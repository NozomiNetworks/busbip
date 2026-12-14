package cdc

import (
	"bytes"
	"testing"

	"busbip"
)

func TestDefaultLineCoding(t *testing.T) {
	h := NewACMHandler()
	lc := h.LineCoding()
	if lc.BaudRate != 9600 {
		t.Errorf("default baud rate = %d, want 9600", lc.BaudRate)
	}
	if lc.DataBits != 8 {
		t.Errorf("default data bits = %d, want 8", lc.DataBits)
	}
	if lc.StopBits != StopBits1 {
		t.Errorf("default stop bits = %d, want %d", lc.StopBits, StopBits1)
	}
	if lc.Parity != ParityNone {
		t.Errorf("default parity = %d, want %d", lc.Parity, ParityNone)
	}
}

func TestDefaultControlState(t *testing.T) {
	h := NewACMHandler()
	if h.ControlLineState() != 0 {
		t.Errorf("default control state = %d, want 0", h.ControlLineState())
	}
	if h.DTR() {
		t.Error("default DTR should be false")
	}
	if h.RTS() {
		t.Error("default RTS should be false")
	}
	if h.IsBreakActive() {
		t.Error("default break should be inactive")
	}
}

func TestSetGetLineCoding(t *testing.T) {
	h := NewACMHandler()

	tests := []LineCoding{
		{BaudRate: 115200, StopBits: StopBits1, Parity: ParityNone, DataBits: 8},
		{BaudRate: 9600, StopBits: StopBits2, Parity: ParityEven, DataBits: 7},
		{BaudRate: 300, StopBits: StopBits1_5, Parity: ParityOdd, DataBits: 5},
		{BaudRate: 921600, StopBits: StopBits1, Parity: ParityMark, DataBits: 8},
	}

	for _, lc := range tests {
		// SET_LINE_CODING
		setup := busbip.SetupPacket{
			BmRequestType: 0x21, // host-to-device, class, interface
			BRequest:      reqSetLineCoding,
			WValue:        0,
			WIndex:        0,
			WLength:       7,
		}
		resp, err := h.HandleControl(setup, lc.Encode())
		if err != nil {
			t.Fatalf("SET_LINE_CODING: %v", err)
		}
		if resp != nil {
			t.Fatalf("SET_LINE_CODING: expected nil response, got %v", resp)
		}

		// GET_LINE_CODING
		setup = busbip.SetupPacket{
			BmRequestType: 0xA1, // device-to-host, class, interface
			BRequest:      reqGetLineCoding,
			WValue:        0,
			WIndex:        0,
			WLength:       7,
		}
		resp, err = h.HandleControl(setup, nil)
		if err != nil {
			t.Fatalf("GET_LINE_CODING: %v", err)
		}
		if len(resp) != 7 {
			t.Fatalf("GET_LINE_CODING: response length = %d, want 7", len(resp))
		}

		got, err := ParseLineCoding(resp)
		if err != nil {
			t.Fatalf("ParseLineCoding: %v", err)
		}
		if got != lc {
			t.Errorf("line coding mismatch: got %+v, want %+v", got, lc)
		}
	}
}

func TestSetControlLineState(t *testing.T) {
	h := NewACMHandler()

	tests := []struct {
		name   string
		wValue uint16
		dtr    bool
		rts    bool
	}{
		{"DTR only", 0x01, true, false},
		{"RTS only", 0x02, false, true},
		{"both", 0x03, true, true},
		{"clear", 0x00, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup := busbip.SetupPacket{
				BmRequestType: 0x21,
				BRequest:      reqSetControlLineState,
				WValue:        tt.wValue,
			}
			_, err := h.HandleControl(setup, nil)
			if err != nil {
				t.Fatalf("SET_CONTROL_LINE_STATE: %v", err)
			}
			if h.ControlLineState() != tt.wValue {
				t.Errorf("control state = %d, want %d", h.ControlLineState(), tt.wValue)
			}
			if h.DTR() != tt.dtr {
				t.Errorf("DTR = %v, want %v", h.DTR(), tt.dtr)
			}
			if h.RTS() != tt.rts {
				t.Errorf("RTS = %v, want %v", h.RTS(), tt.rts)
			}
		})
	}
}

func TestSendBreak(t *testing.T) {
	h := NewACMHandler()

	// Start break
	setup := busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      reqSendBreak,
		WValue:        0xFFFF,
	}
	_, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("SEND_BREAK start: %v", err)
	}
	if !h.IsBreakActive() {
		t.Error("break should be active")
	}

	// Stop break
	setup.WValue = 0
	_, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("SEND_BREAK stop: %v", err)
	}
	if h.IsBreakActive() {
		t.Error("break should be inactive")
	}
}

func TestUnknownControlRequest(t *testing.T) {
	h := NewACMHandler()
	setup := busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0x99, // unknown
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatalf("expected nil response, got %v", resp)
	}
}

func TestNonClassControlRequest(t *testing.T) {
	h := NewACMHandler()
	// Standard request (not class-specific)
	setup := busbip.SetupPacket{
		BmRequestType: 0x80, // standard, device-to-host
		BRequest:      0x06, // GET_DESCRIPTOR
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatalf("expected nil response, got %v", resp)
	}
}

func TestBulkOutAccumulates(t *testing.T) {
	h := NewACMHandler()

	// Write first chunk
	_, err := h.HandleData(2, busbip.DirOut, []byte("hello"))
	if err != nil {
		t.Fatalf("HandleData OUT: %v", err)
	}
	// Write second chunk
	_, err = h.HandleData(2, busbip.DirOut, []byte(" world"))
	if err != nil {
		t.Fatalf("HandleData OUT: %v", err)
	}

	if h.Available() != 11 {
		t.Errorf("Available() = %d, want 11", h.Available())
	}

	got := h.ReadAll()
	if string(got) != "hello world" {
		t.Errorf("ReadAll() = %q, want %q", got, "hello world")
	}

	if h.Available() != 0 {
		t.Errorf("Available() after ReadAll = %d, want 0", h.Available())
	}
}

func TestBulkOutBounded(t *testing.T) {
	h := NewACMHandler()

	// Fill well past the cap in bulk-transfer-sized chunks.
	chunk := bytes.Repeat([]byte{0xAA}, 64*1024)
	for i := 0; i < maxBufSize/len(chunk)+4; i++ {
		if _, err := h.HandleData(2, busbip.DirOut, chunk); err != nil {
			t.Fatalf("HandleData OUT: %v", err)
		}
	}
	if h.Available() > maxBufSize {
		t.Fatalf("Available() = %d, want <= %d", h.Available(), maxBufSize)
	}

	// The newest data must be retained (oldest dropped).
	if _, err := h.HandleData(2, busbip.DirOut, []byte("newest")); err != nil {
		t.Fatalf("HandleData OUT: %v", err)
	}
	got := h.ReadAll()
	if len(got) > maxBufSize {
		t.Errorf("ReadAll length = %d, want <= %d", len(got), maxBufSize)
	}
	if !bytes.HasSuffix(got, []byte("newest")) {
		t.Error("newest data not retained at end of rx buffer")
	}

	// A single transfer larger than the cap is also bounded and keeps
	// its newest bytes.
	big := bytes.Repeat([]byte{0x55}, maxBufSize+512)
	copy(big[len(big)-4:], "tail")
	if _, err := h.HandleData(2, busbip.DirOut, big); err != nil {
		t.Fatalf("HandleData OUT: %v", err)
	}
	if h.Available() != maxBufSize {
		t.Errorf("Available() after oversized transfer = %d, want %d", h.Available(), maxBufSize)
	}
	if !bytes.HasSuffix(h.ReadAll(), []byte("tail")) {
		t.Error("newest bytes of oversized transfer not retained")
	}
}

func TestBulkInFromTxBuf(t *testing.T) {
	h := NewACMHandler()
	h.Write([]byte("response"))

	resp, err := h.HandleData(3, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN: %v", err)
	}
	if string(resp) != "response" {
		t.Errorf("HandleData IN = %q, want %q", resp, "response")
	}
}

func TestBulkInEmpty(t *testing.T) {
	h := NewACMHandler()

	resp, err := h.HandleData(3, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN: %v", err)
	}
	if len(resp) != 0 {
		t.Errorf("HandleData IN on empty = %v, want empty", resp)
	}
}

func TestBulkInChunked(t *testing.T) {
	h := NewACMHandler()

	// Write more than 64 bytes
	data := make([]byte, 100)
	for i := range data {
		data[i] = byte(i)
	}
	h.Write(data)

	// First read: should get 64 bytes
	resp1, err := h.HandleData(3, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN chunk 1: %v", err)
	}
	if len(resp1) != 64 {
		t.Fatalf("chunk 1 length = %d, want 64", len(resp1))
	}
	if !bytes.Equal(resp1, data[:64]) {
		t.Error("chunk 1 data mismatch")
	}

	// Second read: should get remaining 36 bytes
	resp2, err := h.HandleData(3, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN chunk 2: %v", err)
	}
	if len(resp2) != 36 {
		t.Fatalf("chunk 2 length = %d, want 36", len(resp2))
	}
	if !bytes.Equal(resp2, data[64:]) {
		t.Error("chunk 2 data mismatch")
	}

	// Third read: empty
	resp3, err := h.HandleData(3, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN chunk 3: %v", err)
	}
	if len(resp3) != 0 {
		t.Errorf("chunk 3 should be empty, got %d bytes", len(resp3))
	}
}

func TestInterruptINReturnsNil(t *testing.T) {
	h := NewACMHandler()

	resp, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData interrupt IN: %v", err)
	}
	if resp != nil {
		t.Errorf("interrupt IN should return nil, got %v", resp)
	}
}

func TestUnexpectedEndpoint(t *testing.T) {
	h := NewACMHandler()

	_, err := h.HandleData(5, busbip.DirIn, nil)
	if err == nil {
		t.Error("expected error for unexpected endpoint")
	}
}

func TestWriteReadAPI(t *testing.T) {
	h := NewACMHandler()

	n, err := h.Write([]byte("hello"))
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if n != 5 {
		t.Errorf("Write returned %d, want 5", n)
	}

	if h.TxPending() != 5 {
		t.Errorf("TxPending = %d, want 5", h.TxPending())
	}

	// Simulate host writing data
	h.HandleData(2, busbip.DirOut, []byte("from host"))

	buf := make([]byte, 20)
	n = h.Read(buf)
	if n != 9 {
		t.Errorf("Read returned %d, want 9", n)
	}
	if string(buf[:n]) != "from host" {
		t.Errorf("Read data = %q, want %q", buf[:n], "from host")
	}
}

func TestReadPartial(t *testing.T) {
	h := NewACMHandler()
	h.HandleData(2, busbip.DirOut, []byte("abcdefgh"))

	buf := make([]byte, 3)
	n := h.Read(buf)
	if n != 3 || string(buf[:n]) != "abc" {
		t.Errorf("first Read = %q, want %q", buf[:n], "abc")
	}
	if h.Available() != 5 {
		t.Errorf("Available after partial read = %d, want 5", h.Available())
	}

	rest := h.ReadAll()
	if string(rest) != "defgh" {
		t.Errorf("ReadAll = %q, want %q", rest, "defgh")
	}
}

func TestFlush(t *testing.T) {
	h := NewACMHandler()
	h.Write([]byte("tx data"))
	h.HandleData(2, busbip.DirOut, []byte("rx data"))

	h.Flush()

	if h.Available() != 0 {
		t.Errorf("Available after flush = %d, want 0", h.Available())
	}
	if h.TxPending() != 0 {
		t.Errorf("TxPending after flush = %d, want 0", h.TxPending())
	}
}

func TestSetLineCodingPublicAPI(t *testing.T) {
	h := NewACMHandler()
	lc := LineCoding{BaudRate: 115200, StopBits: StopBits1, Parity: ParityNone, DataBits: 8}
	h.SetLineCoding(lc)
	got := h.LineCoding()
	if got != lc {
		t.Errorf("LineCoding = %+v, want %+v", got, lc)
	}
}

func TestInterfaceDescriptors(t *testing.T) {
	h := NewACMHandler()
	ifaces := h.InterfaceDescriptors()

	if len(ifaces) != 2 {
		t.Fatalf("interface count = %d, want 2", len(ifaces))
	}

	// Communication interface
	comm := ifaces[0]
	if comm.Class != busbip.DeviceClassCDC {
		t.Errorf("comm class = 0x%02X, want 0x%02X", comm.Class, busbip.DeviceClassCDC)
	}
	if comm.SubClass != subClassACM {
		t.Errorf("comm subclass = 0x%02X, want 0x%02X", comm.SubClass, subClassACM)
	}
	if comm.Protocol != protocolAT {
		t.Errorf("comm protocol = 0x%02X, want 0x%02X", comm.Protocol, protocolAT)
	}
	if len(comm.Endpoints) != 1 {
		t.Fatalf("comm endpoint count = %d, want 1", len(comm.Endpoints))
	}
	ep1 := comm.Endpoints[0]
	if ep1.Number != 1 || ep1.Direction != busbip.DirIn || ep1.TransferType != busbip.TransferInterrupt {
		t.Errorf("comm EP: num=%d dir=%d type=%d", ep1.Number, ep1.Direction, ep1.TransferType)
	}
	if ep1.MaxPacketSize != 8 {
		t.Errorf("comm EP max packet = %d, want 8", ep1.MaxPacketSize)
	}

	// Data interface
	data := ifaces[1]
	if data.Class != busbip.DeviceClassCDCData {
		t.Errorf("data class = 0x%02X, want 0x%02X", data.Class, busbip.DeviceClassCDCData)
	}
	if len(data.Endpoints) != 2 {
		t.Fatalf("data endpoint count = %d, want 2", len(data.Endpoints))
	}

	ep2 := data.Endpoints[0]
	if ep2.Number != 2 || ep2.Direction != busbip.DirOut || ep2.TransferType != busbip.TransferBulk {
		t.Errorf("data EP OUT: num=%d dir=%d type=%d", ep2.Number, ep2.Direction, ep2.TransferType)
	}
	ep3 := data.Endpoints[1]
	if ep3.Number != 3 || ep3.Direction != busbip.DirIn || ep3.TransferType != busbip.TransferBulk {
		t.Errorf("data EP IN: num=%d dir=%d type=%d", ep3.Number, ep3.Direction, ep3.TransferType)
	}
}

func TestCDCFunctionalDescriptors(t *testing.T) {
	h := NewACMHandler()
	ifaces := h.InterfaceDescriptors()
	extra := ifaces[0].ExtraDescriptors

	if len(extra) != 19 {
		t.Fatalf("functional descriptors length = %d, want 19", len(extra))
	}

	// Header (5 bytes)
	if extra[0] != 5 || extra[1] != csInterface || extra[2] != cdcHeader {
		t.Errorf("header: len=%d type=0x%02X sub=0x%02X", extra[0], extra[1], extra[2])
	}
	// bcdCDC 1.10
	if extra[3] != 0x10 || extra[4] != 0x01 {
		t.Errorf("bcdCDC = 0x%02X%02X, want 0x0110", extra[4], extra[3])
	}

	// Call Management (5 bytes)
	off := 5
	if extra[off] != 5 || extra[off+1] != csInterface || extra[off+2] != cdcCallManagement {
		t.Errorf("call mgmt: len=%d type=0x%02X sub=0x%02X", extra[off], extra[off+1], extra[off+2])
	}
	if extra[off+4] != 1 {
		t.Errorf("call mgmt data interface = %d, want 1", extra[off+4])
	}

	// ACM (4 bytes)
	off = 10
	if extra[off] != 4 || extra[off+1] != csInterface || extra[off+2] != cdcACM {
		t.Errorf("ACM: len=%d type=0x%02X sub=0x%02X", extra[off], extra[off+1], extra[off+2])
	}
	if extra[off+3] != 0x06 {
		t.Errorf("ACM capabilities = 0x%02X, want 0x06", extra[off+3])
	}

	// Union (5 bytes)
	off = 14
	if extra[off] != 5 || extra[off+1] != csInterface || extra[off+2] != cdcUnion {
		t.Errorf("union: len=%d type=0x%02X sub=0x%02X", extra[off], extra[off+1], extra[off+2])
	}
	if extra[off+3] != 0 || extra[off+4] != 1 {
		t.Errorf("union: control=%d data=%d, want 0,1", extra[off+3], extra[off+4])
	}
}

func TestConfigDescriptors(t *testing.T) {
	h := NewACMHandler()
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
	if iad[2] != 0 {
		t.Errorf("bFirstInterface = %d, want 0", iad[2])
	}
	if iad[3] != 2 {
		t.Errorf("bInterfaceCount = %d, want 2", iad[3])
	}
	if iad[4] != 0x02 {
		t.Errorf("bFunctionClass = 0x%02X, want 0x02", iad[4])
	}
	if iad[5] != 0x02 {
		t.Errorf("bFunctionSubClass = 0x%02X, want 0x02", iad[5])
	}
	if iad[6] != 0x01 {
		t.Errorf("bFunctionProtocol = 0x%02X, want 0x01", iad[6])
	}
}

func TestLineCodingEncodeParse(t *testing.T) {
	tests := []LineCoding{
		{BaudRate: 9600, StopBits: StopBits1, Parity: ParityNone, DataBits: 8},
		{BaudRate: 115200, StopBits: StopBits2, Parity: ParityEven, DataBits: 7},
		{BaudRate: 0, StopBits: StopBits1_5, Parity: ParitySpace, DataBits: 5},
		{BaudRate: 4000000, StopBits: StopBits1, Parity: ParityOdd, DataBits: 16},
	}

	for _, lc := range tests {
		encoded := lc.Encode()
		if len(encoded) != 7 {
			t.Fatalf("Encode length = %d, want 7", len(encoded))
		}
		decoded, err := ParseLineCoding(encoded)
		if err != nil {
			t.Fatalf("ParseLineCoding: %v", err)
		}
		if decoded != lc {
			t.Errorf("round-trip: got %+v, want %+v", decoded, lc)
		}
	}
}

func TestParseLineCodingTooShort(t *testing.T) {
	_, err := ParseLineCoding([]byte{1, 2, 3})
	if err == nil {
		t.Error("expected error for short data")
	}
}
