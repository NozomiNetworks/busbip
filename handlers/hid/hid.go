package hid

import "busbip"

// BuildHIDDescriptor returns a 9-byte HID class descriptor embedding
// the given report descriptor length. It is shared by all HID handlers.
func BuildHIDDescriptor(reportDescLen int) []byte {
	return []byte{
		0x09,               // bLength
		busbip.DescTypeHID, // bDescriptorType (HID)
		0x11, 0x01,         // bcdHID (1.11)
		0x00,                     // bCountryCode (not localized)
		0x01,                     // bNumDescriptors
		busbip.DescTypeHIDReport, // bDescriptorType (Report)
		byte(reportDescLen),      // wDescriptorLength (low byte)
		byte(reportDescLen >> 8), // wDescriptorLength (high byte)
	}
}
