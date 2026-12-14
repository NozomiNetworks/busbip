package usbip

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"busbip"
	"busbip/internal/usbstd"
)

func testConfig() *busbip.DeviceConfig {
	return &busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5678,
		BcdDevice:    0x0100,
		DeviceClass:  0xFF,
		Manufacturer: "Test",
		Product:      "Device",
		SerialNumber: "001",
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 512},
					{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 512},
				},
			},
		},
	}
}

// testServer creates a Server from testConfig for control request tests.
func testServer(t *testing.T) *Server {
	t.Helper()
	cfg := testConfig()
	cfg.Handler = &busbip.DefaultHandler{}
	cfg.Logger = discardLogger
	srv, err := NewServer(*cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestControlGetDeviceDescriptor(t *testing.T) {
	srv := testServer(t)

	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      reqGetDescriptor,
		WValue:        uint16(descTypeDevice) << 8,
		WIndex:        0,
		WLength:       18,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if len(data) != 18 {
		t.Errorf("device descriptor length = %d, want 18", len(data))
	}
	if data[1] != descTypeDevice {
		t.Errorf("descriptor type = %d, want %d", data[1], descTypeDevice)
	}
}

func TestControlGetConfigDescriptor(t *testing.T) {
	srv := testServer(t)

	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      reqGetDescriptor,
		WValue:        uint16(descTypeConfiguration) << 8,
		WIndex:        0,
		WLength:       255,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("config descriptor is empty")
	}
	if data[1] != descTypeConfiguration {
		t.Errorf("descriptor type = %d, want %d", data[1], descTypeConfiguration)
	}
}

func TestControlGetStringDescriptor(t *testing.T) {
	srv := testServer(t)

	// String index 1 = manufacturer
	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      reqGetDescriptor,
		WValue:        uint16(descTypeString)<<8 | 1,
		WIndex:        0x0409,
		WLength:       255,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if len(data) < 2 {
		t.Fatal("string descriptor too short")
	}
	if data[1] != descTypeString {
		t.Errorf("descriptor type = %d, want %d", data[1], descTypeString)
	}
}

func TestControlGetStringDescriptorOutOfRange(t *testing.T) {
	srv := testServer(t)

	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      reqGetDescriptor,
		WValue:        uint16(descTypeString)<<8 | 99,
		WIndex:        0,
		WLength:       255,
	}
	_, err := srv.handleControl(setup, nil)
	if err == nil {
		t.Error("expected error for out-of-range string index")
	}
}

func TestControlGetDescriptorTruncated(t *testing.T) {
	srv := testServer(t)

	// Request only 8 bytes of the 18-byte device descriptor.
	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      reqGetDescriptor,
		WValue:        uint16(descTypeDevice) << 8,
		WIndex:        0,
		WLength:       8,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if len(data) != 8 {
		t.Errorf("length = %d, want 8", len(data))
	}
}

func TestControlSetConfiguration(t *testing.T) {
	srv := testServer(t)

	setup := busbip.SetupPacket{
		BmRequestType: 0x00,
		BRequest:      reqSetConfiguration,
		WValue:        1,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if data != nil {
		t.Errorf("expected nil data, got %v", data)
	}
}

func TestControlGetConfigurationMatchesAdvertisedState(t *testing.T) {
	srv := testServer(t)

	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      usbstd.ReqGetConfiguration,
		WLength:       1,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if !bytes.Equal(data, []byte{0}) {
		t.Fatalf("GET_CONFIGURATION = %v, want [0]", data)
	}
}

func TestControlSetConfigurationUpdatesGetConfiguration(t *testing.T) {
	srv := testServer(t)

	_, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x00,
		BRequest:      reqSetConfiguration,
		WValue:        1,
	}, nil)
	if err != nil {
		t.Fatalf("SET_CONFIGURATION(1): %v", err)
	}

	data, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      usbstd.ReqGetConfiguration,
		WLength:       1,
	}, nil)
	if err != nil {
		t.Fatalf("GET_CONFIGURATION after set: %v", err)
	}
	if !bytes.Equal(data, []byte{1}) {
		t.Fatalf("GET_CONFIGURATION after set = %v, want [1]", data)
	}
}

func TestControlSetConfigurationRejectsUnsupportedValue(t *testing.T) {
	srv := testServer(t)

	_, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x00,
		BRequest:      reqSetConfiguration,
		WValue:        2,
	}, nil)
	if err == nil {
		t.Fatal("SET_CONFIGURATION(2) succeeded, want error")
	}

	data, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      usbstd.ReqGetConfiguration,
		WLength:       1,
	}, nil)
	if err != nil {
		t.Fatalf("GET_CONFIGURATION after invalid set: %v", err)
	}
	if !bytes.Equal(data, []byte{0}) {
		t.Fatalf("GET_CONFIGURATION after invalid set = %v, want [0]", data)
	}
}

func TestControlSetConfigurationRejectsHighByte(t *testing.T) {
	srv := testServer(t)

	_, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x00,
		BRequest:      reqSetConfiguration,
		WValue:        0x0100,
	}, nil)
	if err == nil {
		t.Fatal("SET_CONFIGURATION(0x0100) succeeded, want error")
	}

	data, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      usbstd.ReqGetConfiguration,
		WLength:       1,
	}, nil)
	if err != nil {
		t.Fatalf("GET_CONFIGURATION after malformed set: %v", err)
	}
	if !bytes.Equal(data, []byte{0}) {
		t.Fatalf("GET_CONFIGURATION after malformed set = %v, want [0]", data)
	}
}

func TestControlSetConfigurationResetClearsAdvertisedState(t *testing.T) {
	srv := testServer(t)

	if _, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x00,
		BRequest:      reqSetConfiguration,
		WValue:        1,
	}, nil); err != nil {
		t.Fatalf("SET_CONFIGURATION(1): %v", err)
	}

	if _, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x00,
		BRequest:      reqSetConfiguration,
		WValue:        0,
	}, nil); err != nil {
		t.Fatalf("SET_CONFIGURATION(0): %v", err)
	}

	data, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      usbstd.ReqGetConfiguration,
		WLength:       1,
	}, nil)
	if err != nil {
		t.Fatalf("GET_CONFIGURATION after reset: %v", err)
	}
	if !bytes.Equal(data, []byte{0}) {
		t.Fatalf("GET_CONFIGURATION after reset = %v, want [0]", data)
	}
}

func TestControlSetInterface(t *testing.T) {
	srv := testServer(t)

	setup := busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      reqSetInterface,
		WValue:        0,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if data != nil {
		t.Errorf("expected nil data, got %v", data)
	}
}

func TestControlSetInterfaceUpdatesGetInterface(t *testing.T) {
	cfg := testConfig()
	cfg.Interfaces[0].AlternateSettings = []busbip.InterfaceAltSetting{{
		Endpoints: []busbip.EndpointDesc{
			{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 512},
		},
	}}
	cfg.Handler = &busbip.DefaultHandler{}
	cfg.Logger = discardLogger

	srv, err := NewServer(*cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	_, err = srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x00,
		BRequest:      reqSetConfiguration,
		WValue:        1,
	}, nil)
	if err != nil {
		t.Fatalf("SET_CONFIGURATION: %v", err)
	}

	_, err = srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      reqSetInterface,
		WValue:        1,
		WIndex:        0,
	}, nil)
	if err != nil {
		t.Fatalf("SET_INTERFACE: %v", err)
	}

	data, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x81,
		BRequest:      usbstd.ReqGetInterface,
		WIndex:        0,
		WLength:       1,
	}, nil)
	if err != nil {
		t.Fatalf("GET_INTERFACE: %v", err)
	}
	if !bytes.Equal(data, []byte{1}) {
		t.Fatalf("GET_INTERFACE = %v, want [1]", data)
	}
}

func TestControlSetInterfaceIgnoredWhenUnconfigured(t *testing.T) {
	cfg := testConfig()
	cfg.Interfaces[0].AlternateSettings = []busbip.InterfaceAltSetting{{
		Endpoints: []busbip.EndpointDesc{
			{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 512},
		},
	}}
	cfg.Handler = &busbip.DefaultHandler{}
	cfg.Logger = discardLogger

	srv, err := NewServer(*cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	_, err = srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      reqSetInterface,
		WValue:        1,
		WIndex:        0,
	}, nil)
	if err != nil {
		t.Fatalf("SET_INTERFACE while unconfigured: %v", err)
	}

	data, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x81,
		BRequest:      usbstd.ReqGetInterface,
		WIndex:        0,
		WLength:       1,
	}, nil)
	if err != nil {
		t.Fatalf("GET_INTERFACE while unconfigured: %v", err)
	}
	if !bytes.Equal(data, []byte{0}) {
		t.Fatalf("GET_INTERFACE while unconfigured = %v, want [0]", data)
	}
}

func TestControlSetInterfaceRejectsInvalidAlt(t *testing.T) {
	srv := testServer(t)

	_, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      reqSetInterface,
		WValue:        1,
		WIndex:        0,
	}, nil)
	if err == nil {
		t.Fatal("SET_INTERFACE(alt=1) succeeded, want error")
	}

	data, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x81,
		BRequest:      usbstd.ReqGetInterface,
		WIndex:        0,
		WLength:       1,
	}, nil)
	if err != nil {
		t.Fatalf("GET_INTERFACE after invalid set: %v", err)
	}
	if !bytes.Equal(data, []byte{0}) {
		t.Fatalf("GET_INTERFACE after invalid set = %v, want [0]", data)
	}
}

func TestControlSetInterfaceRejectsUnknownInterface(t *testing.T) {
	srv := testServer(t)

	_, err := srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      reqSetInterface,
		WValue:        0,
		WIndex:        1,
	}, nil)
	if err == nil {
		t.Fatal("SET_INTERFACE(iface=1) succeeded, want error")
	}
}

func TestControlSetInterfaceRejectsHighBytesBeforeDelegating(t *testing.T) {
	cfg := testConfig()
	handler := &countingControlHandler{}
	cfg.Handler = handler
	cfg.Logger = discardLogger

	srv, err := NewServer(*cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	_, err = srv.handleControl(busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      reqSetInterface,
		WValue:        0x0100,
		WIndex:        0x0100,
	}, nil)
	if err == nil {
		t.Fatal("SET_INTERFACE with high bytes succeeded, want error")
	}
	if got := handler.Calls(); got != 0 {
		t.Fatalf("handler call count = %d, want 0", got)
	}
}

func TestControlNonStandardRequestDefaultHandler(t *testing.T) {
	srv := testServer(t)

	// Vendor request (bmRequestType bit 6:5 = 0x40), default HandleControl returns nil.
	setup := busbip.SetupPacket{
		BmRequestType: 0xC0,
		BRequest:      0x01,
		WValue:        0,
		WLength:       0,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if data != nil {
		t.Errorf("expected nil data for vendor request with default handler")
	}
}

func TestControlNonStandardRequestWithHandler(t *testing.T) {
	cfg := testConfig()
	cfg.Handler = &testHandlerWithControl{
		response: []byte{0x01, 0x02},
	}
	cfg.Logger = discardLogger
	srv, err := NewServer(*cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	setup := busbip.SetupPacket{
		BmRequestType: 0xC0,
		BRequest:      0x01,
		WValue:        0,
		WLength:       2,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}
	if !bytes.Equal(data, []byte{0x01, 0x02}) {
		t.Errorf("expected {0x01, 0x02}, got %v", data)
	}
}

type testHandlerWithControl struct {
	busbip.DefaultHandler
	response []byte
}

func (h *testHandlerWithControl) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	return h.response, nil
}

type countingControlHandler struct {
	busbip.DefaultHandler
	mu        sync.Mutex
	callCount int
}

func (h *countingControlHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.callCount++
	return nil, nil
}

func (h *countingControlHandler) Calls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.callCount
}

func TestControlUnsupportedDescriptorTypeDelegatesToHandler(t *testing.T) {
	srv := testServer(t)

	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      reqGetDescriptor,
		WValue:        0x0A00, // type 10, index 0
		WIndex:        0,
		WLength:       255,
	}
	// Unsupported descriptor types are delegated to the user handler.
	// The default handler returns nil, nil.
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Errorf("expected no error for delegated descriptor type, got: %v", err)
	}
	if data != nil {
		t.Errorf("expected nil data for delegated descriptor type, got: %v", data)
	}
}

// --- Wire-level integration tests using net.Pipe ---

func newTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := validConfig()
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestDevlistProtocol(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	// Send OP_REQ_DEVLIST.
	writeOpHeader(client, opReqDevlist, 0)

	// Read response header.
	hdr, err := readOpHeader(client)
	if err != nil {
		t.Fatalf("read reply header: %v", err)
	}
	if hdr.Command != opRepDevlist {
		t.Errorf("command = 0x%04x, want 0x%04x", hdr.Command, opRepDevlist)
	}
	if hdr.Status != 0 {
		t.Errorf("status = %d, want 0", hdr.Status)
	}

	// Read device count.
	var numDevices uint32
	if err := binary.Read(client, binary.BigEndian, &numDevices); err != nil {
		t.Fatalf("read device count: %v", err)
	}
	if numDevices != 1 {
		t.Errorf("numDevices = %d, want 1", numDevices)
	}

	// Read device record.
	var dev devlistDevice
	if err := binary.Read(client, binary.BigEndian, &dev); err != nil {
		t.Fatalf("read device: %v", err)
	}
	if dev.VendorID != 0x1234 {
		t.Errorf("VendorID = 0x%04x, want 0x1234", dev.VendorID)
	}
	if dev.ProductID != 0x5678 {
		t.Errorf("ProductID = 0x%04x, want 0x5678", dev.ProductID)
	}
	if dev.Speed != deviceSpeedFull {
		t.Errorf("Speed = %d, want %d", dev.Speed, deviceSpeedFull)
	}
	if dev.NumInterfaces != 1 {
		t.Errorf("NumInterfaces = %d, want 1", dev.NumInterfaces)
	}

	// Read interface records (one per interface).
	for i := uint8(0); i < dev.NumInterfaces; i++ {
		var iface devlistInterface
		if err := binary.Read(client, binary.BigEndian, &iface); err != nil {
			t.Fatalf("read interface %d: %v", i, err)
		}
		if iface.InterfaceClass != 0xFF {
			t.Errorf("InterfaceClass[%d] = 0x%02x, want 0xFF", i, iface.InterfaceClass)
		}
	}

	// Close client to let server exit cleanly.
	client.Close()
	<-done
}

func TestImportProtocol(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	// Send OP_REQ_IMPORT.
	writeOpHeader(client, opReqImport, 0)
	var req importRequest
	copy(req.BusID[:], "1-1")
	binary.Write(client, binary.BigEndian, &req)

	// Read response header.
	hdr, err := readOpHeader(client)
	if err != nil {
		t.Fatalf("read reply header: %v", err)
	}
	if hdr.Command != opRepImport {
		t.Errorf("command = 0x%04x, want 0x%04x", hdr.Command, opRepImport)
	}
	if hdr.Status != 0 {
		t.Errorf("status = %d, want 0 (success)", hdr.Status)
	}

	// Read device record.
	var dev devlistDevice
	if err := binary.Read(client, binary.BigEndian, &dev); err != nil {
		t.Fatalf("read device: %v", err)
	}
	if dev.VendorID != 0x1234 {
		t.Errorf("VendorID = 0x%04x, want 0x1234", dev.VendorID)
	}

	client.Close()
	<-done
}

func TestImportWrongBusID(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	// Send OP_REQ_IMPORT with wrong bus ID.
	writeOpHeader(client, opReqImport, 0)
	var req importRequest
	copy(req.BusID[:], "2-1")
	binary.Write(client, binary.BigEndian, &req)

	// Read response header - should have error status.
	hdr, err := readOpHeader(client)
	if err != nil {
		t.Fatalf("read reply header: %v", err)
	}
	if hdr.Status != 1 {
		t.Errorf("status = %d, want 1 (error)", hdr.Status)
	}

	client.Close()
	<-done
}

// importStatus sends an OP_REQ_IMPORT for bus ID 1-1 and returns the reply
// status. On success it also consumes the device record.
func importStatus(t *testing.T, client net.Conn) uint32 {
	t.Helper()
	writeOpHeader(client, opReqImport, 0)
	var req importRequest
	copy(req.BusID[:], "1-1")
	binary.Write(client, binary.BigEndian, &req)

	hdr, err := readOpHeader(client)
	if err != nil {
		t.Fatalf("read import reply header: %v", err)
	}
	if hdr.Command != opRepImport {
		t.Fatalf("command = 0x%04x, want 0x%04x", hdr.Command, opRepImport)
	}
	if hdr.Status == 0 {
		var dev devlistDevice
		if err := binary.Read(client, binary.BigEndian, &dev); err != nil {
			t.Fatalf("read import reply device: %v", err)
		}
	}
	return hdr.Status
}

func TestImportRejectsSecondConcurrentImporter(t *testing.T) {
	srv := newTestServer(t)

	client1, server1 := net.Pipe()
	defer client1.Close()
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		handleConnection(server1, srv)
	}()

	if status := importStatus(t, client1); status != 0 {
		t.Fatalf("first import status = %d, want 0", status)
	}

	// A second concurrent import must be rejected while the first
	// connection holds the device.
	client2, server2 := net.Pipe()
	defer client2.Close()
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		handleConnection(server2, srv)
	}()

	if status := importStatus(t, client2); status == 0 {
		t.Fatal("second concurrent import status = 0, want non-zero (device busy)")
	}
	client2.Close()
	<-done2

	// After the first importer disconnects, the device can be imported again.
	client1.Close()
	<-done1

	client3, server3 := net.Pipe()
	defer client3.Close()
	done3 := make(chan struct{})
	go func() {
		defer close(done3)
		handleConnection(server3, srv)
	}()

	if status := importStatus(t, client3); status != 0 {
		t.Fatalf("import after first importer disconnected: status = %d, want 0", status)
	}

	client3.Close()
	<-done3
}

func sendImport(t *testing.T, client net.Conn) {
	t.Helper()
	writeOpHeader(client, opReqImport, 0)
	var req importRequest
	copy(req.BusID[:], "1-1")
	binary.Write(client, binary.BigEndian, &req)

	// Read and discard import reply (header + device).
	var hdr opHeader
	binary.Read(client, binary.BigEndian, &hdr)
	var dev devlistDevice
	binary.Read(client, binary.BigEndian, &dev)
}

func sendCmdSubmit(w io.Writer, seqNum uint32, endpoint uint32, dir busbip.Direction, setup [8]byte, transferData []byte) {
	hdr := usbipHeader{
		Command:   usbipCmdSubmit,
		SeqNum:    seqNum,
		DevID:     0,
		Direction: uint32(dir),
		Endpoint:  endpoint,
	}
	binary.Write(w, binary.BigEndian, &hdr)

	body := cmdSubmitBody{
		TransferBufferLen: uint32(len(transferData)),
		Setup:             setup,
	}
	// For IN transfers, TransferBufferLen is the max expected length.
	if dir == busbip.DirIn {
		body.TransferBufferLen = 512
	}
	binary.Write(w, binary.BigEndian, &body)

	if dir == busbip.DirOut && len(transferData) > 0 {
		w.Write(transferData)
	}
}

func readRetSubmit(r io.Reader, dir busbip.Direction) (usbipHeader, retSubmitBody, []byte, error) {
	var hdr usbipHeader
	if err := binary.Read(r, binary.BigEndian, &hdr); err != nil {
		return hdr, retSubmitBody{}, nil, err
	}
	var body retSubmitBody
	if err := binary.Read(r, binary.BigEndian, &body); err != nil {
		return hdr, body, nil, err
	}
	// Response data only follows for IN transfers.
	var data []byte
	if dir == busbip.DirIn && body.ActualLength > 0 {
		data = make([]byte, body.ActualLength)
		if _, err := io.ReadFull(r, data); err != nil {
			return hdr, body, nil, err
		}
	}
	return hdr, body, data, nil
}

func TestControlTransferGetDeviceDescriptor(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// GET_DESCRIPTOR for device descriptor (IN control transfer).
	setup := [8]byte{0x80, 0x06, 0x00, 0x01, 0x00, 0x00, 0x12, 0x00}
	sendCmdSubmit(client, 1, 0, busbip.DirIn, setup, nil)

	hdr, body, data, err := readRetSubmit(client, busbip.DirIn)
	if err != nil {
		t.Fatalf("readRetSubmit: %v", err)
	}
	if hdr.Command != usbipRetSubmit {
		t.Errorf("command = %d, want %d", hdr.Command, usbipRetSubmit)
	}
	if hdr.SeqNum != 1 {
		t.Errorf("seqnum = %d, want 1", hdr.SeqNum)
	}
	if body.Status != 0 {
		t.Errorf("status = %d, want 0", body.Status)
	}
	if body.ActualLength != 18 {
		t.Errorf("actualLength = %d, want 18", body.ActualLength)
	}
	if len(data) != 18 {
		t.Fatalf("data length = %d, want 18", len(data))
	}
	if data[1] != descTypeDevice {
		t.Errorf("descriptor type = %d, want %d", data[1], descTypeDevice)
	}

	client.Close()
	<-done
}

func TestControlTransferSetConfiguration(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// SET_CONFIGURATION (OUT control transfer, no data phase).
	setup := [8]byte{0x00, 0x09, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00}
	sendCmdSubmit(client, 1, 0, busbip.DirOut, setup, nil)

	_, body, _, err := readRetSubmit(client, busbip.DirOut)
	if err != nil {
		t.Fatalf("readRetSubmit: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("status = %d, want 0", body.Status)
	}
	if body.ActualLength != 0 {
		t.Errorf("actualLength = %d, want 0", body.ActualLength)
	}

	client.Close()
	<-done
}

func TestControlTransferSetConfigurationInvalidValue(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	setup := [8]byte{0x00, 0x09, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00}
	sendCmdSubmit(client, 1, 0, busbip.DirOut, setup, nil)

	_, body, _, err := readRetSubmit(client, busbip.DirOut)
	if err != nil {
		t.Fatalf("readRetSubmit: %v", err)
	}
	if body.Status != -32 {
		t.Errorf("status = %d, want -32", body.Status)
	}
	if body.ActualLength != 0 {
		t.Errorf("actualLength = %d, want 0", body.ActualLength)
	}

	client.Close()
	<-done
}

func TestBulkTransferLoopback(t *testing.T) {
	cfg := validConfig()

	// Use a loopback handler.
	lh := &loopbackTestHandler{}
	cfg.Handler = lh

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// Bulk OUT: send data to endpoint 1.
	payload := []byte("hello usbip")
	sendCmdSubmit(client, 1, 1, busbip.DirOut, [8]byte{}, payload)

	_, body, _, err := readRetSubmit(client, busbip.DirOut)
	if err != nil {
		t.Fatalf("readRetSubmit OUT: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("OUT status = %d, want 0", body.Status)
	}

	// Bulk IN: read data back from endpoint 1.
	sendCmdSubmit(client, 2, 1, busbip.DirIn, [8]byte{}, nil)

	_, body, data, err := readRetSubmit(client, busbip.DirIn)
	if err != nil {
		t.Fatalf("readRetSubmit IN: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("IN status = %d, want 0", body.Status)
	}
	if !bytes.Equal(data, payload) {
		t.Errorf("IN data = %q, want %q", data, payload)
	}

	client.Close()
	<-done
}

type loopbackTestHandler struct {
	busbip.DefaultHandler
	mu  sync.Mutex
	buf []byte
}

func (h *loopbackTestHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if dir == busbip.DirOut {
		h.buf = append(h.buf, data...)
		return nil, nil
	}
	out := h.buf
	h.buf = nil
	return out, nil
}

func TestInterruptTransferLoopback(t *testing.T) {
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5678,
		BcdDevice:    0x0100,
		Manufacturer: "Test",
		Product:      "Dev",
		SerialNumber: "001",
		Logger:       discardLogger,
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVendorSpecific,
				Endpoints: []busbip.EndpointDesc{
					{Number: 3, Direction: busbip.DirOut, MaxPacketSize: 64, TransferType: busbip.TransferInterrupt, Interval: 10},
					{Number: 4, Direction: busbip.DirIn, MaxPacketSize: 64, TransferType: busbip.TransferInterrupt, Interval: 10},
				},
			},
		},
	}

	lh := &loopbackTestHandler{}
	cfg.Handler = lh

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// Interrupt OUT: send data to endpoint 3.
	payload := []byte("interrupt data")
	sendCmdSubmit(client, 1, 3, busbip.DirOut, [8]byte{}, payload)

	_, body, _, err := readRetSubmit(client, busbip.DirOut)
	if err != nil {
		t.Fatalf("readRetSubmit OUT: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("OUT status = %d, want 0", body.Status)
	}

	// Interrupt IN: read data back from endpoint 4.
	sendCmdSubmit(client, 2, 4, busbip.DirIn, [8]byte{}, nil)

	_, body, data, err := readRetSubmit(client, busbip.DirIn)
	if err != nil {
		t.Fatalf("readRetSubmit IN: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("IN status = %d, want 0", body.Status)
	}
	if !bytes.Equal(data, payload) {
		t.Errorf("IN data = %q, want %q", data, payload)
	}

	client.Close()
	<-done
}

func TestBulkTransferHandlerError(t *testing.T) {
	// Use default handler which returns error on bulk.
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	sendCmdSubmit(client, 1, 1, busbip.DirOut, [8]byte{}, []byte("data"))

	_, body, _, err := readRetSubmit(client, busbip.DirOut)
	if err != nil {
		t.Fatalf("readRetSubmit: %v", err)
	}
	if body.Status == 0 {
		t.Error("expected non-zero status for handler error")
	}

	client.Close()
	<-done
}

func TestCmdUnlink(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// Send CMD_UNLINK.
	hdr := usbipHeader{
		Command:   usbipCmdUnlink,
		SeqNum:    42,
		DevID:     0,
		Direction: 0,
		Endpoint:  0,
	}
	binary.Write(client, binary.BigEndian, &hdr)

	body := cmdUnlinkBody{UnlinkSeqNum: 1}
	binary.Write(client, binary.BigEndian, &body)

	// Read RET_UNLINK.
	var retHdr usbipHeader
	if err := binary.Read(client, binary.BigEndian, &retHdr); err != nil {
		t.Fatalf("read ret header: %v", err)
	}
	if retHdr.Command != usbipRetUnlink {
		t.Errorf("command = %d, want %d", retHdr.Command, usbipRetUnlink)
	}
	if retHdr.SeqNum != 42 {
		t.Errorf("seqnum = %d, want 42", retHdr.SeqNum)
	}

	var retBody retUnlinkBody
	if err := binary.Read(client, binary.BigEndian, &retBody); err != nil {
		t.Fatalf("read ret body: %v", err)
	}
	if retBody.Status != econnreset {
		t.Errorf("status = %d, want %d", retBody.Status, econnreset)
	}

	client.Close()
	<-done
}

func TestDevlistThenImport(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	// First: devlist.
	writeOpHeader(client, opReqDevlist, 0)

	var hdr opHeader
	binary.Read(client, binary.BigEndian, &hdr)
	var numDev uint32
	binary.Read(client, binary.BigEndian, &numDev)
	var dev devlistDevice
	binary.Read(client, binary.BigEndian, &dev)
	var iface devlistInterface
	binary.Read(client, binary.BigEndian, &iface)

	if hdr.Command != opRepDevlist {
		t.Errorf("devlist command = 0x%04x, want 0x%04x", hdr.Command, opRepDevlist)
	}

	// Then: import.
	sendImport(t, client)

	// Should now be in URB phase. Close to exit.
	client.Close()
	<-done
}

func TestMultipleSubmits(t *testing.T) {
	cfg := validConfig()
	lh := &loopbackTestHandler{}
	cfg.Handler = lh

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// Send multiple bulk OUT transfers.
	for i := uint32(1); i <= 3; i++ {
		payload := []byte{byte(i), byte(i + 10)}
		sendCmdSubmit(client, i, 1, busbip.DirOut, [8]byte{}, payload)
		_, body, _, err := readRetSubmit(client, busbip.DirOut)
		if err != nil {
			t.Fatalf("submit %d: readRetSubmit: %v", i, err)
		}
		if body.Status != 0 {
			t.Errorf("submit %d: status = %d", i, body.Status)
		}
	}

	// Read all accumulated data back.
	sendCmdSubmit(client, 4, 1, busbip.DirIn, [8]byte{}, nil)
	_, body, data, err := readRetSubmit(client, busbip.DirIn)
	if err != nil {
		t.Fatalf("readRetSubmit IN: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("IN status = %d", body.Status)
	}
	expected := []byte{1, 11, 2, 12, 3, 13}
	if !bytes.Equal(data, expected) {
		t.Errorf("data = %v, want %v", data, expected)
	}

	client.Close()
	<-done
}

func TestDevlistMultipleInterfaces(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{
		{Class: busbip.DeviceClassVendorSpecific, SubClass: busbip.DeviceSubClassNone, Protocol: busbip.DeviceProtocolNone, Endpoints: []busbip.EndpointDesc{{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64}}},
		{Class: busbip.DeviceClassHID, SubClass: busbip.DeviceSubClassNone, Protocol: busbip.DeviceProtocolNone, Endpoints: []busbip.EndpointDesc{{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64}}},
	}
	cfg.Handler = newStubHandler(&cfg)
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	writeOpHeader(client, opReqDevlist, 0)

	hdr, err := readOpHeader(client)
	if err != nil {
		t.Fatalf("read reply header: %v", err)
	}
	if hdr.Command != opRepDevlist {
		t.Errorf("command = 0x%04x, want 0x%04x", hdr.Command, opRepDevlist)
	}

	var numDevices uint32
	binary.Read(client, binary.BigEndian, &numDevices)

	var dev devlistDevice
	binary.Read(client, binary.BigEndian, &dev)
	if dev.NumInterfaces != 2 {
		t.Errorf("NumInterfaces = %d, want 2", dev.NumInterfaces)
	}

	// Read interface 0
	var iface0 devlistInterface
	binary.Read(client, binary.BigEndian, &iface0)
	if iface0.InterfaceClass != uint8(busbip.DeviceClassVendorSpecific) {
		t.Errorf("iface0 class = 0x%02x, want 0x%02x", iface0.InterfaceClass, busbip.DeviceClassVendorSpecific)
	}

	// Read interface 1
	var iface1 devlistInterface
	binary.Read(client, binary.BigEndian, &iface1)
	if iface1.InterfaceClass != uint8(busbip.DeviceClassHID) {
		t.Errorf("iface1 class = 0x%02x, want 0x%02x", iface1.InterfaceClass, busbip.DeviceClassHID)
	}

	client.Close()
	<-done
}

// hidKeyboardHandler is a minimal HID keyboard handler for testing.
type hidKeyboardHandler struct {
	busbip.DefaultHandler
	report []byte
}

func (h *hidKeyboardHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	if dir == busbip.DirIn {
		return h.report, nil
	}
	return nil, nil
}

func (h *hidKeyboardHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	// Handle GET_DESCRIPTOR for HID report descriptor
	if setup.BmRequestType == 0x81 && setup.BRequest == 0x06 {
		descType := setup.WValue >> 8
		if descType == busbip.DescTypeHIDReport {
			// Return a minimal report descriptor
			return []byte{0x05, 0x01, 0x09, 0x06, 0xA1, 0x01, 0xC0}, nil
		}
	}
	// Handle GET_REPORT
	if setup.BmRequestType == 0xA1 && setup.BRequest == 0x01 {
		return h.report, nil
	}
	return nil, nil
}

func TestHIDKeyboardConfigDescriptor(t *testing.T) {
	// HID descriptor to include
	hidDesc := []byte{
		0x09,               // bLength
		busbip.DescTypeHID, // bDescriptorType (HID)
		0x11, 0x01,         // bcdHID (1.11)
		0x00,                     // bCountryCode
		0x01,                     // bNumDescriptors
		busbip.DescTypeHIDReport, // bDescriptorType (Report)
		0x07, 0x00,               // wDescriptorLength
	}

	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567A,
		BcdDevice:    0x0100,
		Manufacturer: "Test",
		Product:      "Keyboard",
		SerialNumber: "001",
		Logger:       discardLogger,
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:            busbip.DeviceClassHID,
				SubClass:         busbip.DeviceSubClass(0x01), // Boot
				Protocol:         busbip.DeviceProtocol(0x01), // Keyboard
				ExtraDescriptors: hidDesc,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 8, TransferType: busbip.TransferInterrupt, Interval: 10},
				},
			},
		},
		Handler: &hidKeyboardHandler{report: make([]byte, 8)},
	}

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Get config descriptor
	setup := busbip.SetupPacket{
		BmRequestType: 0x80,
		BRequest:      reqGetDescriptor,
		WValue:        uint16(descTypeConfiguration) << 8,
		WIndex:        0,
		WLength:       255,
	}
	data, err := srv.handleControl(setup, nil)
	if err != nil {
		t.Fatalf("handleControl: %v", err)
	}

	// Config descriptor should include HID descriptor
	// Total length: 9 (config) + 9 (interface) + 9 (HID) + 7 (endpoint) = 34
	expectedLen := 9 + 9 + 9 + 7
	if len(data) != expectedLen {
		t.Errorf("config descriptor length = %d, want %d", len(data), expectedLen)
	}

	// Check wTotalLength in descriptor
	totalLen := uint16(data[2]) | uint16(data[3])<<8
	if int(totalLen) != expectedLen {
		t.Errorf("wTotalLength = %d, want %d", totalLen, expectedLen)
	}

	// Verify HID descriptor is present (starts after interface descriptor)
	hidStart := 9 + 9 // After config and interface
	if data[hidStart] != 0x09 || data[hidStart+1] != busbip.DescTypeHID {
		t.Errorf("HID descriptor not at expected position: got %02x %02x", data[hidStart], data[hidStart+1])
	}
}

func TestHIDKeyboardInterruptTransfer(t *testing.T) {
	hidDesc := []byte{
		0x09, busbip.DescTypeHID, 0x11, 0x01, 0x00, 0x01, busbip.DescTypeHIDReport, 0x07, 0x00,
	}

	handler := &hidKeyboardHandler{
		report: []byte{0x02, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}, // Shift+A
	}

	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567A,
		BcdDevice:    0x0100,
		Manufacturer: "Test",
		Product:      "Keyboard",
		SerialNumber: "001",
		Logger:       discardLogger,
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:            busbip.DeviceClassHID,
				SubClass:         busbip.DeviceSubClass(0x01),
				Protocol:         busbip.DeviceProtocol(0x01),
				ExtraDescriptors: hidDesc,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 8, TransferType: busbip.TransferInterrupt, Interval: 10},
				},
			},
		},
		Handler: handler,
	}

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// Interrupt IN: read keyboard report from endpoint 1
	sendCmdSubmit(client, 1, 1, busbip.DirIn, [8]byte{}, nil)

	_, body, data, err := readRetSubmit(client, busbip.DirIn)
	if err != nil {
		t.Fatalf("readRetSubmit: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("status = %d, want 0", body.Status)
	}
	if !bytes.Equal(data, handler.report) {
		t.Errorf("report = %v, want %v", data, handler.report)
	}

	client.Close()
	<-done
}

func TestHIDKeyboardGetReportDescriptor(t *testing.T) {
	hidDesc := []byte{
		0x09, busbip.DescTypeHID, 0x11, 0x01, 0x00, 0x01, busbip.DescTypeHIDReport, 0x07, 0x00,
	}

	handler := &hidKeyboardHandler{report: make([]byte, 8)}

	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567A,
		BcdDevice:    0x0100,
		Manufacturer: "Test",
		Product:      "Keyboard",
		SerialNumber: "001",
		Logger:       discardLogger,
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:            busbip.DeviceClassHID,
				SubClass:         busbip.DeviceSubClass(0x01),
				Protocol:         busbip.DeviceProtocol(0x01),
				ExtraDescriptors: hidDesc,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 8, TransferType: busbip.TransferInterrupt, Interval: 10},
				},
			},
		},
		Handler: handler,
	}

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// GET_DESCRIPTOR for HID report descriptor (interface-directed)
	setup := [8]byte{0x81, 0x06, 0x00, 0x22, 0x00, 0x00, 0xFF, 0x00}
	sendCmdSubmit(client, 1, 0, busbip.DirIn, setup, nil)

	_, body, data, err := readRetSubmit(client, busbip.DirIn)
	if err != nil {
		t.Fatalf("readRetSubmit: %v", err)
	}
	if body.Status != 0 {
		t.Errorf("status = %d, want 0", body.Status)
	}

	// The handler returns a minimal report descriptor
	expectedDesc := []byte{0x05, 0x01, 0x09, 0x06, 0xA1, 0x01, 0xC0}
	if !bytes.Equal(data, expectedDesc) {
		t.Errorf("report descriptor = %v, want %v", data, expectedDesc)
	}

	client.Close()
	<-done
}

// --- Isochronous transfer tests ---

type isoTestHandler struct {
	busbip.DefaultHandler
	mu      sync.Mutex
	inData  []byte // data returned for each IN packet
	outPkts [][]byte
}

func (h *isoTestHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if dir == busbip.DirIn {
		return h.inData, nil
	}
	pkt := make([]byte, len(data))
	copy(pkt, data)
	h.outPkts = append(h.outPkts, pkt)
	return nil, nil
}

func isoConfig() busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5678,
		BcdDevice:    0x0100,
		Manufacturer: "Test",
		Product:      "Iso",
		SerialNumber: "001",
		Logger:       discardLogger,
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVideo,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 1023, TransferType: busbip.TransferIsochronous, Interval: 1},
				},
			},
		},
	}
}

func sendIsoSubmit(w io.Writer, seqNum uint32, endpoint uint32, dir busbip.Direction, numPackets uint32, isoDescs []isoPacketDescriptor, transferData []byte) {
	hdr := usbipHeader{
		Command:   usbipCmdSubmit,
		SeqNum:    seqNum,
		DevID:     0,
		Direction: uint32(dir),
		Endpoint:  endpoint,
	}
	binary.Write(w, binary.BigEndian, &hdr)

	body := cmdSubmitBody{
		TransferBufferLen: uint32(len(transferData)),
		NumberOfPackets:   numPackets,
	}
	if dir == busbip.DirIn {
		body.TransferBufferLen = 4096 // max expected
	}
	binary.Write(w, binary.BigEndian, &body)

	// For OUT, transfer buffer comes before iso descriptors on the wire
	if dir == busbip.DirOut && len(transferData) > 0 {
		w.Write(transferData)
	}

	// Write iso packet descriptors
	binary.Write(w, binary.BigEndian, isoDescs)
}

func readIsoRetSubmit(r io.Reader, numPackets uint32, dir busbip.Direction) (usbipHeader, retSubmitBody, []isoPacketDescriptor, []byte, error) {
	var hdr usbipHeader
	if err := binary.Read(r, binary.BigEndian, &hdr); err != nil {
		return hdr, retSubmitBody{}, nil, nil, err
	}
	var body retSubmitBody
	if err := binary.Read(r, binary.BigEndian, &body); err != nil {
		return hdr, body, nil, nil, err
	}
	// Wire order: transfer_buffer before iso_packet_descriptors (matching vhci_rx).
	var data []byte
	if dir == busbip.DirIn && body.ActualLength > 0 {
		data = make([]byte, body.ActualLength)
		if _, err := io.ReadFull(r, data); err != nil {
			return hdr, body, nil, nil, err
		}
	}
	descs := make([]isoPacketDescriptor, numPackets)
	if err := binary.Read(r, binary.BigEndian, &descs); err != nil {
		return hdr, body, nil, nil, err
	}
	return hdr, body, descs, data, nil
}

func TestIsochronousSubmitIN(t *testing.T) {
	cfg := isoConfig()
	handler := &isoTestHandler{inData: []byte{0xAA, 0xBB, 0xCC}}
	cfg.Handler = handler

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	numPackets := uint32(3)
	isoDescs := make([]isoPacketDescriptor, numPackets)
	for i := range isoDescs {
		isoDescs[i] = isoPacketDescriptor{Length: 1023}
	}

	sendIsoSubmit(client, 1, 1, busbip.DirIn, numPackets, isoDescs, nil)

	hdr, body, retDescs, data, err := readIsoRetSubmit(client, numPackets, busbip.DirIn)
	if err != nil {
		t.Fatalf("readIsoRetSubmit: %v", err)
	}
	if hdr.Command != usbipRetSubmit {
		t.Errorf("command = %d, want %d", hdr.Command, usbipRetSubmit)
	}
	if body.NumberOfPackets != numPackets {
		t.Errorf("NumberOfPackets = %d, want %d", body.NumberOfPackets, numPackets)
	}

	// Each packet should have 3 bytes
	expectedTotal := uint32(9) // 3 packets * 3 bytes
	if body.ActualLength != expectedTotal {
		t.Errorf("ActualLength = %d, want %d", body.ActualLength, expectedTotal)
	}
	if uint32(len(data)) != expectedTotal {
		t.Errorf("data length = %d, want %d", len(data), expectedTotal)
	}

	for i, d := range retDescs {
		if d.ActualLength != 3 {
			t.Errorf("packet %d ActualLength = %d, want 3", i, d.ActualLength)
		}
		if d.Status != 0 {
			t.Errorf("packet %d Status = %d, want 0", i, d.Status)
		}
	}

	// Verify data content
	for i := 0; i < 3; i++ {
		pkt := data[i*3 : (i+1)*3]
		if !bytes.Equal(pkt, []byte{0xAA, 0xBB, 0xCC}) {
			t.Errorf("packet %d data = %v, want [AA BB CC]", i, pkt)
		}
	}

	client.Close()
	<-done
}

func TestIsochronousSubmitOUT(t *testing.T) {
	cfg := isoConfig()
	// Change endpoint to OUT for this test
	cfg.Interfaces[0].Endpoints[0].Direction = busbip.DirOut
	handler := &isoTestHandler{}
	cfg.Handler = handler

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	pkt0 := []byte{0x01, 0x02, 0x03}
	pkt1 := []byte{0x04, 0x05}
	transferBuf := append(pkt0, pkt1...)

	isoDescs := []isoPacketDescriptor{
		{Offset: 0, Length: 3},
		{Offset: 3, Length: 2},
	}

	sendIsoSubmit(client, 1, 1, busbip.DirOut, 2, isoDescs, transferBuf)

	hdr, body, retDescs, _, err := readIsoRetSubmit(client, 2, busbip.DirOut)
	if err != nil {
		t.Fatalf("readIsoRetSubmit: %v", err)
	}
	if hdr.Command != usbipRetSubmit {
		t.Errorf("command = %d, want %d", hdr.Command, usbipRetSubmit)
	}
	if body.NumberOfPackets != 2 {
		t.Errorf("NumberOfPackets = %d, want 2", body.NumberOfPackets)
	}

	for i, d := range retDescs {
		if d.Status != 0 {
			t.Errorf("packet %d Status = %d, want 0", i, d.Status)
		}
	}
	if retDescs[0].ActualLength != 3 {
		t.Errorf("packet 0 ActualLength = %d, want 3", retDescs[0].ActualLength)
	}
	if retDescs[1].ActualLength != 2 {
		t.Errorf("packet 1 ActualLength = %d, want 2", retDescs[1].ActualLength)
	}

	// Verify handler received the correct data
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if len(handler.outPkts) != 2 {
		t.Fatalf("handler received %d packets, want 2", len(handler.outPkts))
	}
	if !bytes.Equal(handler.outPkts[0], pkt0) {
		t.Errorf("packet 0 = %v, want %v", handler.outPkts[0], pkt0)
	}
	if !bytes.Equal(handler.outPkts[1], pkt1) {
		t.Errorf("packet 1 = %v, want %v", handler.outPkts[1], pkt1)
	}

	client.Close()
	<-done
}

func TestIsochronousSubmitOUTOverflowDescriptor(t *testing.T) {
	cfg := isoConfig()
	// Change endpoint to OUT for this test
	cfg.Interfaces[0].Endpoints[0].Direction = busbip.DirOut
	handler := &isoTestHandler{}
	cfg.Handler = handler

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	transferBuf := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}

	// Packet 1's Offset+Length wraps uint32 (4 + 0xFFFFFFFD = 1 mod 2^32),
	// which used to produce transferBuf[4:1] and a slice-bounds panic.
	isoDescs := []isoPacketDescriptor{
		{Offset: 0, Length: 4},
		{Offset: 4, Length: 0xFFFFFFFD},
	}

	sendIsoSubmit(client, 1, 1, busbip.DirOut, 2, isoDescs, transferBuf)

	hdr, body, retDescs, _, err := readIsoRetSubmit(client, 2, busbip.DirOut)
	if err != nil {
		t.Fatalf("readIsoRetSubmit: %v", err)
	}
	if hdr.Command != usbipRetSubmit {
		t.Errorf("command = %d, want %d", hdr.Command, usbipRetSubmit)
	}
	if body.NumberOfPackets != 2 {
		t.Errorf("NumberOfPackets = %d, want 2", body.NumberOfPackets)
	}

	if retDescs[0].Status != 0 {
		t.Errorf("packet 0 Status = %d, want 0", retDescs[0].Status)
	}
	if retDescs[1].Status != 0xFFFFFFE0 {
		t.Errorf("packet 1 Status = 0x%08x, want 0xFFFFFFE0 (-EPIPE)", retDescs[1].Status)
	}
	if retDescs[1].ActualLength != 0 {
		t.Errorf("packet 1 ActualLength = %d, want 0", retDescs[1].ActualLength)
	}

	// Only the in-range packet should have reached the handler.
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if len(handler.outPkts) != 1 {
		t.Fatalf("handler received %d packets, want 1", len(handler.outPkts))
	}
	if !bytes.Equal(handler.outPkts[0], transferBuf[:4]) {
		t.Errorf("packet 0 = %v, want %v", handler.outPkts[0], transferBuf[:4])
	}

	client.Close()
	<-done
}

func TestIsochronousSubmitRejectsHugeNumberOfPackets(t *testing.T) {
	cfg := isoConfig()
	cfg.Handler = &isoTestHandler{inData: []byte{0xAA}}

	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// A single small message claiming ~4 billion isochronous packets must
	// not let the wire value size any allocation or loop on the server.
	hdr := usbipHeader{
		Command:   usbipCmdSubmit,
		SeqNum:    1,
		DevID:     0,
		Direction: uint32(busbip.DirIn),
		Endpoint:  1,
	}
	binary.Write(client, binary.BigEndian, &hdr)
	body := cmdSubmitBody{
		TransferBufferLen: 4096,
		NumberOfPackets:   0xFFFFFFFE,
	}
	binary.Write(client, binary.BigEndian, &body)

	// The server must reject the URB and drop the connection instead of
	// allocating descriptor arrays sized by the claimed packet count.
	var resp usbipHeader
	if err := binary.Read(client, binary.BigEndian, &resp); err == nil {
		t.Fatalf("expected connection to be dropped, got response header %+v", resp)
	}

	<-done
}

func TestMakeDeviceRecord(t *testing.T) {
	cfg := &busbip.DeviceConfig{
		VendorID:       0xAABB,
		ProductID:      0xCCDD,
		BcdDevice:      0x0200,
		DeviceClass:    0x02,
		DeviceSubClass: 0x03,
		DeviceProtocol: 0x04,
		Logger:         discardLogger,
		Interfaces: []busbip.InterfaceDesc{
			{Class: busbip.DeviceClassVendorSpecific, Endpoints: []busbip.EndpointDesc{{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64}}},
			{Class: busbip.DeviceClassHID, Endpoints: []busbip.EndpointDesc{{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64}}},
		},
	}

	dev := makeDeviceRecord(cfg)

	if dev.VendorID != 0xAABB {
		t.Errorf("VendorID = 0x%04x, want 0xAABB", dev.VendorID)
	}
	if dev.ProductID != 0xCCDD {
		t.Errorf("ProductID = 0x%04x, want 0xCCDD", dev.ProductID)
	}
	if dev.BcdDevice != 0x0200 {
		t.Errorf("BcdDevice = 0x%04x, want 0x0200", dev.BcdDevice)
	}
	if dev.DeviceClass != 0x02 {
		t.Errorf("DeviceClass = 0x%02x, want 0x02", dev.DeviceClass)
	}
	if dev.BusNum != 1 || dev.DevNum != 1 {
		t.Errorf("BusNum/DevNum = %d/%d, want 1/1", dev.BusNum, dev.DevNum)
	}
	if dev.Speed != deviceSpeedFull {
		t.Errorf("Speed = %d, want %d", dev.Speed, deviceSpeedFull)
	}
	if dev.BusID != busID {
		t.Errorf("BusID mismatch")
	}
	if dev.ConfigNum != 1 || dev.CurrentConfig != 1 {
		t.Errorf("config = %d/%d, want 1/1", dev.ConfigNum, dev.CurrentConfig)
	}
	if dev.NumInterfaces != 2 {
		t.Errorf("NumInterfaces = %d, want 2", dev.NumInterfaces)
	}
}

func TestCmdSubmitOversizedTransferBufferLenRejected(t *testing.T) {
	srv := newTestServer(t)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(server, srv)
	}()

	sendImport(t, client)

	// OUT submit claiming a transfer buffer above the cap; the payload is
	// deliberately never sent. The server must drop the connection instead
	// of allocating the claimed buffer and blocking in io.ReadFull.
	hdr := usbipHeader{
		Command:   usbipCmdSubmit,
		SeqNum:    1,
		DevID:     0,
		Direction: uint32(busbip.DirOut),
		Endpoint:  1,
	}
	binary.Write(client, binary.BigEndian, &hdr)
	body := cmdSubmitBody{
		TransferBufferLen: maxTransferBufferLen + 1,
	}
	binary.Write(client, binary.BigEndian, &body)

	select {
	case <-done:
		// Connection dropped without reading a payload: URB was rejected.
	case <-time.After(2 * time.Second):
		t.Fatal("server accepted oversized TransferBufferLen and blocked waiting for payload")
	}
}
