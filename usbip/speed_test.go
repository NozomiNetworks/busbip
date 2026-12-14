package usbip

import (
	"testing"

	"busbip"
)

func TestMakeDeviceRecordAdvertisesSpeed(t *testing.T) {
	cfg := validConfig()

	// Default (unset MaxSpeed) advertises full speed.
	if got := makeDeviceRecord(&cfg).Speed; got != uint32(busbip.SpeedFull) {
		t.Errorf("default Speed = %d, want %d", got, busbip.SpeedFull)
	}

	cfg.MaxSpeed = busbip.SpeedHigh
	if got := makeDeviceRecord(&cfg).Speed; got != uint32(busbip.SpeedHigh) {
		t.Errorf("high-speed Speed = %d, want %d", got, busbip.SpeedHigh)
	}
}
