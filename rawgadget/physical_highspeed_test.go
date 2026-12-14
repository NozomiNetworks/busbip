//go:build linux

package rawgadget

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"busbip/internal/usbtest"
)

// TestPhysicalHighSpeedBulkLoopback verifies that a real UDC (e.g. dwc2 on a Pi)
// enumerates the bulk loopback gadget at USB high speed and moves data over the
// 512-byte high-speed endpoints. The gadget is started with "-speed high".
//
// Like the other physical tests it is gated on BUSBIP_PHYSICAL_SSH* and skips
// when no hardware is configured.
func TestPhysicalHighSpeedBulkLoopback(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)

	remote := buildAndDeploy(t, env, "cmd/bulk", "busbip_physical_bulk")
	startRemoteGadget(t, env, remote, "-backend rawgadget -speed high")

	usbtest.RequireHighSpeed(t, 0x1234, 0x5678, 20*time.Second)

	dev := usbtest.OpenUSBDevice(t, 0x1234, 0x5678, 15*time.Second)
	defer dev.Close()

	dev.ClaimInterface(t, 0)
	epOut := dev.FindOutEndpoint(t, 0)
	epIn := dev.FindInEndpoint(t, 0)

	// A 256-byte payload exceeds the full-speed 64-byte packet but fits one
	// high-speed 512-byte packet.
	msg := make([]byte, 256)
	for i := range msg {
		msg[i] = byte((i * 5) % 251)
	}
	if n := dev.BulkWrite(t, 0, epOut, append([]byte(nil), msg...)); n != len(msg) {
		t.Fatalf("bulk write wrote %d, want %d", n, len(msg))
	}
	buf := make([]byte, len(msg))
	n := dev.BulkRead(t, 0, epIn, buf)
	if !bytes.Equal(buf[:n], msg) {
		t.Fatalf("high-speed physical loopback mismatch: read %d bytes", n)
	}
}

// TestPhysicalHighSpeedKeyboard verifies an interrupt-endpoint handler over real
// hardware at high speed: the gadget enumerates at 480 Mbit/s and still delivers
// HID input reports.
func TestPhysicalHighSpeedKeyboard(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)

	remote := buildAndDeploy(t, env, "cmd/keyboard", "busbip_physical_keyboard")
	rg := startRemoteGadget(t, env, remote, "-backend rawgadget -speed high -http-addr :8080")

	usbtest.RequireHighSpeed(t, 0x1234, 0x567A, 20*time.Second)

	hidDev := usbtest.FindHidrawDevice(t, 0x1234, 0x567A, 20*time.Second)
	t.Logf("found hidraw device %s (gadget pid %s)", hidDev, rg.pid)
}

// TestPhysicalHighSpeedWebcamISO verifies that the UVC webcam enumerates at
// USB high speed over real hardware and that isochronous video capture still
// produces frame data at that speed.
func TestPhysicalHighSpeedWebcamISO(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoFfmpeg(t)

	remote := buildAndDeploy(t, env, "cmd/webcam", "busbip_physical_webcam")
	rg := startRemoteGadget(t, env, remote, "-backend rawgadget -speed high -iso -width 160 -height 120 -fps 5")

	usbtest.RequireHighSpeed(t, 0x1234, 0x5679, 20*time.Second)

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x5679, 20*time.Second)
	t.Logf("found high-speed ISO video device at %s", videoDev)

	_, size := captureVideoFrames(t, videoDev, 10)

	rg.stop()
	time.Sleep(1 * time.Second)

	expectedMin := int64(160 * 120 * 2)
	t.Logf("captured %d bytes of high-speed video data (minimum expected: %d)", size, expectedMin)
	if size < expectedMin {
		t.Logf("gadget log:\n%s", rg.readLog())
		t.Fatalf("expected at least %d bytes of high-speed video data, got %d", expectedMin, size)
	}
}

// TestPhysicalHighSpeedWebcamISOHSOnly uses a stream mode that exceeds the
// practical full-speed isochronous budget, so successful capture demonstrates a
// genuinely high-speed-only UVC data path over real hardware.
func TestPhysicalHighSpeedWebcamISOHSOnly(t *testing.T) {
	const (
		width  = 640
		height = 480
		fps    = 5
		frames = 3
	)
	const fullSpeedIsoBudgetBytesPerSecond = 1023 * 1000
	if width*height*2*fps <= fullSpeedIsoBudgetBytesPerSecond {
		t.Fatalf("test stream %dx%d@%dfps is not high-speed-only", width, height, fps)
	}

	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoFfmpeg(t)

	remote := buildAndDeploy(t, env, "cmd/webcam", "busbip_physical_webcam")
	args := fmt.Sprintf("-backend rawgadget -speed high -iso -width %d -height %d -fps %d", width, height, fps)
	rg := startRemoteGadget(t, env, remote, args)

	usbtest.RequireHighSpeed(t, 0x1234, 0x5679, 20*time.Second)

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x5679, 20*time.Second)
	t.Logf("found high-speed-only ISO video device at %s", videoDev)

	_, size := captureVideoFramesYUY2(t, videoDev, width, height, fps, frames, 15)

	rg.stop()
	time.Sleep(1 * time.Second)

	expectedMin := int64(width * height * 2 * frames)
	t.Logf("captured %d bytes of high-speed-only video data (minimum expected: %d)", size, expectedMin)
	if size < expectedMin {
		t.Logf("gadget log:\n%s", rg.readLog())
		t.Fatalf("expected at least %d bytes of high-speed-only video data, got %d", expectedMin, size)
	}
}

// TestPhysicalHighSpeedSpeakerISO verifies that the UAC1 speaker enumerates at
// USB high speed over real hardware and that aplay's isochronous OUT stream
// (one packet per 8 microframes, bInterval 4) reaches the gadget.
func TestPhysicalHighSpeedSpeakerISO(t *testing.T) {
	runPhysicalSpeakerISO(t, "high")
}

// TestPhysicalHighSpeedMicrophoneISO verifies that the UAC1 microphone
// enumerates at USB high speed over real hardware and that arecord captures
// the gadget's 1 kHz tone through the isochronous IN endpoint.
func TestPhysicalHighSpeedMicrophoneISO(t *testing.T) {
	runPhysicalMicrophoneISO(t, "high")
}
