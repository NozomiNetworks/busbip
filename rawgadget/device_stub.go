//go:build !linux

package rawgadget

import (
	"context"
	"errors"

	"busbip"
)

// Speed constants mirror busbip.Speed and the Linux implementation.
const (
	SpeedFull = uint8(busbip.SpeedFull)
	SpeedHigh = uint8(busbip.SpeedHigh)
)

type options struct {
	udcDriver string
	udcDevice string
	usbSpeed  uint8 // 0 = derive from DeviceConfig.MaxSpeed
	device    string
}

func defaultOptions() options {
	return options{
		device: "/dev/raw-gadget",
	}
}

// Option configures the Raw Gadget backend.
type Option func(*options)

// WithUDC selects the UDC driver and device names used by Raw Gadget.
func WithUDC(driver, device string) Option {
	return func(o *options) {
		o.udcDriver = driver
		o.udcDevice = device
	}
}

// WithSpeed selects the emulated USB speed.
func WithSpeed(speed uint8) Option {
	return func(o *options) {
		o.usbSpeed = speed
	}
}

// WithDevicePath overrides the Raw Gadget device node path.
func WithDevicePath(path string) Option {
	return func(o *options) {
		o.device = path
	}
}

// Device is a stub on non-Linux platforms.
type Device struct{}

var errUnsupported = errors.New("rawgadget: unsupported on this platform (linux only)")

// NewDevice returns an error on non-Linux platforms.
func NewDevice(cfg busbip.DeviceConfig, opts ...Option) (*Device, error) {
	return nil, errUnsupported
}

// Run returns an error on non-Linux platforms.
func (d *Device) Run(ctx context.Context) error {
	return errUnsupported
}
