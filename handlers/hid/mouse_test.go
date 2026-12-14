package hid

import (
	"bytes"
	"testing"

	"busbip"
)

func TestMouseHandlerReport(t *testing.T) {
	h := NewMouseHandler()

	report := h.GetReport()
	if len(report) != 4 {
		t.Errorf("report length = %d, want 4", len(report))
	}
	for i, b := range report {
		if b != 0 {
			t.Errorf("report[%d] = %d, want 0", i, b)
		}
	}
}

func TestMouseHandlerMove(t *testing.T) {
	h := NewMouseHandler()

	h.Move(10, -20)
	report := h.GetReport()
	if int8(report[1]) != 10 {
		t.Errorf("x = %d, want 10", int8(report[1]))
	}
	if int8(report[2]) != -20 {
		t.Errorf("y = %d, want -20", int8(report[2]))
	}

	// Test clamping to [-128, 127]
	h.Move(200, -300)
	report = h.GetReport()
	if int8(report[1]) != 127 {
		t.Errorf("x = %d, want 127 (clamped)", int8(report[1]))
	}
	if int8(report[2]) != -128 {
		t.Errorf("y = %d, want -128 (clamped)", int8(report[2]))
	}
}

func TestMouseHandlerScroll(t *testing.T) {
	h := NewMouseHandler()

	h.Scroll(5)
	report := h.GetReport()
	if int8(report[3]) != 5 {
		t.Errorf("wheel = %d, want 5", int8(report[3]))
	}

	h.Scroll(-10)
	report = h.GetReport()
	if int8(report[3]) != -10 {
		t.Errorf("wheel = %d, want -10", int8(report[3]))
	}
}

func TestMouseHandlerButtons(t *testing.T) {
	h := NewMouseHandler()

	h.PressButton(ButtonLeft)
	report := h.GetReport()
	if report[0] != ButtonLeft {
		t.Errorf("buttons = %d, want %d", report[0], ButtonLeft)
	}

	h.PressButton(ButtonRight)
	report = h.GetReport()
	if report[0] != ButtonLeft|ButtonRight {
		t.Errorf("buttons = %d, want %d", report[0], ButtonLeft|ButtonRight)
	}

	h.ReleaseButton(ButtonLeft)
	report = h.GetReport()
	if report[0] != ButtonRight {
		t.Errorf("buttons = %d, want %d", report[0], ButtonRight)
	}

	h.PressButton(ButtonMiddle)
	report = h.GetReport()
	if report[0] != ButtonRight|ButtonMiddle {
		t.Errorf("buttons = %d, want %d", report[0], ButtonRight|ButtonMiddle)
	}
}

func TestMouseHandlerClick(t *testing.T) {
	h := NewMouseHandler()

	h.Click(ButtonLeft)
	report := h.GetReport()
	if report[0]&ButtonLeft == 0 {
		t.Error("left button not set after Click")
	}
}

func TestMouseHandlerReleaseAll(t *testing.T) {
	h := NewMouseHandler()

	h.PressButton(ButtonLeft | ButtonRight)
	h.Move(50, -30)
	h.Scroll(3)
	h.ReleaseAll()

	report := h.GetReport()
	for i, b := range report {
		if b != 0 {
			t.Errorf("report[%d] = %d after ReleaseAll, want 0", i, b)
		}
	}
}

func TestMouseHandlerGetButtons(t *testing.T) {
	h := NewMouseHandler()

	if h.GetButtons() != 0 {
		t.Errorf("initial buttons = %d, want 0", h.GetButtons())
	}

	h.PressButton(ButtonLeft | ButtonMiddle)
	if h.GetButtons() != ButtonLeft|ButtonMiddle {
		t.Errorf("buttons = %d, want %d", h.GetButtons(), ButtonLeft|ButtonMiddle)
	}
}

func TestMouseHandlerHandleData(t *testing.T) {
	h := NewMouseHandler()

	// No pending data returns nil
	report, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN (no pending): %v", err)
	}
	if report != nil {
		t.Errorf("expected nil report when no pending data, got %v", report)
	}

	// Set some movement
	h.Move(10, 20)
	report, err = h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN: %v", err)
	}
	if len(report) != 4 {
		t.Fatalf("report length = %d, want 4", len(report))
	}
	if int8(report[1]) != 10 || int8(report[2]) != 20 {
		t.Errorf("movement = (%d, %d), want (10, 20)", int8(report[1]), int8(report[2]))
	}

	// After sending, movement should be cleared and no pending
	report, err = h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN (after clear): %v", err)
	}
	if report != nil {
		t.Errorf("expected nil after movement consumed, got %v", report)
	}

	// DirOut returns nil
	report, err = h.HandleData(1, busbip.DirOut, []byte{0x01})
	if err != nil {
		t.Fatalf("HandleData OUT: %v", err)
	}
	if report != nil {
		t.Errorf("expected nil for OUT, got %v", report)
	}
}

func TestMouseHandlerHandleControl(t *testing.T) {
	h := NewMouseHandler()

	// GET_DESCRIPTOR for HID report descriptor
	setup := busbip.SetupPacket{
		BmRequestType: 0x81,
		BRequest:      0x06,
		WValue:        uint16(busbip.DescTypeHIDReport) << 8,
		WIndex:        0,
		WLength:       255,
	}
	desc, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_DESCRIPTOR(HID Report): %v", err)
	}
	if !bytes.Equal(desc, h.ReportDescriptor()) {
		t.Error("HID report descriptor mismatch")
	}

	// GET_DESCRIPTOR for HID descriptor
	setup = busbip.SetupPacket{
		BmRequestType: 0x81,
		BRequest:      0x06,
		WValue:        uint16(busbip.DescTypeHID) << 8,
		WIndex:        0,
		WLength:       9,
	}
	desc, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl GET_DESCRIPTOR(HID): %v", err)
	}
	if !bytes.Equal(desc, h.HIDDescriptor()) {
		t.Error("HID descriptor mismatch")
	}
}

func TestMouseHandlerHIDRequests(t *testing.T) {
	h := NewMouseHandler()
	h.Move(5, -5)

	// GET_REPORT (input)
	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0x01, // GET_REPORT
		WValue:        0x0100,
		WIndex:        0,
		WLength:       4,
	}
	report, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("GET_REPORT: %v", err)
	}
	if len(report) != 4 {
		t.Errorf("report length = %d, want 4", len(report))
	}

	// SET_REPORT (mice typically ignore this)
	setup = busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0x09, // SET_REPORT
		WValue:        0x0200,
		WIndex:        0,
		WLength:       1,
	}
	_, err = h.HandleControl(setup, []byte{0})
	if err != nil {
		t.Fatalf("SET_REPORT: %v", err)
	}

	// GET_IDLE (default 0)
	setup = busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0x02, // GET_IDLE
		WValue:        0,
		WIndex:        0,
		WLength:       1,
	}
	idle, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("GET_IDLE: %v", err)
	}
	if len(idle) != 1 || idle[0] != 0 {
		t.Errorf("idle = %v, want [0]", idle)
	}

	// SET_IDLE to 10
	setup = busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0x0A, // SET_IDLE
		WValue:        0x0A00,
		WIndex:        0,
		WLength:       0,
	}
	_, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("SET_IDLE: %v", err)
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
		t.Fatalf("GET_IDLE: %v", err)
	}
	if len(idle) != 1 || idle[0] != 10 {
		t.Errorf("idle = %v, want [10]", idle)
	}

	// GET_PROTOCOL (default 1 = report protocol)
	setup = busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0x03, // GET_PROTOCOL
		WValue:        0,
		WIndex:        0,
		WLength:       1,
	}
	proto, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("GET_PROTOCOL: %v", err)
	}
	if len(proto) != 1 || proto[0] != 1 {
		t.Errorf("protocol = %v, want [1]", proto)
	}

	// SET_PROTOCOL to boot (0)
	setup = busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0x0B, // SET_PROTOCOL
		WValue:        0,
		WIndex:        0,
		WLength:       0,
	}
	_, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("SET_PROTOCOL: %v", err)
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
		t.Fatalf("GET_PROTOCOL: %v", err)
	}
	if len(proto) != 1 || proto[0] != 0 {
		t.Errorf("protocol = %v, want [0]", proto)
	}
}

func TestMouseHandlerReportDescriptor(t *testing.T) {
	h := NewMouseHandler()
	desc := h.ReportDescriptor()

	// Should start with Usage Page (Generic Desktop)
	if len(desc) < 2 || desc[0] != 0x05 || desc[1] != 0x01 {
		t.Errorf("report descriptor doesn't start with Usage Page, got %v", desc[:min(10, len(desc))])
	}

	// Should contain Usage (Mouse) = 0x09, 0x02
	found := false
	for i := 0; i < len(desc)-1; i++ {
		if desc[i] == 0x09 && desc[i+1] == 0x02 {
			found = true
			break
		}
	}
	if !found {
		t.Error("report descriptor missing Usage (Mouse)")
	}
}

func TestMouseHandlerHIDDescriptor(t *testing.T) {
	h := NewMouseHandler()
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
	if desc[5] != 1 {
		t.Errorf("bNumDescriptors = %d, want 1", desc[5])
	}
	if desc[6] != busbip.DescTypeHIDReport {
		t.Errorf("descriptor type = %d, want %d", desc[6], busbip.DescTypeHIDReport)
	}
}

func TestMouseHandlerInterfaceDescriptors(t *testing.T) {
	h := NewMouseHandler()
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
	if iface.Protocol != ProtocolMouse {
		t.Errorf("protocol = %d, want %d", iface.Protocol, ProtocolMouse)
	}
	if len(iface.Endpoints) != 1 {
		t.Fatalf("endpoints = %d, want 1", len(iface.Endpoints))
	}
	ep := iface.Endpoints[0]
	if ep.Direction != busbip.DirIn {
		t.Errorf("endpoint direction = %d, want %d", ep.Direction, busbip.DirIn)
	}
	if ep.TransferType != busbip.TransferInterrupt {
		t.Errorf("transfer type = %d, want %d", ep.TransferType, busbip.TransferInterrupt)
	}
	if ep.MaxPacketSize != 4 {
		t.Errorf("max packet size = %d, want 4", ep.MaxPacketSize)
	}
	if len(iface.ExtraDescriptors) == 0 {
		t.Error("missing HID descriptor in ExtraDescriptors")
	}
}

func TestClampInt8(t *testing.T) {
	tests := []struct {
		input int
		want  int8
	}{
		{0, 0},
		{1, 1},
		{-1, -1},
		{127, 127},
		{-128, -128},
		{128, 127},
		{-129, -128},
		{1000, 127},
		{-1000, -128},
	}
	for _, tc := range tests {
		got := clampInt8(tc.input)
		if got != tc.want {
			t.Errorf("clampInt8(%d) = %d, want %d", tc.input, got, tc.want)
		}
	}
}
