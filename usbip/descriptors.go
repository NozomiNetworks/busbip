package usbip

import (
	"busbip"
	"busbip/internal/usbdesc"
)

const (
	descTypeDevice        = usbdesc.DescTypeDevice
	descTypeConfiguration = usbdesc.DescTypeConfiguration
	descTypeString        = usbdesc.DescTypeString
)

// descriptorSet is kept as a thin compatibility wrapper for existing tests.
// The shared implementation lives in internal/usbdesc.
type descriptorSet struct {
	device  []byte
	config  []byte
	strings [][]byte
}

func buildDescriptors(cfg *busbip.DeviceConfig) descriptorSet {
	ds := usbdesc.Build(cfg)
	return descriptorSet{
		device:  ds.Device,
		config:  ds.Config,
		strings: ds.Strings,
	}
}

func buildDeviceDescriptor(cfg *busbip.DeviceConfig) []byte {
	return usbdesc.BuildDeviceDescriptor(cfg)
}

func buildConfigDescriptor(cfg *busbip.DeviceConfig) []byte {
	return usbdesc.BuildConfigDescriptor(cfg)
}

func buildStringDescriptors(cfg *busbip.DeviceConfig) [][]byte {
	return usbdesc.BuildStringDescriptors(cfg)
}

func encodeStringDescriptor(s string) []byte {
	return usbdesc.EncodeStringDescriptor(s)
}
