// Package hid provides USB Human Interface Device (HID) implementations.
package hid

import (
	"fmt"
	"sync"

	"busbip"
)

// HID class constants.
const (
	SubClassBoot     busbip.DeviceSubClass = 0x01
	ProtocolKeyboard busbip.DeviceProtocol = 0x01
	ProtocolMouse    busbip.DeviceProtocol = 0x02
)

// HID class request codes.
const (
	reqGetReport   = 0x01
	reqGetIdle     = 0x02
	reqGetProtocol = 0x03
	reqSetReport   = 0x09
	reqSetIdle     = 0x0A
	reqSetProtocol = 0x0B
)

// HID report types.
const (
	reportTypeInput   = 1
	reportTypeOutput  = 2
	reportTypeFeature = 3
)

// Modifier key bits for the first byte of the keyboard report.
const (
	ModLeftCtrl   uint8 = 1 << 0
	ModLeftShift  uint8 = 1 << 1
	ModLeftAlt    uint8 = 1 << 2
	ModLeftGUI    uint8 = 1 << 3
	ModRightCtrl  uint8 = 1 << 4
	ModRightShift uint8 = 1 << 5
	ModRightAlt   uint8 = 1 << 6
	ModRightGUI   uint8 = 1 << 7
)

// Common USB HID keyboard scan codes (Usage IDs from USB HID Usage Tables).
const (
	KeyNone       uint8 = 0x00
	KeyA          uint8 = 0x04
	KeyB          uint8 = 0x05
	KeyC          uint8 = 0x06
	KeyD          uint8 = 0x07
	KeyE          uint8 = 0x08
	KeyF          uint8 = 0x09
	KeyG          uint8 = 0x0A
	KeyH          uint8 = 0x0B
	KeyI          uint8 = 0x0C
	KeyJ          uint8 = 0x0D
	KeyK          uint8 = 0x0E
	KeyL          uint8 = 0x0F
	KeyM          uint8 = 0x10
	KeyN          uint8 = 0x11
	KeyO          uint8 = 0x12
	KeyP          uint8 = 0x13
	KeyQ          uint8 = 0x14
	KeyR          uint8 = 0x15
	KeyS          uint8 = 0x16
	KeyT          uint8 = 0x17
	KeyU          uint8 = 0x18
	KeyV          uint8 = 0x19
	KeyW          uint8 = 0x1A
	KeyX          uint8 = 0x1B
	KeyY          uint8 = 0x1C
	KeyZ          uint8 = 0x1D
	Key1          uint8 = 0x1E
	Key2          uint8 = 0x1F
	Key3          uint8 = 0x20
	Key4          uint8 = 0x21
	Key5          uint8 = 0x22
	Key6          uint8 = 0x23
	Key7          uint8 = 0x24
	Key8          uint8 = 0x25
	Key9          uint8 = 0x26
	Key0          uint8 = 0x27
	KeyEnter      uint8 = 0x28
	KeyEscape     uint8 = 0x29
	KeyBackspace  uint8 = 0x2A
	KeyTab        uint8 = 0x2B
	KeySpace      uint8 = 0x2C
	KeyMinus      uint8 = 0x2D
	KeyEqual      uint8 = 0x2E
	KeyLeftBrace  uint8 = 0x2F
	KeyRightBrace uint8 = 0x30
	KeyBackslash  uint8 = 0x31
	KeySemicolon  uint8 = 0x33
	KeyQuote      uint8 = 0x34
	KeyGrave      uint8 = 0x35
	KeyComma      uint8 = 0x36
	KeyDot        uint8 = 0x37
	KeySlash      uint8 = 0x38
	KeyCapsLock   uint8 = 0x39
	KeyF1         uint8 = 0x3A
	KeyF2         uint8 = 0x3B
	KeyF3         uint8 = 0x3C
	KeyF4         uint8 = 0x3D
	KeyF5         uint8 = 0x3E
	KeyF6         uint8 = 0x3F
	KeyF7         uint8 = 0x40
	KeyF8         uint8 = 0x41
	KeyF9         uint8 = 0x42
	KeyF10        uint8 = 0x43
	KeyF11        uint8 = 0x44
	KeyF12        uint8 = 0x45
	KeyRight      uint8 = 0x4F
	KeyLeft       uint8 = 0x50
	KeyDown       uint8 = 0x51
	KeyUp         uint8 = 0x52
)

// LED bits for the output report (from host to keyboard).
const (
	LEDNumLock    uint8 = 1 << 0
	LEDCapsLock   uint8 = 1 << 1
	LEDScrollLock uint8 = 1 << 2
)

// Boot protocol keyboard report descriptor.
// This is the standard HID report descriptor for a boot-compliant keyboard.
var keyboardReportDescriptor = []byte{
	0x05, 0x01, // Usage Page (Generic Desktop)
	0x09, 0x06, // Usage (Keyboard)
	0xA1, 0x01, // Collection (Application)

	// Modifier keys (input)
	0x05, 0x07, //   Usage Page (Key Codes)
	0x19, 0xE0, //   Usage Minimum (224) - Left Control
	0x29, 0xE7, //   Usage Maximum (231) - Right GUI
	0x15, 0x00, //   Logical Minimum (0)
	0x25, 0x01, //   Logical Maximum (1)
	0x75, 0x01, //   Report Size (1)
	0x95, 0x08, //   Report Count (8)
	0x81, 0x02, //   Input (Data, Variable, Absolute)

	// Reserved byte
	0x95, 0x01, //   Report Count (1)
	0x75, 0x08, //   Report Size (8)
	0x81, 0x01, //   Input (Constant)

	// LED output report
	0x95, 0x05, //   Report Count (5)
	0x75, 0x01, //   Report Size (1)
	0x05, 0x08, //   Usage Page (LEDs)
	0x19, 0x01, //   Usage Minimum (1) - Num Lock
	0x29, 0x05, //   Usage Maximum (5) - Kana
	0x91, 0x02, //   Output (Data, Variable, Absolute)
	// LED padding
	0x95, 0x01, //   Report Count (1)
	0x75, 0x03, //   Report Size (3)
	0x91, 0x01, //   Output (Constant)

	// Key array (6 keys)
	0x95, 0x06, //   Report Count (6)
	0x75, 0x08, //   Report Size (8)
	0x15, 0x00, //   Logical Minimum (0)
	0x25, 0x65, //   Logical Maximum (101)
	0x05, 0x07, //   Usage Page (Key Codes)
	0x19, 0x00, //   Usage Minimum (0)
	0x29, 0x65, //   Usage Maximum (101)
	0x81, 0x00, //   Input (Data, Array)

	0xC0, // End Collection
}

// KeyboardHandler implements busbip.Handler for a USB HID keyboard.
type KeyboardHandler struct {
	busbip.DefaultHandler
	mu        sync.Mutex
	modifiers uint8
	keys      [6]uint8 // Up to 6 simultaneous keys (boot protocol)
	ledState  uint8    // Current LED state from host
	idle      uint8    // Idle rate (4ms units, 0 = infinite)
	protocol  uint8    // 0 = boot protocol, 1 = report protocol
	pending   bool     // True if there's a pending report to send
}

// NewKeyboardHandler creates a new keyboard handler.
func NewKeyboardHandler() *KeyboardHandler {
	return &KeyboardHandler{
		protocol: 1, // Default to report protocol
	}
}

// ReportDescriptor returns the HID report descriptor for the keyboard.
func (h *KeyboardHandler) ReportDescriptor() []byte {
	return keyboardReportDescriptor
}

// HIDDescriptor returns the 9-byte HID descriptor to be included
// in the configuration descriptor.
func (h *KeyboardHandler) HIDDescriptor() []byte {
	return BuildHIDDescriptor(len(keyboardReportDescriptor))
}

// InterfaceDescriptors returns the interface descriptors for the keyboard,
// including the HID class-specific descriptor.
func (h *KeyboardHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return []busbip.InterfaceDesc{{
		Class:            busbip.DeviceClassHID,
		SubClass:         SubClassBoot,
		Protocol:         ProtocolKeyboard,
		ExtraDescriptors: h.HIDDescriptor(),
		Endpoints: []busbip.EndpointDesc{
			{
				Number:        1,
				Direction:     busbip.DirIn,
				MaxPacketSize: 8,
				TransferType:  busbip.TransferInterrupt,
				Interval:      10, // 10ms polling
			},
		},
	}}
}

// PressKey presses a key (adds it to the current key state).
// Returns false if there's no room (max 6 keys).
func (h *KeyboardHandler) PressKey(keyCode uint8) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	// Check if key is already pressed
	for _, k := range h.keys {
		if k == keyCode {
			return true // Already pressed
		}
	}

	// Find empty slot
	for i, k := range h.keys {
		if k == KeyNone {
			h.keys[i] = keyCode
			h.pending = true
			return true
		}
	}
	return false // No room
}

// ReleaseKey releases a key (removes it from the current key state).
func (h *KeyboardHandler) ReleaseKey(keyCode uint8) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for i, k := range h.keys {
		if k == keyCode {
			h.keys[i] = KeyNone
			h.pending = true
			return
		}
	}
}

// SetModifiers sets the modifier key state.
func (h *KeyboardHandler) SetModifiers(mods uint8) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.modifiers != mods {
		h.modifiers = mods
		h.pending = true
	}
}

// GetModifiers returns the current modifier key state.
func (h *KeyboardHandler) GetModifiers() uint8 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.modifiers
}

// ReleaseAll releases all keys and modifiers.
func (h *KeyboardHandler) ReleaseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.modifiers = 0
	h.keys = [6]uint8{}
	h.pending = true
}

// GetLEDState returns the current LED state set by the host.
func (h *KeyboardHandler) GetLEDState() uint8 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ledState
}

// TypeKey presses and releases a single key.
// Call this twice with different keys to simulate typing.
func (h *KeyboardHandler) TypeKey(keyCode uint8, modifiers uint8) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.modifiers = modifiers
	for i := range h.keys {
		h.keys[i] = KeyNone
	}
	if keyCode != KeyNone {
		h.keys[0] = keyCode
	}
	h.pending = true
}

// GetReport returns the current 8-byte keyboard report.
func (h *KeyboardHandler) GetReport() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buildReport()
}

// buildReport creates the 8-byte boot protocol report (must be called with lock held).
func (h *KeyboardHandler) buildReport() []byte {
	report := make([]byte, 8)
	report[0] = h.modifiers
	report[1] = 0 // Reserved
	copy(report[2:], h.keys[:])
	return report
}

// HandleData processes interrupt transfers for the keyboard.
func (h *KeyboardHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if dir == busbip.DirIn {
		if !h.pending {
			return nil, nil
		}
		h.pending = false
		return h.buildReport(), nil
	}

	// DIR_OUT would be for LED reports, but boot keyboards typically
	// receive LEDs via SET_REPORT control transfer, not interrupt OUT.
	return nil, nil
}

// HandleControl processes HID class-specific control requests.
func (h *KeyboardHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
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

func (h *KeyboardHandler) handleHIDRequest(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	switch setup.BRequest {
	case reqGetReport:
		reportType := setup.WValue >> 8
		// reportID := setup.WValue & 0xFF // Not used for boot keyboards
		h.mu.Lock()
		defer h.mu.Unlock()
		switch reportType {
		case reportTypeInput:
			return h.buildReport(), nil
		case reportTypeOutput:
			return []byte{h.ledState}, nil
		default:
			return nil, fmt.Errorf("unsupported report type %d", reportType)
		}

	case reqSetReport:
		reportType := setup.WValue >> 8
		h.mu.Lock()
		defer h.mu.Unlock()
		if reportType == reportTypeOutput && len(data) >= 1 {
			h.ledState = data[0]
		}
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

// CharToKeyCode converts an ASCII character to a USB HID key code and modifier.
// Returns (keyCode, modifiers, ok).
func CharToKeyCode(c byte) (uint8, uint8, bool) {
	switch {
	case c >= 'a' && c <= 'z':
		return KeyA + (c - 'a'), 0, true
	case c >= 'A' && c <= 'Z':
		return KeyA + (c - 'A'), ModLeftShift, true
	case c >= '1' && c <= '9':
		return Key1 + (c - '1'), 0, true
	case c == '0':
		return Key0, 0, true
	case c == ' ':
		return KeySpace, 0, true
	case c == '\n' || c == '\r':
		return KeyEnter, 0, true
	case c == '\t':
		return KeyTab, 0, true
	case c == '-':
		return KeyMinus, 0, true
	case c == '=':
		return KeyEqual, 0, true
	case c == '[':
		return KeyLeftBrace, 0, true
	case c == ']':
		return KeyRightBrace, 0, true
	case c == '\\':
		return KeyBackslash, 0, true
	case c == ';':
		return KeySemicolon, 0, true
	case c == '\'':
		return KeyQuote, 0, true
	case c == '`':
		return KeyGrave, 0, true
	case c == ',':
		return KeyComma, 0, true
	case c == '.':
		return KeyDot, 0, true
	case c == '/':
		return KeySlash, 0, true
	// Shifted characters
	case c == '!':
		return Key1, ModLeftShift, true
	case c == '@':
		return Key2, ModLeftShift, true
	case c == '#':
		return Key3, ModLeftShift, true
	case c == '$':
		return Key4, ModLeftShift, true
	case c == '%':
		return Key5, ModLeftShift, true
	case c == '^':
		return Key6, ModLeftShift, true
	case c == '&':
		return Key7, ModLeftShift, true
	case c == '*':
		return Key8, ModLeftShift, true
	case c == '(':
		return Key9, ModLeftShift, true
	case c == ')':
		return Key0, ModLeftShift, true
	case c == '_':
		return KeyMinus, ModLeftShift, true
	case c == '+':
		return KeyEqual, ModLeftShift, true
	case c == '{':
		return KeyLeftBrace, ModLeftShift, true
	case c == '}':
		return KeyRightBrace, ModLeftShift, true
	case c == '|':
		return KeyBackslash, ModLeftShift, true
	case c == ':':
		return KeySemicolon, ModLeftShift, true
	case c == '"':
		return KeyQuote, ModLeftShift, true
	case c == '~':
		return KeyGrave, ModLeftShift, true
	case c == '<':
		return KeyComma, ModLeftShift, true
	case c == '>':
		return KeyDot, ModLeftShift, true
	case c == '?':
		return KeySlash, ModLeftShift, true
	default:
		return 0, 0, false
	}
}

// StringToKeystrokes converts a string to a sequence of (keyCode, modifiers) pairs.
// Each character becomes a key press followed by a key release (modifiers=0, keyCode=0).
func StringToKeystrokes(s string) [][2]uint8 {
	var result [][2]uint8
	for i := 0; i < len(s); i++ {
		keyCode, mods, ok := CharToKeyCode(s[i])
		if ok {
			result = append(result, [2]uint8{keyCode, mods})
			result = append(result, [2]uint8{KeyNone, 0}) // Release
		}
	}
	return result
}
