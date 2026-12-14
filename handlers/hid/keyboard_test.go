package hid

import (
	"bytes"
	"testing"

	"busbip"
)

func TestKeyboardHandlerReport(t *testing.T) {
	h := NewKeyboardHandler()

	// Initial report should be all zeros
	report := h.GetReport()
	if len(report) != 8 {
		t.Errorf("report length = %d, want 8", len(report))
	}
	for i, b := range report {
		if b != 0 {
			t.Errorf("report[%d] = %d, want 0", i, b)
		}
	}
}

func TestKeyboardHandlerPressRelease(t *testing.T) {
	h := NewKeyboardHandler()

	// Press key A
	if !h.PressKey(KeyA) {
		t.Error("PressKey(A) returned false")
	}

	report := h.GetReport()
	if report[2] != KeyA {
		t.Errorf("report[2] = %d, want %d (KeyA)", report[2], KeyA)
	}

	// Press same key again should succeed (already pressed)
	if !h.PressKey(KeyA) {
		t.Error("PressKey(A) second time returned false")
	}

	// Press key B
	if !h.PressKey(KeyB) {
		t.Error("PressKey(B) returned false")
	}

	report = h.GetReport()
	foundA, foundB := false, false
	for i := 2; i < 8; i++ {
		if report[i] == KeyA {
			foundA = true
		}
		if report[i] == KeyB {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Errorf("expected both A and B in report, got %v", report)
	}

	// Release key A
	h.ReleaseKey(KeyA)
	report = h.GetReport()
	for i := 2; i < 8; i++ {
		if report[i] == KeyA {
			t.Error("key A still in report after release")
		}
	}
}

func TestKeyboardHandlerMaxKeys(t *testing.T) {
	h := NewKeyboardHandler()

	// Press 6 keys (max for boot protocol)
	for i := uint8(0); i < 6; i++ {
		if !h.PressKey(KeyA + i) {
			t.Errorf("PressKey(%d) returned false", KeyA+i)
		}
	}

	// 7th key should fail
	if h.PressKey(KeyG) {
		t.Error("PressKey(G) should return false when 6 keys are pressed")
	}
}

func TestKeyboardHandlerModifiers(t *testing.T) {
	h := NewKeyboardHandler()

	h.SetModifiers(ModLeftShift | ModLeftCtrl)
	if h.GetModifiers() != ModLeftShift|ModLeftCtrl {
		t.Errorf("modifiers = %d, want %d", h.GetModifiers(), ModLeftShift|ModLeftCtrl)
	}

	report := h.GetReport()
	if report[0] != ModLeftShift|ModLeftCtrl {
		t.Errorf("report[0] = %d, want %d", report[0], ModLeftShift|ModLeftCtrl)
	}
}

func TestKeyboardHandlerReleaseAll(t *testing.T) {
	h := NewKeyboardHandler()

	h.SetModifiers(ModLeftShift)
	h.PressKey(KeyA)
	h.PressKey(KeyB)

	h.ReleaseAll()

	report := h.GetReport()
	for i, b := range report {
		if b != 0 {
			t.Errorf("report[%d] = %d after ReleaseAll, want 0", i, b)
		}
	}
}

func TestKeyboardHandlerTypeKey(t *testing.T) {
	h := NewKeyboardHandler()

	// Press existing keys first
	h.PressKey(KeyX)

	// TypeKey should set exactly one key
	h.TypeKey(KeyA, ModLeftShift)
	report := h.GetReport()

	if report[0] != ModLeftShift {
		t.Errorf("modifiers = %d, want %d", report[0], ModLeftShift)
	}
	if report[2] != KeyA {
		t.Errorf("key[0] = %d, want %d", report[2], KeyA)
	}
	// Other key slots should be empty
	for i := 3; i < 8; i++ {
		if report[i] != 0 {
			t.Errorf("report[%d] = %d, want 0", i, report[i])
		}
	}
}

func TestKeyboardHandlerLEDs(t *testing.T) {
	h := NewKeyboardHandler()

	// Simulate host setting LEDs via SET_REPORT
	setup := busbip.SetupPacket{
		BmRequestType: 0x21,   // Class request, interface recipient
		BRequest:      0x09,   // SET_REPORT
		WValue:        0x0200, // Output report, report ID 0
		WIndex:        0,
		WLength:       1,
	}
	ledData := []byte{LEDCapsLock | LEDNumLock}
	_, err := h.HandleControl(setup, ledData)
	if err != nil {
		t.Fatalf("HandleControl SET_REPORT: %v", err)
	}

	if h.GetLEDState() != LEDCapsLock|LEDNumLock {
		t.Errorf("LED state = %d, want %d", h.GetLEDState(), LEDCapsLock|LEDNumLock)
	}
}

func TestKeyboardHandlerGetReport(t *testing.T) {
	h := NewKeyboardHandler()
	h.SetModifiers(ModLeftAlt)
	h.PressKey(KeyF4)

	// GET_REPORT for input report
	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,   // Class request IN, interface recipient
		BRequest:      0x01,   // GET_REPORT
		WValue:        0x0100, // Input report, report ID 0
		WIndex:        0,
		WLength:       8,
	}
	report, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_REPORT: %v", err)
	}

	if len(report) != 8 {
		t.Errorf("report length = %d, want 8", len(report))
	}
	if report[0] != ModLeftAlt {
		t.Errorf("modifiers = %d, want %d", report[0], ModLeftAlt)
	}
}

func TestKeyboardHandlerGetProtocol(t *testing.T) {
	h := NewKeyboardHandler()

	// GET_PROTOCOL
	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0x03, // GET_PROTOCOL
		WValue:        0,
		WIndex:        0,
		WLength:       1,
	}
	proto, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_PROTOCOL: %v", err)
	}
	if len(proto) != 1 || proto[0] != 1 {
		t.Errorf("protocol = %v, want [1]", proto)
	}

	// SET_PROTOCOL to boot (0)
	setup = busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0x0B, // SET_PROTOCOL
		WValue:        0,    // Boot protocol
		WIndex:        0,
		WLength:       0,
	}
	_, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl SET_PROTOCOL: %v", err)
	}

	// Verify protocol changed
	setup = busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0x03,
		WValue:        0,
		WIndex:        0,
		WLength:       1,
	}
	proto, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_PROTOCOL: %v", err)
	}
	if len(proto) != 1 || proto[0] != 0 {
		t.Errorf("protocol = %v, want [0]", proto)
	}
}

func TestKeyboardHandlerGetIdle(t *testing.T) {
	h := NewKeyboardHandler()

	// GET_IDLE
	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0x02, // GET_IDLE
		WValue:        0,
		WIndex:        0,
		WLength:       1,
	}
	idle, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_IDLE: %v", err)
	}
	if len(idle) != 1 || idle[0] != 0 {
		t.Errorf("idle = %v, want [0]", idle)
	}

	// SET_IDLE to 10 (40ms)
	setup = busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0x0A,   // SET_IDLE
		WValue:        0x0A00, // Duration in high byte
		WIndex:        0,
		WLength:       0,
	}
	_, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl SET_IDLE: %v", err)
	}

	// Verify idle changed
	setup = busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0x02,
		WValue:        0,
		WIndex:        0,
		WLength:       1,
	}
	idle, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_IDLE: %v", err)
	}
	if len(idle) != 1 || idle[0] != 10 {
		t.Errorf("idle = %v, want [10]", idle)
	}
}

func TestKeyboardHandlerHandleData(t *testing.T) {
	h := NewKeyboardHandler()
	h.SetModifiers(ModLeftCtrl)
	h.PressKey(KeyC)

	// Interrupt IN transfer
	report, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN: %v", err)
	}

	if len(report) != 8 {
		t.Errorf("report length = %d, want 8", len(report))
	}
	if report[0] != ModLeftCtrl {
		t.Errorf("modifiers = %d, want %d", report[0], ModLeftCtrl)
	}
	if report[2] != KeyC {
		t.Errorf("key = %d, want %d", report[2], KeyC)
	}

	// Interrupt OUT (LED data) - typically not used for boot keyboards
	_, err = h.HandleData(1, busbip.DirOut, []byte{0x01})
	if err != nil {
		t.Fatalf("HandleData OUT: %v", err)
	}
}

func TestKeyboardHandlerReportDescriptor(t *testing.T) {
	h := NewKeyboardHandler()
	desc := h.ReportDescriptor()

	// Report descriptor should start with Usage Page (Generic Desktop)
	if len(desc) < 2 || desc[0] != 0x05 || desc[1] != 0x01 {
		t.Errorf("report descriptor doesn't start with Usage Page, got %v", desc[:min(10, len(desc))])
	}

	// Should contain Usage (Keyboard)
	found := false
	for i := 0; i < len(desc)-1; i++ {
		if desc[i] == 0x09 && desc[i+1] == 0x06 {
			found = true
			break
		}
	}
	if !found {
		t.Error("report descriptor missing Usage (Keyboard)")
	}
}

func TestKeyboardHandlerHIDDescriptor(t *testing.T) {
	h := NewKeyboardHandler()
	desc := h.HIDDescriptor()

	if len(desc) != 9 {
		t.Errorf("HID descriptor length = %d, want 9", len(desc))
	}
	if desc[0] != 9 {
		t.Errorf("bLength = %d, want 9", desc[0])
	}
	if desc[1] != busbip.DescTypeHID {
		t.Errorf("bDescriptorType = %d, want %d", desc[1], busbip.DescTypeHID)
	}
	// bcdHID should be 1.11
	if desc[2] != 0x11 || desc[3] != 0x01 {
		t.Errorf("bcdHID = %02x%02x, want 0111", desc[3], desc[2])
	}
	// bNumDescriptors
	if desc[5] != 1 {
		t.Errorf("bNumDescriptors = %d, want 1", desc[5])
	}
	// Descriptor type should be Report
	if desc[6] != busbip.DescTypeHIDReport {
		t.Errorf("descriptor type = %d, want %d", desc[6], busbip.DescTypeHIDReport)
	}
}

func TestKeyboardHandlerInterfaceDescriptors(t *testing.T) {
	h := NewKeyboardHandler()
	ifaces := h.InterfaceDescriptors()
	if len(ifaces) != 1 {
		t.Fatalf("interface count = %d, want 1", len(ifaces))
	}
	iface := ifaces[0]

	if iface.Class != busbip.DeviceClassHID {
		t.Errorf("class = %d, want %d", iface.Class, busbip.DeviceClassHID)
	}
	if iface.SubClass != SubClassBoot {
		t.Errorf("subclass = %d, want %d", iface.SubClass, SubClassBoot)
	}
	if iface.Protocol != ProtocolKeyboard {
		t.Errorf("protocol = %d, want %d", iface.Protocol, ProtocolKeyboard)
	}
	if len(iface.Endpoints) != 1 {
		t.Errorf("endpoints = %d, want 1", len(iface.Endpoints))
	}
	ep := iface.Endpoints[0]
	if ep.Direction != busbip.DirIn {
		t.Errorf("endpoint direction = %d, want %d", ep.Direction, busbip.DirIn)
	}
	if ep.TransferType != busbip.TransferInterrupt {
		t.Errorf("transfer type = %d, want %d", ep.TransferType, busbip.TransferInterrupt)
	}
	if len(iface.ExtraDescriptors) == 0 {
		t.Error("missing HID descriptor in ExtraDescriptors")
	}
}

func TestCharToKeyCode(t *testing.T) {
	tests := []struct {
		char byte
		key  uint8
		mod  uint8
		ok   bool
	}{
		{'a', KeyA, 0, true},
		{'A', KeyA, ModLeftShift, true},
		{'z', KeyZ, 0, true},
		{'Z', KeyZ, ModLeftShift, true},
		{'0', Key0, 0, true},
		{'1', Key1, 0, true},
		{'9', Key9, 0, true},
		{' ', KeySpace, 0, true},
		{'\n', KeyEnter, 0, true},
		{'\t', KeyTab, 0, true},
		{'!', Key1, ModLeftShift, true},
		{'@', Key2, ModLeftShift, true},
		{'#', Key3, ModLeftShift, true},
		{0x00, 0, 0, false}, // Null
		{0x7F, 0, 0, false}, // DEL
	}

	for _, tc := range tests {
		key, mod, ok := CharToKeyCode(tc.char)
		if ok != tc.ok {
			t.Errorf("CharToKeyCode(%q): ok = %v, want %v", tc.char, ok, tc.ok)
			continue
		}
		if ok && (key != tc.key || mod != tc.mod) {
			t.Errorf("CharToKeyCode(%q) = (%d, %d), want (%d, %d)", tc.char, key, mod, tc.key, tc.mod)
		}
	}
}

func TestStringToKeystrokes(t *testing.T) {
	keystrokes := StringToKeystrokes("Hi")

	// Should be: H (shift+h), release, i, release
	if len(keystrokes) != 4 {
		t.Fatalf("keystrokes length = %d, want 4", len(keystrokes))
	}

	// 'H' = KeyH with shift
	if keystrokes[0][0] != KeyH || keystrokes[0][1] != ModLeftShift {
		t.Errorf("keystroke[0] = %v, want [%d, %d]", keystrokes[0], KeyH, ModLeftShift)
	}
	// Release
	if keystrokes[1][0] != KeyNone || keystrokes[1][1] != 0 {
		t.Errorf("keystroke[1] = %v, want [0, 0]", keystrokes[1])
	}
	// 'i' = KeyI without shift
	if keystrokes[2][0] != KeyI || keystrokes[2][1] != 0 {
		t.Errorf("keystroke[2] = %v, want [%d, 0]", keystrokes[2], KeyI)
	}
	// Release
	if keystrokes[3][0] != KeyNone || keystrokes[3][1] != 0 {
		t.Errorf("keystroke[3] = %v, want [0, 0]", keystrokes[3])
	}
}

func TestKeyboardHandlerGetHIDReportDescriptor(t *testing.T) {
	h := NewKeyboardHandler()

	// GET_DESCRIPTOR for HID report descriptor (interface-directed)
	setup := busbip.SetupPacket{
		BmRequestType: 0x81, // Standard request, interface recipient, IN
		BRequest:      0x06, // GET_DESCRIPTOR
		WValue:        uint16(busbip.DescTypeHIDReport) << 8,
		WIndex:        0,
		WLength:       255,
	}
	desc, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_DESCRIPTOR(HID Report): %v", err)
	}

	expected := h.ReportDescriptor()
	if !bytes.Equal(desc, expected) {
		t.Errorf("HID report descriptor mismatch")
	}
}

func TestKeyboardHandlerGetHIDDescriptor(t *testing.T) {
	h := NewKeyboardHandler()

	// GET_DESCRIPTOR for HID descriptor (interface-directed)
	setup := busbip.SetupPacket{
		BmRequestType: 0x81,
		BRequest:      0x06,
		WValue:        uint16(busbip.DescTypeHID) << 8,
		WIndex:        0,
		WLength:       9,
	}
	desc, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_DESCRIPTOR(HID): %v", err)
	}

	expected := h.HIDDescriptor()
	if !bytes.Equal(desc, expected) {
		t.Errorf("HID descriptor mismatch")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
