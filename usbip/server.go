// Package usbip implements a USB/IP server that exposes virtual USB devices
// over TCP. Clients such as the Linux usbip tool can attach to the server
// and interact with the device through bulk and control transfers.
package usbip

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sync"

	"busbip"
	"busbip/internal/usbdesc"
	"busbip/internal/usbstd"
)

// Server is a USB/IP server exposing a single virtual device.
type Server struct {
	config      busbip.DeviceConfig
	opts        options
	descriptors usbdesc.Set
	control     *usbstd.Control
	logger      *log.Logger
	listener    net.Listener
	mu          sync.Mutex
	conns       map[net.Conn]struct{}
	imported    bool
	done        chan struct{}
}

// NewServer creates a new USB/IP server with the given device configuration.
func NewServer(config busbip.DeviceConfig, opts ...Option) (*Server, error) {
	if config.Handler == nil {
		return nil, errors.New("busbip: Handler must not be nil")
	}
	if len(config.Interfaces) == 0 {
		return nil, errors.New("busbip: at least one interface is required")
	}
	if err := busbip.ValidateDeviceConfig(config); err != nil {
		return nil, err
	}

	backendOpts := defaultOptions()
	for _, opt := range opts {
		opt(&backendOpts)
	}

	logger := config.Logger
	if logger == nil {
		logger = log.New(os.Stdout, "", log.LstdFlags)
	}
	busbip.WarnDeviceConfig(config, logger)

	s := &Server{
		config:      config,
		opts:        backendOpts,
		descriptors: usbdesc.Build(&config),
		logger:      logger,
		conns:       make(map[net.Conn]struct{}),
		done:        make(chan struct{}),
	}
	s.control = usbstd.New(config.Handler, &s.config, s.descriptors)
	if config.Verbose {
		s.control.SetVerbose(logger)
	}
	return s, nil
}

// ListenAndServe starts listening on the configured TCP address and serves
// USB/IP connections. It blocks until the server is shut down or a fatal
// listener error occurs.
//
// When called with an address, that address overrides any address configured
// with WithListenAddress for this call.
func (s *Server) ListenAndServe(addr ...string) error {
	if len(addr) > 1 {
		return errors.New("busbip: ListenAndServe accepts at most one address")
	}

	listenAddr := s.opts.listenAddress
	if len(addr) > 0 && addr[0] != "" {
		listenAddr = addr[0]
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("busbip: listen: %w", err)
	}
	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()

	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-s.done:
				return nil
			default:
				return fmt.Errorf("busbip: accept: %w", err)
			}
		}
		// Disable Nagle's algorithm for lower latency on small writes
		// (critical for real-time isochronous audio responses).
		if tc, ok := conn.(*net.TCPConn); ok {
			if err := tc.SetNoDelay(true); err != nil && s.config.Verbose {
				s.logger.Printf("SetNoDelay: %v", err)
			}
		}
		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		go func() {
			handleConnection(conn, s)
			s.mu.Lock()
			delete(s.conns, conn)
			s.mu.Unlock()
		}()
	}
}

// Shutdown gracefully shuts down the server, closing the listener and
// all active connections.
func (s *Server) Shutdown(ctx context.Context) error {
	close(s.done)

	s.mu.Lock()
	ln := s.listener
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	if ln != nil {
		ln.Close()
	}
	for _, c := range conns {
		c.Close()
	}
	return nil
}

// acquireImporter marks the device as imported by a connection. It returns
// false if another connection has already imported the device.
func (s *Server) acquireImporter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.imported {
		return false
	}
	s.imported = true
	return true
}

// releaseImporter clears the imported flag when the importing connection's
// session ends.
func (s *Server) releaseImporter() {
	s.mu.Lock()
	s.imported = false
	s.mu.Unlock()
}
