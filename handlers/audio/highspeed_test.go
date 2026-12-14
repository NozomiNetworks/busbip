package audio

import (
	"encoding/binary"
	"testing"

	"busbip"
	"busbip/internal/usbdesc"
)

// endpointDescs returns the standard endpoint descriptors (type 5) found in a
// configuration descriptor.
func endpointDescs(t *testing.T, config []byte) [][]byte {
	t.Helper()
	var eps [][]byte
	for off := 0; off < len(config); {
		l := int(config[off])
		if l < 2 || off+l > len(config) {
			t.Fatalf("malformed descriptor at offset %d: %x", off, config[off:])
		}
		if config[off+1] == 5 {
			eps = append(eps, config[off:off+l])
		}
		off += l
	}
	return eps
}

// TestAudioEndpointsAtHighSpeed checks the wire encoding of the isochronous
// audio endpoint when the device runs at high speed. The endpoint keeps one
// packet per 1 ms: bInterval 4 (2^(4-1) = 8 microframes) at high speed and
// bInterval 1 in the full-speed OTHER_SPEED_CONFIGURATION, with the same
// wMaxPacketSize, so the handlers' 1 ms packet sizing holds at both speeds.
func TestAudioEndpointsAtHighSpeed(t *testing.T) {
	tests := []struct {
		name   string
		addr   byte
		attrs  byte // isochronous + sync type
		iface  []busbip.InterfaceDesc
		maxPkt uint16
	}{
		{"speaker", 0x01, 0x01 | 0x08, NewSpeakerHandler(48000, 16, 2).InterfaceDescriptors(), 192},
		{"microphone", 0x81, 0x01 | 0x04, NewMicrophoneHandler(44100, 16, 2).InterfaceDescriptors(), 180},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &busbip.DeviceConfig{
				VendorID:               0x1234,
				ProductID:              0x5678,
				MaxSpeed:               busbip.SpeedHigh,
				Interfaces:             tt.iface,
				ConfigExtraDescriptors: iadDescriptor(),
			}
			set := usbdesc.Build(cfg)

			for _, c := range []struct {
				name      string
				config    []byte
				bInterval byte
			}{
				{"high speed", set.Config, 4},
				{"other speed (full)", set.OtherSpeedConfig, 1},
			} {
				eps := endpointDescs(t, c.config)
				if len(eps) != 1 {
					t.Fatalf("%s: %d endpoint descriptors, want 1", c.name, len(eps))
				}
				ep := eps[0]
				if ep[2] != tt.addr {
					t.Errorf("%s: bEndpointAddress = 0x%02x, want 0x%02x", c.name, ep[2], tt.addr)
				}
				if ep[3] != tt.attrs {
					t.Errorf("%s: bmAttributes = 0x%02x, want 0x%02x", c.name, ep[3], tt.attrs)
				}
				if got := binary.LittleEndian.Uint16(ep[4:6]); got != tt.maxPkt {
					t.Errorf("%s: wMaxPacketSize = %d, want %d", c.name, got, tt.maxPkt)
				}
				if ep[6] != c.bInterval {
					t.Errorf("%s: bInterval = %d, want %d", c.name, ep[6], c.bInterval)
				}
			}
		})
	}
}
