// Package busbip provides shared USB types and interfaces for virtual USB
// device emulation. Backend-specific implementations live in subpackages such
// as busbip/usbip and busbip/rawgadget.
package busbip

import "errors"

// Handler processes USB requests from the host.
type Handler interface {
	// HandleData is called for bulk or interrupt transfers to/from non-zero endpoints.
	// For OUT transfers, data contains the payload from the host; the returned
	// byte slice is ignored. For IN transfers, data is nil; the returned byte
	// slice is sent to the host.
	HandleData(endpoint uint8, dir Direction, data []byte) ([]byte, error)

	// HandleControl is called for control transfers that are not standard
	// device requests (class-specific, vendor-specific, etc.). Standard
	// requests such as GET_DESCRIPTOR, SET_CONFIGURATION, and SET_INTERFACE
	// are handled automatically by the library.
	// Return (nil, nil) if you don't need to handle custom control requests.
	HandleControl(setup SetupPacket, data []byte) ([]byte, error)
}

// DefaultHandler provides a base implementation of Handler. Users should
// embed this in their own handler and override the methods they need, or
// implement Handler directly.
type DefaultHandler struct{}

// HandleData returns an error by default. Users must override this method.
func (h *DefaultHandler) HandleData(endpoint uint8, dir Direction, data []byte) ([]byte, error) {
	return nil, errors.New("data transfer not implemented")
}

// HandleControl returns (nil, nil) by default, meaning no custom control
// request handling. Override this method to handle class-specific or
// vendor-specific control requests.
func (h *DefaultHandler) HandleControl(setup SetupPacket, data []byte) ([]byte, error) {
	return nil, nil
}

// SetupPacket represents a USB control setup packet (8 bytes).
type SetupPacket struct {
	BmRequestType uint8
	BRequest      uint8
	WValue        uint16
	WIndex        uint16
	WLength       uint16
}
