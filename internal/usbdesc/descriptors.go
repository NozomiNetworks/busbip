package usbdesc

import (
	"encoding/binary"

	"busbip"
)

// USB descriptor type constants.
const (
	DescTypeDevice           = 1
	DescTypeConfiguration    = 2
	DescTypeString           = 3
	DescTypeDeviceQualifier  = 6
	DescTypeOtherSpeedConfig = 7
)

// bcdUSB values by emulated speed.
const (
	bcdUSB11 = 0x0110
	bcdUSB20 = 0x0200
)

// Set holds the pre-built USB descriptors for a device.
type Set struct {
	Device  []byte
	Config  []byte
	Strings [][]byte // index 0 = language, 1 = manufacturer, 2 = product, 3 = serial

	// DeviceQualifier and OtherSpeedConfig are only populated for high-speed
	// devices (cfg.MaxSpeed == SpeedHigh); they are nil otherwise. A full-speed
	// device must STALL GET_DESCRIPTOR requests for these types.
	DeviceQualifier  []byte // DEVICE_QUALIFIER (type 6)
	OtherSpeedConfig []byte // OTHER_SPEED_CONFIGURATION (type 7)
}

// Build precomputes the descriptor set for cfg.
func Build(cfg *busbip.DeviceConfig) Set {
	set := Set{
		Device:  BuildDeviceDescriptor(cfg),
		Config:  BuildConfigDescriptor(cfg),
		Strings: BuildStringDescriptors(cfg),
	}
	if cfg.MaxSpeed.OrDefault() == busbip.SpeedHigh {
		set.DeviceQualifier = BuildDeviceQualifier(cfg)
		set.OtherSpeedConfig = BuildOtherSpeedConfig(cfg)
	}
	return set
}

func bcdUSBForSpeed(speed busbip.Speed) uint16 {
	if speed.OrDefault() == busbip.SpeedHigh {
		return bcdUSB20
	}
	return bcdUSB11
}

func BuildDeviceDescriptor(cfg *busbip.DeviceConfig) []byte {
	d := make([]byte, 18)
	d[0] = 18             // bLength
	d[1] = DescTypeDevice // bDescriptorType
	binary.LittleEndian.PutUint16(d[2:4], bcdUSBForSpeed(cfg.MaxSpeed))
	d[4] = uint8(cfg.DeviceClass)    // bDeviceClass
	d[5] = uint8(cfg.DeviceSubClass) // bDeviceSubClass
	d[6] = uint8(cfg.DeviceProtocol) // bDeviceProtocol
	d[7] = 64                        // bMaxPacketSize0
	binary.LittleEndian.PutUint16(d[8:10], cfg.VendorID)
	binary.LittleEndian.PutUint16(d[10:12], cfg.ProductID)
	binary.LittleEndian.PutUint16(d[12:14], cfg.BcdDevice)
	d[14] = 1 // iManufacturer
	d[15] = 2 // iProduct
	d[16] = 3 // iSerialNumber
	d[17] = 1 // bNumConfigurations
	return d
}

// BuildDeviceQualifier builds the DEVICE_QUALIFIER descriptor (type 6), which a
// high-speed-capable device must expose. It mirrors the device descriptor but
// reports the bMaxPacketSize0 and bNumConfigurations that would apply at the
// other speed (identical here).
func BuildDeviceQualifier(cfg *busbip.DeviceConfig) []byte {
	d := make([]byte, 10)
	d[0] = 10                      // bLength
	d[1] = DescTypeDeviceQualifier // bDescriptorType
	binary.LittleEndian.PutUint16(d[2:4], bcdUSBForSpeed(cfg.MaxSpeed))
	d[4] = uint8(cfg.DeviceClass)    // bDeviceClass
	d[5] = uint8(cfg.DeviceSubClass) // bDeviceSubClass
	d[6] = uint8(cfg.DeviceProtocol) // bDeviceProtocol
	d[7] = 64                        // bMaxPacketSize0 for other speed
	d[8] = 1                         // bNumConfigurations
	d[9] = 0                         // bReserved
	return d
}

// BuildOtherSpeedConfig builds the OTHER_SPEED_CONFIGURATION descriptor (type 7):
// the configuration the device would use at the other speed. For a high-speed
// device the other speed is full speed, so endpoints are sized accordingly and
// only the leading bDescriptorType byte differs from a full-speed configuration
// descriptor.
func BuildOtherSpeedConfig(cfg *busbip.DeviceConfig) []byte {
	d := buildConfigDescriptorForSpeed(cfg, busbip.SpeedFull)
	if len(d) > 1 {
		d[1] = DescTypeOtherSpeedConfig
	}
	return d
}

func BuildConfigDescriptor(cfg *busbip.DeviceConfig) []byte {
	return buildConfigDescriptorForSpeed(cfg, cfg.MaxSpeed.OrDefault())
}

func buildConfigDescriptorForSpeed(cfg *busbip.DeviceConfig, speed busbip.Speed) []byte {
	// If the caller supplied a pre-built (possibly malformed) config
	// descriptor, return it verbatim.  This is used for security research
	// where intentionally broken descriptors are needed.
	if len(cfg.CraftedConfigDesc) > 0 {
		out := make([]byte, len(cfg.CraftedConfigDesc))
		copy(out, cfg.CraftedConfigDesc)
		return out
	}

	numIfaces := len(cfg.Interfaces)
	epLen := 7
	ifaceLen := 9

	totalLen := 9 + len(cfg.ConfigExtraDescriptors)
	for _, iface := range cfg.Interfaces {
		totalLen += ifaceLen + len(iface.ExtraDescriptors)
		for _, ep := range iface.Endpoints {
			totalLen += epLen + len(ep.ExtraDescriptors)
		}
		for _, alt := range iface.AlternateSettings {
			totalLen += ifaceLen + len(alt.ExtraDescriptors)
			for _, ep := range alt.Endpoints {
				totalLen += epLen + len(ep.ExtraDescriptors)
			}
		}
	}

	d := make([]byte, 0, totalLen)

	confDesc := make([]byte, 9)
	confDesc[0] = 9
	confDesc[1] = DescTypeConfiguration
	binary.LittleEndian.PutUint16(confDesc[2:4], uint16(totalLen))
	if cfg.FakeWTotalLength > 0 {
		binary.LittleEndian.PutUint16(confDesc[2:4], cfg.FakeWTotalLength) // override for vuln research
	}
	confDesc[4] = uint8(numIfaces)
	confDesc[5] = 1
	confDesc[6] = 0
	confDesc[7] = 0x80
	confDesc[8] = 50
	d = append(d, confDesc...)

	if len(cfg.ConfigExtraDescriptors) > 0 {
		d = append(d, cfg.ConfigExtraDescriptors...)
	}

	for ifNum, iface := range cfg.Interfaces {
		d = appendInterfaceDescriptor(d, uint8(ifNum), 0, iface.Class, iface.SubClass, iface.Protocol, iface.ExtraDescriptors, iface.Endpoints, speed)
		for altIdx, alt := range iface.AlternateSettings {
			d = appendInterfaceDescriptor(d, uint8(ifNum), uint8(altIdx+1), iface.Class, iface.SubClass, iface.Protocol, alt.ExtraDescriptors, alt.Endpoints, speed)
		}
	}

	return d
}

func appendInterfaceDescriptor(d []byte, ifNum, altSetting uint8, class busbip.DeviceClass, subClass busbip.DeviceSubClass, protocol busbip.DeviceProtocol, extraDesc []byte, endpoints []busbip.EndpointDesc, speed busbip.Speed) []byte {
	ifDesc := make([]byte, 9)
	ifDesc[0] = 9
	ifDesc[1] = busbip.WireDescTypeInterface
	ifDesc[2] = ifNum
	ifDesc[3] = altSetting
	ifDesc[4] = uint8(len(endpoints))
	ifDesc[5] = uint8(class)
	ifDesc[6] = uint8(subClass)
	ifDesc[7] = uint8(protocol)
	ifDesc[8] = 0
	d = append(d, ifDesc...)

	if len(extraDesc) > 0 {
		d = append(d, extraDesc...)
	}

	for _, ep := range endpoints {
		ep = busbip.AdjustEndpointForSpeed(ep, speed)
		epDesc := make([]byte, 7)
		epDesc[0] = 7
		epDesc[1] = busbip.WireDescTypeEndpoint
		epDesc[2] = busbip.WireEndpointAddress(ep.Number, ep.Direction)
		epDesc[3] = busbip.WireEndpointAttributes(ep)
		binary.LittleEndian.PutUint16(epDesc[4:6], ep.MaxPacketSize)
		epDesc[6] = busbip.WireInterval(ep, speed)
		d = append(d, epDesc...)
		if len(ep.ExtraDescriptors) > 0 {
			d = append(d, ep.ExtraDescriptors...)
		}
	}

	return d
}

func BuildStringDescriptors(cfg *busbip.DeviceConfig) [][]byte {
	strs := make([][]byte, 4+len(cfg.ExtraStrings))
	strs[0] = []byte{4, DescTypeString, 0x09, 0x04}
	strs[1] = EncodeStringDescriptor(cfg.Manufacturer)
	strs[2] = EncodeStringDescriptor(cfg.Product)
	strs[3] = EncodeStringDescriptor(cfg.SerialNumber)
	for i, s := range cfg.ExtraStrings {
		strs[4+i] = EncodeStringDescriptor(s)
	}
	return strs
}

func EncodeStringDescriptor(s string) []byte {
	runes := []rune(s)
	if len(runes) > 126 {
		runes = runes[:126]
	}
	bLen := 2 + len(runes)*2
	d := make([]byte, bLen)
	d[0] = byte(bLen)
	d[1] = DescTypeString
	for i, r := range runes {
		binary.LittleEndian.PutUint16(d[2+i*2:], uint16(r))
	}
	return d
}
