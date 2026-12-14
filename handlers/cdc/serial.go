package cdc

// SerialPort provides non-blocking buffered access to a USB serial port.
// Both USB/IP (ACMHandler) and FFS (BufferedSerial) backends implement
// this interface.
type SerialPort interface {
	// Write sends data to the host.
	Write(data []byte) (int, error)
	// ReadAll returns all buffered data from host (non-blocking).
	ReadAll() []byte
	// Available returns bytes available from host.
	Available() int
	// Flush clears both buffers.
	Flush()
}

// SerialStatus provides optional CDC ACM status information.
// Implementations that track line coding and control signals (such as
// ACMHandler) implement this interface. Consumers should use a type
// assertion to check for availability.
type SerialStatus interface {
	LineCoding() LineCoding
	DTR() bool
	RTS() bool
	IsBreakActive() bool
	TxPending() int
}
