package hid

import (
	"fmt"
	"sync"

	"busbip"
)

// Mouse button bits for the first byte of the mouse report.
const (
	ButtonLeft   uint8 = 1 << 0
	ButtonRight  uint8 = 1 << 1
	ButtonMiddle uint8 = 1 << 2
)

// Boot protocol mouse report descriptor.
// This is a standard HID report descriptor for a boot-compliant mouse
// with 3 buttons, X/Y movement, and a scroll wheel.
var mouseReportDescriptor = []byte{
	0x05, 0x01, // Usage Page (Generic Desktop)
	0x09, 0x02, // Usage (Mouse)
	0xA1, 0x01, // Collection (Application)

	0x09, 0x01, //   Usage (Pointer)
	0xA1, 0x00, //   Collection (Physical)

	// Buttons (3 buttons)
	0x05, 0x09, //     Usage Page (Button)
	0x19, 0x01, //     Usage Minimum (Button 1)
	0x29, 0x03, //     Usage Maximum (Button 3)
	0x15, 0x00, //     Logical Minimum (0)
	0x25, 0x01, //     Logical Maximum (1)
	0x95, 0x03, //     Report Count (3)
	0x75, 0x01, //     Report Size (1)
	0x81, 0x02, //     Input (Data, Variable, Absolute)

	// Padding (5 bits)
	0x95, 0x01, //     Report Count (1)
	0x75, 0x05, //     Report Size (5)
	0x81, 0x01, //     Input (Constant)

	// X and Y movement (relative)
	0x05, 0x01, //     Usage Page (Generic Desktop)
	0x09, 0x30, //     Usage (X)
	0x09, 0x31, //     Usage (Y)
	0x15, 0x81, //     Logical Minimum (-127)
	0x25, 0x7F, //     Logical Maximum (127)
	0x75, 0x08, //     Report Size (8)
	0x95, 0x02, //     Report Count (2)
	0x81, 0x06, //     Input (Data, Variable, Relative)

	// Scroll wheel (relative)
	0x09, 0x38, //     Usage (Wheel)
	0x15, 0x81, //     Logical Minimum (-127)
	0x25, 0x7F, //     Logical Maximum (127)
	0x75, 0x08, //     Report Size (8)
	0x95, 0x01, //     Report Count (1)
	0x81, 0x06, //     Input (Data, Variable, Relative)

	0xC0, //   End Collection (Physical)
	0xC0, // End Collection (Application)
}

// MouseHandler implements busbip.Handler for a USB HID mouse.
type MouseHandler struct {
	busbip.DefaultHandler
	mu       sync.Mutex
	buttons  uint8 // Current button state
	x        int8  // Pending X movement
	y        int8  // Pending Y movement
	wheel    int8  // Pending scroll wheel movement
	idle     uint8 // Idle rate (4ms units, 0 = infinite)
	protocol uint8 // 0 = boot protocol, 1 = report protocol
	pending  bool  // True if there's a pending report to send
}

// NewMouseHandler creates a new mouse handler.
func NewMouseHandler() *MouseHandler {
	return &MouseHandler{
		protocol: 1, // Default to report protocol
	}
}

// ReportDescriptor returns the HID report descriptor for the mouse.
func (h *MouseHandler) ReportDescriptor() []byte {
	return mouseReportDescriptor
}

// HIDDescriptor returns the 9-byte HID descriptor to be included
// in the configuration descriptor.
func (h *MouseHandler) HIDDescriptor() []byte {
	return BuildHIDDescriptor(len(mouseReportDescriptor))
}

// InterfaceDescriptors returns the interface descriptors for the mouse,
// including the HID class-specific descriptor.
func (h *MouseHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return []busbip.InterfaceDesc{{
		Class:            busbip.DeviceClassHID,
		SubClass:         SubClassBoot,
		Protocol:         ProtocolMouse,
		ExtraDescriptors: h.HIDDescriptor(),
		Endpoints: []busbip.EndpointDesc{
			{
				Number:        1,
				Direction:     busbip.DirIn,
				MaxPacketSize: 4, // 4 bytes: buttons, X, Y, wheel
				TransferType:  busbip.TransferInterrupt,
				Interval:      10, // 10ms polling
			},
		},
	}}
}

// Move queues a relative mouse movement.
// Values are clamped to the range [-127, 127].
func (h *MouseHandler) Move(dx, dy int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.x = clampInt8(dx)
	h.y = clampInt8(dy)
	h.pending = true
}

// Scroll queues a scroll wheel movement.
// Positive values scroll up, negative values scroll down.
// Values are clamped to the range [-127, 127].
func (h *MouseHandler) Scroll(delta int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.wheel = clampInt8(delta)
	h.pending = true
}

// PressButton presses a mouse button.
func (h *MouseHandler) PressButton(button uint8) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.buttons |= button
	h.pending = true
}

// ReleaseButton releases a mouse button.
func (h *MouseHandler) ReleaseButton(button uint8) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.buttons &^= button
	h.pending = true
}

// Click presses and releases a mouse button.
// The release happens on the next report cycle.
func (h *MouseHandler) Click(button uint8) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.buttons |= button
	h.pending = true
}

// ReleaseAll releases all buttons and clears pending movement.
func (h *MouseHandler) ReleaseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.buttons = 0
	h.x = 0
	h.y = 0
	h.wheel = 0
	h.pending = true
}

// GetButtons returns the current button state.
func (h *MouseHandler) GetButtons() uint8 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buttons
}

// GetReport returns the current 4-byte mouse report.
func (h *MouseHandler) GetReport() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buildReport()
}

// buildReport creates the 4-byte boot protocol report (must be called with lock held).
func (h *MouseHandler) buildReport() []byte {
	report := make([]byte, 4)
	report[0] = h.buttons
	report[1] = byte(h.x)
	report[2] = byte(h.y)
	report[3] = byte(h.wheel)
	return report
}

// HandleData processes interrupt transfers for the mouse.
func (h *MouseHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if dir == busbip.DirIn {
		if !h.pending {
			return nil, nil
		}
		report := h.buildReport()
		// Clear movement after sending (relative values are consumed)
		h.x = 0
		h.y = 0
		h.wheel = 0
		h.pending = false
		return report, nil
	}

	return nil, nil
}

// HandleControl processes HID class-specific control requests.
func (h *MouseHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	// Check for interface-directed GET_DESCRIPTOR for HID report descriptor
	if setup.BmRequestType == 0x81 && setup.BRequest == 0x06 {
		descType := setup.WValue >> 8
		if descType == busbip.DescTypeHIDReport {
			desc := h.ReportDescriptor()
			if uint16(len(desc)) > setup.WLength {
				desc = desc[:setup.WLength]
			}
			return desc, nil
		}
		if descType == busbip.DescTypeHID {
			desc := h.HIDDescriptor()
			if uint16(len(desc)) > setup.WLength {
				desc = desc[:setup.WLength]
			}
			return desc, nil
		}
	}

	// HID class requests (bmRequestType & 0x60 == 0x20)
	if setup.BmRequestType&0x60 == 0x20 {
		return h.handleHIDRequest(setup, data)
	}

	return nil, nil
}

func (h *MouseHandler) handleHIDRequest(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	switch setup.BRequest {
	case reqGetReport:
		reportType := setup.WValue >> 8
		h.mu.Lock()
		defer h.mu.Unlock()
		switch reportType {
		case reportTypeInput:
			return h.buildReport(), nil
		default:
			return nil, fmt.Errorf("unsupported report type %d", reportType)
		}

	case reqSetReport:
		// Mice don't typically have output reports
		return nil, nil

	case reqGetIdle:
		h.mu.Lock()
		defer h.mu.Unlock()
		return []byte{h.idle}, nil

	case reqSetIdle:
		h.mu.Lock()
		defer h.mu.Unlock()
		h.idle = uint8(setup.WValue >> 8)
		return nil, nil

	case reqGetProtocol:
		h.mu.Lock()
		defer h.mu.Unlock()
		return []byte{h.protocol}, nil

	case reqSetProtocol:
		h.mu.Lock()
		defer h.mu.Unlock()
		h.protocol = uint8(setup.WValue)
		return nil, nil

	default:
		return nil, fmt.Errorf("unknown HID request 0x%02X", setup.BRequest)
	}
}

// clampInt8 clamps an integer to the int8 range [-128, 127].
func clampInt8(v int) int8 {
	if v > 127 {
		return 127
	}
	if v < -128 {
		return -128
	}
	return int8(v)
}
