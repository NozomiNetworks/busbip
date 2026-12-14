//go:build linux

package rawgadget

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	"busbip/internal/loopback"
	"busbip/internal/usbtest"
)

func TestMain(m *testing.M) {
	if err := ReexecWithAsyncPreemptOff(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	os.Exit(m.Run())
}

func skipIfNoRawGadget(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/dev/raw-gadget"); err != nil {
		t.Skip("raw-gadget device not available")
	}
	if _, err := os.Stat("/sys/class/udc/dummy_udc.0"); err != nil {
		t.Skip("dummy_udc.0 not available")
	}
}

func reloadDummyHCD(timeout time.Duration) error {
	modprobe := usbtest.FindSystemCommand("modprobe")
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out, err := exec.Command(modprobe, "-r", "dummy_hcd").CombinedOutput()
		if err == nil {
			break
		}
		if strings.Contains(string(out), "not found") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	out, err := exec.Command(modprobe, "dummy_hcd").CombinedOutput()
	if err != nil {
		return fmt.Errorf("reload dummy_hcd: %v\n%s", err, out)
	}
	if !waitForDummyUDC(5 * time.Second) {
		return errors.New("dummy_udc.0 did not reappear after dummy_hcd reload")
	}
	return nil
}

func waitForDummyUDC(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/sys/class/udc/dummy_udc.0"); err == nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

type rawDeviceRun struct {
	done chan struct{}
	mu   sync.Mutex
	err  error
}

func newRawDeviceRun() *rawDeviceRun {
	return &rawDeviceRun{done: make(chan struct{})}
}

func (r *rawDeviceRun) finish(err error) {
	r.mu.Lock()
	r.err = err
	r.mu.Unlock()
	close(r.done)
}

func (r *rawDeviceRun) peek() (error, bool) {
	select {
	case <-r.done:
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.err, true
	default:
		return nil, false
	}
}

func (r *rawDeviceRun) wait(timeout time.Duration) (error, bool) {
	select {
	case <-r.done:
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.err, true
	case <-time.After(timeout):
		return nil, false
	}
}

func (r *rawDeviceRun) waitStarted(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err, done := r.peek(); done {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

func startRawDevice(t *testing.T, cfg busbip.DeviceConfig) (*rawDeviceRun, context.CancelFunc) {
	t.Helper()
	usbtest.SkipIfNotRoot(t)
	skipIfNoRawGadget(t)
	if err := reloadDummyHCD(10 * time.Second); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	run := newRawDeviceRun()

	startAttempt := func(currentRun *rawDeviceRun) {
		go func() {
			dev, err := NewDevice(cfg, WithUDC("dummy_udc", "dummy_udc.0"))
			if err != nil {
				currentRun.finish(err)
				return
			}
			currentRun.finish(dev.Run(ctx))
		}()
	}

	var lastErr error
	started := false
	for i := 0; i < 60; i++ {
		run = newRawDeviceRun()
		startAttempt(run)
		if err := run.waitStarted(750 * time.Millisecond); err == nil {
			started = true
			break
		} else if errors.Is(err, context.Canceled) {
			t.Fatal("rawgadget startup canceled unexpectedly")
		} else if !strings.Contains(err.Error(), "device or resource busy") && !errors.Is(err, syscall.EINTR) {
			t.Fatalf("rawgadget startup failed: %v", err)
		} else {
			lastErr = err
		}

		if err := reloadDummyHCD(10 * time.Second); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	if !started {
		t.Fatalf("rawgadget did not start: %v", lastErr)
	}

	t.Cleanup(func() {
		cancel()
		err, ok := run.wait(5 * time.Second)
		if !ok {
			t.Fatal("timed out waiting for rawgadget shutdown")
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("Run returned %v", err)
		}
		if err := reloadDummyHCD(10 * time.Second); err != nil {
			t.Fatalf("reload dummy_hcd during cleanup: %v", err)
		}
		time.Sleep(3 * time.Second)
	})

	return run, cancel
}

func waitForHidrawOrError(t *testing.T, run *rawDeviceRun, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err, done := run.peek(); done {
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("Run returned early: %v", err)
			}
			t.Fatalf("Run exited before hidraw appeared")
		}

		matches, _ := os.ReadDir("/sys/class/hidraw")
		for _, entry := range matches {
			path := "/dev/" + entry.Name()
			if hasMatchingUSBIDs("/sys/class/hidraw/"+entry.Name()+"/device", vid, pid, 6) {
				return path
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no /dev/hidraw* device for %04x:%04x found within %v", vid, pid, timeout)
	return ""
}

func hasMatchingUSBIDs(deviceLink string, vid, pid uint16, maxDepth int) bool {
	realPath, err := filepath.EvalSymlinks(deviceLink)
	if err != nil {
		return false
	}
	vidStr := fmt.Sprintf("%04x", vid)
	pidStr := fmt.Sprintf("%04x", pid)
	dir := realPath
	for i := 0; i < maxDepth; i++ {
		vData, err := os.ReadFile(filepath.Join(dir, "idVendor"))
		if err == nil {
			if strings.TrimSpace(string(vData)) == vidStr {
				pData, err := os.ReadFile(filepath.Join(dir, "idProduct"))
				return err == nil && strings.TrimSpace(string(pData)) == pidStr
			}
			return false
		}
		dir = filepath.Dir(dir)
	}
	return false
}

func loopbackConfig() busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5680,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Raw Gadget Loopback",
		SerialNumber: "RGLOOP001",
		Interfaces: []busbip.InterfaceDesc{
			{
				Class: busbip.DeviceClassVendorSpecific,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64},
					{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64},
				},
			},
			{
				Class: busbip.DeviceClassVendorSpecific,
				Endpoints: []busbip.EndpointDesc{
					{Number: 3, Direction: busbip.DirOut, MaxPacketSize: 64},
					{Number: 4, Direction: busbip.DirIn, MaxPacketSize: 64},
				},
			},
		},
		Handler: loopback.NewHandler(),
	}
}

func massStorageConfig() busbip.DeviceConfig {
	backend := msc.NewMemoryBackend(10 * 1024 * 1024)
	handler := msc.NewMassStorageHandler(backend)
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5681,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Raw Gadget Disk",
		SerialNumber: "RGMSC001",
		Interfaces:   handler.InterfaceDescriptors(),
		Handler:      handler,
	}
}

func TestIntegrationLoopbackBulk(t *testing.T) {
	run, _ := startRawDevice(t, loopbackConfig())

	dev := usbtest.OpenUSBDevice(t, 0x1234, 0x5680, 10*time.Second)
	defer dev.Close()
	if err, done := run.peek(); done {
		t.Fatalf("Run returned early: %v", err)
	}

	dev.ClaimInterface(t, 0)
	epOut := dev.FindOutEndpoint(t, 0)
	epIn := dev.FindInEndpoint(t, 0)

	t.Run("Small", func(t *testing.T) {
		msg := []byte("Hello from raw-gadget loopback!")
		n := dev.BulkWrite(t, 0, epOut, append([]byte(nil), msg...))
		if n != len(msg) {
			t.Fatalf("bulk OUT: wrote %d, want %d", n, len(msg))
		}
		buf := make([]byte, 64)
		n = dev.BulkRead(t, 0, epIn, buf)
		if !bytes.Equal(buf[:n], msg) {
			t.Fatalf("loopback mismatch: got %q, want %q", buf[:n], msg)
		}
	})

	t.Run("Large", func(t *testing.T) {
		data := make([]byte, 4096)
		for i := range data {
			data[i] = byte(i % 256)
		}
		n := dev.BulkWrite(t, 0, epOut, data)
		if n != len(data) {
			t.Fatalf("bulk OUT: wrote %d, want %d", n, len(data))
		}
		buf := make([]byte, 4096)
		n = dev.BulkRead(t, 0, epIn, buf)
		if n != len(data) {
			t.Fatalf("bulk IN: read %d, want %d", n, len(data))
		}
		if !bytes.Equal(buf[:n], data) {
			t.Fatal("large loopback data mismatch")
		}
	})
}

func TestIntegrationMassStorageIO(t *testing.T) {
	startRawDevice(t, massStorageConfig())

	blockDev := usbtest.FindBlockDevice(t, 15*time.Second)
	t.Logf("found block device at %s", blockDev)
	time.Sleep(2 * time.Second)

	f, err := os.OpenFile(blockDev, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open block device: %v", err)
	}
	defer f.Close()

	writeBuf := make([]byte, 4096)
	for i := range writeBuf {
		writeBuf[i] = byte((i * 17) % 251)
	}
	offset := int64(8 * 512) // leave the first sectors alone
	n, err := f.WriteAt(writeBuf, offset)
	if err != nil {
		t.Fatalf("write block device: %v", err)
	}
	if n != len(writeBuf) {
		t.Fatalf("write block device: wrote %d, want %d", n, len(writeBuf))
	}

	if err := f.Sync(); err != nil {
		t.Fatalf("sync block device: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close block device: %v", err)
	}

	f, err = os.Open(blockDev)
	if err != nil {
		t.Fatalf("reopen block device: %v", err)
	}
	defer f.Close()

	readBack := make([]byte, len(writeBuf))
	n, err = f.ReadAt(readBack, offset)
	if err != nil {
		t.Fatalf("read block device: %v", err)
	}
	if n != len(readBack) {
		t.Fatalf("read block device: read %d, want %d", n, len(readBack))
	}
	if !bytes.Equal(readBack, writeBuf) {
		t.Fatal("block device content mismatch")
	}
}

func TestIntegrationMassStorageFilesystem(t *testing.T) {
	usbtest.SkipIfNoMkfs(t)

	mkfs := usbtest.FindSystemCommand("mkfs.vfat")
	mount := usbtest.FindSystemCommand("mount")
	umount := usbtest.FindSystemCommand("umount")
	syncCmd := usbtest.FindSystemCommand("sync")

	startRawDevice(t, massStorageConfig())

	blockDev := usbtest.FindBlockDevice(t, 15*time.Second)
	t.Logf("found block device at %s", blockDev)

	out, err := exec.Command(mkfs, blockDev).CombinedOutput()
	if err != nil {
		t.Fatalf("mkfs.vfat: %v\n%s", err, out)
	}

	mountDir := t.TempDir()
	out, err = exec.Command(mount, blockDev, mountDir).CombinedOutput()
	if err != nil {
		t.Fatalf("mount: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command(umount, "-f", mountDir).Run()
	})

	testContent := "Hello from raw-gadget mass storage filesystem test!\n"
	testFile := filepath.Join(mountDir, "test.txt")
	if err := os.WriteFile(testFile, []byte(testContent), 0644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	_ = exec.Command(syncCmd).Run()
	out, err = exec.Command(umount, mountDir).CombinedOutput()
	if err != nil {
		t.Fatalf("umount: %v\n%s", err, out)
	}

	out, err = exec.Command(mount, "-o", "ro", blockDev, mountDir).CombinedOutput()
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

func TestIntegrationKeyboardHidraw(t *testing.T) {
	handler := hid.NewKeyboardHandler()
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5683,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Raw Gadget Keyboard",
		SerialNumber: "RGKBD001",
		Interfaces:   handler.InterfaceDescriptors(),
		Handler:      handler,
	}

	run, _ := startRawDevice(t, cfg)
	hidDev := waitForHidrawOrError(t, run, 0x1234, 0x5683, 20*time.Second)
	t.Logf("found hidraw device at %s", hidDev)

	f, err := os.OpenFile(hidDev, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open %s: %v", hidDev, err)
	}
	defer f.Close()

	drainHidReports(f, 8)
	handler.TypeKey(hid.KeyA, hid.ModLeftShift)

	report := readHidReport(t, f, 8)
	if report[0] != hid.ModLeftShift {
		t.Fatalf("modifier = 0x%02x, want 0x%02x", report[0], hid.ModLeftShift)
	}
	if report[2] != hid.KeyA {
		t.Fatalf("key = 0x%02x, want 0x%02x", report[2], hid.KeyA)
	}

	handler.TypeKey(hid.KeyNone, 0)
	report = readHidReport(t, f, 8)
	for i := range report {
		if report[i] != 0 {
			t.Fatalf("release report[%d] = 0x%02x, want 0", i, report[i])
		}
	}
}

func TestIntegrationMouseHidraw(t *testing.T) {
	handler := hid.NewMouseHandler()
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5684,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Raw Gadget Mouse",
		SerialNumber: "RGMOU001",
		Interfaces:   handler.InterfaceDescriptors(),
		Handler:      handler,
	}

	run, _ := startRawDevice(t, cfg)
	hidDev := waitForHidrawOrError(t, run, 0x1234, 0x5684, 20*time.Second)
	t.Logf("found hidraw device at %s", hidDev)

	f, err := os.OpenFile(hidDev, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open %s: %v", hidDev, err)
	}
	defer f.Close()

	drainHidReports(f, 4)
	handler.PressButton(hid.ButtonLeft)
	handler.Move(10, -5)
	report := readHidReport(t, f, 4)
	if report[0] != hid.ButtonLeft || int8(report[1]) != 10 || int8(report[2]) != -5 {
		t.Fatalf("mouse report = %v, want [1 10 251 0]-style left-click move", report)
	}

	handler.ReleaseAll()
	report = readHidReport(t, f, 4)
	if report[0] != 0 {
		t.Fatalf("mouse release buttons = %d, want 0", report[0])
	}
}

func TestIntegrationACMReadWrite(t *testing.T) {
	usbtest.SkipIfNoCDCACM(t)
	stty := usbtest.FindSystemCommand("stty")

	handler := cdc.NewACMHandler()
	cfg := busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x5685,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Raw Gadget Serial",
		SerialNumber:           "RGACM001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}

	startRawDevice(t, cfg)

	hostDev := usbtest.FindTTYDevice(t, 0x1234, 0x5685, 10*time.Second)
	t.Logf("host-side device: %s", hostDev)
	_ = exec.Command(stty, "-F", hostDev, "115200", "raw", "-echo").Run()

	hostFile, err := os.OpenFile(hostDev, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open host device: %v", err)
	}
	defer hostFile.Close()
	time.Sleep(500 * time.Millisecond)

	t.Run("DeviceToHost", func(t *testing.T) {
		msg := []byte("hello from raw-gadget acm")
		if _, err := handler.Write(msg); err != nil {
			t.Fatalf("handler.Write: %v", err)
		}
		buf := make([]byte, 256)
		hostFile.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := hostFile.Read(buf)
		if err != nil {
			t.Fatalf("host read: %v", err)
		}
		if !bytes.Equal(buf[:n], msg) {
			t.Fatalf("host received %q, want %q", buf[:n], msg)
		}
	})

	t.Run("HostToDevice", func(t *testing.T) {
		msg := []byte("hello from host")
		if _, err := hostFile.Write(msg); err != nil {
			t.Fatalf("host write: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if handler.Available() > 0 {
				if got := handler.ReadAll(); !bytes.Equal(got, msg) {
					t.Fatalf("device received %q, want %q", got, msg)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("timed out waiting for device to receive ACM data")
	})
}

func TestIntegrationECM(t *testing.T) {
	usbtest.SkipIfNoCDCEther(t)
	ip := usbtest.FindSystemCommand("ip")

	handler := cdc.NewECMHandler()
	cfg := busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x5686,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Raw Gadget Ethernet",
		SerialNumber:           "RGECM001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		ExtraStrings:           handler.ExtraStrings(),
		Handler:                handler,
	}

	startRawDevice(t, cfg)

	hostIf := usbtest.FindNetDevice(t, 0x1234, 0x5686, 10*time.Second)
	t.Logf("host-side interface: %s", hostIf)

	for _, iface := range []string{"all", hostIf} {
		_ = os.WriteFile(fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/rp_filter", iface), []byte("0"), 0644)
		_ = os.WriteFile(fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/accept_local", iface), []byte("1"), 0644)
	}

	_ = exec.Command(ip, "addr", "flush", "dev", hostIf).Run()
	if out, err := exec.Command(ip, "addr", "add", "10.99.1.2/24", "dev", hostIf).CombinedOutput(); err != nil {
		t.Fatalf("ip addr add host: %v: %s", err, out)
	}
	if out, err := exec.Command(ip, "link", "set", hostIf, "up").CombinedOutput(); err != nil {
		t.Fatalf("ip link set host up: %v: %s", err, out)
	}
	time.Sleep(2 * time.Second)

	if pf := handler.PacketFilter(); pf == 0 {
		t.Fatalf("expected non-zero ECM packet filter after host driver bind")
	}
}

func TestIntegrationWebcamVideoDevice(t *testing.T) {
	handler := uvc.NewWebcamHandler(160, 120, 5)
	ifaces := handler.InterfaceDescriptors()
	ifaces[1].AlternateSettings[0].Endpoints[0].TransferType = busbip.TransferBulk
	ifaces[1].AlternateSettings[0].Endpoints[0].MaxPacketSize = 64
	handler.MaxPacketSize = 64
	cfg := busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              0x5687,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Raw Gadget Webcam",
		SerialNumber:           "RGUVC001",
		Interfaces:             ifaces,
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}

	startRawDevice(t, cfg)

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x5687, 15*time.Second)
	t.Logf("found video device at %s", videoDev)
}

func drainHidReports(f *os.File, size int) {
	buf := make([]byte, size)
	for {
		_ = f.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := f.Read(buf); err != nil {
			return
		}
	}
}

func readHidReport(t *testing.T, f *os.File, size int) []byte {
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

// TestIntegrationSpeakerBulkWrite exercises the speaker handler over raw-gadget
// by writing audio data directly via gousb. The endpoint is forced to bulk
// because dummy_hcd does not support isochronous transfers.
func TestIntegrationSpeakerBulkWrite(t *testing.T) {
	runSpeakerBulkWrite(t, busbip.SpeedFull, 0x5688)
}

// runSpeakerBulkWrite runs the speaker bulk write test with the device
// emulated at the given speed and product ID.
func runSpeakerBulkWrite(t *testing.T, speed busbip.Speed, pid uint16) {
	var mu sync.Mutex
	var totalBytes int
	handler := audio.NewSpeakerHandler(48000, 16, 1)
	handler.OnAudio = func(samples []byte) {
		mu.Lock()
		totalBytes += len(samples)
		mu.Unlock()
	}

	ifaces := handler.InterfaceDescriptors()
	ifaces[1].AlternateSettings[0].Endpoints[0].TransferType = busbip.TransferBulk
	ifaces[1].AlternateSettings[0].Endpoints[0].MaxPacketSize = 64

	cfg := busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              pid,
		MaxSpeed:               speed,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Raw Gadget Speaker",
		SerialNumber:           "RGSPK001",
		Interfaces:             ifaces,
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}

	startRawDevice(t, cfg)
	if speed == busbip.SpeedHigh {
		usbtest.RequireHighSpeed(t, 0x1234, pid, 15*time.Second)
	}

	dev := usbtest.OpenUSBDevice(t, 0x1234, pid, 10*time.Second)
	defer dev.Close()

	// Claim audio streaming interface (1) with alt setting 1 to activate
	// the endpoint.
	dev.ClaimInterfaceAlt(t, 1, 1)
	epNum := dev.FindOutEndpoint(t, 1)

	// Write several packets of PCM silence (48 kHz, 16-bit, mono).
	packet := make([]byte, 64)
	for i := 0; i < 50; i++ {
		dev.BulkWrite(t, 1, epNum, packet)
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

// TestIntegrationMicrophoneBulkRead exercises the microphone handler over
// raw-gadget by reading audio data directly via gousb. The endpoint is forced
// to bulk because dummy_hcd does not support isochronous transfers. Bulk is
// lossless, so the counter source must arrive without a single break.
func TestIntegrationMicrophoneBulkRead(t *testing.T) {
	runMicrophoneBulkRead(t, busbip.SpeedFull, 0x568A)
}

// runMicrophoneBulkRead runs the microphone bulk read test with the device
// emulated at the given speed and product ID.
func runMicrophoneBulkRead(t *testing.T, speed busbip.Speed, pid uint16) {
	handler := audio.NewMicrophoneHandler(48000, 16, 1)
	handler.Source = &usbtest.CounterSource{}

	ifaces := handler.InterfaceDescriptors()
	ifaces[1].AlternateSettings[0].Endpoints[0].TransferType = busbip.TransferBulk
	ifaces[1].AlternateSettings[0].Endpoints[0].MaxPacketSize = 64

	cfg := busbip.DeviceConfig{
		VendorID:               0x1234,
		ProductID:              pid,
		MaxSpeed:               speed,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Raw Gadget Microphone",
		SerialNumber:           "RGMIC001",
		Interfaces:             ifaces,
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}

	startRawDevice(t, cfg)
	if speed == busbip.SpeedHigh {
		usbtest.RequireHighSpeed(t, 0x1234, pid, 15*time.Second)
	}

	dev := usbtest.OpenUSBDevice(t, 0x1234, pid, 10*time.Second)
	defer dev.Close()

	// Claim audio streaming interface (1) with alt setting 1 to activate
	// the endpoint.
	dev.ClaimInterfaceAlt(t, 1, 1)
	epNum := dev.FindInEndpoint(t, 1)

	// Each handler packet is 96 bytes (1 ms at 48 kHz, 16-bit mono). At full
	// speed it is sent as a 64-byte packet followed by a short 32-byte one;
	// at high speed the endpoint is bumped to 512 bytes and it is a single
	// short packet.
	var pcm []byte
	for i := 0; i < 50; i++ {
		buf := make([]byte, 96)
		n := dev.BulkRead(t, 1, epNum, buf)
		if n != 96 {
			t.Fatalf("read %d: got %d bytes, want 96", i, n)
		}
		pcm = append(pcm, buf[:n]...)
	}

	if breaks := usbtest.CounterBreaks(pcm); breaks != 0 {
		t.Fatalf("%d breaks in sample sequence", breaks)
	}
	t.Logf("read %d bytes of audio data", len(pcm))
}
