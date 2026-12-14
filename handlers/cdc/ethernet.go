package cdc

// EthernetPort provides non-blocking buffered access to a USB Ethernet port.
// Both USB/IP (ECMHandler) and FFS (BufferedEthernet) backends implement
// this interface.
type EthernetPort interface {
	// SendFrame enqueues an Ethernet frame to send to the host.
	SendFrame(frame []byte)
	// ReceiveFrame dequeues a received Ethernet frame from the host.
	// Returns nil if no frames are available.
	ReceiveFrame() []byte
	// Available returns the number of Ethernet frames available from the host.
	Available() int
	// Flush clears both receive and transmit frame buffers.
	Flush()
}

// EthernetStatus provides optional CDC ECM status information.
// Implementations that track MAC address, packet filter, and carrier state
// (such as ECMHandler) implement this interface. Consumers should use a
// type assertion to check for availability.
type EthernetStatus interface {
	MAC() [6]byte
	PacketFilter() uint16
	TxPending() int
	SetCarrier(connected bool)
}
