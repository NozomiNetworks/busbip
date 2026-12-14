package usbdesc

import (
	"encoding/binary"
	"testing"

	"busbip"
)

func hsConfig() *busbip.DeviceConfig {
	return &busbip.DeviceConfig{
		VendorID:       0x1234,
		ProductID:      0x5678,
		MaxSpeed:       busbip.SpeedHigh,
		DeviceClass:    0xff,
		DeviceSubClass: 0x01,
		DeviceProtocol: 0x02,
		Interfaces: []busbip.InterfaceDesc{{
			Class: busbip.DeviceClassVendorSpecific,
			Endpoints: []busbip.EndpointDesc{
				{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64, TransferType: busbip.TransferBulk},
				{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64, TransferType: busbip.TransferBulk},
			},
		}},
	}
}

func TestDeviceDescriptorBcdUSB(t *testing.T) {
	fs := BuildDeviceDescriptor(&busbip.DeviceConfig{}) // MaxSpeed zero -> full
	if got := binary.LittleEndian.Uint16(fs[2:4]); got != 0x0110 {
		t.Errorf("full-speed bcdUSB = 0x%04x, want 0x0110", got)
	}
	hs := BuildDeviceDescriptor(hsConfig())
	if got := binary.LittleEndian.Uint16(hs[2:4]); got != 0x0200 {
		t.Errorf("high-speed bcdUSB = 0x%04x, want 0x0200", got)
	}
}

func TestBuildSetPopulatesHighSpeedDescriptors(t *testing.T) {
	fs := Build(&busbip.DeviceConfig{Interfaces: hsConfig().Interfaces})
	if fs.DeviceQualifier != nil || fs.OtherSpeedConfig != nil {
		t.Error("full-speed Set must not carry qualifier/other-speed descriptors")
	}
	hs := Build(hsConfig())
	if hs.DeviceQualifier == nil || hs.OtherSpeedConfig == nil {
		t.Fatal("high-speed Set must carry qualifier and other-speed descriptors")
	}
}

func TestDeviceQualifierLayout(t *testing.T) {
	q := BuildDeviceQualifier(hsConfig())
	if len(q) != 10 {
		t.Fatalf("qualifier length = %d, want 10", len(q))
	}
	if q[0] != 10 || q[1] != DescTypeDeviceQualifier {
		t.Errorf("bLength/bDescriptorType = %d/%d, want 10/%d", q[0], q[1], DescTypeDeviceQualifier)
	}
	if got := binary.LittleEndian.Uint16(q[2:4]); got != 0x0200 {
		t.Errorf("qualifier bcdUSB = 0x%04x, want 0x0200", got)
	}
	if q[4] != 0xff || q[5] != 0x01 || q[6] != 0x02 {
		t.Errorf("qualifier class triple = %d/%d/%d, want 255/1/2", q[4], q[5], q[6])
	}
	if q[7] != 64 {
		t.Errorf("qualifier bMaxPacketSize0 = %d, want 64", q[7])
	}
	if q[8] != 1 || q[9] != 0 {
		t.Errorf("qualifier bNumConfigurations/bReserved = %d/%d, want 1/0", q[8], q[9])
	}
}

func TestHighSpeedConfigBulkIs512(t *testing.T) {
	cfg := hsConfig()
	desc := BuildConfigDescriptor(cfg)
	sizes := endpointMaxPacketSizes(desc)
	if len(sizes) != 2 {
		t.Fatalf("found %d endpoints, want 2", len(sizes))
	}
	for _, s := range sizes {
		if s != 512 {
			t.Errorf("high-speed bulk wMaxPacketSize = %d, want 512", s)
		}
	}
}

func TestOtherSpeedConfigUsesOtherSpeedSizes(t *testing.T) {
	cfg := hsConfig()
	other := BuildOtherSpeedConfig(cfg)
	if other[1] != DescTypeOtherSpeedConfig {
		t.Errorf("other-speed bDescriptorType = %d, want %d", other[1], DescTypeOtherSpeedConfig)
	}
	// Other speed for a high-speed device is full speed: bulk endpoints are 64.
	for _, s := range endpointMaxPacketSizes(other) {
		if s != 64 {
			t.Errorf("other-speed bulk wMaxPacketSize = %d, want 64", s)
		}
	}
}

func TestHighSpeedIntervalEncoding(t *testing.T) {
	cfg := &busbip.DeviceConfig{
		MaxSpeed: busbip.SpeedHigh,
		Interfaces: []busbip.InterfaceDesc{{
			Class: busbip.DeviceClassHID,
			Endpoints: []busbip.EndpointDesc{
				{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 8, TransferType: busbip.TransferInterrupt, Interval: 1},
			},
		}},
	}
	desc := BuildConfigDescriptor(cfg)
	iv := endpointIntervals(desc)
	if len(iv) != 1 {
		t.Fatalf("found %d endpoints, want 1", len(iv))
	}
	if iv[0] != 4 { // 1 ms -> 8 microframes -> 2^(4-1) = 8
		t.Errorf("high-speed bInterval = %d, want 4", iv[0])
	}
}

// endpointMaxPacketSizes walks a configuration descriptor and returns the
// wMaxPacketSize of every endpoint descriptor it contains.
func endpointMaxPacketSizes(desc []byte) []uint16 {
	var out []uint16
	for i := 0; i+1 < len(desc); {
		bLen := int(desc[i])
		if bLen < 2 || i+bLen > len(desc) {
			break
		}
		if desc[i+1] == busbip.WireDescTypeEndpoint && bLen >= 7 {
			out = append(out, binary.LittleEndian.Uint16(desc[i+4:i+6]))
		}
		i += bLen
	}
	return out
}

func endpointIntervals(desc []byte) []uint8 {
	var out []uint8
	for i := 0; i+1 < len(desc); {
		bLen := int(desc[i])
		if bLen < 2 || i+bLen > len(desc) {
			break
		}
		if desc[i+1] == busbip.WireDescTypeEndpoint && bLen >= 7 {
			out = append(out, desc[i+6])
		}
		i += bLen
	}
	return out
}
