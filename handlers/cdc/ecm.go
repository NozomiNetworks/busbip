// ECM (Ethernet Control Model) device handler for USB Ethernet emulation.

package cdc

import (
	"encoding/binary"
	"fmt"
	"sync"

	"busbip"
)

// ECM subclass constant.
const subClassECM busbip.DeviceSubClass = 0x06

// ECM class request codes.
const reqSetEthernetPacketFilter = 0x43

// macStringIndex is the string descriptor index for the MAC address.
// Indices 1-3 are manufacturer/product/serial; the MAC is the first
// extra string at index 4.
const macStringIndex = 4

// Default max segment size (standard Ethernet MTU + header).
const defaultMaxSegment = 1514

// maxQueuedFrames caps the depth of the rx and tx frame queues. Frames
// arriving when a queue is full are dropped (tail drop) so the total
// buffered memory is bounded regardless of consumer behavior.
const maxQueuedFrames = 256

// maxQueuedNotifications bounds the interrupt notification queue.
const maxQueuedNotifications = 64

// ECMHandler implements busbip.Handler for a USB CDC ECM virtual Ethernet adapter.
type ECMHandler struct {
	mu             sync.Mutex
	mac            [6]byte
	maxSegmentSize uint16
	packetFilter   uint16
	rxFrames       [][]byte // Ethernet frames received from host (Bulk OUT EP2)
	txFrames       [][]byte // Ethernet frames to send to host (Bulk IN EP3)
	notifications  [][]byte // pending interrupt IN notifications (EP1)
}

// NewECMHandler creates a new CDC ECM handler with a default locally-administered
// MAC address (02:00:00:00:00:01).
func NewECMHandler() *ECMHandler {
	return NewECMHandlerWithMAC([6]byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01})
}

// NewECMHandlerWithMAC creates a new CDC ECM handler with the given MAC address.
func NewECMHandlerWithMAC(mac [6]byte) *ECMHandler {
	h := &ECMHandler{
		mac:            mac,
		maxSegmentSize: defaultMaxSegment,
	}
	h.queueConnectionNotification(true)
	return h
}

// HandleControl processes CDC ECM class-specific and standard control requests.
func (h *ECMHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	// SET_INTERFACE (standard request forwarded by usbip server)
	if setup.BmRequestType&0x60 == 0x00 && setup.BRequest == 0x0B {
		return nil, nil
	}

	// CDC class requests have bmRequestType & 0x60 == 0x20
	if setup.BmRequestType&0x60 != 0x20 {
		return nil, nil
	}

	switch setup.BRequest {
	case reqSetEthernetPacketFilter:
		h.mu.Lock()
		h.packetFilter = setup.WValue
		h.mu.Unlock()
		return nil, nil
	default:
		return nil, nil
	}
}

// HandleData processes bulk and interrupt transfers for the CDC ECM device.
func (h *ECMHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	switch {
	// EP1 IN - Interrupt notification endpoint (communication interface)
	case endpoint == 1 && dir == busbip.DirIn:
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.notifications) == 0 {
			return nil, nil
		}
		n := h.notifications[0]
		h.notifications = h.notifications[1:]
		return n, nil

	// EP2 OUT - Bulk data from host (Ethernet frame)
	case endpoint == 2 && dir == busbip.DirOut:
		// Drop frames larger than the advertised wMaxSegmentSize.
		if len(data) > int(h.maxSegmentSize) {
			return nil, nil
		}
		frame := make([]byte, len(data))
		copy(frame, data)
		h.mu.Lock()
		// Tail-drop when the receive queue is full to bound memory use.
		if len(h.rxFrames) < maxQueuedFrames {
			h.rxFrames = append(h.rxFrames, frame)
		}
		h.mu.Unlock()
		return nil, nil

	// EP3 IN - Bulk data to host (Ethernet frame)
	case endpoint == 3 && dir == busbip.DirIn:
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.txFrames) == 0 {
			return []byte{}, nil
		}
		frame := h.txFrames[0]
		h.txFrames = h.txFrames[1:]
		return frame, nil

	default:
		return nil, fmt.Errorf("unexpected endpoint %d direction %d", endpoint, dir)
	}
}

// SendFrame enqueues an Ethernet frame for the host to receive via Bulk IN.
// Frames larger than the max segment size, or arriving while the transmit
// queue is full, are silently dropped.
func (h *ECMHandler) SendFrame(frame []byte) {
	if len(frame) > int(h.maxSegmentSize) {
		return
	}
	cp := make([]byte, len(frame))
	copy(cp, frame)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.txFrames) >= maxQueuedFrames {
		return
	}
	h.txFrames = append(h.txFrames, cp)
}

// ReceiveFrame dequeues a received Ethernet frame from the host.
// Returns nil if no frames are available.
func (h *ECMHandler) ReceiveFrame() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.rxFrames) == 0 {
		return nil
	}
	frame := h.rxFrames[0]
	h.rxFrames = h.rxFrames[1:]
	return frame
}

// Available returns the number of Ethernet frames available from the host.
func (h *ECMHandler) Available() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rxFrames)
}

// TxPending returns the number of frames pending to send to the host.
func (h *ECMHandler) TxPending() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.txFrames)
}

// PacketFilter returns the current Ethernet packet filter bitmap.
func (h *ECMHandler) PacketFilter() uint16 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.packetFilter
}

// MAC returns the device MAC address.
func (h *ECMHandler) MAC() [6]byte {
	return h.mac
}

// Flush clears both receive and transmit frame buffers.
func (h *ECMHandler) Flush() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rxFrames = nil
	h.txFrames = nil
}

// SetCarrier queues a NETWORK_CONNECTION notification to indicate link state.
func (h *ECMHandler) SetCarrier(connected bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.queueConnectionNotification(connected)
}

// queueConnectionNotification adds a NETWORK_CONNECTION notification.
// Must be called with h.mu held or before the handler is shared.
func (h *ECMHandler) queueConnectionNotification(connected bool) {
	if len(h.notifications) >= maxQueuedNotifications {
		return
	}
	var val uint16
	if connected {
		val = 1
	}
	n := make([]byte, 8)
	n[0] = 0xA1 // bmRequestType: device-to-host, class, interface
	n[1] = 0x00 // bNotification: NETWORK_CONNECTION
	binary.LittleEndian.PutUint16(n[2:], val)
	// wIndex=0 (interface), wLength=0
	h.notifications = append(h.notifications, n)
}

// macString returns the MAC address as a 12-character uppercase hex string
// (format required by the USB CDC ECM Ethernet Networking Functional Descriptor).
func (h *ECMHandler) macString() string {
	return fmt.Sprintf("%02X%02X%02X%02X%02X%02X",
		h.mac[0], h.mac[1], h.mac[2], h.mac[3], h.mac[4], h.mac[5])
}

// ExtraStrings returns additional string descriptors needed by the ECM device.
// These must be added to DeviceConfig.ExtraStrings.
func (h *ECMHandler) ExtraStrings() []string {
	return []string{h.macString()}
}

// ConfigDescriptors returns config-level extra descriptors (IAD).
func (h *ECMHandler) ConfigDescriptors() []byte {
	return cdcIAD(0x06, 0x00) // ECM subclass, no protocol
}

// DeviceClassTriple returns the device-descriptor class code triple
// (misc / common / IAD) matching the IAD-based CDC function.
func (h *ECMHandler) DeviceClassTriple() (busbip.DeviceClass, busbip.DeviceSubClass, busbip.DeviceProtocol) {
	return busbip.DeviceClassMisc, busbip.DeviceSubClassCommon, busbip.DeviceProtocolIAD
}

// ecmFunctionalDescriptors returns the CDC functional descriptors for the
// ECM Communication interface: Header + Union + Ethernet Networking.
func (h *ECMHandler) ecmFunctionalDescriptors() []byte {
	var d []byte
	d = append(d, headerFuncDesc()...)
	d = append(d, unionFuncDesc(0, 1)...)
	d = append(d, h.ethernetFuncDesc()...)
	return d
}

// ethernetFuncDesc returns a 13-byte Ethernet Networking Functional Descriptor.
func (h *ECMHandler) ethernetFuncDesc() []byte {
	d := make([]byte, 13)
	d[0] = 13          // bLength
	d[1] = csInterface // bDescriptorType (CS_INTERFACE)
	d[2] = cdcEthernet // bDescriptorSubtype (Ethernet Networking)
	d[3] = macStringIndex
	// d[4..7] = bmEthernetStatistics (0, no stats supported)
	binary.LittleEndian.PutUint16(d[8:], h.maxSegmentSize) // wMaxSegmentSize
	// d[10..11] = wNumberMCFilters (0)
	// d[12] = bNumberPowerFilters (0)
	return d
}

// InterfaceDescriptors returns the two CDC ECM interfaces
// (Communication + Data with alternate settings).
func (h *ECMHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return []busbip.InterfaceDesc{
		{
			// Interface 0: Communication Interface
			Class:            busbip.DeviceClassCDC,
			SubClass:         subClassECM,
			Protocol:         busbip.DeviceProtocolNone,
			ExtraDescriptors: h.ecmFunctionalDescriptors(),
			Endpoints: []busbip.EndpointDesc{
				{
					Number:        1,
					Direction:     busbip.DirIn,
					MaxPacketSize: 16,
					TransferType:  busbip.TransferInterrupt,
					Interval:      32,
				},
			},
		},
		{
			// Interface 1: Data Interface
			// Alt 0: no endpoints (idle)
			Class:    busbip.DeviceClassCDCData,
			SubClass: busbip.DeviceSubClassNone,
			Protocol: busbip.DeviceProtocolNone,
			AlternateSettings: []busbip.InterfaceAltSetting{
				{
					// Alt 1: bulk endpoints (active)
					Endpoints: []busbip.EndpointDesc{
						{Number: 2, Direction: busbip.DirOut, MaxPacketSize: 64, TransferType: busbip.TransferBulk},
						{Number: 3, Direction: busbip.DirIn, MaxPacketSize: 64, TransferType: busbip.TransferBulk},
					},
				},
			},
		},
	}
}
