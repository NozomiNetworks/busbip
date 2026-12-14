package usbstd

import (
	"fmt"
	"log"
	"sync"

	"busbip"
	"busbip/internal/usbdesc"
)

const (
	ReqGetConfiguration = 0x08
	ReqGetInterface     = 0x0A
	ReqGetStatus        = 0x00
	ReqGetDescriptor    = 0x06
	ReqSetConfiguration = 0x09
	ReqSetInterface     = 0x0B
)

// Control dispatches standard USB requests and delegates non-standard requests
// to the device handler. It also manages shared USB device state
// (configuration, alt settings) so both backends don't duplicate this logic.
type Control struct {
	handler     busbip.Handler
	config      *busbip.DeviceConfig
	descriptors usbdesc.Set
	logger      *log.Logger
	verbose     bool

	mu          sync.RWMutex
	currentCfg  uint8
	altSettings map[uint8]uint8
}

func New(handler busbip.Handler, config *busbip.DeviceConfig, descriptors usbdesc.Set) *Control {
	return &Control{
		handler:     handler,
		config:      config,
		descriptors: descriptors,
		altSettings: make(map[uint8]uint8),
	}
}

// SetVerbose enables detailed protocol logging.
func (c *Control) SetVerbose(logger *log.Logger) {
	c.verbose = true
	c.logger = logger
}

func (c *Control) logf(format string, args ...interface{}) {
	if c.verbose && c.logger != nil {
		c.logger.Printf(format, args...)
	}
}

// Configuration returns the current USB configuration number.
func (c *Control) Configuration() uint8 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.currentCfg
}

// AltSetting returns the current alternate setting for the given interface.
func (c *Control) AltSetting(iface uint8) uint8 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.altSettings[iface]
}

// SetConfiguration validates and updates the current configuration number.
// It clears all alt settings to their defaults when the configuration changes.
func (c *Control) SetConfiguration(cfg uint8) error {
	if !c.IsValidConfiguration(cfg) {
		return fmt.Errorf("usbstd: unsupported configuration %d", cfg)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.currentCfg = cfg
	clear(c.altSettings)
	return nil
}

// SetAltSetting validates and updates the alt setting for an interface.
func (c *Control) SetAltSetting(iface, alt uint8) error {
	if !c.IsValidAltSetting(iface, alt) {
		return fmt.Errorf("usbstd: invalid alt setting %d for interface %d", alt, iface)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.altSettings[iface] = alt
	return nil
}

// IsValidConfiguration returns true if cfg is a valid configuration number
// for this device (0 = unconfigured, 1 = the single configuration).
func (c *Control) IsValidConfiguration(cfg uint8) bool {
	return cfg <= 1
}

// IsValidAltSetting returns true if alt is a valid alternate setting for the
// given interface.
func (c *Control) IsValidAltSetting(iface, alt uint8) bool {
	if int(iface) >= len(c.config.Interfaces) {
		return false
	}
	if alt == 0 {
		return true
	}
	return int(alt-1) < len(c.config.Interfaces[iface].AlternateSettings)
}

// ValidateSetConfiguration parses and validates a SET_CONFIGURATION setup
// packet's wValue, returning the configuration number.
func (c *Control) ValidateSetConfiguration(wValue uint16) (uint8, error) {
	if wValue > 0x00ff {
		return 0, fmt.Errorf("usbstd: invalid SET_CONFIGURATION wValue 0x%04x", wValue)
	}
	cfg := uint8(wValue)
	if !c.IsValidConfiguration(cfg) {
		return 0, fmt.Errorf("usbstd: unsupported configuration %d", cfg)
	}
	return cfg, nil
}

// ValidateSetInterface parses and validates a SET_INTERFACE setup packet's
// wIndex (interface) and wValue (alt setting).
func (c *Control) ValidateSetInterface(wIndex, wValue uint16) (uint8, uint8, error) {
	if wIndex > 0x00ff {
		return 0, 0, fmt.Errorf("usbstd: invalid SET_INTERFACE wIndex 0x%04x", wIndex)
	}
	if wValue > 0x00ff {
		return 0, 0, fmt.Errorf("usbstd: invalid SET_INTERFACE wValue 0x%04x", wValue)
	}
	iface := uint8(wIndex)
	alt := uint8(wValue)
	if !c.IsValidAltSetting(iface, alt) {
		return 0, 0, fmt.Errorf("usbstd: invalid alt setting %d for interface %d", alt, iface)
	}
	return iface, alt, nil
}

// Reset clears the configuration and alt-setting state.
func (c *Control) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.currentCfg = 0
	clear(c.altSettings)
}

// Handle dispatches a control transfer. Standard device requests
// (GET_DESCRIPTOR, SET_CONFIGURATION, SET_INTERFACE) are handled by the
// library. All other requests are forwarded to the user's Handler.
func (c *Control) Handle(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	c.logf("[CTRL] Handle: bmRequestType=0x%02x bRequest=0x%02x wValue=0x%04x wIndex=0x%04x wLength=%d",
		setup.BmRequestType, setup.BRequest, setup.WValue, setup.WIndex, setup.WLength)

	if setup.BmRequestType&0x60 == 0x00 {
		switch setup.BRequest {
		case ReqGetStatus:
			c.logf("[CTRL]   -> GET_STATUS -> [0x00, 0x00]")
			return []byte{0x00, 0x00}, nil
		case ReqGetDescriptor:
			desc, handled, err := c.GetDescriptor(setup)
			if handled {
				c.logf("[CTRL]   -> GET_DESCRIPTOR handled, len=%d err=%v", len(desc), err)
				return desc, err
			}
			c.logf("[CTRL]   -> GET_DESCRIPTOR NOT handled (unknown type 0x%02x), delegating to user handler",
				setup.WValue>>8)
		case ReqGetConfiguration:
			cfg := c.Configuration()
			c.logf("[CTRL]   -> GET_CONFIGURATION -> %d", cfg)
			return []byte{cfg}, nil
		case ReqGetInterface:
			alt := c.AltSetting(uint8(setup.WIndex))
			c.logf("[CTRL]   -> GET_INTERFACE(iface=%d) -> alt=%d", setup.WIndex, alt)
			return []byte{alt}, nil
		case ReqSetConfiguration:
			c.logf("[CTRL]   -> SET_CONFIGURATION(%d)", setup.WValue)
			return nil, nil
		case ReqSetInterface:
			c.logf("[CTRL]   -> SET_INTERFACE(iface=%d, alt=%d), delegating to user handler",
				setup.WIndex, setup.WValue)
			return c.handler.HandleControl(setup, data)
		}
	}

	resp, err := c.handler.HandleControl(setup, data)
	c.logf("[CTRL]   -> user handler returned len=%d err=%v", len(resp), err)
	return resp, err
}

// GetDescriptor handles a standard GET_DESCRIPTOR request. handled=false means
// the descriptor type is not library-owned and should be delegated.
func (c *Control) GetDescriptor(setup busbip.SetupPacket) ([]byte, bool, error) {
	descType := setup.WValue >> 8
	descIndex := setup.WValue & 0xFF

	var desc []byte
	switch descType {
	case usbdesc.DescTypeDevice:
		c.logf("[DESC] GET_DESCRIPTOR type=DEVICE(0x01) index=%d wLength=%d -> len=%d",
			descIndex, setup.WLength, len(c.descriptors.Device))
		desc = c.descriptors.Device
	case usbdesc.DescTypeConfiguration:
		c.logf("[DESC] GET_DESCRIPTOR type=CONFIGURATION(0x02) index=%d wLength=%d -> len=%d",
			descIndex, setup.WLength, len(c.descriptors.Config))
		desc = c.descriptors.Config
	case usbdesc.DescTypeString:
		if int(descIndex) < len(c.descriptors.Strings) {
			c.logf("[DESC] GET_DESCRIPTOR type=STRING(0x03) index=%d wLength=%d -> len=%d",
				descIndex, setup.WLength, len(c.descriptors.Strings[descIndex]))
			desc = c.descriptors.Strings[descIndex]
		} else {
			c.logf("[DESC] GET_DESCRIPTOR type=STRING(0x03) index=%d OUT OF RANGE (max=%d)",
				descIndex, len(c.descriptors.Strings)-1)
			return nil, true, fmt.Errorf("string descriptor index %d out of range", descIndex)
		}
	case usbdesc.DescTypeDeviceQualifier:
		// A full-speed-only device must STALL this request; a high-speed device
		// returns its qualifier. Either way the request is library-owned.
		if c.descriptors.DeviceQualifier == nil {
			c.logf("[DESC] GET_DESCRIPTOR type=DEVICE_QUALIFIER(0x06) -> STALL (full-speed only)")
			return nil, true, fmt.Errorf("device qualifier not available at this speed")
		}
		c.logf("[DESC] GET_DESCRIPTOR type=DEVICE_QUALIFIER(0x06) wLength=%d -> len=%d",
			setup.WLength, len(c.descriptors.DeviceQualifier))
		desc = c.descriptors.DeviceQualifier
	case usbdesc.DescTypeOtherSpeedConfig:
		if c.descriptors.OtherSpeedConfig == nil {
			c.logf("[DESC] GET_DESCRIPTOR type=OTHER_SPEED_CONFIG(0x07) -> STALL (full-speed only)")
			return nil, true, fmt.Errorf("other-speed configuration not available at this speed")
		}
		c.logf("[DESC] GET_DESCRIPTOR type=OTHER_SPEED_CONFIG(0x07) wLength=%d -> len=%d",
			setup.WLength, len(c.descriptors.OtherSpeedConfig))
		desc = c.descriptors.OtherSpeedConfig
	default:
		c.logf("[DESC] GET_DESCRIPTOR type=UNKNOWN(0x%02x) index=%d wLength=%d -> NOT HANDLED (delegating)",
			descType, descIndex, setup.WLength)
		return nil, false, nil
	}

	if uint16(len(desc)) > setup.WLength {
		desc = desc[:setup.WLength]
	}
	return desc, true, nil
}
