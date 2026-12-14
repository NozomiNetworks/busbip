package cdc

import (
	"bytes"
	"encoding/binary"
	"testing"

	"busbip"
)

func TestECMDefaultMAC(t *testing.T) {
	h := NewECMHandler()
	mac := h.MAC()
	expected := [6]byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	if mac != expected {
		t.Errorf("default MAC = %x, want %x", mac, expected)
	}
}

func TestECMCustomMAC(t *testing.T) {
	mac := [6]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	h := NewECMHandlerWithMAC(mac)
	if h.MAC() != mac {
		t.Errorf("MAC = %x, want %x", h.MAC(), mac)
	}
}

func TestECMMACString(t *testing.T) {
	h := NewECMHandlerWithMAC([6]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF})
	if s := h.macString(); s != "AABBCCDDEEFF" {
		t.Errorf("macString = %q, want %q", s, "AABBCCDDEEFF")
	}
}

func TestECMExtraStrings(t *testing.T) {
	h := NewECMHandler()
	strs := h.ExtraStrings()
	if len(strs) != 1 {
		t.Fatalf("ExtraStrings length = %d, want 1", len(strs))
	}
	if strs[0] != "020000000001" {
		t.Errorf("ExtraStrings[0] = %q, want %q", strs[0], "020000000001")
	}
}

func TestECMDefaultState(t *testing.T) {
	h := NewECMHandler()
	if h.Available() != 0 {
		t.Errorf("Available = %d, want 0", h.Available())
	}
	if h.TxPending() != 0 {
		t.Errorf("TxPending = %d, want 0", h.TxPending())
	}
	if h.PacketFilter() != 0 {
		t.Errorf("PacketFilter = %d, want 0", h.PacketFilter())
	}
	if h.ReceiveFrame() != nil {
		t.Error("ReceiveFrame should return nil when empty")
	}
}

func TestECMSetEthernetPacketFilter(t *testing.T) {
	h := NewECMHandler()

	tests := []struct {
		name   string
		wValue uint16
	}{
		{"promiscuous", 0x01},
		{"all multicast", 0x02},
		{"directed", 0x04},
		{"broadcast", 0x08},
		{"multicast", 0x10},
		{"combined", 0x0D},
		{"clear", 0x00},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup := busbip.SetupPacket{
				BmRequestType: 0x21,
				BRequest:      reqSetEthernetPacketFilter,
				WValue:        tt.wValue,
			}
			_, err := h.HandleControl(setup, nil)
			if err != nil {
				t.Fatalf("SET_ETHERNET_PACKET_FILTER: %v", err)
			}
			if h.PacketFilter() != tt.wValue {
				t.Errorf("PacketFilter = 0x%04X, want 0x%04X", h.PacketFilter(), tt.wValue)
			}
		})
	}
}

func TestECMSetInterface(t *testing.T) {
	h := NewECMHandler()
	// SET_INTERFACE is a standard request forwarded by the usbip server.
	setup := busbip.SetupPacket{
		BmRequestType: 0x01, // host-to-device, standard, interface
		BRequest:      0x0B, // SET_INTERFACE
		WValue:        1,    // alt setting 1
		WIndex:        1,    // data interface
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("SET_INTERFACE: %v", err)
	}
	if resp != nil {
		t.Fatalf("SET_INTERFACE: expected nil response, got %v", resp)
	}
}

func TestECMNonClassControlRequest(t *testing.T) {
	h := NewECMHandler()
	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      0x06,
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatalf("expected nil response, got %v", resp)
	}
}

func TestECMUnknownClassRequest(t *testing.T) {
	h := NewECMHandler()
	setup := busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0x99,
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatalf("expected nil response, got %v", resp)
	}
}

func TestECMReceiveFrame(t *testing.T) {
	h := NewECMHandler()

	frame1 := []byte{0xDE, 0xAD, 0xBE, 0xEF, 0x00, 0x01}
	frame2 := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x02}

	// Simulate host sending frames via Bulk OUT.
	_, err := h.HandleData(2, busbip.DirOut, frame1)
	if err != nil {
		t.Fatalf("HandleData OUT frame1: %v", err)
	}
	_, err = h.HandleData(2, busbip.DirOut, frame2)
	if err != nil {
		t.Fatalf("HandleData OUT frame2: %v", err)
	}

	if h.Available() != 2 {
		t.Errorf("Available = %d, want 2", h.Available())
	}

	got := h.ReceiveFrame()
	if !bytes.Equal(got, frame1) {
		t.Errorf("frame1: got %x, want %x", got, frame1)
	}

	got = h.ReceiveFrame()
	if !bytes.Equal(got, frame2) {
		t.Errorf("frame2: got %x, want %x", got, frame2)
	}

	if h.Available() != 0 {
		t.Errorf("Available after reading all = %d, want 0", h.Available())
	}
}

func TestECMSendFrame(t *testing.T) {
	h := NewECMHandler()

	frame := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06,
		0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x08, 0x00,
		0x48, 0x65, 0x6C, 0x6C, 0x6F} // minimal Ethernet-like frame
	h.SendFrame(frame)

	if h.TxPending() != 1 {
		t.Errorf("TxPending = %d, want 1", h.TxPending())
	}

	resp, err := h.HandleData(3, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN: %v", err)
	}
	if !bytes.Equal(resp, frame) {
		t.Errorf("HandleData IN: got %x, want %x", resp, frame)
	}

	if h.TxPending() != 0 {
		t.Errorf("TxPending after send = %d, want 0", h.TxPending())
	}
}

func TestECMSendFrameDoesNotMutate(t *testing.T) {
	h := NewECMHandler()
	frame := []byte{0x01, 0x02, 0x03}
	h.SendFrame(frame)

	// Mutate original - should not affect queued frame.
	frame[0] = 0xFF

	resp, _ := h.HandleData(3, busbip.DirIn, nil)
	if resp[0] != 0x01 {
		t.Error("SendFrame did not copy the frame data")
	}
}

func TestECMBulkInEmpty(t *testing.T) {
	h := NewECMHandler()
	resp, err := h.HandleData(3, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN: %v", err)
	}
	if len(resp) != 0 {
		t.Errorf("empty bulk IN = %v, want empty", resp)
	}
}

func TestECMMultipleFrames(t *testing.T) {
	h := NewECMHandler()

	frames := [][]byte{
		{0x01, 0x02, 0x03},
		{0x04, 0x05, 0x06, 0x07},
		{0x08},
	}
	for _, f := range frames {
		h.SendFrame(f)
	}

	if h.TxPending() != 3 {
		t.Fatalf("TxPending = %d, want 3", h.TxPending())
	}

	for i, want := range frames {
		got, err := h.HandleData(3, busbip.DirIn, nil)
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("frame %d: got %x, want %x", i, got, want)
		}
	}
}

func TestECMFlush(t *testing.T) {
	h := NewECMHandler()
	h.SendFrame([]byte{0x01})
	h.HandleData(2, busbip.DirOut, []byte{0x02})

	h.Flush()

	if h.Available() != 0 {
		t.Errorf("Available after flush = %d, want 0", h.Available())
	}
	if h.TxPending() != 0 {
		t.Errorf("TxPending after flush = %d, want 0", h.TxPending())
	}
}

func TestECMUnexpectedEndpoint(t *testing.T) {
	h := NewECMHandler()
	_, err := h.HandleData(5, busbip.DirIn, nil)
	if err == nil {
		t.Error("expected error for unexpected endpoint")
	}
}

func TestECMNotificationOnCreate(t *testing.T) {
	h := NewECMHandler()

	// First EP1 IN poll should return NETWORK_CONNECTION notification.
	resp, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData EP1 IN: %v", err)
	}
	if len(resp) != 8 {
		t.Fatalf("notification length = %d, want 8", len(resp))
	}
	if resp[0] != 0xA1 {
		t.Errorf("bmRequestType = 0x%02X, want 0xA1", resp[0])
	}
	if resp[1] != 0x00 {
		t.Errorf("bNotification = 0x%02X, want 0x00 (NETWORK_CONNECTION)", resp[1])
	}
	wValue := binary.LittleEndian.Uint16(resp[2:4])
	if wValue != 1 {
		t.Errorf("wValue = %d, want 1 (connected)", wValue)
	}

	// Second poll should return nil (no more notifications).
	resp, err = h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData EP1 IN second: %v", err)
	}
	if resp != nil {
		t.Errorf("second poll should return nil, got %x", resp)
	}
}

func TestECMSetCarrier(t *testing.T) {
	h := NewECMHandler()

	// Drain initial notification.
	h.HandleData(1, busbip.DirIn, nil)

	// Set carrier down.
	h.SetCarrier(false)
	resp, _ := h.HandleData(1, busbip.DirIn, nil)
	if len(resp) != 8 {
		t.Fatalf("disconnect notification length = %d, want 8", len(resp))
	}
	wValue := binary.LittleEndian.Uint16(resp[2:4])
	if wValue != 0 {
		t.Errorf("wValue = %d, want 0 (disconnected)", wValue)
	}

	// Set carrier up.
	h.SetCarrier(true)
	resp, _ = h.HandleData(1, busbip.DirIn, nil)
	wValue = binary.LittleEndian.Uint16(resp[2:4])
	if wValue != 1 {
		t.Errorf("wValue = %d, want 1 (connected)", wValue)
	}
}

func TestECMInterfaceDescriptors(t *testing.T) {
	h := NewECMHandler()
	ifaces := h.InterfaceDescriptors()

	if len(ifaces) != 2 {
		t.Fatalf("interface count = %d, want 2", len(ifaces))
	}

	// Communication interface
	comm := ifaces[0]
	if comm.Class != busbip.DeviceClassCDC {
		t.Errorf("comm class = 0x%02X, want 0x%02X", comm.Class, busbip.DeviceClassCDC)
	}
	if comm.SubClass != subClassECM {
		t.Errorf("comm subclass = 0x%02X, want 0x%02X", comm.SubClass, subClassECM)
	}
	if comm.Protocol != busbip.DeviceProtocolNone {
		t.Errorf("comm protocol = 0x%02X, want 0x%02X", comm.Protocol, busbip.DeviceProtocolNone)
	}
	if len(comm.Endpoints) != 1 {
		t.Fatalf("comm endpoint count = %d, want 1", len(comm.Endpoints))
	}
	ep1 := comm.Endpoints[0]
	if ep1.Number != 1 || ep1.Direction != busbip.DirIn || ep1.TransferType != busbip.TransferInterrupt {
		t.Errorf("comm EP: num=%d dir=%d type=%d", ep1.Number, ep1.Direction, ep1.TransferType)
	}
	if ep1.MaxPacketSize != 16 {
		t.Errorf("comm EP max packet = %d, want 16", ep1.MaxPacketSize)
	}

	// Data interface
	data := ifaces[1]
	if data.Class != busbip.DeviceClassCDCData {
		t.Errorf("data class = 0x%02X, want 0x%02X", data.Class, busbip.DeviceClassCDCData)
	}
	if len(data.Endpoints) != 0 {
		t.Errorf("data alt 0 endpoints = %d, want 0", len(data.Endpoints))
	}
	if len(data.AlternateSettings) != 1 {
		t.Fatalf("data alt settings = %d, want 1", len(data.AlternateSettings))
	}

	alt1 := data.AlternateSettings[0]
	if len(alt1.Endpoints) != 2 {
		t.Fatalf("data alt 1 endpoints = %d, want 2", len(alt1.Endpoints))
	}
	ep2 := alt1.Endpoints[0]
	if ep2.Number != 2 || ep2.Direction != busbip.DirOut || ep2.TransferType != busbip.TransferBulk {
		t.Errorf("data EP OUT: num=%d dir=%d type=%d", ep2.Number, ep2.Direction, ep2.TransferType)
	}
	ep3 := alt1.Endpoints[1]
	if ep3.Number != 3 || ep3.Direction != busbip.DirIn || ep3.TransferType != busbip.TransferBulk {
		t.Errorf("data EP IN: num=%d dir=%d type=%d", ep3.Number, ep3.Direction, ep3.TransferType)
	}
}

func TestECMFunctionalDescriptors(t *testing.T) {
	h := NewECMHandler()
	ifaces := h.InterfaceDescriptors()
	extra := ifaces[0].ExtraDescriptors

	// Header (5) + Union (5) + Ethernet (13) = 23 bytes
	if len(extra) != 23 {
		t.Fatalf("functional descriptors length = %d, want 23", len(extra))
	}

	// Header (5 bytes)
	if extra[0] != 5 || extra[1] != csInterface || extra[2] != cdcHeader {
		t.Errorf("header: len=%d type=0x%02X sub=0x%02X", extra[0], extra[1], extra[2])
	}
	if extra[3] != 0x10 || extra[4] != 0x01 {
		t.Errorf("bcdCDC = 0x%02X%02X, want 0x0110", extra[4], extra[3])
	}

	// Union (5 bytes)
	off := 5
	if extra[off] != 5 || extra[off+1] != csInterface || extra[off+2] != cdcUnion {
		t.Errorf("union: len=%d type=0x%02X sub=0x%02X", extra[off], extra[off+1], extra[off+2])
	}
	if extra[off+3] != 0 || extra[off+4] != 1 {
		t.Errorf("union: control=%d data=%d, want 0,1", extra[off+3], extra[off+4])
	}

	// Ethernet Networking (13 bytes)
	off = 10
	if extra[off] != 13 || extra[off+1] != csInterface || extra[off+2] != cdcEthernet {
		t.Errorf("ethernet: len=%d type=0x%02X sub=0x%02X", extra[off], extra[off+1], extra[off+2])
	}
	if extra[off+3] != macStringIndex {
		t.Errorf("iMACAddress = %d, want %d", extra[off+3], macStringIndex)
	}
	maxSeg := binary.LittleEndian.Uint16(extra[off+8 : off+10])
	if maxSeg != 1514 {
		t.Errorf("wMaxSegmentSize = %d, want 1514", maxSeg)
	}
}

func TestECMConfigDescriptors(t *testing.T) {
	h := NewECMHandler()
	iad := h.ConfigDescriptors()

	if len(iad) != 8 {
		t.Fatalf("IAD length = %d, want 8", len(iad))
	}
	if iad[0] != 8 {
		t.Errorf("bLength = %d, want 8", iad[0])
	}
	if iad[1] != busbip.DescTypeIAD {
		t.Errorf("bDescriptorType = 0x%02X, want 0x%02X", iad[1], busbip.DescTypeIAD)
	}
	if iad[4] != 0x02 {
		t.Errorf("bFunctionClass = 0x%02X, want 0x02", iad[4])
	}
	if iad[5] != 0x06 {
		t.Errorf("bFunctionSubClass = 0x%02X, want 0x06 (ECM)", iad[5])
	}
	if iad[6] != 0x00 {
		t.Errorf("bFunctionProtocol = 0x%02X, want 0x00", iad[6])
	}
}

func TestECMBulkOutCopiesData(t *testing.T) {
	h := NewECMHandler()

	data := []byte{0x01, 0x02, 0x03}
	h.HandleData(2, busbip.DirOut, data)

	// Mutate original data - should not affect received frame.
	data[0] = 0xFF

	frame := h.ReceiveFrame()
	if frame[0] != 0x01 {
		t.Error("HandleData OUT did not copy the frame data")
	}
}

func TestECMQueueBounds(t *testing.T) {
	h := NewECMHandler()

	// Oversized frames (> wMaxSegmentSize) are dropped on ingress.
	oversized := make([]byte, defaultMaxSegment+1)
	if _, err := h.HandleData(2, busbip.DirOut, oversized); err != nil {
		t.Fatalf("HandleData OUT oversized: %v", err)
	}
	if h.Available() != 0 {
		t.Errorf("Available after oversized frame = %d, want 0", h.Available())
	}
	h.SendFrame(oversized)
	if h.TxPending() != 0 {
		t.Errorf("TxPending after oversized frame = %d, want 0", h.TxPending())
	}

	// Flooding more frames than the cap leaves both queues bounded.
	frame := []byte{0x01, 0x02, 0x03}
	for i := 0; i < maxQueuedFrames+10; i++ {
		if _, err := h.HandleData(2, busbip.DirOut, frame); err != nil {
			t.Fatalf("HandleData OUT frame %d: %v", i, err)
		}
		h.SendFrame(frame)
	}
	if h.Available() != maxQueuedFrames {
		t.Errorf("Available = %d, want %d", h.Available(), maxQueuedFrames)
	}
	if h.TxPending() != maxQueuedFrames {
		t.Errorf("TxPending = %d, want %d", h.TxPending(), maxQueuedFrames)
	}
}
