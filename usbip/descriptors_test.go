package usbip

import (
	"encoding/binary"
	"testing"

	"busbip"
)

func TestBuildDeviceDescriptor(t *testing.T) {
	cfg := testConfig()
	d := buildDeviceDescriptor(cfg)

	if len(d) != 18 {
		t.Fatalf("length = %d, want 18", len(d))
	}
	if d[0] != 18 {
		t.Errorf("bLength = %d, want 18", d[0])
	}
	if d[1] != descTypeDevice {
		t.Errorf("bDescriptorType = %d, want %d", d[1], descTypeDevice)
	}

	bcdUSB := binary.LittleEndian.Uint16(d[2:4])
	if bcdUSB != 0x0110 {
		t.Errorf("bcdUSB = 0x%04x, want 0x0110", bcdUSB)
	}

	if d[4] != 0xFF {
		t.Errorf("bDeviceClass = 0x%02x, want 0xFF", d[4])
	}
	if d[7] != 64 {
		t.Errorf("bMaxPacketSize0 = %d, want 64", d[7])
	}

	vid := binary.LittleEndian.Uint16(d[8:10])
	if vid != 0x1234 {
		t.Errorf("idVendor = 0x%04x, want 0x1234", vid)
	}

	pid := binary.LittleEndian.Uint16(d[10:12])
	if pid != 0x5678 {
		t.Errorf("idProduct = 0x%04x, want 0x5678", pid)
	}

	bcd := binary.LittleEndian.Uint16(d[12:14])
	if bcd != 0x0100 {
		t.Errorf("bcdDevice = 0x%04x, want 0x0100", bcd)
	}

	if d[14] != 1 || d[15] != 2 || d[16] != 3 {
		t.Errorf("string indices = [%d,%d,%d], want [1,2,3]", d[14], d[15], d[16])
	}
	if d[17] != 1 {
		t.Errorf("bNumConfigurations = %d, want 1", d[17])
	}
}

func TestBuildConfigDescriptor(t *testing.T) {
	cfg := testConfig()
	d := buildConfigDescriptor(cfg)

	// 9 (config) + 9 (interface) + 2*7 (endpoints) = 32
	expectedLen := 32
	if len(d) != expectedLen {
		t.Fatalf("length = %d, want %d", len(d), expectedLen)
	}

	// Config descriptor header
	if d[0] != 9 {
		t.Errorf("config bLength = %d, want 9", d[0])
	}
	if d[1] != descTypeConfiguration {
		t.Errorf("config bDescriptorType = %d, want %d", d[1], descTypeConfiguration)
	}
	wTotalLength := binary.LittleEndian.Uint16(d[2:4])
	if wTotalLength != uint16(expectedLen) {
		t.Errorf("wTotalLength = %d, want %d", wTotalLength, expectedLen)
	}
	if d[4] != 1 {
		t.Errorf("bNumInterfaces = %d, want 1", d[4])
	}

	// Interface descriptor at offset 9
	iface := d[9:]
	if iface[0] != 9 {
		t.Errorf("iface bLength = %d, want 9", iface[0])
	}
	if iface[1] != busbip.WireDescTypeInterface {
		t.Errorf("iface bDescriptorType = %d, want %d", iface[1], busbip.WireDescTypeInterface)
	}
	if iface[4] != 2 {
		t.Errorf("bNumEndpoints = %d, want 2", iface[4])
	}
	if iface[5] != 0xFF {
		t.Errorf("bInterfaceClass = 0x%02x, want 0xFF", iface[5])
	}

	// Endpoint 1 OUT at offset 18
	ep1 := d[18:]
	if ep1[0] != 7 {
		t.Errorf("ep1 bLength = %d, want 7", ep1[0])
	}
	if ep1[1] != busbip.WireDescTypeEndpoint {
		t.Errorf("ep1 bDescriptorType = %d, want %d", ep1[1], busbip.WireDescTypeEndpoint)
	}
	if ep1[2] != 0x01 { // endpoint 1, OUT (no 0x80 bit)
		t.Errorf("ep1 address = 0x%02x, want 0x01", ep1[2])
	}
	if ep1[3] != busbip.WireTransferBulk {
		t.Errorf("ep1 bmAttributes = 0x%02x, want 0x%02x", ep1[3], busbip.WireTransferBulk)
	}
	maxPkt := binary.LittleEndian.Uint16(ep1[4:6])
	if maxPkt != 512 {
		t.Errorf("ep1 wMaxPacketSize = %d, want 512", maxPkt)
	}

	// Endpoint 2 IN at offset 25
	ep2 := d[25:]
	if ep2[2] != 0x82 { // endpoint 2, IN (0x80 bit set)
		t.Errorf("ep2 address = 0x%02x, want 0x82", ep2[2])
	}
}

func TestBuildConfigDescriptorSingleEndpoint(t *testing.T) {
	cfg := &busbip.DeviceConfig{
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVendorSpecific,
				Endpoints: []busbip.EndpointDesc{
					{Number: 3, Direction: busbip.DirIn, MaxPacketSize: 64},
				},
			},
		},
	}
	d := buildConfigDescriptor(cfg)

	expectedLen := 9 + 9 + 7
	if len(d) != expectedLen {
		t.Fatalf("length = %d, want %d", len(d), expectedLen)
	}

	iface := d[9:]
	if iface[4] != 1 {
		t.Errorf("bNumEndpoints = %d, want 1", iface[4])
	}

	ep := d[18:]
	if ep[2] != 0x83 {
		t.Errorf("ep address = 0x%02x, want 0x83", ep[2])
	}
	maxPkt := binary.LittleEndian.Uint16(ep[4:6])
	if maxPkt != 64 {
		t.Errorf("wMaxPacketSize = %d, want 64", maxPkt)
	}
}

func TestBuildConfigDescriptorInterrupt(t *testing.T) {
	cfg := &busbip.DeviceConfig{
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVendorSpecific,
				Endpoints: []busbip.EndpointDesc{
					{Number: 3, Direction: busbip.DirOut, MaxPacketSize: 64, TransferType: busbip.TransferInterrupt, Interval: 10},
					{Number: 4, Direction: busbip.DirIn, MaxPacketSize: 64, TransferType: busbip.TransferInterrupt, Interval: 10},
				},
			},
		},
	}
	d := buildConfigDescriptor(cfg)

	// 9 (config) + 9 (interface) + 2*7 (endpoints) = 32
	expectedLen := 32
	if len(d) != expectedLen {
		t.Fatalf("length = %d, want %d", len(d), expectedLen)
	}

	// Endpoint 1 (interrupt OUT) at offset 18
	ep1 := d[18:]
	if ep1[2] != 0x03 { // endpoint 3, OUT
		t.Errorf("ep1 address = 0x%02x, want 0x03", ep1[2])
	}
	if ep1[3] != busbip.WireTransferInterrupt {
		t.Errorf("ep1 bmAttributes = 0x%02x, want 0x%02x", ep1[3], busbip.WireTransferInterrupt)
	}
	if ep1[6] != 10 {
		t.Errorf("ep1 bInterval = %d, want 10", ep1[6])
	}

	// Endpoint 2 (interrupt IN) at offset 25
	ep2 := d[25:]
	if ep2[2] != 0x84 { // endpoint 4, IN
		t.Errorf("ep2 address = 0x%02x, want 0x84", ep2[2])
	}
	if ep2[3] != busbip.WireTransferInterrupt {
		t.Errorf("ep2 bmAttributes = 0x%02x, want 0x%02x", ep2[3], busbip.WireTransferInterrupt)
	}
	if ep2[6] != 10 {
		t.Errorf("ep2 bInterval = %d, want 10", ep2[6])
	}
}

func TestBuildConfigDescriptorMultipleInterfaces(t *testing.T) {
	cfg := &busbip.DeviceConfig{
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 512},
				},
			},
			{
				Class:    busbip.DeviceClassHID,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64, TransferType: busbip.TransferInterrupt, Interval: 10},
				},
			},
		},
	}
	d := buildConfigDescriptor(cfg)

	// 9 (config) + 9 (iface0) + 7 (ep) + 9 (iface1) + 7 (ep) = 41
	expectedLen := 41
	if len(d) != expectedLen {
		t.Fatalf("length = %d, want %d", len(d), expectedLen)
	}

	// bNumInterfaces
	if d[4] != 2 {
		t.Errorf("bNumInterfaces = %d, want 2", d[4])
	}

	wTotalLength := binary.LittleEndian.Uint16(d[2:4])
	if wTotalLength != uint16(expectedLen) {
		t.Errorf("wTotalLength = %d, want %d", wTotalLength, expectedLen)
	}

	// Interface 0 at offset 9
	if0 := d[9:]
	if if0[1] != busbip.WireDescTypeInterface {
		t.Errorf("iface0 type = %d, want %d", if0[1], busbip.WireDescTypeInterface)
	}
	if if0[2] != 0 {
		t.Errorf("iface0 number = %d, want 0", if0[2])
	}
	if if0[4] != 1 {
		t.Errorf("iface0 bNumEndpoints = %d, want 1", if0[4])
	}
	if if0[5] != uint8(busbip.DeviceClassVendorSpecific) {
		t.Errorf("iface0 class = 0x%02x, want 0x%02x", if0[5], busbip.DeviceClassVendorSpecific)
	}

	// Interface 1 at offset 9+9+7 = 25
	if1 := d[25:]
	if if1[1] != busbip.WireDescTypeInterface {
		t.Errorf("iface1 type = %d, want %d", if1[1], busbip.WireDescTypeInterface)
	}
	if if1[2] != 1 {
		t.Errorf("iface1 number = %d, want 1", if1[2])
	}
	if if1[4] != 1 {
		t.Errorf("iface1 bNumEndpoints = %d, want 1", if1[4])
	}
	if if1[5] != uint8(busbip.DeviceClassHID) {
		t.Errorf("iface1 class = 0x%02x, want 0x%02x", if1[5], busbip.DeviceClassHID)
	}

	// Endpoint in interface 1 at offset 25+9 = 34
	ep := d[34:]
	if ep[2] != 0x82 { // endpoint 2, IN
		t.Errorf("ep address = 0x%02x, want 0x82", ep[2])
	}
	if ep[3] != busbip.WireTransferInterrupt {
		t.Errorf("ep bmAttributes = 0x%02x, want 0x%02x", ep[3], busbip.WireTransferInterrupt)
	}
	if ep[6] != 10 {
		t.Errorf("ep bInterval = %d, want 10", ep[6])
	}
}

func TestBuildConfigDescriptorIsochronous(t *testing.T) {
	cfg := &busbip.DeviceConfig{
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVideo,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 1023, TransferType: busbip.TransferIsochronous, Interval: 1},
				},
			},
		},
	}
	d := buildConfigDescriptor(cfg)

	// 9 (config) + 9 (interface) + 7 (endpoint) = 25
	expectedLen := 25
	if len(d) != expectedLen {
		t.Fatalf("length = %d, want %d", len(d), expectedLen)
	}

	// Endpoint at offset 18
	ep := d[18:]
	if ep[3] != busbip.WireTransferIsochronous {
		t.Errorf("ep bmAttributes = 0x%02x, want 0x%02x", ep[3], busbip.WireTransferIsochronous)
	}
	maxPkt := binary.LittleEndian.Uint16(ep[4:6])
	if maxPkt != 1023 {
		t.Errorf("ep wMaxPacketSize = %d, want 1023", maxPkt)
	}
	if ep[6] != 1 {
		t.Errorf("ep bInterval = %d, want 1", ep[6])
	}
}

func TestBuildConfigDescriptorWithExtraDescriptors(t *testing.T) {
	iad := []byte{
		8,                  // bLength
		busbip.DescTypeIAD, // bDescriptorType
		0, 2,               // bFirstInterface, bInterfaceCount
		0x0E, 0x03, 0x00, // bFunctionClass, bFunctionSubClass, bFunctionProtocol
		0, // iFunction
	}
	cfg := &busbip.DeviceConfig{
		ConfigExtraDescriptors: iad,
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVideo,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 512},
				},
			},
		},
	}
	d := buildConfigDescriptor(cfg)

	// 9 (config) + 8 (IAD) + 9 (interface) + 7 (endpoint) = 33
	expectedLen := 33
	if len(d) != expectedLen {
		t.Fatalf("length = %d, want %d", len(d), expectedLen)
	}

	wTotalLength := binary.LittleEndian.Uint16(d[2:4])
	if wTotalLength != uint16(expectedLen) {
		t.Errorf("wTotalLength = %d, want %d", wTotalLength, expectedLen)
	}

	// IAD should be at offset 9 (right after config header)
	if d[9] != 8 || d[10] != busbip.DescTypeIAD {
		t.Errorf("IAD at offset 9: got [%d, %d], want [8, %d]", d[9], d[10], busbip.DescTypeIAD)
	}

	// Interface should follow IAD at offset 17
	if d[17] != 9 || d[18] != busbip.WireDescTypeInterface {
		t.Errorf("interface at offset 17: got [%d, %d], want [9, %d]", d[17], d[18], busbip.WireDescTypeInterface)
	}
}

func TestBuildConfigDescriptorAlternateSettings(t *testing.T) {
	cfg := &busbip.DeviceConfig{
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVideo,
				// Alt 0: no endpoints (zero bandwidth)
				AlternateSettings: []busbip.InterfaceAltSetting{
					{
						// Alt 1: isochronous endpoint
						Endpoints: []busbip.EndpointDesc{
							{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 1023, TransferType: busbip.TransferIsochronous, Interval: 1},
						},
					},
				},
			},
		},
	}
	d := buildConfigDescriptor(cfg)

	// 9 (config) + 9 (iface alt0, 0 endpoints) + 9 (iface alt1) + 7 (endpoint) = 34
	expectedLen := 34
	if len(d) != expectedLen {
		t.Fatalf("length = %d, want %d", len(d), expectedLen)
	}

	wTotalLength := binary.LittleEndian.Uint16(d[2:4])
	if wTotalLength != uint16(expectedLen) {
		t.Errorf("wTotalLength = %d, want %d", wTotalLength, expectedLen)
	}

	// bNumInterfaces should be 1 (alt settings don't count as separate interfaces)
	if d[4] != 1 {
		t.Errorf("bNumInterfaces = %d, want 1", d[4])
	}

	// Interface alt 0 at offset 9
	alt0 := d[9:]
	if alt0[0] != 9 {
		t.Errorf("alt0 bLength = %d, want 9", alt0[0])
	}
	if alt0[1] != busbip.WireDescTypeInterface {
		t.Errorf("alt0 bDescriptorType = %d, want %d", alt0[1], busbip.WireDescTypeInterface)
	}
	if alt0[2] != 0 {
		t.Errorf("alt0 bInterfaceNumber = %d, want 0", alt0[2])
	}
	if alt0[3] != 0 {
		t.Errorf("alt0 bAlternateSetting = %d, want 0", alt0[3])
	}
	if alt0[4] != 0 {
		t.Errorf("alt0 bNumEndpoints = %d, want 0", alt0[4])
	}

	// Interface alt 1 at offset 18
	alt1 := d[18:]
	if alt1[1] != busbip.WireDescTypeInterface {
		t.Errorf("alt1 bDescriptorType = %d, want %d", alt1[1], busbip.WireDescTypeInterface)
	}
	if alt1[2] != 0 {
		t.Errorf("alt1 bInterfaceNumber = %d, want 0", alt1[2])
	}
	if alt1[3] != 1 {
		t.Errorf("alt1 bAlternateSetting = %d, want 1", alt1[3])
	}
	if alt1[4] != 1 {
		t.Errorf("alt1 bNumEndpoints = %d, want 1", alt1[4])
	}

	// Endpoint in alt 1 at offset 27
	ep := d[27:]
	if ep[3] != busbip.WireTransferIsochronous {
		t.Errorf("ep bmAttributes = 0x%02x, want 0x%02x", ep[3], busbip.WireTransferIsochronous)
	}
	maxPkt := binary.LittleEndian.Uint16(ep[4:6])
	if maxPkt != 1023 {
		t.Errorf("ep wMaxPacketSize = %d, want 1023", maxPkt)
	}
	if ep[6] != 1 {
		t.Errorf("ep bInterval = %d, want 1", ep[6])
	}
}

func TestBuildStringDescriptors(t *testing.T) {
	cfg := testConfig()
	strs := buildStringDescriptors(cfg)

	if len(strs) != 4 {
		t.Fatalf("count = %d, want 4", len(strs))
	}

	// Index 0: language descriptor
	lang := strs[0]
	if len(lang) != 4 {
		t.Fatalf("lang descriptor length = %d, want 4", len(lang))
	}
	if lang[0] != 4 || lang[1] != descTypeString {
		t.Errorf("lang header = [%d, %d], want [4, %d]", lang[0], lang[1], descTypeString)
	}
	if lang[2] != 0x09 || lang[3] != 0x04 {
		t.Errorf("lang ID = [%02x, %02x], want [09, 04]", lang[2], lang[3])
	}

	// Index 1: manufacturer "Test"
	mfr := strs[1]
	expectedLen := 2 + 4*2 // header + 4 runes * 2 bytes
	if len(mfr) != expectedLen {
		t.Errorf("manufacturer length = %d, want %d", len(mfr), expectedLen)
	}
	if mfr[0] != byte(expectedLen) {
		t.Errorf("manufacturer bLength = %d, want %d", mfr[0], expectedLen)
	}
	if mfr[1] != descTypeString {
		t.Errorf("manufacturer type = %d, want %d", mfr[1], descTypeString)
	}
	// Check first char 'T' = 0x0054
	ch := binary.LittleEndian.Uint16(mfr[2:4])
	if ch != 'T' {
		t.Errorf("first char = 0x%04x, want 0x%04x", ch, 'T')
	}
}

func TestEncodeStringDescriptor(t *testing.T) {
	d := encodeStringDescriptor("AB")
	// 2 header bytes + 2 chars * 2 bytes = 6
	if len(d) != 6 {
		t.Fatalf("length = %d, want 6", len(d))
	}
	if d[0] != 6 {
		t.Errorf("bLength = %d, want 6", d[0])
	}
	if d[1] != descTypeString {
		t.Errorf("type = %d, want %d", d[1], descTypeString)
	}
	a := binary.LittleEndian.Uint16(d[2:4])
	b := binary.LittleEndian.Uint16(d[4:6])
	if a != 'A' || b != 'B' {
		t.Errorf("chars = [%c, %c], want [A, B]", rune(a), rune(b))
	}
}

func TestEncodeStringDescriptorEmpty(t *testing.T) {
	d := encodeStringDescriptor("")
	if len(d) != 2 {
		t.Fatalf("length = %d, want 2", len(d))
	}
	if d[0] != 2 {
		t.Errorf("bLength = %d, want 2", d[0])
	}
}

func TestBuildDescriptorsFull(t *testing.T) {
	cfg := testConfig()
	ds := buildDescriptors(cfg)

	if len(ds.device) != 18 {
		t.Errorf("device descriptor length = %d, want 18", len(ds.device))
	}
	if len(ds.config) == 0 {
		t.Error("config descriptor is empty")
	}
	if len(ds.strings) != 4 {
		t.Errorf("string descriptors count = %d, want 4", len(ds.strings))
	}
}
