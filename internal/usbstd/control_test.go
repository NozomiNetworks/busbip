package usbstd

import (
	"testing"

	"busbip"
	"busbip/internal/usbdesc"
)

func newControl(cfg *busbip.DeviceConfig) *Control {
	return New(&busbip.DefaultHandler{}, cfg, usbdesc.Build(cfg))
}

func getDescriptorSetup(descType uint16) busbip.SetupPacket {
	return busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      ReqGetDescriptor,
		WValue:        descType << 8,
		WLength:       64,
	}
}

func vendorConfig(speed busbip.Speed) *busbip.DeviceConfig {
	return &busbip.DeviceConfig{
		VendorID:  0x1234,
		ProductID: 0x5678,
		MaxSpeed:  speed,
		Interfaces: []busbip.InterfaceDesc{{
			Class: busbip.DeviceClassVendorSpecific,
			Endpoints: []busbip.EndpointDesc{
				{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 64, TransferType: busbip.TransferBulk},
			},
		}},
	}
}

func TestGetDescriptorQualifierHighSpeed(t *testing.T) {
	c := newControl(vendorConfig(busbip.SpeedHigh))

	desc, handled, err := c.GetDescriptor(getDescriptorSetup(usbdesc.DescTypeDeviceQualifier))
	if !handled {
		t.Fatal("device qualifier request must be library-handled")
	}
	if err != nil {
		t.Fatalf("unexpected error for high-speed qualifier: %v", err)
	}
	if len(desc) != 10 || desc[1] != usbdesc.DescTypeDeviceQualifier {
		t.Fatalf("qualifier descriptor malformed: %v", desc)
	}

	other, handled, err := c.GetDescriptor(getDescriptorSetup(usbdesc.DescTypeOtherSpeedConfig))
	if !handled || err != nil {
		t.Fatalf("other-speed config: handled=%v err=%v", handled, err)
	}
	if len(other) == 0 || other[1] != usbdesc.DescTypeOtherSpeedConfig {
		t.Fatalf("other-speed descriptor malformed: %v", other)
	}
}

func TestGetDescriptorQualifierFullSpeedStalls(t *testing.T) {
	c := newControl(vendorConfig(busbip.SpeedFull))

	for _, descType := range []uint16{usbdesc.DescTypeDeviceQualifier, usbdesc.DescTypeOtherSpeedConfig} {
		_, handled, err := c.GetDescriptor(getDescriptorSetup(descType))
		if !handled {
			t.Errorf("descType 0x%02x: full-speed device must own (and STALL) the request", descType)
		}
		if err == nil {
			t.Errorf("descType 0x%02x: full-speed device must STALL (return error)", descType)
		}
	}
}
