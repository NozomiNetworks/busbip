package busbip

import (
	"fmt"
	"log"
	"math/bits"
)

// Direction indicates whether an endpoint is IN (device-to-host) or OUT (host-to-device).
type Direction uint8

const (
	DirOut Direction = 0
	DirIn  Direction = 1
)

// Speed selects the USB bus speed the virtual device is emulated at. The values
// match the kernel's enum usb_device_speed, so they flow directly into both the
// USB/IP devlist record and Raw Gadget's usb_raw_init.speed field.
type Speed uint8

const (
	SpeedFull Speed = 2 // USB 1.1 full speed (12 Mbit/s)
	SpeedHigh Speed = 3 // USB 2.0 high speed (480 Mbit/s)
)

// OrDefault maps the zero value to SpeedFull so a DeviceConfig that does not set
// MaxSpeed keeps its historical USB 1.1 full-speed behaviour.
func (s Speed) OrDefault() Speed {
	if s == 0 {
		return SpeedFull
	}
	return s
}

// hsBulkMaxPacketSize is the only legal wMaxPacketSize for a high-speed bulk
// endpoint.
const hsBulkMaxPacketSize = 512

// AdjustEndpointForSpeed returns ep with its MaxPacketSize corrected for the
// given bus speed. At high speed bulk endpoints must use a 512-byte max packet;
// interrupt and isochronous endpoints keep their caller-chosen size (their wire
// bInterval is re-encoded separately via WireInterval). At full speed the
// endpoint is returned unchanged.
func AdjustEndpointForSpeed(ep EndpointDesc, speed Speed) EndpointDesc {
	if speed.OrDefault() == SpeedHigh && ep.TransferType == TransferBulk {
		ep.MaxPacketSize = hsBulkMaxPacketSize
	}
	return ep
}

// WireInterval returns the bInterval byte to place in an endpoint descriptor for
// the given speed. EndpointDesc.Interval is always expressed in milliseconds
// (full-speed frame units). At full speed it is emitted verbatim. At high speed
// interrupt and isochronous endpoints use a 2^(bInterval-1) microframe (125 us)
// encoding, so the millisecond period is converted to the nearest power-of-two
// microframe exponent (1 ms = 8 microframes -> bInterval 4) and clamped to the
// legal 1..16 range.
func WireInterval(ep EndpointDesc, speed Speed) uint8 {
	if speed.OrDefault() != SpeedHigh {
		return ep.Interval
	}
	if ep.TransferType != TransferInterrupt && ep.TransferType != TransferIsochronous {
		return ep.Interval
	}
	if ep.Interval == 0 {
		return 0
	}
	// microframes = Interval(ms) * 8; bInterval = log2(microframes) + 1.
	microframes := uint32(ep.Interval) * 8
	exp := bits.Len32(microframes) - 1 // floor(log2(microframes))
	bInterval := exp + 1
	if bInterval < 1 {
		bInterval = 1
	}
	if bInterval > 16 {
		bInterval = 16
	}
	return uint8(bInterval)
}

// TransferType indicates the USB transfer type of an endpoint.
type TransferType uint8

const (
	TransferBulk        TransferType = 0 // default for backwards compatibility
	TransferInterrupt   TransferType = 1
	TransferIsochronous TransferType = 2
)

// IsoSyncType indicates the synchronisation type for isochronous endpoints.
// These values correspond to bits [3:2] of the endpoint bmAttributes field.
type IsoSyncType uint8

const (
	IsoSyncNone     IsoSyncType = 0 // No synchronisation
	IsoSyncAsync    IsoSyncType = 1 // Asynchronous
	IsoSyncAdaptive IsoSyncType = 2 // Adaptive
	IsoSyncSync     IsoSyncType = 3 // Synchronous
)

// DeviceClass represents the bDeviceClass byte of the device descriptor, with
// the base class values defined by the USB-IF
// (https://www.usb.org/defined-class-codes). Whether a base class may appear
// in the device descriptor, the interface descriptors, or both is annotated
// per constant; busbip forwards the byte as configured regardless, so
// non-conforming values remain usable for host-stack research.
type DeviceClass uint8

const (
	// DeviceClassPerInterface signals that class code information lives in
	// the interface descriptors. This is the normal choice for composite
	// (multi-function) gadgets.
	DeviceClassPerInterface   DeviceClass = 0x00
	DeviceClassAudio          DeviceClass = 0x01 // Audio; interface descriptor only
	DeviceClassCDC            DeviceClass = 0x02 // Communications and CDC Control; device or interface
	DeviceClassHID            DeviceClass = 0x03 // HID; interface descriptor only
	DeviceClassPhysical       DeviceClass = 0x05 // Physical; interface descriptor only
	DeviceClassImage          DeviceClass = 0x06 // Still Imaging; interface descriptor only
	DeviceClassPrinter        DeviceClass = 0x07 // Printer; interface descriptor only
	DeviceClassMassStorage    DeviceClass = 0x08 // Mass Storage; interface descriptor only
	DeviceClassHub            DeviceClass = 0x09 // Hub; device descriptor only (see DeviceProtocolHub*)
	DeviceClassCDCData        DeviceClass = 0x0A // CDC-Data; interface descriptor only
	DeviceClassSmartCard      DeviceClass = 0x0B // Smart Card; interface descriptor only
	DeviceClassContentSec     DeviceClass = 0x0D // Content Security; interface descriptor only
	DeviceClassVideo          DeviceClass = 0x0E // Video; interface descriptor only
	DeviceClassHealthcare     DeviceClass = 0x0F // Personal Healthcare; interface descriptor only
	DeviceClassAudioVideo     DeviceClass = 0x10 // Audio/Video; interface descriptor only
	DeviceClassBillboard      DeviceClass = 0x11 // Billboard; device descriptor only
	DeviceClassTypeCBridge    DeviceClass = 0x12 // USB Type-C Bridge; interface descriptor only
	DeviceClassBulkDisplay    DeviceClass = 0x13 // USB Bulk Display Protocol; interface descriptor only
	DeviceClassMCTP           DeviceClass = 0x14 // MCTP over USB; interface descriptor only
	DeviceClassI3C            DeviceClass = 0x3C // I3C; interface descriptor only
	DeviceClassDiagnostic     DeviceClass = 0xDC // Diagnostic / debug; device or interface
	DeviceClassWireless       DeviceClass = 0xE0 // Wireless Controller; interface descriptor only (Bluetooth also device)
	DeviceClassMisc           DeviceClass = 0xEF // Miscellaneous; device or interface (e.g. IAD, see DeviceProtocolIAD)
	DeviceClassAppSpecific    DeviceClass = 0xFE // Application Specific; interface descriptor only
	DeviceClassVendorSpecific DeviceClass = 0xFF // Vendor Specific; device or interface
)

// DeviceSubClass represents the bDeviceSubClass byte of the device
// descriptor. Subclass codes are namespaced by base class; the constants
// below cover the device-level triples USB-IF defines, plus the catch-alls.
type DeviceSubClass uint8

const (
	DeviceSubClassNone           DeviceSubClass = 0x00 // Used by hub, billboard, CDC and other single-subclass devices
	DeviceSubClassSync           DeviceSubClass = 0x01 // Misc (0xEF): Active Sync / Palm Sync
	DeviceSubClassCommon         DeviceSubClass = 0x02 // Misc (0xEF): common class; pair with DeviceProtocolIAD
	DeviceSubClassRNDIS          DeviceSubClass = 0x04 // Misc (0xEF): RNDIS (with protocol 0x01 = RNDIS over Ethernet)
	DeviceSubClassVendorSpecific DeviceSubClass = 0xFF
)

// DeviceProtocol represents the bDeviceProtocol byte of the device
// descriptor. Protocol codes are namespaced by base class; the constants
// below cover the device-level triples USB-IF defines, plus the catch-alls.
type DeviceProtocol uint8

const (
	DeviceProtocolNone           DeviceProtocol = 0x00
	DeviceProtocolIAD            DeviceProtocol = 0x01 // Misc (0xEF) common class: IAD, as used by CDC composite gadgets
	DeviceProtocolHubFullSpeed   DeviceProtocol = 0x00 // Hub (0x09): full-speed hub
	DeviceProtocolHubSingleTT    DeviceProtocol = 0x01 // Hub (0x09): hi-speed hub with single TT
	DeviceProtocolHubMultiTT     DeviceProtocol = 0x02 // Hub (0x09): hi-speed hub with multiple TTs
	DeviceProtocolVendorSpecific DeviceProtocol = 0xFF
)

// DeviceClassProvider is an optional Handler extension for handlers that model
// a USB class with a fixed device-descriptor class code triple. CDC handlers,
// for example, supply DeviceClassMisc/DeviceClassCommon/DeviceProtocolIAD
// because their functions are described with Interface Association
// Descriptors. Handlers whose class information lives only in the interface
// descriptors (HID, MSC, ...) need not implement it: the zero value already
// means DeviceClassPerInterface.
type DeviceClassProvider interface {
	DeviceClassTriple() (DeviceClass, DeviceSubClass, DeviceProtocol)
}

// InterfaceDescriptorsProvider is an optional Handler extension for handlers
// that know their full interface descriptor set. Handlers such as CDC, HID,
// MSC, audio, and UVC expose it already; ApplyHandlerDefaults injects it when
// DeviceConfig.Interfaces is empty, so callers can point the config at the
// handler alone.
type InterfaceDescriptorsProvider interface {
	InterfaceDescriptors() []InterfaceDesc
}

// ConfigDescriptorsProvider is an optional Handler extension for handlers that
// produce config-level extra descriptors (e.g. IADs). ApplyHandlerDefaults
// injects it when DeviceConfig.ConfigExtraDescriptors is empty.
type ConfigDescriptorsProvider interface {
	ConfigDescriptors() []byte
}

// ExtraStringsProvider is an optional Handler extension for handlers that need
// additional string descriptors (e.g. the ECM MAC address). These must be
// added to DeviceConfig.ExtraStrings; ApplyHandlerDefaults injects it when
// ExtraStrings is empty.
type ExtraStringsProvider interface {
	ExtraStrings() []string
}

// ApplyHandlerDefaults fills cfg from optional Handler extensions, field by
// field: the device class triple from a DeviceClassProvider when all three
// bytes are zero, the interface descriptors from an InterfaceDescriptorsProvider
// when Interfaces is empty, the config-level extra descriptors from a
// ConfigDescriptorsProvider when ConfigExtraDescriptors is empty, and extra
// strings from an ExtraStringsProvider when ExtraStrings is empty. Any
// explicitly configured field is kept as-is. Backends call it before building
// descriptors.
func ApplyHandlerDefaults(cfg DeviceConfig) DeviceConfig {
	if cfg.DeviceClass == 0 && cfg.DeviceSubClass == 0 && cfg.DeviceProtocol == 0 {
		if provider, ok := cfg.Handler.(DeviceClassProvider); ok {
			cfg.DeviceClass, cfg.DeviceSubClass, cfg.DeviceProtocol = provider.DeviceClassTriple()
		}
	}
	if len(cfg.Interfaces) == 0 {
		if provider, ok := cfg.Handler.(InterfaceDescriptorsProvider); ok {
			cfg.Interfaces = provider.InterfaceDescriptors()
		}
	}
	if len(cfg.ConfigExtraDescriptors) == 0 {
		if provider, ok := cfg.Handler.(ConfigDescriptorsProvider); ok {
			cfg.ConfigExtraDescriptors = provider.ConfigDescriptors()
		}
	}
	if len(cfg.ExtraStrings) == 0 {
		if provider, ok := cfg.Handler.(ExtraStringsProvider); ok {
			cfg.ExtraStrings = provider.ExtraStrings()
		}
	}
	return cfg
}

// EndpointDesc describes an endpoint exposed by the virtual device.
type EndpointDesc struct {
	Number           uint8     // 1-15
	Direction        Direction // DirIn or DirOut
	MaxPacketSize    uint16
	TransferType     TransferType // TransferBulk, TransferInterrupt, or TransferIsochronous
	IsoSyncType      IsoSyncType  // Synchronisation type for isochronous endpoints (bits [3:2] of bmAttributes)
	Interval         uint8        // polling interval in ms (required for interrupt and isochronous endpoints)
	ExtraDescriptors []byte       // Class-specific endpoint descriptors (e.g., CS_ENDPOINT for audio)
}

// InterfaceAltSetting describes an alternate setting for a USB interface.
// The Class, SubClass, and Protocol are inherited from the parent InterfaceDesc.
type InterfaceAltSetting struct {
	Endpoints        []EndpointDesc
	ExtraDescriptors []byte
}

// InterfaceDesc describes a USB interface with its class codes and endpoints.
// The fields describe alternate setting 0. Additional alternate settings
// (1, 2, ...) can be specified via AlternateSettings.
type InterfaceDesc struct {
	Class             DeviceClass
	SubClass          DeviceSubClass
	Protocol          DeviceProtocol
	Endpoints         []EndpointDesc
	ExtraDescriptors  []byte                // Class-specific descriptors (e.g., HID descriptor)
	AlternateSettings []InterfaceAltSetting // additional alt settings (1, 2, ...)
}

// Descriptor type constants (exported for class implementations).
const (
	DescTypeHID       = 0x21
	DescTypeHIDReport = 0x22
	DescTypeIAD       = 0x0B
)

// USB wire constants for descriptor building.
const (
	WireDescTypeInterface = 4
	WireDescTypeEndpoint  = 5

	WireDirIn = 0x80

	WireTransferIsochronous = 0x01
	WireTransferBulk        = 0x02
	WireTransferInterrupt   = 0x03
)

// WireTransferType maps a TransferType enum to its USB wire value.
func WireTransferType(t TransferType) uint8 {
	switch t {
	case TransferIsochronous:
		return WireTransferIsochronous
	case TransferInterrupt:
		return WireTransferInterrupt
	default:
		return WireTransferBulk
	}
}

// WireEndpointAttributes returns the full bmAttributes byte for an endpoint,
// combining transfer type (bits [1:0]) and isochronous sync type (bits [3:2]).
func WireEndpointAttributes(ep EndpointDesc) uint8 {
	attr := WireTransferType(ep.TransferType)
	if ep.TransferType == TransferIsochronous {
		attr |= (uint8(ep.IsoSyncType) & 0x03) << 2
	}
	return attr
}

// WireEndpointAddress returns the USB endpoint address byte
// (endpoint number | direction bit).
func WireEndpointAddress(number uint8, dir Direction) uint8 {
	if dir == DirIn {
		return number | WireDirIn
	}
	return number
}

// ValidateEndpoint checks that an endpoint descriptor has valid values.
func ValidateEndpoint(ep EndpointDesc) error {
	if ep.Number == 0 || ep.Number > 15 {
		return fmt.Errorf("busbip: endpoint number must be 1-15, got %d", ep.Number)
	}
	if ep.TransferType == TransferInterrupt && ep.Interval == 0 {
		return fmt.Errorf("busbip: interrupt endpoint %d must have non-zero Interval", ep.Number)
	}
	if ep.TransferType == TransferIsochronous && ep.Interval == 0 {
		return fmt.Errorf("busbip: isochronous endpoint %d must have non-zero Interval", ep.Number)
	}
	if ep.TransferType == TransferIsochronous && ep.IsoSyncType > 3 {
		return fmt.Errorf("busbip: isochronous endpoint %d IsoSyncType must be 0-3, got %d", ep.Number, ep.IsoSyncType)
	}
	return nil
}

// ValidateDeviceConfig validates the device configuration, checking that
// all endpoint descriptors have valid values.
func ValidateDeviceConfig(cfg DeviceConfig) error {
	for _, iface := range cfg.Interfaces {
		for _, ep := range iface.Endpoints {
			if err := ValidateEndpoint(ep); err != nil {
				return err
			}
		}
		for _, alt := range iface.AlternateSettings {
			for _, ep := range alt.Endpoints {
				if err := ValidateEndpoint(ep); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// WarnDeviceConfig logs non-fatal warnings about endpoint descriptors that are
// legal for busbip to forward but that real USB hosts are likely to reject.
//
// busbip intentionally forwards malformed descriptors as-is (e.g. for security
// research and fuzzing host stacks), so these conditions are warned about here
// rather than rejected by ValidateDeviceConfig. If logger is nil, nothing is
// emitted.
//
// Currently it flags a zero wMaxPacketSize: every endpoint described by
// EndpointDesc is a non-control endpoint (control is the implicit EP0, not
// modelled here), and a maximum packet size of 0 is invalid for any such
// endpoint.
func WarnDeviceConfig(cfg DeviceConfig, logger *log.Logger) {
	if logger == nil {
		return
	}
	warnEndpoint := func(ep EndpointDesc) {
		if ep.MaxPacketSize == 0 {
			logger.Printf("busbip: WARNING: endpoint 0x%02x declares wMaxPacketSize=0; "+
				"forwarding it as configured, but a zero maximum packet size is invalid "+
				"for a non-control endpoint and will most likely be rejected by real host "+
				"hardware and by the Windows USB kernel stack",
				WireEndpointAddress(ep.Number, ep.Direction))
		}
	}
	for _, iface := range cfg.Interfaces {
		for _, ep := range iface.Endpoints {
			warnEndpoint(ep)
		}
		for _, alt := range iface.AlternateSettings {
			for _, ep := range alt.Endpoints {
				warnEndpoint(ep)
			}
		}
	}
}

// DeviceConfig holds the virtual device's USB identity and interfaces.
type DeviceConfig struct {
	VendorID  uint16
	ProductID uint16
	// MaxSpeed selects the emulated bus speed. The zero value defaults to
	// SpeedFull (USB 1.1). Set SpeedHigh to emulate a USB 2.0 high-speed device;
	// the library then advertises bcdUSB 0x0200, emits the device-qualifier and
	// other-speed-configuration descriptors, and corrects endpoint sizing.
	MaxSpeed               Speed
	BcdDevice              uint16
	DeviceClass            DeviceClass
	DeviceSubClass         DeviceSubClass
	DeviceProtocol         DeviceProtocol
	Manufacturer           string
	Product                string
	SerialNumber           string
	ExtraStrings           []string // Additional string descriptors (indices 4, 5, ...)
	Interfaces             []InterfaceDesc
	ConfigExtraDescriptors []byte // Raw bytes inserted before interfaces in config descriptor (e.g., IAD)
	FakeWTotalLength       uint16 // Override wTotalLength in config descriptor (0 = use real value)
	CraftedConfigDesc      []byte // When non-nil, replaces the entire auto-generated configuration descriptor.
	// The caller is responsible for providing a valid (or intentionally
	// malformed) USB configuration descriptor including the 9-byte header.
	// Useful for security research where malformed descriptors are needed
	// that cannot be expressed through the normal InterfaceDesc API.
	Handler Handler
	Logger  *log.Logger
	Verbose bool // When true, log detailed USB protocol traces (control transfers, descriptors, etc.)
}
