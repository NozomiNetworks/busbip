package usbip

import (
	"context"
	"io"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"busbip"
)

var discardLogger = log.New(io.Discard, "", 0)

type stubHandler struct {
	busbip.DefaultHandler
}

func newStubHandler(_ *busbip.DeviceConfig) *stubHandler {
	return &stubHandler{}
}

func validConfig() busbip.DeviceConfig {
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
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 512},
				},
			},
		},
	}
	cfg.Handler = newStubHandler(&cfg)
	return cfg
}

func TestNewServerValid(t *testing.T) {
	cfg := validConfig()
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if srv == nil {
		t.Fatal("server is nil")
	}
}

func TestNewServerNilHandler(t *testing.T) {
	cfg := validConfig()
	cfg.Handler = nil
	_, err := NewServer(cfg)
	if err == nil {
		t.Error("expected error for nil handler")
	}
}

func TestNewServerNoInterfaces(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = nil
	_, err := NewServer(cfg)
	if err == nil {
		t.Error("expected error for no interfaces")
	}
}

func TestNewServerNoEndpoints(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{{Class: busbip.DeviceClassVendorSpecific}}
	_, err := NewServer(cfg)
	if err != nil {
		t.Errorf("zero-endpoint interfaces should be allowed, got: %v", err)
	}
}

func TestNewServerEndpointZero(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{{
		Class:     busbip.DeviceClassVendorSpecific,
		Endpoints: []busbip.EndpointDesc{{Number: 0, Direction: busbip.DirOut, MaxPacketSize: 64}},
	}}
	_, err := NewServer(cfg)
	if err == nil {
		t.Error("expected error for endpoint number 0")
	}
}

func TestNewServerEndpointTooHigh(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{{
		Class:     busbip.DeviceClassVendorSpecific,
		Endpoints: []busbip.EndpointDesc{{Number: 16, Direction: busbip.DirOut, MaxPacketSize: 64}},
	}}
	_, err := NewServer(cfg)
	if err == nil {
		t.Error("expected error for endpoint number 16")
	}
}

func TestNewServerIsochronousEndpointZeroInterval(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{{
		Class:     busbip.DeviceClassVendorSpecific,
		Endpoints: []busbip.EndpointDesc{{Number: 1, Direction: busbip.DirIn, MaxPacketSize: 1023, TransferType: busbip.TransferIsochronous, Interval: 0}},
	}}
	_, err := NewServer(cfg)
	if err == nil {
		t.Error("expected error for isochronous endpoint with zero interval")
	}
}

func TestNewServerInterruptEndpointZeroInterval(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{{
		Class:     busbip.DeviceClassVendorSpecific,
		Endpoints: []busbip.EndpointDesc{{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64, TransferType: busbip.TransferInterrupt, Interval: 0}},
	}}
	_, err := NewServer(cfg)
	if err == nil {
		t.Error("expected error for interrupt endpoint with zero interval")
	}
}

func TestNewServerEndpoint15Valid(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{{
		Class:     busbip.DeviceClassVendorSpecific,
		Endpoints: []busbip.EndpointDesc{{Number: 15, Direction: busbip.DirIn, MaxPacketSize: 64}},
	}}
	_, err := NewServer(cfg)
	if err != nil {
		t.Errorf("endpoint 15 should be valid, got: %v", err)
	}
}

func TestNewServerMultipleInterfaces(t *testing.T) {
	cfg := validConfig()
	cfg.Interfaces = []busbip.InterfaceDesc{
		{
			Class:     busbip.DeviceClassVendorSpecific,
			Endpoints: []busbip.EndpointDesc{{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64}},
		},
		{
			Class:     busbip.DeviceClassHID,
			SubClass:  busbip.DeviceSubClassNone,
			Protocol:  busbip.DeviceProtocolNone,
			Endpoints: []busbip.EndpointDesc{{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64}},
		},
	}
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer with multiple interfaces: %v", err)
	}
	if srv == nil {
		t.Fatal("server is nil")
	}
}

func TestListenAndServeShutdown(t *testing.T) {
	cfg := validConfig()
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe("127.0.0.1:0")
	}()

	// Wait for the server to start listening.
	time.Sleep(50 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("ListenAndServe returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ListenAndServe did not return after shutdown")
	}
}

func TestListenAndServeUsesConfiguredAddress(t *testing.T) {
	cfg := validConfig()
	srv, err := NewServer(cfg, WithListenAddress("127.0.0.1:0"))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	listener := waitForListener(t, srv, time.Second)
	if listener == nil {
		t.Fatal("server did not start listening")
	}
	if !strings.HasPrefix(listener.Addr().String(), "127.0.0.1:") {
		t.Fatalf("listener address = %q, want prefix %q", listener.Addr().String(), "127.0.0.1:")
	}

	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("ListenAndServe returned error: %v", err)
	}
}

func TestListenAndServeTooManyAddresses(t *testing.T) {
	cfg := validConfig()
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	err = srv.ListenAndServe("127.0.0.1:0", "127.0.0.1:1")
	if err == nil {
		t.Fatal("expected error when passing multiple addresses")
	}
}

func waitForListener(t *testing.T, srv *Server, timeout time.Duration) net.Listener {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		listener := srv.listener
		srv.mu.Unlock()
		if listener != nil {
			return listener
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func TestListenAndServeBadAddress(t *testing.T) {
	cfg := validConfig()
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	err = srv.ListenAndServe("invalid-address-no-port")
	if err == nil {
		t.Error("expected error for bad address")
	}
}

func TestShutdownClosesConnections(t *testing.T) {
	cfg := validConfig()
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	go srv.ListenAndServe("127.0.0.1:0")
	time.Sleep(50 * time.Millisecond)

	// Get the listener address.
	srv.mu.Lock()
	addr := srv.listener.Addr().String()
	srv.mu.Unlock()

	// Connect a client.
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Give the server time to accept.
	time.Sleep(50 * time.Millisecond)

	srv.Shutdown(context.Background())

	// The connection should be closed by the server.
	buf := make([]byte, 1)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	_, err = conn.Read(buf)
	if err == nil {
		t.Error("expected read error after shutdown")
	}
}
