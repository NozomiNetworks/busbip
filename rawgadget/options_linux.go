//go:build linux

package rawgadget

import "busbip"

// Speed constants mirror busbip.Speed (and the kernel usb_device_speed enum) so
// the raw_gadget init speed stays aligned with the shared model.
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
