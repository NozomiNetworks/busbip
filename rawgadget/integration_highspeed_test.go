//go:build linux

package rawgadget

import (
	"bytes"
	"os"
	"syscall"
	"testing"
	"time"

	"busbip"
	"busbip/handlers/hid"
	"busbip/internal/usbtest"
)

// highSpeed returns a copy of cfg switched to USB 2.0 high speed with the given
// vendor/product IDs, so high-speed tests do not collide with their full-speed
// counterparts in sysfs.
func highSpeed(cfg busbip.DeviceConfig, vid, pid uint16) busbip.DeviceConfig {
	cfg.MaxSpeed = busbip.SpeedHigh
	cfg.VendorID = vid
	cfg.ProductID = pid
	return cfg
}

// TestIntegrationHighSpeedLoopbackBulk exercises a bulk handler at high speed.
// It confirms the device enumerates at 480 Mbit/s and that the data path works
// with a payload larger than a full-speed packet, which only succeeds if the
// library auto-bumped the bulk endpoints to the high-speed 512-byte max packet.
func TestIntegrationHighSpeedLoopbackBulk(t *testing.T) {
	const vid, pid = 0x1234, 0x56a0
	run, _ := startRawDevice(t, highSpeed(loopbackConfig(), vid, pid))

	usbtest.RequireHighSpeed(t, vid, pid, 15*time.Second)

	dev := usbtest.OpenUSBDevice(t, vid, pid, 10*time.Second)
	defer dev.Close()
	if err, done := run.peek(); done {
		t.Fatalf("Run returned early: %v", err)
	}

	dev.ClaimInterface(t, 0)
	epOut := dev.FindOutEndpoint(t, 0)
	epIn := dev.FindInEndpoint(t, 0)

	// 200 bytes spans multiple full-speed packets but fits a single 512-byte
	// high-speed packet.
	msg := make([]byte, 200)
	for i := range msg {
		msg[i] = byte((i * 7) % 251)
	}
	if n := dev.BulkWrite(t, 0, epOut, append([]byte(nil), msg...)); n != len(msg) {
		t.Fatalf("bulk write wrote %d, want %d", n, len(msg))
	}

	buf := make([]byte, len(msg))
	n := dev.BulkRead(t, 0, epIn, buf)
	if !bytes.Equal(buf[:n], msg) {
		t.Fatalf("loopback mismatch: got %d bytes", n)
	}
}

// TestIntegrationHighSpeedKeyboard exercises an interrupt handler at high speed:
// the device must enumerate at 480 Mbit/s and still deliver HID reports (the
// interrupt endpoint's bInterval is re-encoded for high speed).
func TestIntegrationHighSpeedKeyboard(t *testing.T) {
	const vid, pid = 0x1234, 0x56a1
	handler := hid.NewKeyboardHandler()
	cfg := highSpeed(busbip.DeviceConfig{
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Raw Gadget HS Keyboard",
		SerialNumber: "RGKBDHS001",
		Interfaces:   handler.InterfaceDescriptors(),
		Handler:      handler,
	}, vid, pid)

	run, _ := startRawDevice(t, cfg)
	hidDev := waitForHidrawOrError(t, run, vid, pid, 20*time.Second)
	usbtest.RequireHighSpeed(t, vid, pid, 15*time.Second)

	f, err := os.OpenFile(hidDev, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open %s: %v", hidDev, err)
	}
	defer f.Close()

	drainHidReports(f, 8)
	handler.TypeKey(hid.KeyA, hid.ModLeftShift)
	report := readHidReport(t, f, 8)
	if report[0] != hid.ModLeftShift || report[2] != hid.KeyA {
		t.Fatalf("HID report = %v, want shift+A", report)
	}
}

// TestIntegrationHighSpeedMassStorage exercises a class handler (mass storage)
// at high speed end to end: enumeration at 480 Mbit/s plus a block-device
// read/write round trip over the 512-byte bulk endpoints.
func TestIntegrationHighSpeedMassStorage(t *testing.T) {
	const vid, pid = 0x1234, 0x56a2
	startRawDevice(t, highSpeed(massStorageConfig(), vid, pid))

	usbtest.RequireHighSpeed(t, vid, pid, 15*time.Second)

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
		writeBuf[i] = byte((i * 13) % 251)
	}
	offset := int64(8 * 512)
	if _, err := f.WriteAt(writeBuf, offset); err != nil {
		t.Fatalf("write block device: %v", err)
	}
	if err := f.Sync(); err != nil {
		t.Fatalf("sync block device: %v", err)
	}

	readBack := make([]byte, len(writeBuf))
	if _, err := f.ReadAt(readBack, offset); err != nil {
		t.Fatalf("read block device: %v", err)
	}
	if !bytes.Equal(readBack, writeBuf) {
		t.Fatal("block device content mismatch at high speed")
	}
}

// TestIntegrationHighSpeedSpeakerBulkWrite runs the speaker bulk write test at
// high speed. dummy_hcd has no isochronous support, so like the full-speed
// test this uses a bulk endpoint (auto-bumped to 512 bytes); it covers
// high-speed enumeration of the audio descriptors and the OUT data path.
func TestIntegrationHighSpeedSpeakerBulkWrite(t *testing.T) {
	runSpeakerBulkWrite(t, busbip.SpeedHigh, 0x56a3)
}

// TestIntegrationHighSpeedMicrophoneBulkRead runs the microphone bulk read
// test at high speed, covering enumeration and the lossless IN data path.
func TestIntegrationHighSpeedMicrophoneBulkRead(t *testing.T) {
	runMicrophoneBulkRead(t, busbip.SpeedHigh, 0x56a4)
}
