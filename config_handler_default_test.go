package busbip

import "testing"

type fullDefaultsHandler struct {
	DefaultHandler
}

func (h *fullDefaultsHandler) DeviceClassTriple() (DeviceClass, DeviceSubClass, DeviceProtocol) {
	return DeviceClassMisc, DeviceSubClassCommon, DeviceProtocolIAD
}

func (h *fullDefaultsHandler) InterfaceDescriptors() []InterfaceDesc {
	return []InterfaceDesc{{Class: DeviceClassVendorSpecific}}
}

func (h *fullDefaultsHandler) ConfigDescriptors() []byte {
	return []byte{0x01, 0x02}
}

func (h *fullDefaultsHandler) ExtraStrings() []string {
	return []string{"extra"}
}

func TestApplyHandlerDefaults(t *testing.T) {
	// A handler implementing every provider fills all unset fields.
	cfg := ApplyHandlerDefaults(DeviceConfig{Handler: &fullDefaultsHandler{}})
	if cfg.DeviceClass != DeviceClassMisc || cfg.DeviceSubClass != DeviceSubClassCommon || cfg.DeviceProtocol != DeviceProtocolIAD {
		t.Errorf("DeviceClass = %d/%d/%d, want %d/%d/%d",
			cfg.DeviceClass, cfg.DeviceSubClass, cfg.DeviceProtocol,
			DeviceClassMisc, DeviceSubClassCommon, DeviceProtocolIAD)
	}
	if len(cfg.Interfaces) != 1 || cfg.Interfaces[0].Class != DeviceClassVendorSpecific {
		t.Errorf("Interfaces = %+v, want one vendor-specific interface", cfg.Interfaces)
	}
	if string(cfg.ConfigExtraDescriptors) != "\x01\x02" {
		t.Errorf("ConfigExtraDescriptors = %x, want 0102", cfg.ConfigExtraDescriptors)
	}
	if len(cfg.ExtraStrings) != 1 || cfg.ExtraStrings[0] != "extra" {
		t.Errorf("ExtraStrings = %q, want [extra]", cfg.ExtraStrings)
	}

	// An explicitly configured device class triple is preserved as-is.
	cfg = ApplyHandlerDefaults(DeviceConfig{
		DeviceClass:    DeviceClassHub,
		DeviceSubClass: DeviceSubClassNone,
		DeviceProtocol: DeviceProtocolHubMultiTT,
		Handler:        &fullDefaultsHandler{},
	})
	if cfg.DeviceClass != DeviceClassHub || cfg.DeviceSubClass != DeviceSubClassNone || cfg.DeviceProtocol != DeviceProtocolHubMultiTT {
		t.Errorf("DeviceClass = %d/%d/%d, want %d/%d/%d",
			cfg.DeviceClass, cfg.DeviceSubClass, cfg.DeviceProtocol,
			DeviceClassHub, DeviceSubClassNone, DeviceProtocolHubMultiTT)
	}

	// Explicitly configured descriptor fields are preserved field by field.
	explicitIfaces := []InterfaceDesc{{Class: DeviceClassHID}}
	cfg = ApplyHandlerDefaults(DeviceConfig{
		Interfaces:   explicitIfaces,
		ExtraStrings: []string{"mine"},
		MaxSpeed:     SpeedHigh,
		Handler:      &fullDefaultsHandler{},
	})
	if len(cfg.Interfaces) != 1 || cfg.Interfaces[0].Class != DeviceClassHID {
		t.Errorf("Interfaces = %+v, want the explicitly configured slice", cfg.Interfaces)
	}
	if len(cfg.ExtraStrings) != 1 || cfg.ExtraStrings[0] != "mine" {
		t.Errorf("ExtraStrings = %q, want [mine]", cfg.ExtraStrings)
	}

	// Handlers that implement none of the providers leave zeros untouched.
	cfg = ApplyHandlerDefaults(DeviceConfig{Handler: &DefaultHandler{}})
	if cfg.DeviceClass != 0 || cfg.DeviceSubClass != 0 || cfg.DeviceProtocol != 0 ||
		len(cfg.Interfaces) != 0 || len(cfg.ConfigExtraDescriptors) != 0 || len(cfg.ExtraStrings) != 0 {
		t.Errorf("defaults = class %d/%d/%d, ifaces %d, extra %d, strings %d; want all zero/empty",
			cfg.DeviceClass, cfg.DeviceSubClass, cfg.DeviceProtocol,
			len(cfg.Interfaces), len(cfg.ConfigExtraDescriptors), len(cfg.ExtraStrings))
	}
}
