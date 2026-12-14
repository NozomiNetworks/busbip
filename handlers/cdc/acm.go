// ACM (Abstract Control Model) device handler for virtual serial port
// emulation (/dev/ttyACM*).

package cdc

import (
	"encoding/binary"
	"fmt"
	"sync"

	"busbip"
)

// ACM class/subclass constants.
const (
	subClassACM busbip.DeviceSubClass = 0x02
	protocolAT  busbip.DeviceProtocol = 0x01
)

// ACM class request codes.
const (
	reqSetLineCoding       = 0x20
	reqGetLineCoding       = 0x21
	reqSetControlLineState = 0x22
	reqSendBreak           = 0x23
)

// Stop bit constants for LineCoding.StopBits.
const (
	StopBits1   uint8 = 0
	StopBits1_5 uint8 = 1
	StopBits2   uint8 = 2
)

// Parity constants for LineCoding.Parity.
const (
	ParityNone  uint8 = 0
	ParityOdd   uint8 = 1
	ParityEven  uint8 = 2
	ParityMark  uint8 = 3
	ParitySpace uint8 = 4
)

// LineCoding represents the 7-byte USB CDC line coding structure.
type LineCoding struct {
	BaudRate uint32 // dwDTERate: baud rate in bits per second
	StopBits uint8  // bCharFormat: 0=1, 1=1.5, 2=2
	Parity   uint8  // bParityType: 0=None, 1=Odd, 2=Even, 3=Mark, 4=Space
	DataBits uint8  // bDataBits: 5, 6, 7, 8, or 16
}

// Encode serializes the LineCoding to 7 bytes (little-endian).
func (lc LineCoding) Encode() []byte {
	buf := make([]byte, 7)
	binary.LittleEndian.PutUint32(buf[0:4], lc.BaudRate)
	buf[4] = lc.StopBits
	buf[5] = lc.Parity
	buf[6] = lc.DataBits
	return buf
}

// ParseLineCoding decodes a 7-byte buffer into a LineCoding.
func ParseLineCoding(data []byte) (LineCoding, error) {
	if len(data) < 7 {
		return LineCoding{}, fmt.Errorf("line coding data too short: %d bytes", len(data))
	}
	return LineCoding{
		BaudRate: binary.LittleEndian.Uint32(data[0:4]),
		StopBits: data[4],
		Parity:   data[5],
		DataBits: data[6],
	}, nil
}

// maxBufSize caps the receive and transmit buffers, emulating a serial
// FIFO of finite depth. Bulk OUT data beyond the cap drops the oldest
// buffered bytes; Write beyond the cap returns a short write.
const maxBufSize = 1 << 20 // 1 MiB

// ACMHandler implements busbip.Handler for a USB CDC ACM virtual serial port.
type ACMHandler struct {
	mu           sync.Mutex
	lineCoding   LineCoding
	controlState uint16 // DTR (bit 0) / RTS (bit 1)
	breakActive  bool
	rxBuf        []byte // data from host (Bulk OUT EP2)
	txBuf        []byte // data to host (Bulk IN EP3)
}

// NewACMHandler creates a new CDC ACM handler with default line coding (9600 8N1).
func NewACMHandler() *ACMHandler {
	return &ACMHandler{
		lineCoding: LineCoding{
			BaudRate: 9600,
			StopBits: StopBits1,
			Parity:   ParityNone,
			DataBits: 8,
		},
	}
}

// HandleControl processes CDC ACM class-specific control requests.
func (h *ACMHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	// CDC class requests have bmRequestType & 0x60 == 0x20
	if setup.BmRequestType&0x60 != 0x20 {
		return nil, nil
	}

	switch setup.BRequest {
	case reqSetLineCoding:
		lc, err := ParseLineCoding(data)
		if err != nil {
			return nil, err
		}
		h.mu.Lock()
		h.lineCoding = lc
		h.mu.Unlock()
		return nil, nil

	case reqGetLineCoding:
		h.mu.Lock()
		lc := h.lineCoding
		h.mu.Unlock()
		return lc.Encode(), nil

	case reqSetControlLineState:
		h.mu.Lock()
		h.controlState = setup.WValue
		h.mu.Unlock()
		return nil, nil

	case reqSendBreak:
		h.mu.Lock()
		h.breakActive = setup.WValue != 0
		h.mu.Unlock()
		return nil, nil

	default:
		return nil, nil
	}
}

// HandleData processes bulk and interrupt transfers for the CDC ACM device.
func (h *ACMHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	switch {
	// EP1 IN - Interrupt notification endpoint (communication interface)
	case endpoint == 1 && dir == busbip.DirIn:
		return nil, nil

	// EP2 OUT - Bulk data from host
	case endpoint == 2 && dir == busbip.DirOut:
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(data) >= maxBufSize {
			// The incoming transfer alone fills the FIFO: keep
			// only its newest bytes.
			h.rxBuf = append(h.rxBuf[:0], data[len(data)-maxBufSize:]...)
			return nil, nil
		}
		if excess := len(h.rxBuf) + len(data) - maxBufSize; excess > 0 {
			// Emulate a finite serial FIFO: drop the oldest
			// buffered bytes to make room for the newest.
			n := copy(h.rxBuf, h.rxBuf[excess:])
			h.rxBuf = h.rxBuf[:n]
		}
		h.rxBuf = append(h.rxBuf, data...)
		return nil, nil

	// EP3 IN - Bulk data to host
	case endpoint == 3 && dir == busbip.DirIn:
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.txBuf) == 0 {
			return []byte{}, nil
		}
		n := len(h.txBuf)
		if n > 64 {
			n = 64
		}
		chunk := make([]byte, n)
		copy(chunk, h.txBuf[:n])
		h.txBuf = h.txBuf[n:]
		return chunk, nil

	default:
		return nil, fmt.Errorf("unexpected endpoint %d direction %d", endpoint, dir)
	}
}

// Write enqueues data for the host to read via Bulk IN. The transmit
// buffer is capped at maxBufSize; if data does not fit, Write stores
// what fits and returns a short write count with a non-nil error.
func (h *ACMHandler) Write(data []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := len(data)
	if space := maxBufSize - len(h.txBuf); n > space {
		n = space
	}
	h.txBuf = append(h.txBuf, data[:n]...)
	if n < len(data) {
		return n, fmt.Errorf("cdc acm: tx buffer full (cap %d bytes)", maxBufSize)
	}
	return n, nil
}

// Read consumes data received from the host via Bulk OUT.
// Returns the number of bytes read.
func (h *ACMHandler) Read(buf []byte) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := copy(buf, h.rxBuf)
	h.rxBuf = h.rxBuf[n:]
	return n
}

// ReadAll consumes and returns all buffered data from the host.
func (h *ACMHandler) ReadAll() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	data := h.rxBuf
	h.rxBuf = nil
	return data
}

// Available returns the number of bytes available from the host.
func (h *ACMHandler) Available() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rxBuf)
}

// TxPending returns the number of bytes pending to send to the host.
func (h *ACMHandler) TxPending() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.txBuf)
}

// LineCoding returns the current line coding.
func (h *ACMHandler) LineCoding() LineCoding {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lineCoding
}

// SetLineCoding sets the line coding.
func (h *ACMHandler) SetLineCoding(lc LineCoding) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lineCoding = lc
}

// ControlLineState returns the raw control line state (DTR=bit0, RTS=bit1).
func (h *ACMHandler) ControlLineState() uint16 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.controlState
}

// DTR returns whether the Data Terminal Ready signal is active.
func (h *ACMHandler) DTR() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.controlState&0x01 != 0
}

// RTS returns whether the Request To Send signal is active.
func (h *ACMHandler) RTS() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.controlState&0x02 != 0
}

// IsBreakActive returns whether a break signal is active.
func (h *ACMHandler) IsBreakActive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.breakActive
}

// Flush clears both receive and transmit buffers.
func (h *ACMHandler) Flush() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rxBuf = nil
	h.txBuf = nil
}

// ConfigDescriptors returns config-level extra descriptors (IAD).
func (h *ACMHandler) ConfigDescriptors() []byte {
	return cdcIAD(0x02, 0x01) // ACM subclass, AT Commands protocol
}

// DeviceClassTriple returns the device-descriptor class code triple
// (misc / common / IAD) matching the IAD-based CDC function.
func (h *ACMHandler) DeviceClassTriple() (busbip.DeviceClass, busbip.DeviceSubClass, busbip.DeviceProtocol) {
	return busbip.DeviceClassMisc, busbip.DeviceSubClassCommon, busbip.DeviceProtocolIAD
}

// acmFunctionalDescriptors returns the 19-byte CDC functional descriptors
// for the ACM Communication interface.
func acmFunctionalDescriptors() []byte {
	var d []byte
	d = append(d, headerFuncDesc()...)

	// Call Management Functional Descriptor (5 bytes)
	d = append(d, []byte{
		5,                 // bLength
		csInterface,       // bDescriptorType (CS_INTERFACE)
		cdcCallManagement, // bDescriptorSubtype
		0x00,              // bmCapabilities (no call management)
		1,                 // bDataInterface
	}...)

	// ACM Functional Descriptor (4 bytes)
	d = append(d, []byte{
		4,           // bLength
		csInterface, // bDescriptorType (CS_INTERFACE)
		cdcACM,      // bDescriptorSubtype
		0x06,        // bmCapabilities (line coding + send break)
	}...)

	d = append(d, unionFuncDesc(0, 1)...)
	return d
}

// InterfaceDescriptors returns the two CDC ACM interfaces
// (Communication + Data).
func (h *ACMHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return []busbip.InterfaceDesc{
		{
			// Interface 0: Communication Interface
			Class:            busbip.DeviceClassCDC,
			SubClass:         subClassACM,
			Protocol:         protocolAT,
			ExtraDescriptors: acmFunctionalDescriptors(),
			Endpoints: []busbip.EndpointDesc{
				{
					Number:        1,
					Direction:     busbip.DirIn,
					MaxPacketSize: 8,
					TransferType:  busbip.TransferInterrupt,
					Interval:      255,
				},
			},
		},
		{
			// Interface 1: Data Interface
			Class:    busbip.DeviceClassCDCData,
			SubClass: busbip.DeviceSubClassNone,
			Protocol: busbip.DeviceProtocolNone,
			Endpoints: []busbip.EndpointDesc{
				{
					Number:        2,
					Direction:     busbip.DirOut,
					MaxPacketSize: 64,
					TransferType:  busbip.TransferBulk,
				},
				{
					Number:        3,
					Direction:     busbip.DirIn,
					MaxPacketSize: 64,
					TransferType:  busbip.TransferBulk,
				},
			},
		},
	}
}
