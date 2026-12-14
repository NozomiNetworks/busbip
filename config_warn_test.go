package busbip

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func warnOutput(cfg DeviceConfig) string {
	var buf bytes.Buffer
	logger := log.New(&buf, "", 0)
	WarnDeviceConfig(cfg, logger)
	return buf.String()
}

func TestWarnDeviceConfigZeroMaxPacket(t *testing.T) {
	cfg := DeviceConfig{
		Interfaces: []InterfaceDesc{{
			Endpoints: []EndpointDesc{
				{Number: 1, Direction: DirOut, MaxPacketSize: 0, TransferType: TransferInterrupt, Interval: 1},
				{Number: 2, Direction: DirIn, MaxPacketSize: 64, TransferType: TransferBulk},
			},
		}},
	}
	out := warnOutput(cfg)
	if !strings.Contains(out, "wMaxPacketSize=0") {
		t.Fatalf("expected a zero-max-packet warning, got %q", out)
	}
	// The address byte for OUT endpoint 1 is 0x01; the IN/64 endpoint must not warn.
	if !strings.Contains(out, "endpoint 0x01") {
		t.Errorf("expected warning to name endpoint 0x01, got %q", out)
	}
	if strings.Contains(out, "0x82") || strings.Count(out, "WARNING") != 1 {
		t.Errorf("expected exactly one warning (only the zero-max-packet endpoint), got %q", out)
	}
}

func TestWarnDeviceConfigZeroMaxPacketInAltSetting(t *testing.T) {
	cfg := DeviceConfig{
		Interfaces: []InterfaceDesc{{
			Endpoints: []EndpointDesc{{Number: 1, Direction: DirIn, MaxPacketSize: 64, TransferType: TransferBulk}},
			AlternateSettings: []InterfaceAltSetting{{
				Endpoints: []EndpointDesc{{Number: 2, Direction: DirIn, MaxPacketSize: 0, TransferType: TransferBulk}},
			}},
		}},
	}
	out := warnOutput(cfg)
	// IN endpoint 2 -> address 0x82.
	if !strings.Contains(out, "endpoint 0x82") || !strings.Contains(out, "wMaxPacketSize=0") {
		t.Fatalf("expected zero-max-packet warning for alt-setting endpoint 0x82, got %q", out)
	}
}

func TestWarnDeviceConfigNoWarningWhenValid(t *testing.T) {
	cfg := DeviceConfig{
		Interfaces: []InterfaceDesc{{
			Endpoints: []EndpointDesc{{Number: 1, Direction: DirOut, MaxPacketSize: 64, TransferType: TransferBulk}},
		}},
	}
	if out := warnOutput(cfg); out != "" {
		t.Fatalf("expected no warnings for a valid config, got %q", out)
	}
}

func TestWarnDeviceConfigNilLogger(t *testing.T) {
	// Must not panic with a nil logger.
	WarnDeviceConfig(DeviceConfig{
		Interfaces: []InterfaceDesc{{
			Endpoints: []EndpointDesc{{Number: 1, Direction: DirOut, MaxPacketSize: 0, TransferType: TransferBulk}},
		}},
	}, nil)
}
