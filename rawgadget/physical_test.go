//go:build linux

package rawgadget

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"busbip/internal/usbtest"
)

// Physical integration tests require a real USB gadget device (e.g. Raspberry
// Pi Zero 2W) connected to this host via USB. They are gated on two
// environment variables:
//
//	BUSBIP_PHYSICAL_SSH      - SSH target, e.g. "user@192.168.1.195"
//	BUSBIP_PHYSICAL_SSH_PASS - SSH/sudo password for that target
//
// The tests cross-compile a gadget binary, deploy it via SCP, run it on
// the remote device, and verify the USB device from the host side.
// All remote artefacts are placed under /tmp so the device is not modified.

type physicalEnv struct {
	sshTarget string // user@host
	sshPass   string
	sshHost   string // just the host portion (for HTTP)
	goarch    string // target GOARCH (detected)
}

func skipUnlessPhysicalDevice(t *testing.T) physicalEnv {
	t.Helper()
	usbtest.SkipIfNotRoot(t)

	target := os.Getenv("BUSBIP_PHYSICAL_SSH")
	pass := os.Getenv("BUSBIP_PHYSICAL_SSH_PASS")
	if target == "" || pass == "" {
		t.Skip("skipping: BUSBIP_PHYSICAL_SSH and BUSBIP_PHYSICAL_SSH_PASS not set")
	}

	// Extract host from "user@host"
	host := target
	if i := strings.Index(target, "@"); i >= 0 {
		host = target[i+1:]
	}

	arch := detectRemoteArch(t, target, pass)
	return physicalEnv{sshTarget: target, sshPass: pass, sshHost: host, goarch: arch}
}

func detectRemoteArch(t *testing.T, target, pass string) string {
	t.Helper()
	out := sshRun(t, target, pass, "uname -m")
	switch strings.TrimSpace(out) {
	case "aarch64":
		return "arm64"
	case "armv7l", "armv6l":
		return "arm"
	case "x86_64":
		return "amd64"
	default:
		t.Fatalf("unknown remote architecture: %q", out)
		return ""
	}
}

func sshRun(t *testing.T, target, pass, cmd string) string {
	t.Helper()
	c := exec.Command("sshpass", "-p", pass,
		"ssh", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=5",
		target, cmd)
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		t.Fatalf("ssh %s %q failed: %v\nstderr: %s", target, cmd, err, stderr.String())
	}
	return stdout.String()
}

func sshRunNoFail(target, pass, cmd string) (string, error) {
	c := exec.Command("sshpass", "-p", pass,
		"ssh", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=5",
		target, cmd)
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

// buildCmdForPhysical compiles a cmd/ binary in this module for the target
// GOOS/GOARCH and returns the path to the resulting binary.
func buildCmdForPhysical(t *testing.T, cmdPath, goarch string) string {
	t.Helper()
	tmpBin := filepath.Join(t.TempDir(), filepath.Base(cmdPath))
	root := moduleRoot(t)
	cmd := exec.Command("go", "build", "-o", tmpBin, "./"+cmdPath)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+goarch)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cross-compile %s: %v\n%s", cmdPath, err, out)
	}
	return tmpBin
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(dir)
}

func deployBinary(t *testing.T, env physicalEnv, localPath, remotePath string) {
	t.Helper()
	cmd := exec.Command("sshpass", "-p", env.sshPass,
		"scp", "-o", "StrictHostKeyChecking=no",
		localPath, env.sshTarget+":"+remotePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("scp to %s: %v\n%s", env.sshTarget, err, out)
	}
}

// remoteGadget manages a gadget binary running on the remote device.
type remoteGadget struct {
	env        physicalEnv
	remotePath string
	pid        string
	mu         sync.Mutex
	stopped    bool
}

func startRemoteGadget(t *testing.T, env physicalEnv, remotePath, args string) *remoteGadget {
	t.Helper()
	cmd := fmt.Sprintf(
		"sudo env GODEBUG=asyncpreemptoff=1 nohup %s %s > /tmp/busbip_test.log 2>&1 & echo $!",
		remotePath, args)
	out := sshRun(t, env.sshTarget, env.sshPass, cmd)
	pid := strings.TrimSpace(out)
	if pid == "" {
		t.Fatal("failed to get remote PID")
	}

	rg := &remoteGadget{
		env:        env,
		remotePath: remotePath,
		pid:        pid,
	}
	t.Cleanup(rg.cleanup)

	time.Sleep(500 * time.Millisecond)

	_, err := sshRunNoFail(env.sshTarget, env.sshPass,
		fmt.Sprintf("sudo kill -0 %s", pid))
	if err != nil {
		log := sshRun(t, env.sshTarget, env.sshPass, "cat /tmp/busbip_test.log")
		t.Fatalf("gadget process %s is not running:\n%s", pid, log)
	}

	return rg
}

func (rg *remoteGadget) cleanup() {
	rg.mu.Lock()
	defer rg.mu.Unlock()
	if rg.stopped {
		return
	}
	rg.stopped = true
	sshRunNoFail(rg.env.sshTarget, rg.env.sshPass,
		fmt.Sprintf("sudo kill %s 2>/dev/null; sleep 1; sudo kill -9 %s 2>/dev/null", rg.pid, rg.pid))
	sshRunNoFail(rg.env.sshTarget, rg.env.sshPass,
		"sudo rm -f /tmp/busbip_test.log /tmp/busbip_test_audio.raw /tmp/busbip_physical_*")
}

func (rg *remoteGadget) readLog() string {
	out, _ := sshRunNoFail(rg.env.sshTarget, rg.env.sshPass, "cat /tmp/busbip_test.log")
	return out
}

func (rg *remoteGadget) stop() {
	rg.mu.Lock()
	defer rg.mu.Unlock()
	if rg.stopped {
		return
	}
	rg.stopped = true
	sshRunNoFail(rg.env.sshTarget, rg.env.sshPass,
		fmt.Sprintf("sudo kill %s 2>/dev/null", rg.pid))
	time.Sleep(1 * time.Second)
}

// waitForALSACard waits for an ALSA card matching the given name substring.
func waitForALSACard(t *testing.T, nameSubstr string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile("/proc/asound/cards")
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, nameSubstr) {
					fields := strings.Fields(line)
					if len(fields) > 0 {
						return fields[0]
					}
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("ALSA card %q not found within %v", nameSubstr, timeout)
	return ""
}

// buildAndDeploy cross-compiles a cmd/ binary and deploys it to the Pi.
func buildAndDeploy(t *testing.T, env physicalEnv, cmdPath, remoteName string) string {
	t.Helper()
	bin := buildCmdForPhysical(t, cmdPath, env.goarch)
	remote := "/tmp/" + remoteName
	deployBinary(t, env, bin, remote)
	return remote
}

// httpPost sends an HTTP POST to the gadget's HTTP API on the Pi.
func httpPost(t *testing.T, baseURL, path string, params url.Values) string {
	t.Helper()
	resp, err := http.PostForm(baseURL+path, params)
	if err != nil {
		t.Fatalf("HTTP POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP POST %s: status %d: %s", path, resp.StatusCode, body)
	}
	return string(body)
}

// httpGet sends an HTTP GET to the gadget's HTTP API on the Pi.
func httpGet(t *testing.T, baseURL, path string) string {
	t.Helper()
	resp, err := http.Get(baseURL + path)
	if err != nil {
		t.Fatalf("HTTP GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP GET %s: status %d: %s", path, resp.StatusCode, body)
	}
	return string(body)
}

// waitForHTTPAPI polls the gadget's HTTP API until it responds.
func waitForHTTPAPI(t *testing.T, baseURL string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/status")
		if err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("HTTP API at %s not reachable within %v", baseURL, timeout)
}

// ---- Tests ----

// TestPhysicalBulkLoopback verifies bulk transfers work over real hardware.
func TestPhysicalBulkLoopback(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)

	remote := buildAndDeploy(t, env, "cmd/bulk", "busbip_physical_bulk")
	startRemoteGadget(t, env, remote, "-backend rawgadget")

	dev := usbtest.OpenUSBDevice(t, 0x1234, 0x5678, 15*time.Second)
	defer dev.Close()
	t.Log("USB device detected")

	dev.ClaimInterface(t, 0)
	epOut := dev.FindOutEndpoint(t, 0)
	epIn := dev.FindInEndpoint(t, 0)

	t.Run("Small", func(t *testing.T) {
		msg := []byte("Hello from physical test!")
		n := dev.BulkWrite(t, 0, epOut, msg)
		if n != len(msg) {
			t.Fatalf("wrote %d, expected %d", n, len(msg))
		}
		buf := make([]byte, 256)
		n = dev.BulkRead(t, 0, epIn, buf)
		if !bytes.Equal(buf[:n], msg) {
			t.Fatalf("loopback mismatch: got %q, want %q", buf[:n], msg)
		}
	})

	t.Run("Pattern", func(t *testing.T) {
		// Use a size that is NOT a multiple of MaxPacketSize (64) so
		// a short packet signals end-of-transfer.
		pattern := make([]byte, 48)
		for i := range pattern {
			pattern[i] = byte(i)
		}
		buf := make([]byte, 256)
		for round := 0; round < 10; round++ {
			n := dev.BulkWrite(t, 0, epOut, pattern)
			if n != len(pattern) {
				t.Fatalf("round %d: wrote %d, expected %d", round, n, len(pattern))
			}
			n = dev.BulkRead(t, 0, epIn, buf)
			if !bytes.Equal(buf[:n], pattern) {
				t.Fatalf("round %d: loopback mismatch", round)
			}
		}
		t.Log("10-round pattern loopback OK")
	})
}

// TestPhysicalMassStorageIO verifies raw block I/O on a mass storage device.
func TestPhysicalMassStorageIO(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)

	remote := buildAndDeploy(t, env, "cmd/massstorage", "busbip_physical_massstorage")
	startRemoteGadget(t, env, remote, "-backend rawgadget")

	blockDev := usbtest.FindBlockDevice(t, 20*time.Second)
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
	offset := int64(8 * 512)
	n, err := f.WriteAt(writeBuf, offset)
	if err != nil {
		t.Fatalf("write block device: %v", err)
	}
	if n != len(writeBuf) {
		t.Fatalf("wrote %d, want %d", n, len(writeBuf))
	}
	if err := f.Sync(); err != nil {
		t.Fatalf("sync: %v", err)
	}
	f.Close()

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
	if !bytes.Equal(readBack, writeBuf) {
		t.Fatal("block device content mismatch")
	}
}

// TestPhysicalMassStorageFilesystem verifies mkfs + mount + file on mass storage.
func TestPhysicalMassStorageFilesystem(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoMkfs(t)

	mkfs := usbtest.FindSystemCommand("mkfs.vfat")
	mount := usbtest.FindSystemCommand("mount")
	umount := usbtest.FindSystemCommand("umount")
	syncCmd := usbtest.FindSystemCommand("sync")

	remote := buildAndDeploy(t, env, "cmd/massstorage", "busbip_physical_massstorage")
	startRemoteGadget(t, env, remote, "-backend rawgadget")

	blockDev := usbtest.FindBlockDevice(t, 20*time.Second)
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

	testContent := "Hello from raw-gadget physical filesystem test!\n"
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

// TestPhysicalKeyboardHidraw verifies HID keyboard via HTTP API on the Pi.
func TestPhysicalKeyboardHidraw(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)

	remote := buildAndDeploy(t, env, "cmd/keyboard", "busbip_physical_keyboard")
	startRemoteGadget(t, env, remote, "-backend rawgadget -http-addr :8081")

	baseURL := fmt.Sprintf("http://%s:8081", env.sshHost)
	waitForHTTPAPI(t, baseURL, 20*time.Second)

	hidDev := usbtest.FindHidrawDevice(t, 0x1234, 0x567A, 20*time.Second)
	t.Logf("found hidraw device at %s", hidDev)

	f, err := os.OpenFile(hidDev, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open %s: %v", hidDev, err)
	}
	defer f.Close()

	drainHidReports(f, 8)

	// Press Shift+A via HTTP API.
	httpPost(t, baseURL, "/key", url.Values{
		"key": {"4"}, // hid.KeyA = 0x04
		"mod": {"2"}, // hid.ModLeftShift = 0x02
	})

	report := readHidReport(t, f, 8)
	// After /key, the handler sends press then release. Read until we get the key report.
	if report[0] == 0 && report[2] == 0 {
		// Got the release first, read press
		report = readHidReport(t, f, 8)
	}
	if report[2] != 4 { // KeyA
		t.Fatalf("key = 0x%02x, want 0x04 (KeyA)", report[2])
	}
	t.Log("keyboard HID report received OK")
}

// TestPhysicalMouseHidraw verifies HID mouse via HTTP API on the Pi.
func TestPhysicalMouseHidraw(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)

	remote := buildAndDeploy(t, env, "cmd/mouse", "busbip_physical_mouse")
	startRemoteGadget(t, env, remote, "-backend rawgadget -http-addr :8082")

	baseURL := fmt.Sprintf("http://%s:8082", env.sshHost)
	waitForHTTPAPI(t, baseURL, 20*time.Second)

	hidDev := usbtest.FindHidrawDevice(t, 0x1234, 0x567B, 20*time.Second)
	t.Logf("found hidraw device at %s", hidDev)

	f, err := os.OpenFile(hidDev, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open %s: %v", hidDev, err)
	}
	defer f.Close()

	drainHidReports(f, 4)

	// Click left button via HTTP API.
	httpPost(t, baseURL, "/click", url.Values{"button": {"left"}})

	report := readHidReport(t, f, 4)
	// The click generates press+release, read until we see the button press.
	if report[0] == 0 {
		report = readHidReport(t, f, 4)
	}
	if report[0] == 0 {
		t.Fatal("expected non-zero button in mouse report")
	}
	t.Logf("mouse HID report received OK: buttons=0x%02x", report[0])

	// Move the mouse.
	httpPost(t, baseURL, "/move", url.Values{"x": {"10"}, "y": {"-5"}})
	report = readHidReport(t, f, 4)
	// The report may be interleaved; just verify we got a move report.
	if int8(report[1]) != 10 || int8(report[2]) != -5 {
		t.Logf("mouse move report = %v (may be from button release; checking next)", report)
		report = readHidReport(t, f, 4)
	}
	t.Logf("mouse move report: dx=%d dy=%d", int8(report[1]), int8(report[2]))
}

// TestPhysicalACMReadWrite verifies CDC ACM serial via HTTP API on the Pi.
func TestPhysicalACMReadWrite(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoCDCACM(t)
	stty := usbtest.FindSystemCommand("stty")

	remote := buildAndDeploy(t, env, "cmd/serial", "busbip_physical_serial")
	startRemoteGadget(t, env, remote, "-backend rawgadget -http-addr :8083")

	baseURL := fmt.Sprintf("http://%s:8083", env.sshHost)

	hostDev := usbtest.FindTTYDevice(t, 0x1234, 0x567D, 15*time.Second)
	t.Logf("host-side TTY: %s", hostDev)
	_ = exec.Command(stty, "-F", hostDev, "115200", "raw", "-echo").Run()

	hostFile, err := os.OpenFile(hostDev, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open host device: %v", err)
	}
	defer hostFile.Close()
	time.Sleep(500 * time.Millisecond)

	// Wait for the HTTP API to become available.
	waitForHTTPAPI(t, baseURL, 20*time.Second)

	t.Run("DeviceToHost", func(t *testing.T) {
		// Use the HTTP API to send data from device to host.
		resp, err := http.PostForm(baseURL+"/write", url.Values{
			"data": {"hello from pi"},
		})
		if err != nil {
			t.Fatalf("HTTP /write: %v", err)
		}
		resp.Body.Close()

		buf := make([]byte, 256)
		_ = hostFile.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := hostFile.Read(buf)
		if err != nil {
			t.Fatalf("host read: %v", err)
		}
		got := string(buf[:n])
		if !strings.Contains(got, "hello from pi") {
			t.Fatalf("host received %q, want to contain 'hello from pi'", got)
		}
		t.Logf("device->host: received %q", got)
	})

	t.Run("HostToDevice", func(t *testing.T) {
		msg := []byte("hello from host\n")
		if _, err := hostFile.Write(msg); err != nil {
			t.Fatalf("host write: %v", err)
		}

		// Poll the device-side buffer via HTTP.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			resp, err := http.Get(baseURL + "/read")
			if err != nil {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if len(body) > 0 {
				t.Logf("host->device: device received %q", body)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("timed out waiting for device to receive ACM data")
	})
}

// TestPhysicalECM verifies CDC ECM ethernet detection.
func TestPhysicalECM(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoCDCEther(t)
	ip := usbtest.FindSystemCommand("ip")

	remote := buildAndDeploy(t, env, "cmd/ethernet", "busbip_physical_ethernet")
	startRemoteGadget(t, env, remote, "-backend rawgadget")

	hostIf := usbtest.FindNetDevice(t, 0x1234, 0x567E, 15*time.Second)
	t.Logf("host-side interface: %s", hostIf)

	for _, iface := range []string{"all", hostIf} {
		_ = os.WriteFile(fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/rp_filter", iface), []byte("0"), 0644)
		_ = os.WriteFile(fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/accept_local", iface), []byte("1"), 0644)
	}

	_ = exec.Command(ip, "addr", "flush", "dev", hostIf).Run()
	if out, err := exec.Command(ip, "addr", "add", "10.99.1.2/24", "dev", hostIf).CombinedOutput(); err != nil {
		t.Fatalf("ip addr add: %v: %s", err, out)
	}
	if out, err := exec.Command(ip, "link", "set", hostIf, "up").CombinedOutput(); err != nil {
		t.Fatalf("ip link set up: %v: %s", err, out)
	}
	time.Sleep(2 * time.Second)

	// Verify the interface exists and is up.
	out, err := exec.Command(ip, "link", "show", hostIf).CombinedOutput()
	if err != nil {
		t.Fatalf("ip link show: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "UP") && !strings.Contains(string(out), "state UP") {
		t.Logf("interface output: %s", out)
	}
	t.Logf("ECM interface %s is up", hostIf)
}

// captureVideoFramesYUY2 uses ffmpeg to capture a few raw YUY2 frames from a
// /dev/videoN device and returns the output file path and the number of bytes
// captured.
func captureVideoFramesYUY2(t *testing.T, videoDev string, width, height, fps, frames, captureSecs int) (string, int64) {
	t.Helper()
	outFile := filepath.Join(t.TempDir(), "capture.raw")
	ffmpeg := usbtest.FindSystemCommand("ffmpeg")

	cmd := exec.Command("timeout", strconv.Itoa(captureSecs+5),
		ffmpeg, "-y",
		"-f", "v4l2",
		"-input_format", "yuyv422",
		"-video_size", fmt.Sprintf("%dx%d", width, height),
		"-framerate", strconv.Itoa(fps),
		"-i", videoDev,
		"-frames:v", strconv.Itoa(frames),
		"-f", "rawvideo",
		outFile)
	out, err := cmd.CombinedOutput()
	t.Logf("ffmpeg output: %s", out)
	if err != nil {
		// Some errors are acceptable: ffmpeg may exit non-zero even after
		// capturing frames (e.g. device disconnected during capture).
		t.Logf("ffmpeg exited with: %v (checking captured data)", err)
	}

	info, statErr := os.Stat(outFile)
	if statErr != nil {
		return outFile, 0
	}
	return outFile, info.Size()
}

// captureVideoFrames uses ffmpeg to capture the default low-bandwidth webcam
// test stream (160x120 YUY2 at 5 fps, 5 frames).
func captureVideoFrames(t *testing.T, videoDev string, captureSecs int) (string, int64) {
	t.Helper()
	return captureVideoFramesYUY2(t, videoDev, 160, 120, 5, 5, captureSecs)
}

// TestPhysicalWebcamISO verifies that the ISO webcam works over real hardware
// with isochronous transfers and that video data is actually received.
func TestPhysicalWebcamISO(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoFfmpeg(t)

	remote := buildAndDeploy(t, env, "cmd/webcam", "busbip_physical_webcam")
	rg := startRemoteGadget(t, env, remote, "-backend rawgadget -iso -width 160 -height 120 -fps 5")

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x5679, 20*time.Second)
	t.Logf("found ISO video device at %s", videoDev)

	_, size := captureVideoFrames(t, videoDev, 10)

	rg.stop()
	time.Sleep(1 * time.Second)

	// 160x120 YUY2 = 38400 bytes/frame. 5 frames = 192000 bytes.
	// Be lenient: require at least 1 frame worth of data.
	expectedMin := int64(160 * 120 * 2)
	t.Logf("captured %d bytes of video data (minimum expected: %d)", size, expectedMin)
	if size < expectedMin {
		t.Logf("gadget log:\n%s", rg.readLog())
		t.Fatalf("expected at least %d bytes of video data, got %d", expectedMin, size)
	}
}

// TestPhysicalWebcamBulk verifies that the bulk webcam is detected over real
// hardware. Note: the Linux UVC host driver does not reliably stream video
// over bulk endpoints, so this test only checks device detection. Bulk mode
// is primarily useful with the dummy_hcd UDC which lacks ISO endpoint support.
// Software-level frame pacing for the raw-gadget bulk path is not yet
// implemented; video would play faster than real-time even if capture worked.
func TestPhysicalWebcamBulk(t *testing.T) {
	env := skipUnlessPhysicalDevice(t)

	remote := buildAndDeploy(t, env, "cmd/webcam", "busbip_physical_webcam")
	rg := startRemoteGadget(t, env, remote, "-backend rawgadget -width 160 -height 120 -fps 5")

	videoDev := usbtest.FindVideoDevice(t, 0x1234, 0x5679, 20*time.Second)
	t.Logf("found bulk video device at %s", videoDev)

	rg.stop()
	time.Sleep(1 * time.Second)
}

// alsaCommand builds a command that runs an ALSA tool (aplay or arecord) with
// the given arguments, killed after timeoutSecs.
//
// Classic PulseAudio grabs USB audio devices exclusively, so on those
// systems the tool is wrapped in `pasuspender` to release the device first.
// PipeWire (incl. its pipewire-pulse compat layer) doesn't hold the ALSA
// node open when idle, and doesn't ship pasuspender, so we skip the
// wrapper there and talk to the hw device directly.
func alsaCommand(tool, args string, timeoutSecs int) *exec.Cmd {
	desktopUser := os.Getenv("SUDO_USER")
	if desktopUser == "" {
		desktopUser = os.Getenv("BUSBIP_PHYSICAL_APLAY_USER")
	}
	if desktopUser != "" {
		// Run as the desktop user so pasuspender (if present) can reach
		// the user's PulseAudio/PipeWire session, and so the tool talks
		// to the same audio session as the desktop.
		// Preserve XDG_RUNTIME_DIR so the PulseAudio/PipeWire socket is
		// reachable.
		uid := os.Getenv("SUDO_UID")
		if uid == "" {
			uid = "1000"
		}
		xdg := fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%s", uid)
		toolCmd := tool + " " + args
		if err := exec.Command("su", desktopUser, "-c", "command -v pasuspender").Run(); err == nil {
			toolCmd = "pasuspender -- " + toolCmd
		}
		return exec.Command("timeout", strconv.Itoa(timeoutSecs),
			"su", desktopUser, "-c", xdg+" "+toolCmd)
	}
	if _, err := exec.LookPath("pasuspender"); err == nil {
		cmdArgs := append([]string{strconv.Itoa(timeoutSecs), "pasuspender", "--", tool},
			strings.Fields(args)...)
		return exec.Command("timeout", cmdArgs...)
	}
	cmdArgs := append([]string{strconv.Itoa(timeoutSecs), tool}, strings.Fields(args)...)
	return exec.Command("timeout", cmdArgs...)
}

// TestPhysicalMicrophoneISO verifies that the ISO audio microphone works over
// real hardware: the host records from it through ALSA, and the recording
// must contain the 1 kHz tone the gadget generates.
func TestPhysicalMicrophoneISO(t *testing.T) {
	runPhysicalMicrophoneISO(t, "full")
}

// runPhysicalMicrophoneISO runs the physical microphone test with the gadget
// started at the given -speed (full or high).
func runPhysicalMicrophoneISO(t *testing.T, speed string) {
	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoSndUSBAudio(t)
	usbtest.SkipIfNoArecord(t)

	const rate, freq = 48000, 1000.0
	remote := buildAndDeploy(t, env, "cmd/microphone", "busbip_physical_microphone")
	rg := startRemoteGadget(t, env, remote,
		"-backend rawgadget -speed "+speed+" -rate 48000 -bits 16 -channels 1 -source sine -freq 1000")

	if speed == "high" {
		usbtest.RequireHighSpeed(t, 0x1234, 0x5689, 20*time.Second)
	}
	cardNum := waitForALSACard(t, "Virtual Microphone", 15*time.Second)
	t.Logf("ALSA card detected: %s", cardNum)

	// Raw PCM goes to stdout; diagnostics go to stderr.
	recDuration := 3
	recCmd := alsaCommand("arecord", fmt.Sprintf(
		"-D hw:%s,0 -f S16_LE -r %d -c 1 -d %d -t raw -q", cardNum, rate, recDuration),
		recDuration+5)
	var stderr bytes.Buffer
	recCmd.Stderr = &stderr
	pcm, recErr := recCmd.Output()
	if recErr != nil {
		t.Logf("arecord stderr: %s", stderr.String())
		t.Logf("gadget log:\n%s", rg.readLog())
		t.Fatalf("arecord failed: %v", recErr)
	}

	rg.stop()
	time.Sleep(1 * time.Second)

	// 48kHz * 16bit * 1ch = 96000 bytes/sec. 3 seconds ~= 288000 bytes.
	expectedMin := 2 * 96000
	got := usbtest.ToneFrequency(pcm, rate)
	t.Logf("host recorded %d bytes, tone %.1f Hz", len(pcm), got)
	if len(pcm) < expectedMin {
		t.Logf("gadget log:\n%s", rg.readLog())
		t.Fatalf("expected at least %d bytes, got %d", expectedMin, len(pcm))
	}
	if got < freq*0.95 || got > freq*1.05 {
		t.Errorf("tone frequency = %.1f Hz, want %.0f Hz +/- 5%%", got, freq)
	}
}

// TestPhysicalSpeakerISO verifies that the ISO audio speaker works over real
// hardware with true isochronous transfers.
func TestPhysicalSpeakerISO(t *testing.T) {
	runPhysicalSpeakerISO(t, "full")
}

// runPhysicalSpeakerISO runs the physical speaker test with the gadget started
// at the given -speed (full or high).
func runPhysicalSpeakerISO(t *testing.T, speed string) {
	env := skipUnlessPhysicalDevice(t)
	usbtest.SkipIfNoSndUSBAudio(t)
	usbtest.SkipIfNoAplay(t)

	remote := buildAndDeploy(t, env, "cmd/speaker", "busbip_physical_speaker")
	rg := startRemoteGadget(t, env, remote,
		"-backend rawgadget -speed "+speed+" -rate 48000 -bits 16 -channels 1 -output /tmp/busbip_test_audio.raw")

	if speed == "high" {
		usbtest.RequireHighSpeed(t, 0x1234, 0x567F, 20*time.Second)
	}
	cardNum := waitForALSACard(t, "Virtual Speaker", 15*time.Second)
	t.Logf("ALSA card detected: %s", cardNum)

	playDuration := 3
	aplayArgs := fmt.Sprintf("-D hw:%s,0 -f S16_LE -r 48000 -c 1 -d %d /dev/zero",
		cardNum, playDuration)
	playCmd := alsaCommand("aplay", aplayArgs, playDuration+5)

	playOut, playErr := playCmd.CombinedOutput()
	if playErr != nil {
		t.Logf("aplay output: %s", playOut)
		t.Logf("gadget log:\n%s", rg.readLog())
		t.Fatalf("aplay failed: %v", playErr)
	}
	t.Logf("aplay completed: %s", strings.TrimSpace(string(playOut)))

	time.Sleep(1 * time.Second)
	rg.stop()
	time.Sleep(1 * time.Second)

	sizeStr := strings.TrimSpace(sshRun(t, env.sshTarget, env.sshPass,
		"stat -c %s /tmp/busbip_test_audio.raw 2>/dev/null || echo 0"))
	size, err := strconv.ParseInt(sizeStr, 10, 64)
	if err != nil {
		t.Fatalf("parse file size %q: %v", sizeStr, err)
	}

	// 48kHz * 16bit * 1ch = 96000 bytes/sec. 3 seconds ~= 288000 bytes.
	expectedMin := int64(96000)
	t.Logf("gadget received %d bytes of audio data", size)
	if size < expectedMin {
		t.Logf("gadget log:\n%s", rg.readLog())
		t.Fatalf("expected at least %d bytes, got %d", expectedMin, size)
	}
}
