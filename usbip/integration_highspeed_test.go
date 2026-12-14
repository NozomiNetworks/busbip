//go:build linux

package usbip_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"busbip"
	"busbip/handlers/uvc"
	"busbip/internal/usbtest"
)

func highSpeedWebcamConfig(vid, pid uint16, width, height, fps int) busbip.DeviceConfig {
	handler := uvc.NewWebcamHandler(width, height, fps)
	return busbip.DeviceConfig{
		VendorID:               vid,
		ProductID:              pid,
		MaxSpeed:               busbip.SpeedHigh,
		BcdDevice:              0x0100,
		DeviceClass:            0xEF,
		DeviceSubClass:         0x02,
		DeviceProtocol:         0x01,
		Manufacturer:           "BusBip",
		Product:                "Virtual HS Webcam",
		SerialNumber:           "HSUVC001",
		Interfaces:             handler.InterfaceDescriptors(),
		ConfigExtraDescriptors: handler.ConfigDescriptors(),
		Handler:                handler,
	}
}

func captureVideoFramesYUY2(t *testing.T, videoDev string, width, height, fps, frames, captureSecs int) int64 {
	t.Helper()
	outFile := filepath.Join(t.TempDir(), "capture.raw")
	ffmpeg := usbtest.FindSystemCommand("ffmpeg")
	timeout := usbtest.FindSystemCommand("timeout")
	cmd := exec.Command(timeout, strconv.Itoa(captureSecs),
		ffmpeg, "-y",
		"-f", "v4l2",
		"-input_format", "yuyv422",
		"-video_size", fmt.Sprintf("%dx%d", width, height),
		"-framerate", strconv.Itoa(fps),
		"-i", videoDev,
		"-frames:v", strconv.Itoa(frames),
		"-f", "rawvideo",
		outFile,
	)
	out, err := cmd.CombinedOutput()
	t.Logf("ffmpeg output: %s", out)
	if err != nil {
		t.Logf("ffmpeg exited with: %v (checking captured data)", err)
	}

	info, statErr := os.Stat(outFile)
	if statErr != nil {
		t.Fatalf("stat capture output: %v", statErr)
	}
	return info.Size()
}

// TestIntegrationHighSpeedLoopback attaches the loopback device over USB/IP at
// high speed and confirms vhci-hcd enumerates it at 480 Mbit/s and that the bulk
// data path works with the high-speed 512-byte endpoints.
func TestIntegrationHighSpeedLoopback(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)

	const vid, pid = 0x1234, 0x56b0
	cfg := loopbackConfig()
	cfg.MaxSpeed = busbip.SpeedHigh
	cfg.VendorID = vid
	cfg.ProductID = pid

	addr := startServer(t, cfg)
	usbipAttach(t, addr)

	usbtest.RequireHighSpeed(t, vid, pid, 15*time.Second)

	dev := usbtest.OpenUSBDevice(t, vid, pid, 10*time.Second)
	defer dev.Close()
	dev.ClaimInterface(t, 0)

	data := make([]byte, 1024)
	for i := range data {
		data[i] = byte((i * 11) % 251)
	}
	if n := dev.BulkWrite(t, 0, 1, data); n != len(data) {
		t.Fatalf("bulk OUT wrote %d, want %d", n, len(data))
	}
	recv := make([]byte, len(data))
	n := dev.BulkRead(t, 0, 2, recv)
	if !bytes.Equal(recv[:n], data) {
		t.Fatalf("high-speed loopback mismatch: read %d bytes", n)
	}
}

// TestIntegrationHighSpeedWebcamISOCapture attaches a UVC webcam over USB/IP
// at high speed, verifies 480 Mbit/s enumeration, and captures a few frames to
// confirm that the isochronous video path still carries payload data.
func TestIntegrationHighSpeedWebcamISOCapture(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoFfmpeg(t)

	const vid, pid = 0x1234, 0x56b1
	addr := startServer(t, highSpeedWebcamConfig(vid, pid, 160, 120, 5))
	usbipAttach(t, addr)

	usbtest.RequireHighSpeed(t, vid, pid, 15*time.Second)

	videoDev := usbtest.FindVideoDevice(t, vid, pid, 15*time.Second)
	t.Logf("found high-speed video device at %s", videoDev)
	time.Sleep(500 * time.Millisecond)

	size := captureVideoFramesYUY2(t, videoDev, 160, 120, 5, 5, 15)
	expectedMin := int64(160 * 120 * 2)
	if size < expectedMin {
		t.Fatalf("captured %d bytes, want at least %d", size, expectedMin)
	}
	t.Logf("captured %d bytes of high-speed webcam data", size)
}

// TestIntegrationHighSpeedWebcamISOHSOnly uses a UVC mode whose payload rate
// exceeds the practical full-speed isochronous ceiling, so successful capture
// confirms a genuinely high-speed-only streaming path over USB/IP.
func TestIntegrationHighSpeedWebcamISOHSOnly(t *testing.T) {
	usbtest.SkipIfNotRoot(t)
	skipIfNoUsbip(t)
	skipIfNoVhciHcd(t)
	usbtest.SkipIfNoFfmpeg(t)

	const (
		vid    = 0x1234
		pid    = 0x56b2
		width  = 640
		height = 480
		fps    = 5
		frames = 3
	)
	const fullSpeedIsoBudgetBytesPerSecond = 1023 * 1000
	if width*height*2*fps <= fullSpeedIsoBudgetBytesPerSecond {
		t.Fatalf("test stream %dx%d@%dfps is not high-speed-only", width, height, fps)
	}

	addr := startServer(t, highSpeedWebcamConfig(vid, pid, width, height, fps))
	usbipAttach(t, addr)

	usbtest.RequireHighSpeed(t, vid, pid, 15*time.Second)

	videoDev := usbtest.FindVideoDevice(t, vid, pid, 15*time.Second)
	t.Logf("found high-speed-only video device at %s", videoDev)
	time.Sleep(500 * time.Millisecond)

	size := captureVideoFramesYUY2(t, videoDev, width, height, fps, frames, 20)
	expectedMin := int64(width * height * 2 * frames)
	if size < expectedMin {
		t.Fatalf("captured %d bytes, want at least %d", size, expectedMin)
	}
	t.Logf("captured %d bytes of high-speed-only webcam data", size)
}

// TestIntegrationHighSpeedSpeakerIsoWrite runs the speaker isochronous write
// test at high speed. The endpoint keeps a 1 ms period (bInterval 4), so the
// host still sends one 96-byte packet per millisecond.
func TestIntegrationHighSpeedSpeakerIsoWrite(t *testing.T) {
	runSpeakerIsoWrite(t, busbip.SpeedHigh, 0x56b3)
}

// TestIntegrationHighSpeedMicrophoneIsoRead runs the microphone isochronous
// read test at high speed: packets must arrive in order with no lost samples.
func TestIntegrationHighSpeedMicrophoneIsoRead(t *testing.T) {
	runMicrophoneIsoRead(t, busbip.SpeedHigh, 0x56b4)
}

// TestIntegrationHighSpeedMicrophoneArecord records from the microphone
// through ALSA at high speed, exercising snd-usb-audio's high-speed
// (bInterval 4) capture path and the microframe-based iso pacing.
func TestIntegrationHighSpeedMicrophoneArecord(t *testing.T) {
	runMicrophoneArecord(t, busbip.SpeedHigh, 0x56b4)
}
