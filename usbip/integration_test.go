//go:build linux

package usbip_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"busbip"
	"busbip/handlers/audio"
	"busbip/handlers/cdc"
	"busbip/handlers/hid"
	"busbip/handlers/msc"
	"busbip/handlers/uvc"
	"busbip/internal/usbtest"
	"busbip/usbip"
)

// ---------------------------------------------------------------------------
// Skip helpers
// ---------------------------------------------------------------------------

func skipIfNoUsbip(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("usbip"); err != nil {
		t.Skip("skipping: usbip not in PATH")
	}
}

func skipIfNoVhciHcd(t *testing.T) {
	t.Helper()
	if err := exec.Command("modprobe", "vhci-hcd").Run(); err != nil {
		t.Skip("skipping: cannot load vhci-hcd module")
	}
}

// ---------------------------------------------------------------------------
// Server helpers
// ---------------------------------------------------------------------------

// startServer starts a USBIP server on 127.0.0.1:0 and returns host:port.
// The server is shut down when the test finishes.
func startServer(t *testing.T, cfg busbip.DeviceConfig) string {
	t.Helper()

	// Suppress server logging in tests.
	cfg.Logger = log.New(io.Discard, "", 0)

	srv, err := usbip.NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	ln.Close() // free the port so ListenAndServe can use it

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe(addr)
	}()

	// Wait for server to be accepting connections.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Cleanup(func() {
		srv.Shutdown(context.Background())
		// Drain the error channel.
		select {
		case <-errCh:
		case <-time.After(2 * time.Second):
		}
	})

	return addr
}

// ---------------------------------------------------------------------------
// usbip CLI helpers
// ---------------------------------------------------------------------------

func usbipList(t *testing.T, hostPort string) string {
	t.Helper()
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", hostPort, err)
	}
	// usbip list wants -r <host> and optionally --tcp-port
	cmd := exec.Command("usbip", "--tcp-port", port, "list", "-r", host)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("usbip list: %v\n%s", err, out)
	}
	return string(out)
}

func usbipAttach(t *testing.T, hostPort string) {
	t.Helper()
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", hostPort, err)
	}
	cmd := exec.Command("usbip", "--tcp-port", port, "attach", "-r", host, "-d", "1-1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("usbip attach: %v\n%s", err, out)
	}

	t.Cleanup(func() {
		// Find and detach the port.
		// Try port 0 first; if multiple devices are attached this may need adjustment.
		exec.Command("usbip", "detach", "-p", "00").Run()
	})
}

// ---------------------------------------------------------------------------
// Loopback handler (same as cmd/example)
// ---------------------------------------------------------------------------

type loopbackHandler struct {
	busbip.DefaultHandler
	mu   sync.Mutex
	bufs map[uint8][]byte
}

func (h *loopbackHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	switch dir {
	case busbip.DirOut:
		h.bufs[endpoint] = append(h.bufs[endpoint], data...)
		return nil, nil
	case busbip.DirIn:
		outEP := endpoint - 1
		buf := h.bufs[outEP]
		if len(buf) == 0 {
			return []byte{}, nil
		}
		h.bufs[outEP] = nil
		return buf, nil
	default:
		return nil, fmt.Errorf("unknown direction %d", dir)
	}
}

func loopbackConfig() busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5678,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Loopback Device",
		SerialNumber: "000000001",
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64},
					{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64},
				},
			},
			{
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 3, Direction: busbip.DirOut, MaxPacketSize: 64},
					{Number: 4, Direction: busbip.DirIn, MaxPacketSize: 64},
				},
			},
		},
		Handler: &loopbackHandler{bufs: make(map[uint8][]byte)},
	}
}

// ---------------------------------------------------------------------------
// Mass storage config
// ---------------------------------------------------------------------------

func mscConfig() busbip.DeviceConfig {
	backend := msc.NewMemoryBackend(10 * 1024 * 1024) // 10 MB
	handler := msc.NewMassStorageHandler(backend)

	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5679,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Disk",
		SerialNumber: "000000001",
		Interfaces:   handler.InterfaceDescriptors(),
		Handler:      handler,
	}
}

// ---------------------------------------------------------------------------
// Keyboard config + HTTP server
// ---------------------------------------------------------------------------

func keyboardConfig(handler *hid.KeyboardHandler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567A,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Keyboard",
		SerialNumber: "000000001",
		Interfaces:   handler.InterfaceDescriptors(),
		Handler:      handler,
	}
}

type keyboardHTTPServer struct {
	handler *hid.KeyboardHandler
	mu      sync.Mutex
}

func (s *keyboardHTTPServer) handleType(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	text := r.FormValue("text")
	if text == "" {
		http.Error(w, "missing 'text' parameter", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range []byte(text) {
		keyCode, mods, ok := hid.CharToKeyCode(c)
		if !ok {
			continue
		}
		s.handler.TypeKey(keyCode, mods)
		time.Sleep(20 * time.Millisecond)
		s.handler.TypeKey(hid.KeyNone, 0)
		time.Sleep(20 * time.Millisecond)
	}
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "typed %d characters\n", len(text))
}

func (s *keyboardHTTPServer) handleKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	keyStr := r.FormValue("key")
	if keyStr == "" {
		http.Error(w, "missing 'key' parameter", http.StatusBadRequest)
		return
	}
	var key uint64
	fmt.Sscanf(keyStr, "%d", &key)
	var mods uint64
	if modStr := r.FormValue("mod"); modStr != "" {
		fmt.Sscanf(modStr, "%d", &mods)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handler.TypeKey(uint8(key), uint8(mods))
	time.Sleep(50 * time.Millisecond)
	s.handler.TypeKey(hid.KeyNone, 0)
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "pressed key %d with mods %d\n", key, mods)
}

func (s *keyboardHTTPServer) handlePress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	keyStr := r.FormValue("key")
	if keyStr == "" {
		http.Error(w, "missing 'key' parameter", http.StatusBadRequest)
		return
	}
	var key uint64
	fmt.Sscanf(keyStr, "%d", &key)
	s.handler.PressKey(uint8(key))
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "pressed key %d\n", key)
}

func (s *keyboardHTTPServer) handleRelease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	keyStr := r.FormValue("key")
	if keyStr == "" {
		s.handler.ReleaseAll()
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "released all keys")
		return
	}
	var key uint64
	fmt.Sscanf(keyStr, "%d", &key)
	s.handler.ReleaseKey(uint8(key))
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "released key %d\n", key)
}

func (s *keyboardHTTPServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	report := s.handler.GetReport()
	ledState := s.handler.GetLEDState()
	keys := []int{int(report[2]), int(report[3]), int(report[4]), int(report[5]), int(report[6]), int(report[7])}
	status := map[string]interface{}{
		"modifiers": int(report[0]),
		"keys":      keys,
		"leds": map[string]bool{
			"num_lock":    ledState&hid.LEDNumLock != 0,
			"caps_lock":   ledState&hid.LEDCapsLock != 0,
			"scroll_lock": ledState&hid.LEDScrollLock != 0,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

// startKeyboardHTTPServer starts the HTTP control server and returns its base URL.
func startKeyboardHTTPServer(t *testing.T, handler *hid.KeyboardHandler) string {
	t.Helper()
	s := &keyboardHTTPServer{handler: handler}
	mux := http.NewServeMux()
	mux.HandleFunc("/type", s.handleType)
	mux.HandleFunc("/key", s.handleKey)
	mux.HandleFunc("/press", s.handlePress)
	mux.HandleFunc("/release", s.handleRelease)
	mux.HandleFunc("/status", s.handleStatus)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen HTTP: %v", err)
	}
	httpSrv := &http.Server{Handler: mux}
	go httpSrv.Serve(ln)
	t.Cleanup(func() {
		httpSrv.Shutdown(context.Background())
	})
	return "http://" + ln.Addr().String()
}

// ===========================================================================
// Loopback tests
// ===========================================================================

func TestIntegrationLoopbackList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	addr := startServer(t, loopbackConfig())
	out := usbipList(t, addr)

	// Verify VID:PID.
	if !strings.Contains(out, "1234:5678") {
		t.Errorf("usbip list output missing VID:PID 1234:5678:\n%s", out)
	}
	// Verify bus ID.
	if !strings.Contains(out, "1-1") {
		t.Errorf("usbip list output missing bus ID 1-1:\n%s", out)
	}
}

func testLoopbackBulk(t *testing.T, iface int, epOut, epIn int) {
	t.Helper()

	addr := startServer(t, loopbackConfig())
	usbipAttach(t, addr)

	dev := usbtest.OpenUSBDevice(t, 0x1234, 0x5678, 10*time.Second)
	defer dev.Close()
	t.Log("opened USB device via gousb")

	dev.ClaimInterface(t, iface)

	// --- Small loopback ---
	t.Run("Small", func(t *testing.T) {
		msg := []byte("Hello from Go integration test!")
		sendBuf := make([]byte, len(msg))
		copy(sendBuf, msg)

		n := dev.BulkWrite(t, iface, epOut, sendBuf)
		if n != len(msg) {
			t.Fatalf("bulk OUT: wrote %d, want %d", n, len(msg))
		}

		recvBuf := make([]byte, 64)
		n = dev.BulkRead(t, iface, epIn, recvBuf)
		if !bytes.Equal(recvBuf[:n], msg) {
			t.Fatalf("loopback mismatch: got %q, want %q", recvBuf[:n], msg)
		}
	})

	// --- Large loopback (4 KiB) ---
	t.Run("Large", func(t *testing.T) {
		data := make([]byte, 4096)
		for i := range data {
			data[i] = byte(i % 256)
		}

		n := dev.BulkWrite(t, iface, epOut, data)
		if n != len(data) {
			t.Fatalf("bulk OUT: wrote %d, want %d", n, len(data))
		}

		recvBuf := make([]byte, 4096)
		n = dev.BulkRead(t, iface, epIn, recvBuf)
		if n != len(data) {
			t.Fatalf("bulk IN: read %d, want %d", n, len(data))
		}
		if !bytes.Equal(recvBuf[:n], data) {
			t.Fatal("large loopback data mismatch")
		}
	})

	// --- Multi-chunk loopback (3 writes, 1 read) ---
	t.Run("MultiChunk", func(t *testing.T) {
		chunks := [][]byte{
			[]byte("aaa"),
			[]byte("bbb"),
			[]byte("ccc"),
		}
		var expected []byte
		for _, chunk := range chunks {
			buf := make([]byte, len(chunk))
			copy(buf, chunk)
			n := dev.BulkWrite(t, iface, epOut, buf)
			if n != len(chunk) {
				t.Fatalf("bulk OUT chunk: wrote %d, want %d", n, len(chunk))
			}
			expected = append(expected, chunk...)
		}

		recvBuf := make([]byte, 256)
		n := dev.BulkRead(t, iface, epIn, recvBuf)
		if !bytes.Equal(recvBuf[:n], expected) {
			t.Fatalf("multi-chunk mismatch: got %q, want %q", recvBuf[:n], expected)
		}
	})
}

func TestIntegrationLoopbackBulk(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	testLoopbackBulk(t, 0, 1, 2)
}

func TestIntegrationLoopbackBulkIface1(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	testLoopbackBulk(t, 1, 3, 4)
}

// ===========================================================================
// Mass Storage tests
// ===========================================================================

func TestIntegrationMassStorageList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	addr := startServer(t, mscConfig())
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:5679") {
		t.Errorf("usbip list output missing VID:PID 1234:5679:\n%s", out)
	}
	if !strings.Contains(out, "08/") {
		t.Errorf("usbip list output missing Mass Storage class 08/:\n%s", out)
	}
}

func TestIntegrationMassStorageIO(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoMkfs(t)

	addr := startServer(t, mscConfig())
	usbipAttach(t, addr)

	blockDev := usbtest.FindBlockDevice(t, 15*time.Second)
	t.Logf("found block device at %s", blockDev)

	// Format with FAT.
	out, err := exec.Command("mkfs.vfat", blockDev).CombinedOutput()
	if err != nil {
		t.Fatalf("mkfs.vfat: %v\n%s", err, out)
	}

	// Mount.
	mountDir := t.TempDir()
	out, err = exec.Command("mount", blockDev, mountDir).CombinedOutput()
	if err != nil {
		t.Fatalf("mount: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		exec.Command("umount", "-f", mountDir).Run()
	})

	// Write a test file.
	testContent := "Hello from busbip mass storage integration test!\n"
	testFile := filepath.Join(mountDir, "test.txt")
	if err := os.WriteFile(testFile, []byte(testContent), 0644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	// Sync and unmount.
	exec.Command("sync").Run()
	out, err = exec.Command("umount", mountDir).CombinedOutput()
	if err != nil {
		t.Fatalf("umount: %v\n%s", err, out)
	}

	// Remount and read back.
	out, err = exec.Command("mount", "-o", "ro", blockDev, mountDir).CombinedOutput()
	if err != nil {
		t.Fatalf("remount: %v\n%s", err, out)
	}

	readBack, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("read test file: %v", err)
	}
	if string(readBack) != testContent {
		t.Fatalf("content mismatch: got %q, want %q", readBack, testContent)
	}
}

// ===========================================================================
// Keyboard tests
// ===========================================================================

func TestIntegrationKeyboardList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := hid.NewKeyboardHandler()
	addr := startServer(t, keyboardConfig(handler))
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:567a") {
		t.Errorf("usbip list output missing VID:PID 1234:567a:\n%s", out)
	}
	if !strings.Contains(out, "03/") {
		t.Errorf("usbip list output missing HID class 03/:\n%s", out)
	}
}

func TestIntegrationKeyboardHTTP(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := hid.NewKeyboardHandler()
	addr := startServer(t, keyboardConfig(handler))
	httpBase := startKeyboardHTTPServer(t, handler)

	usbipAttach(t, addr)

	// Wait for hidraw device to appear.
	hidDev := usbtest.FindHidrawDevice(t, 0x1234, 0x567A, 10*time.Second)
	t.Logf("found hidraw device at %s", hidDev)

	httpClient := &http.Client{Timeout: 5 * time.Second}

	// --- GET /status ---
	t.Run("Status", func(t *testing.T) {
		resp, err := httpClient.Get(httpBase + "/status")
		if err != nil {
			t.Fatalf("GET /status: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /status: status %d", resp.StatusCode)
		}
		var status map[string]interface{}
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatalf("decode status: %v", err)
		}
		if _, ok := status["modifiers"]; !ok {
			t.Error("status missing 'modifiers' field")
		}
		if _, ok := status["keys"]; !ok {
			t.Error("status missing 'keys' field")
		}
		if _, ok := status["leds"]; !ok {
			t.Error("status missing 'leds' field")
		}
	})

	// --- POST /type ---
	t.Run("Type", func(t *testing.T) {
		resp, err := httpClient.PostForm(httpBase+"/type", url.Values{"text": {"hello"}})
		if err != nil {
			t.Fatalf("POST /type: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("POST /type: status %d: %s", resp.StatusCode, body)
		}
	})

	// --- POST /key ---
	t.Run("Key", func(t *testing.T) {
		resp, err := httpClient.PostForm(httpBase+"/key", url.Values{
			"key": {fmt.Sprintf("%d", hid.KeyA)},
			"mod": {fmt.Sprintf("%d", hid.ModLeftShift)},
		})
		if err != nil {
			t.Fatalf("POST /key: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("POST /key: status %d: %s", resp.StatusCode, body)
		}
	})

	// --- POST /press + /release ---
	t.Run("PressRelease", func(t *testing.T) {
		// Press a key.
		resp, err := httpClient.PostForm(httpBase+"/press", url.Values{
			"key": {fmt.Sprintf("%d", hid.KeyB)},
		})
		if err != nil {
			t.Fatalf("POST /press: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /press: status %d", resp.StatusCode)
		}

		// Verify key is pressed via status.
		resp, err = httpClient.Get(httpBase + "/status")
		if err != nil {
			t.Fatalf("GET /status: %v", err)
		}
		var status map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()

		keys := status["keys"].([]interface{})
		found := false
		for _, k := range keys {
			if int(k.(float64)) == int(hid.KeyB) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("key %d not found in status after press: %v", hid.KeyB, keys)
		}

		// Release the specific key.
		resp, err = httpClient.PostForm(httpBase+"/release", url.Values{
			"key": {fmt.Sprintf("%d", hid.KeyB)},
		})
		if err != nil {
			t.Fatalf("POST /release: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /release: status %d", resp.StatusCode)
		}

		// Verify all keys released.
		resp, err = httpClient.Get(httpBase + "/status")
		if err != nil {
			t.Fatalf("GET /status: %v", err)
		}
		json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()

		keys = status["keys"].([]interface{})
		for _, k := range keys {
			if int(k.(float64)) != 0 {
				t.Errorf("key still pressed after release: %v", keys)
				break
			}
		}
	})

	// --- POST /release (all) ---
	t.Run("ReleaseAll", func(t *testing.T) {
		// Press some keys first.
		httpClient.PostForm(httpBase+"/press", url.Values{"key": {fmt.Sprintf("%d", hid.KeyC)}})
		httpClient.PostForm(httpBase+"/press", url.Values{"key": {fmt.Sprintf("%d", hid.KeyD)}})

		// Release all.
		resp, err := httpClient.PostForm(httpBase+"/release", url.Values{})
		if err != nil {
			t.Fatalf("POST /release (all): %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /release (all): status %d", resp.StatusCode)
		}

		// Verify all released.
		resp, err = httpClient.Get(httpBase + "/status")
		if err != nil {
			t.Fatalf("GET /status: %v", err)
		}
		var status map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()

		keys := status["keys"].([]interface{})
		for _, k := range keys {
			if int(k.(float64)) != 0 {
				t.Errorf("key still pressed after release all: %v", keys)
				break
			}
		}
		if int(status["modifiers"].(float64)) != 0 {
			t.Error("modifiers not zero after release all")
		}
	})
}

// ===========================================================================
// Isochronous tests
// ===========================================================================

type isoProducerHandler struct {
	busbip.DefaultHandler
	mu       sync.Mutex
	received [][]byte
}

func (h *isoProducerHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	switch dir {
	case busbip.DirIn:
		return []byte{0xDE, 0xAD, 0xBE, 0xEF}, nil
	case busbip.DirOut:
		cp := make([]byte, len(data))
		copy(cp, data)
		h.mu.Lock()
		h.received = append(h.received, cp)
		h.mu.Unlock()
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown direction %d", dir)
	}
}

func isoConfig(handler *isoProducerHandler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567C,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Iso Test Device",
		SerialNumber: "000000001",
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirOut, TransferType: busbip.TransferIsochronous, MaxPacketSize: 64, Interval: 1},
					{Number: 2, Direction: busbip.DirIn, TransferType: busbip.TransferIsochronous, MaxPacketSize: 64, Interval: 1},
				},
			},
		},
		Handler: handler,
	}
}

func TestIntegrationIsochronousTransfer(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := &isoProducerHandler{}
	addr := startServer(t, isoConfig(handler))
	usbipAttach(t, addr)

	dev := usbtest.OpenUSBDevice(t, 0x1234, 0x567C, 10*time.Second)
	defer dev.Close()
	t.Log("opened USB device via gousb")

	dev.ClaimInterface(t, 0)

	epIn := dev.FindIsoInEndpoint(t, 0)
	epOut := dev.FindIsoOutEndpoint(t, 0)
	t.Logf("iso endpoints: OUT=%d IN=%d", epOut, epIn)

	t.Run("IN", func(t *testing.T) {
		buf := make([]byte, 64)
		n := dev.IsoRead(t, 0, epIn, buf)
		expected := []byte{0xDE, 0xAD, 0xBE, 0xEF}
		if !bytes.Equal(buf[:n], expected) {
			t.Fatalf("iso IN mismatch: got %x, want %x", buf[:n], expected)
		}
	})

	t.Run("OUT", func(t *testing.T) {
		payload := []byte{0xCA, 0xFE, 0xBA, 0xBE}
		dev.IsoWrite(t, 0, epOut, payload)

		// Give handler time to process.
		time.Sleep(200 * time.Millisecond)

		handler.mu.Lock()
		defer handler.mu.Unlock()
		if len(handler.received) == 0 {
			t.Fatal("handler received no data")
		}
		got := handler.received[len(handler.received)-1]
		if !bytes.Equal(got, payload) {
			t.Fatalf("iso OUT mismatch: got %x, want %x", got, payload)
		}
	})
}

// ===========================================================================
// Webcam (UVC) tests
// ===========================================================================

func webcamConfig() busbip.DeviceConfig {
	handler := uvc.NewWebcamHandler(160, 120, 5)
	return busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x567B,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Virtual Webcam",
		SerialNumber:           "000000001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}
}

func TestIntegrationWebcamList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	addr := startServer(t, webcamConfig())
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:567b") {
		t.Errorf("usbip list output missing VID:PID 1234:567b:\n%s", out)
	}
}

func TestIntegrationWebcamVideoDevice(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	addr := startServer(t, webcamConfig())
	usbipAttach(t, addr)

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x567B, 15*time.Second)
	t.Logf("found video device at %s", videoDev)

	// Verify the device exists and is accessible.
	info, err := os.Stat(videoDev)
	if err != nil {
		t.Fatalf("stat %s: %v", videoDev, err)
	}
	t.Logf("video device mode: %s", info.Mode())
}

func TestIntegrationWebcamV4l2Info(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoV4l2Ctl(t)

	addr := startServer(t, webcamConfig())
	usbipAttach(t, addr)

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x567B, 15*time.Second)
	t.Logf("found video device at %s", videoDev)

	// Query device capabilities.
	out, err := exec.Command("v4l2-ctl", "--device", videoDev, "--all").CombinedOutput()
	if err != nil {
		t.Fatalf("v4l2-ctl --all: %v\n%s", err, out)
	}
	outStr := string(out)
	t.Logf("v4l2-ctl --all output:\n%s", outStr)

	// Verify basic properties.
	if !strings.Contains(outStr, "Virtual Webcam") && !strings.Contains(outStr, "Video") {
		t.Errorf("v4l2-ctl output does not mention device name:\n%s", outStr)
	}

	// List supported formats.
	out, err = exec.Command("v4l2-ctl", "--device", videoDev, "--list-formats-ext").CombinedOutput()
	if err != nil {
		t.Fatalf("v4l2-ctl --list-formats-ext: %v\n%s", err, out)
	}
	t.Logf("v4l2-ctl --list-formats-ext output:\n%s", string(out))
}

func TestIntegrationWebcamFfmpegCapture(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoFfmpeg(t)

	addr := startServer(t, webcamConfig())
	usbipAttach(t, addr)

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x567B, 15*time.Second)
	t.Logf("found video device at %s", videoDev)

	// Give the device a moment to settle.
	time.Sleep(500 * time.Millisecond)

	// Try to capture a single frame to a temporary file.
	outFile := filepath.Join(t.TempDir(), "frame.jpg")
	cmd := exec.Command("ffmpeg",
		"-f", "v4l2",
		"-input_format", "yuyv422",
		"-video_size", "160x120",
		"-framerate", "5",
		"-i", videoDev,
		"-frames:v", "1",
		"-update", "1",
		"-y",
		outFile,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("ffmpeg capture failed: %v\n%s\n", err, out)
		return
	}

	// Verify the output file exists and has content.
	info, err := os.Stat(outFile)
	if err != nil {
		t.Fatalf("stat output file: %v", err)
	}
	if info.Size() == 0 {
		t.Error("captured frame is empty")
	}
	t.Logf("captured frame: %s (%d bytes)", outFile, info.Size())
}

// ===========================================================================
// String descriptor tests
// ===========================================================================

func TestIntegrationStringDescriptors(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	cfg := loopbackConfig()
	cfg.ProductID = 0x56B0 // unique PID to avoid conflicts
	cfg.Manufacturer = "StrTestMfg"
	cfg.Product = "StrTestProd"
	cfg.SerialNumber = "STRTEST001"
	cfg.ExtraStrings = []string{"ExtraAlpha", "ExtraBeta"}

	addr := startServer(t, cfg)
	usbipAttach(t, addr)

	dev := usbtest.OpenUSBDevice(t, 0x1234, 0x56B0, 10*time.Second)
	defer dev.Close()

	// Collect all queryable strings.
	strs := make(map[int]string)
	for idx := 1; idx <= 10; idx++ {
		s, err := dev.GetStringDescriptor(idx)
		if err != nil {
			continue
		}
		strs[idx] = s
		t.Logf("  string[%d]: %q", idx, s)
	}

	// Verify standard strings (indices 1-3).
	want := map[int]string{
		1: "StrTestMfg",
		2: "StrTestProd",
		3: "STRTEST001",
	}
	for idx, expected := range want {
		got, ok := strs[idx]
		if !ok {
			t.Errorf("string[%d] not found, want %q", idx, expected)
		} else if got != expected {
			t.Errorf("string[%d] = %q, want %q", idx, got, expected)
		}
	}

	// Verify ExtraStrings (indices 4+).
	wantExtra := map[int]string{
		4: "ExtraAlpha",
		5: "ExtraBeta",
	}
	for idx, expected := range wantExtra {
		got, ok := strs[idx]
		if !ok {
			t.Errorf("extra string[%d] not found, want %q", idx, expected)
		} else if got != expected {
			t.Errorf("extra string[%d] = %q, want %q", idx, got, expected)
		}
	}
}

// ===========================================================================
// CDC ACM (Virtual Serial Port) tests
// ===========================================================================

func acmConfig(handler *cdc.ACMHandler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x567D,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Virtual Serial Port",
		SerialNumber:           "000000001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}
}

func TestIntegrationACMList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := cdc.NewACMHandler()
	addr := startServer(t, acmConfig(handler))
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:567d") {
		t.Errorf("usbip list output missing VID:PID 1234:567d:\n%s", out)
	}
}

func TestIntegrationACMTTYDevice(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoCDCACM(t)

	handler := cdc.NewACMHandler()
	addr := startServer(t, acmConfig(handler))
	usbipAttach(t, addr)

	ttyDev := usbtest.FindTTYDevice(t, 0x1234, 0x567D, 15*time.Second)
	t.Logf("found tty device at %s", ttyDev)

	info, err := os.Stat(ttyDev)
	if err != nil {
		t.Fatalf("stat %s: %v", ttyDev, err)
	}
	t.Logf("tty device mode: %s", info.Mode())
}

func TestIntegrationACMReadWrite(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoCDCACM(t)

	handler := cdc.NewACMHandler()
	addr := startServer(t, acmConfig(handler))
	usbipAttach(t, addr)

	ttyDev := usbtest.FindTTYDevice(t, 0x1234, 0x567D, 15*time.Second)
	t.Logf("found tty device at %s", ttyDev)

	// Configure raw mode.
	out, err := exec.Command("stty", "-F", ttyDev, "raw", "-echo").CombinedOutput()
	if err != nil {
		t.Fatalf("stty: %v\n%s", err, out)
	}

	// Open tty for read/write.
	ttyFile, err := os.OpenFile(ttyDev, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open tty: %v", err)
	}
	defer ttyFile.Close()

	// --- Device-to-host: handler.Write() -> read from tty ---
	t.Run("DeviceToHost", func(t *testing.T) {
		msg := "hello from device"
		handler.Write([]byte(msg))

		readCh := make(chan []byte, 1)
		go func() {
			buf := make([]byte, 256)
			n, _ := ttyFile.Read(buf)
			readCh <- buf[:n]
		}()

		select {
		case got := <-readCh:
			if string(got) != msg {
				t.Errorf("device-to-host: got %q, want %q", got, msg)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("device-to-host: timed out reading from tty")
		}
	})

	// --- Host-to-device: write to tty -> handler.ReadAll() ---
	t.Run("HostToDevice", func(t *testing.T) {
		msg := "hello from host"
		_, err := ttyFile.Write([]byte(msg))
		if err != nil {
			t.Fatalf("write to tty: %v", err)
		}

		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if handler.Available() >= len(msg) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}

		got := handler.ReadAll()
		if string(got) != msg {
			t.Errorf("host-to-device: got %q, want %q", got, msg)
		}
	})
}

// ===========================================================================
// CDC ECM (Virtual Ethernet) tests
// ===========================================================================

func ecmConfig(handler *cdc.ECMHandler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x567E,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Virtual Ethernet",
		SerialNumber:           "000000001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		ExtraStrings:           handler.ExtraStrings(),
		Handler:                handler,
	}
}

func TestIntegrationECMList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := cdc.NewECMHandler()
	addr := startServer(t, ecmConfig(handler))
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:567e") {
		t.Errorf("usbip list output missing VID:PID 1234:567e:\n%s", out)
	}
}

func TestIntegrationECMNetDevice(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoCDCEther(t)

	handler := cdc.NewECMHandler()
	addr := startServer(t, ecmConfig(handler))
	usbipAttach(t, addr)

	netDev := usbtest.FindNetDevice(t, 0x1234, 0x567E, 15*time.Second)
	t.Logf("found network device: %s", netDev)

	// Verify interface exists.
	out, err := exec.Command("ip", "link", "show", netDev).CombinedOutput()
	if err != nil {
		t.Fatalf("ip link show: %v\n%s", err, out)
	}
	t.Logf("interface info:\n%s", out)
}

func TestIntegrationECMSetIP(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoCDCEther(t)

	handler := cdc.NewECMHandler()
	addr := startServer(t, ecmConfig(handler))
	usbipAttach(t, addr)

	netDev := usbtest.FindNetDevice(t, 0x1234, 0x567E, 15*time.Second)
	t.Logf("found network device: %s", netDev)

	// Set IP address and bring up.
	out, err := exec.Command("ip", "addr", "add", "10.99.0.1/24", "dev", netDev).CombinedOutput()
	if err != nil {
		t.Fatalf("ip addr add: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		exec.Command("ip", "addr", "del", "10.99.0.1/24", "dev", netDev).Run()
	})

	out, err = exec.Command("ip", "link", "set", netDev, "up").CombinedOutput()
	if err != nil {
		t.Fatalf("ip link set up: %v\n%s", err, out)
	}

	// Verify interface is up and has the IP.
	out, err = exec.Command("ip", "addr", "show", netDev).CombinedOutput()
	if err != nil {
		t.Fatalf("ip addr show: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "10.99.0.1") {
		t.Errorf("IP address not set:\n%s", out)
	}
	t.Logf("interface with IP:\n%s", out)
}

// ===========================================================================
// Mouse (HID) tests
// ===========================================================================

func mouseConfig(handler *hid.MouseHandler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5680,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Mouse",
		SerialNumber: "000000001",
		Interfaces:   handler.InterfaceDescriptors(),
		Handler:      handler,
	}
}

func TestIntegrationMouseList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := hid.NewMouseHandler()
	addr := startServer(t, mouseConfig(handler))
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:5680") {
		t.Errorf("usbip list output missing VID:PID 1234:5680:\n%s", out)
	}
	if !strings.Contains(out, "03/") {
		t.Errorf("usbip list output missing HID class 03/:\n%s", out)
	}
}

func TestIntegrationMouseHidraw(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := hid.NewMouseHandler()
	addr := startServer(t, mouseConfig(handler))
	usbipAttach(t, addr)

	hidDev := usbtest.FindHidrawDevice(t, 0x1234, 0x5680, 10*time.Second)
	t.Logf("found hidraw device at %s", hidDev)

	f, err := os.OpenFile(hidDev, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open %s: %v", hidDev, err)
	}
	defer f.Close()

	// Drain any pending reports.
	drainReports(f, 4)

	handler.PressButton(hid.ButtonLeft)
	handler.Move(10, -5)

	report := readReport(t, f, 4)
	if report[0] != hid.ButtonLeft || int8(report[1]) != 10 || int8(report[2]) != -5 {
		t.Fatalf("mouse report = %v, want left-click+move(10,-5)", report)
	}

	handler.ReleaseAll()
	report = readReport(t, f, 4)
	if report[0] != 0 {
		t.Fatalf("mouse release buttons = %d, want 0", report[0])
	}
}

func drainReports(f *os.File, size int) {
	buf := make([]byte, size)
	for {
		_ = f.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := f.Read(buf); err != nil {
			return
		}
	}
}

func readReport(t *testing.T, f *os.File, size int) []byte {
	t.Helper()
	report := make([]byte, size)
	_ = f.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := f.Read(report)
	if err != nil {
		t.Fatalf("read hidraw report: %v", err)
	}
	if n < size {
		t.Fatalf("short report: got %d bytes, want %d", n, size)
	}
	return report[:size]
}

// ===========================================================================
// Speaker (Audio) tests
// ===========================================================================

func speakerConfig(handler *audio.SpeakerHandler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x567F,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF, // Misc (IAD)
		DeviceSubClass:         0x02, // Common Class
		DeviceProtocol:         0x01, // IAD
		Manufacturer:           "BusBip",
		Product:                "Virtual Speaker",
		SerialNumber:           "000000001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}
}

func TestIntegrationSpeakerList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := audio.NewSpeakerHandler(48000, 16, 1)
	addr := startServer(t, speakerConfig(handler))
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:567f") {
		t.Errorf("usbip list output missing VID:PID 1234:567f:\n%s", out)
	}
}

func TestIntegrationSpeakerAudioDevice(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoSndUSBAudio(t)

	handler := audio.NewSpeakerHandler(48000, 16, 1)
	addr := startServer(t, speakerConfig(handler))
	usbipAttach(t, addr)

	alsaDev := usbtest.FindSoundDevice(t, 0x1234, 0x567F, 15*time.Second)
	t.Logf("found ALSA playback device at %s", alsaDev)
}

// TestIntegrationSpeakerIsoWrite attaches a speaker device via USB/IP and
// writes isochronous audio data directly using gousb, bypassing ALSA
// (avoids PulseAudio/PipeWire device-busy issues).
func TestIntegrationSpeakerIsoWrite(t *testing.T) {
	runSpeakerIsoWrite(t, busbip.SpeedFull, 0x567F)
}

// runSpeakerIsoWrite runs the speaker isochronous write test with the device
// emulated at the given speed and product ID.
func runSpeakerIsoWrite(t *testing.T, speed busbip.Speed, pid uint16) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	var mu sync.Mutex
	var totalBytes int
	handler := audio.NewSpeakerHandler(48000, 16, 1)
	handler.OnAudio = func(samples []byte) {
		mu.Lock()
		totalBytes += len(samples)
		mu.Unlock()
	}

	cfg := speakerConfig(handler)
	cfg.MaxSpeed = speed
	cfg.ProductID = pid
	addr := startServer(t, cfg)
	usbipAttach(t, addr)
	if speed == busbip.SpeedHigh {
		usbtest.RequireHighSpeed(t, 0x1234, pid, 15*time.Second)
	}

	dev := usbtest.OpenUSBDevice(t, 0x1234, pid, 10*time.Second)
	defer dev.Close()

	// Claim audio streaming interface (1) with alt setting 1 to activate
	// the isochronous endpoint.
	dev.ClaimInterfaceAlt(t, 1, 1)
	epNum := dev.FindIsoOutEndpoint(t, 1)

	// Write several packets of PCM silence (48 kHz, 16-bit, mono).
	// Each USB frame carries ~48 samples at 48 kHz (1 ms worth).
	packet := make([]byte, 96) // 48 samples * 2 bytes
	for i := 0; i < 50; i++ {
		dev.IsoWrite(t, 1, epNum, packet)
	}

	time.Sleep(500 * time.Millisecond)
	handler.Flush()

	mu.Lock()
	defer mu.Unlock()
	if totalBytes == 0 {
		t.Fatal("handler received no audio data")
	}
	t.Logf("handler received %d bytes of audio data", totalBytes)
}

// ===========================================================================
// Microphone (Audio) tests
// ===========================================================================

func microphoneConfig(handler *audio.MicrophoneHandler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x5689,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF, // Misc (IAD)
		DeviceSubClass:         0x02, // Common Class
		DeviceProtocol:         0x01, // IAD
		Manufacturer:           "BusBip",
		Product:                "Virtual Microphone",
		SerialNumber:           "000000001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}
}

func TestIntegrationMicrophoneList(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := audio.NewMicrophoneHandler(48000, 16, 1)
	addr := startServer(t, microphoneConfig(handler))
	out := usbipList(t, addr)

	if !strings.Contains(out, "1234:5689") {
		t.Errorf("usbip list output missing VID:PID 1234:5689:\n%s", out)
	}
}

func TestIntegrationMicrophoneAudioDevice(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoSndUSBAudio(t)

	handler := audio.NewMicrophoneHandler(48000, 16, 1)
	addr := startServer(t, microphoneConfig(handler))
	usbipAttach(t, addr)

	alsaDev := usbtest.FindCaptureDevice(t, 0x1234, 0x5689, 15*time.Second)
	t.Logf("found ALSA capture device at %s", alsaDev)
}

// TestIntegrationMicrophoneIsoRead attaches a microphone via USB/IP and reads
// isochronous audio directly using gousb, bypassing ALSA. The source is a
// sample counter, so any lost or reordered packet within a URB shows up as a
// break in the sequence.
func TestIntegrationMicrophoneIsoRead(t *testing.T) {
	runMicrophoneIsoRead(t, busbip.SpeedFull, 0x5689)
}

// runMicrophoneIsoRead runs the microphone isochronous read test with the
// device emulated at the given speed and product ID.
func runMicrophoneIsoRead(t *testing.T, speed busbip.Speed, pid uint16) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	handler := audio.NewMicrophoneHandler(48000, 16, 1)
	handler.Source = &usbtest.CounterSource{}
	cfg := microphoneConfig(handler)
	cfg.MaxSpeed = speed
	cfg.ProductID = pid
	addr := startServer(t, cfg)
	usbipAttach(t, addr)
	if speed == busbip.SpeedHigh {
		usbtest.RequireHighSpeed(t, 0x1234, pid, 15*time.Second)
	}

	dev := usbtest.OpenUSBDevice(t, 0x1234, pid, 10*time.Second)
	defer dev.Close()

	// Claim audio streaming interface (1) with alt setting 1 to activate
	// the isochronous endpoint.
	dev.ClaimInterfaceAlt(t, 1, 1)
	epNum := dev.FindIsoInEndpoint(t, 1)

	// Each read spans 8 packets of 48 samples (1 ms at 48 kHz, 16-bit mono).
	total := 0
	for i := 0; i < 20; i++ {
		buf := make([]byte, 96*8)
		n := dev.IsoRead(t, 1, epNum, buf)
		if n != len(buf) {
			t.Fatalf("read %d: got %d bytes, want %d", i, n, len(buf))
		}
		if breaks := usbtest.CounterBreaks(buf[:n]); breaks != 0 {
			t.Fatalf("read %d: %d breaks in sample sequence", i, breaks)
		}
		total += n
	}
	t.Logf("read %d bytes of audio data", total)
}

// TestIntegrationMicrophoneArecord captures from the microphone through the
// host's ALSA driver and checks that the recorded tone has the frequency the
// device generated.
func TestIntegrationMicrophoneArecord(t *testing.T) {
	runMicrophoneArecord(t, busbip.SpeedFull, 0x5689)
}

// runMicrophoneArecord runs the microphone ALSA capture test with the device
// emulated at the given speed and product ID.
func runMicrophoneArecord(t *testing.T, speed busbip.Speed, pid uint16) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoSndUSBAudio(t)
	usbtest.SkipIfNoArecord(t)

	const rate, freq = 48000, 1000.0
	handler := audio.NewMicrophoneHandler(rate, 16, 1)
	handler.Source = audio.NewSineSource(freq, rate, 16, 1)
	cfg := microphoneConfig(handler)
	cfg.MaxSpeed = speed
	cfg.ProductID = pid
	addr := startServer(t, cfg)
	usbipAttach(t, addr)
	if speed == busbip.SpeedHigh {
		usbtest.RequireHighSpeed(t, 0x1234, pid, 15*time.Second)
	}

	alsaDev := usbtest.FindCaptureDevice(t, 0x1234, pid, 15*time.Second)

	var stderr bytes.Buffer
	cmd := exec.Command("timeout", "10", "arecord", "-D", alsaDev,
		"-f", "S16_LE", "-r", "48000", "-c", "1", "-d", "2", "-t", "raw", "-q")
	cmd.Stderr = &stderr
	pcm, err := cmd.Output()
	if err != nil {
		t.Fatalf("arecord failed: %v\n%s", err, stderr.String())
	}

	// 2 s at 96000 bytes/s; allow for a short start-up.
	if len(pcm) < 96000 {
		t.Fatalf("captured %d bytes, want at least 96000", len(pcm))
	}
	got := usbtest.ToneFrequency(pcm, rate)
	t.Logf("captured %d bytes, tone %.1f Hz", len(pcm), got)
	if got < freq*0.95 || got > freq*1.05 {
		t.Errorf("tone frequency = %.1f Hz, want %.0f Hz +/- 5%%", got, freq)
	}
}
