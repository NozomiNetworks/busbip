//go:build linux

// Package usbtest provides shared test helpers for USB integration tests.
// Used by backend test packages.
package usbtest

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/gousb"
)

// FindSystemCommand resolves common admin/system binaries that may live
// outside a reduced PATH in sudo/root test environments.
func FindSystemCommand(name string) string {
	for _, path := range []string{
		"/usr/sbin/" + name,
		"/sbin/" + name,
		"/usr/bin/" + name,
		"/bin/" + name,
	} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return name
}

// SkipIfNotRoot skips the test if not running as root.
func SkipIfNotRoot(t *testing.T) {
	t.Helper()
	if os.Getuid() != 0 {
		t.Skip("skipping: must be root")
	}
}

// SkipIfNoMkfs skips the test if mkfs.vfat is not available.
func SkipIfNoMkfs(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath(FindSystemCommand("mkfs.vfat")); err != nil {
		t.Skip("skipping: mkfs.vfat not available")
	}
}

// USBDeviceInfo holds information about a discovered USB device.
type USBDeviceInfo struct {
	DevPath string // /dev/bus/usb/BBB/DDD
	SysDir  string // /sys/bus/usb/devices/X-Y
}

// FindUSBDevice scans sysfs for a USB device matching vid:pid and returns
// the /dev/bus/usb/BBB/DDD path. Retries for up to timeout.
func FindUSBDevice(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	info := FindUSBDeviceInfo(t, vid, pid, timeout)
	return info.DevPath
}

// FindUSBDeviceInfo scans sysfs for a USB device matching vid:pid and returns
// both the devfs path and sysfs directory. Retries for up to timeout.
func FindUSBDeviceInfo(t *testing.T, vid, pid uint16, timeout time.Duration) USBDeviceInfo {
	t.Helper()
	vidStr := fmt.Sprintf("%04x", vid)
	pidStr := fmt.Sprintf("%04x", pid)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob("/sys/bus/usb/devices/*/idVendor")
		for _, vPath := range matches {
			vData, err := os.ReadFile(vPath)
			if err != nil {
				continue
			}
			if strings.TrimSpace(string(vData)) != vidStr {
				continue
			}
			dir := filepath.Dir(vPath)
			pData, err := os.ReadFile(filepath.Join(dir, "idProduct"))
			if err != nil {
				continue
			}
			if strings.TrimSpace(string(pData)) != pidStr {
				continue
			}
			busnumData, err := os.ReadFile(filepath.Join(dir, "busnum"))
			if err != nil {
				continue
			}
			devnumData, err := os.ReadFile(filepath.Join(dir, "devnum"))
			if err != nil {
				continue
			}
			var busnum, devnum int
			fmt.Sscanf(strings.TrimSpace(string(busnumData)), "%d", &busnum)
			fmt.Sscanf(strings.TrimSpace(string(devnumData)), "%d", &devnum)
			return USBDeviceInfo{
				DevPath: fmt.Sprintf("/dev/bus/usb/%03d/%03d", busnum, devnum),
				SysDir:  dir,
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("USB device %04x:%04x not found within %v", vid, pid, timeout)
	return USBDeviceInfo{}
}

// DeviceSpeed reads the negotiated bus speed (the contents of the sysfs "speed"
// attribute, e.g. "12" for full speed or "480" for high speed) for the USB
// device matching vid:pid. Retries for up to timeout.
func DeviceSpeed(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	info := FindUSBDeviceInfo(t, vid, pid, timeout)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(info.SysDir, "speed"))
		if err == nil {
			return strings.TrimSpace(string(data))
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("could not read speed for %04x:%04x within %v", vid, pid, timeout)
	return ""
}

// RequireHighSpeed fails the test unless the device matching vid:pid enumerated
// at USB high speed (480 Mbit/s).
func RequireHighSpeed(t *testing.T, vid, pid uint16, timeout time.Duration) {
	t.Helper()
	if got := DeviceSpeed(t, vid, pid, timeout); got != "480" {
		t.Fatalf("device %04x:%04x enumerated at speed %q, want 480 (high speed)", vid, pid, got)
	}
}

// EndpointInfo holds the endpoint addresses for a USB interface.
type EndpointInfo struct {
	OutAddr uint8 // OUT endpoint address (without direction bit)
	InAddr  uint8 // IN endpoint address (with 0x80 direction bit)
}

// FindEndpoints reads sysfs to discover the actual endpoint addresses
// for a given interface of a USB device. This is needed because FFS may
// renumber endpoints.
func FindEndpoints(t *testing.T, sysDir string, ifaceNum int) EndpointInfo {
	t.Helper()
	var info EndpointInfo

	// Find the interface directory (format: X-Y:C.N)
	ifaceDirs, _ := filepath.Glob(filepath.Join(sysDir, fmt.Sprintf("*:*.%d", ifaceNum)))
	if len(ifaceDirs) == 0 {
		t.Fatalf("interface %d not found in %s", ifaceNum, sysDir)
	}
	ifaceDir := ifaceDirs[0]

	// Read endpoint addresses
	epDirs, _ := filepath.Glob(filepath.Join(ifaceDir, "ep_*"))
	for _, epDir := range epDirs {
		addrData, err := os.ReadFile(filepath.Join(epDir, "bEndpointAddress"))
		if err != nil {
			continue
		}
		var addr int
		fmt.Sscanf(strings.TrimSpace(string(addrData)), "%x", &addr)
		if addr&0x80 != 0 {
			info.InAddr = uint8(addr)
		} else if addr != 0 { // skip EP0
			info.OutAddr = uint8(addr)
		}
	}

	if info.OutAddr == 0 && info.InAddr == 0 {
		t.Fatalf("no endpoints found for interface %d in %s", ifaceNum, sysDir)
	}
	return info
}

// FindBlockDevice scans for a /dev/sd* block device backed by USB.
// Returns the device path (e.g. /dev/sda). Retries for up to timeout.
func FindBlockDevice(t *testing.T, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob("/sys/block/sd*")
		for _, sysPath := range matches {
			realPath, err := filepath.EvalSymlinks(sysPath)
			if err != nil {
				continue
			}
			if strings.Contains(realPath, "usb") {
				devName := filepath.Base(sysPath)
				return "/dev/" + devName
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no USB-backed block device found within %v", timeout)
	return ""
}

// FindHidrawDevice scans for a /dev/hidraw* device matching the given VID:PID.
// Retries for up to timeout.
func FindHidrawDevice(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	vidStr := fmt.Sprintf("%04x", vid)
	pidStr := fmt.Sprintf("%04x", pid)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob("/sys/class/hidraw/hidraw*")
		for _, sysPath := range matches {
			// Walk up from hidraw to find the USB device with matching VID:PID.
			deviceLink := filepath.Join(sysPath, "device")
			realPath, err := filepath.EvalSymlinks(deviceLink)
			if err != nil {
				continue
			}
			// Walk up the directory tree to find idVendor.
			dir := realPath
			for i := 0; i < 6; i++ {
				vPath := filepath.Join(dir, "idVendor")
				vData, err := os.ReadFile(vPath)
				if err == nil {
					if strings.TrimSpace(string(vData)) == vidStr {
						pData, _ := os.ReadFile(filepath.Join(dir, "idProduct"))
						if strings.TrimSpace(string(pData)) == pidStr {
							devName := filepath.Base(sysPath)
							return "/dev/" + devName
						}
					}
					break // Found a USB device but wrong VID:PID
				}
				dir = filepath.Dir(dir)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no /dev/hidraw* device for %04x:%04x found within %v", vid, pid, timeout)
	return ""
}

// FindVideoDevice scans for a /dev/video* device backed by a USB device
// matching the given VID:PID. Retries for up to timeout.
func FindVideoDevice(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	vidStr := fmt.Sprintf("%04x", vid)
	pidStr := fmt.Sprintf("%04x", pid)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob("/sys/class/video4linux/video*")
		for _, sysPath := range matches {
			// Walk up from video device to find the USB device with matching VID:PID.
			deviceLink := filepath.Join(sysPath, "device")
			realPath, err := filepath.EvalSymlinks(deviceLink)
			if err != nil {
				continue
			}
			// Walk up the directory tree to find idVendor.
			dir := realPath
			for i := 0; i < 8; i++ {
				vPath := filepath.Join(dir, "idVendor")
				vData, err := os.ReadFile(vPath)
				if err == nil {
					if strings.TrimSpace(string(vData)) == vidStr {
						pData, _ := os.ReadFile(filepath.Join(dir, "idProduct"))
						if strings.TrimSpace(string(pData)) == pidStr {
							devName := filepath.Base(sysPath)
							return "/dev/" + devName
						}
					}
					break // Found a USB device but wrong VID:PID
				}
				dir = filepath.Dir(dir)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no /dev/video* device for %04x:%04x found within %v", vid, pid, timeout)
	return ""
}

// SkipIfNoV4l2Ctl skips the test if v4l2-ctl is not available.
func SkipIfNoV4l2Ctl(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("v4l2-ctl"); err != nil {
		t.Skip("skipping: v4l2-ctl not in PATH")
	}
}

// SkipIfNoFfmpeg skips the test if ffmpeg is not available.
func SkipIfNoFfmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("skipping: ffmpeg not in PATH")
	}
}

// SkipIfNoCDCACM skips the test if the cdc_acm kernel module cannot be loaded.
func SkipIfNoCDCACM(t *testing.T) {
	t.Helper()
	if err := exec.Command(FindSystemCommand("modprobe"), "cdc_acm").Run(); err != nil {
		t.Skip("skipping: cannot load cdc_acm module")
	}
}

// SkipIfNoCDCEther skips the test if the cdc_ether kernel module cannot be loaded.
func SkipIfNoCDCEther(t *testing.T) {
	t.Helper()
	if err := exec.Command(FindSystemCommand("modprobe"), "cdc_ether").Run(); err != nil {
		t.Skip("skipping: cannot load cdc_ether module")
	}
}

// SkipIfNoSndUSBAudio skips the test if the snd-usb-audio kernel module cannot be loaded.
func SkipIfNoSndUSBAudio(t *testing.T) {
	t.Helper()
	if err := exec.Command(FindSystemCommand("modprobe"), "snd-usb-audio").Run(); err != nil {
		t.Skip("skipping: cannot load snd-usb-audio module")
	}
}

// SkipIfNoAplay skips the test if aplay is not available.
func SkipIfNoAplay(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("aplay"); err != nil {
		t.Skip("skipping: aplay not in PATH")
	}
}

// SkipIfNoArecord skips the test if arecord is not available.
func SkipIfNoArecord(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("arecord"); err != nil {
		t.Skip("skipping: arecord not in PATH")
	}
}

// ToneFrequency estimates the frequency in Hz of a pure tone in mono S16_LE
// PCM by counting rising zero crossings. It returns 0 for silence.
func ToneFrequency(pcm []byte, sampleRate int) float64 {
	n := len(pcm) / 2
	if n < 2 {
		return 0
	}
	crossings := 0
	prev := int16(binary.LittleEndian.Uint16(pcm))
	for i := 1; i < n; i++ {
		cur := int16(binary.LittleEndian.Uint16(pcm[2*i:]))
		if prev < 0 && cur >= 0 {
			crossings++
		}
		prev = cur
	}
	return float64(crossings) * float64(sampleRate) / float64(n)
}

// CounterSource is an audio.SampleSource that produces mono S16_LE samples
// counting up by one (wrapping at 65536), so a receiver can detect lost,
// duplicated or reordered audio with CounterBreaks.
type CounterSource struct {
	mu   sync.Mutex
	next uint16
}

// Read fills p with whole 16-bit samples.
func (s *CounterSource) Read(p []byte) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(p) &^ 1
	for i := 0; i < n; i += 2 {
		binary.LittleEndian.PutUint16(p[i:], s.next)
		s.next++
	}
	return n
}

// CounterBreaks returns the number of places in mono S16_LE pcm where a
// sample is not the previous sample plus one.
func CounterBreaks(pcm []byte) int {
	breaks := 0
	for i := 2; i+1 < len(pcm); i += 2 {
		if binary.LittleEndian.Uint16(pcm[i:]) != binary.LittleEndian.Uint16(pcm[i-2:])+1 {
			breaks++
		}
	}
	return breaks
}

// FindSoundDevice scans /sys/class/sound/ for a PCM playback device backed by a
// USB device matching the given VID:PID. Returns the ALSA device string
// (e.g. "hw:1,0"). Retries for up to timeout.
func FindSoundDevice(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	return findPCMDevice(t, vid, pid, "p", timeout)
}

// FindCaptureDevice is like FindSoundDevice but looks for a PCM capture device.
func FindCaptureDevice(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	return findPCMDevice(t, vid, pid, "c", timeout)
}

// findPCMDevice looks for pcmC<card>D<device><kind>, where kind is "p"
// (playback) or "c" (capture).
func findPCMDevice(t *testing.T, vid, pid uint16, kind string, timeout time.Duration) string {
	t.Helper()
	vidStr := fmt.Sprintf("%04x", vid)
	pidStr := fmt.Sprintf("%04x", pid)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob("/sys/class/sound/pcmC*D*" + kind)
		for _, sysPath := range matches {
			deviceLink := filepath.Join(sysPath, "device")
			realPath, err := filepath.EvalSymlinks(deviceLink)
			if err != nil {
				continue
			}
			dir := realPath
			for i := 0; i < 8; i++ {
				vData, err := os.ReadFile(filepath.Join(dir, "idVendor"))
				if err == nil {
					if strings.TrimSpace(string(vData)) == vidStr {
						pData, _ := os.ReadFile(filepath.Join(dir, "idProduct"))
						if strings.TrimSpace(string(pData)) == pidStr {
							// Extract card and device numbers from pcmC<card>D<device>p
							base := filepath.Base(sysPath)
							var card, dev int
							if _, err := fmt.Sscanf(base, "pcmC%dD%d"+kind, &card, &dev); err == nil {
								return fmt.Sprintf("hw:%d,%d", card, dev)
							}
						}
					}
					break
				}
				dir = filepath.Dir(dir)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	kindName := map[string]string{"p": "playback", "c": "capture"}[kind]
	t.Fatalf("no ALSA %s device for %04x:%04x found within %v", kindName, vid, pid, timeout)
	return ""
}

// FindTTYDevice scans /sys/class/tty/ttyACM* for a device matching the given
// VID:PID. Returns the /dev/ttyACMX path. Retries for up to timeout.
func FindTTYDevice(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	vidStr := fmt.Sprintf("%04x", vid)
	pidStr := fmt.Sprintf("%04x", pid)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob("/sys/class/tty/ttyACM*")
		for _, sysPath := range matches {
			devPath, ok := ttyDevicePathForVIDPID(sysPath, vidStr, pidStr)
			if !ok {
				continue
			}

			// The sysfs tty entry can appear slightly before the /dev node is
			// usable, and stale ttyACM entries can linger briefly after detach.
			// Require the node to exist and survive one more probe before returning.
			if _, err := os.Stat(devPath); err != nil {
				continue
			}
			time.Sleep(250 * time.Millisecond)
			stablePath, stillMatches := ttyDevicePathForVIDPID(sysPath, vidStr, pidStr)
			if stillMatches && stablePath == devPath {
				if _, err := os.Stat(devPath); err == nil {
					return devPath
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no /dev/ttyACM* device for %04x:%04x found within %v", vid, pid, timeout)
	return ""
}

func ttyDevicePathForVIDPID(sysPath, vidStr, pidStr string) (string, bool) {
	deviceLink := filepath.Join(sysPath, "device")
	realPath, err := filepath.EvalSymlinks(deviceLink)
	if err != nil {
		return "", false
	}

	// Walk up the directory tree to find idVendor.
	dir := realPath
	for i := 0; i < 8; i++ {
		vPath := filepath.Join(dir, "idVendor")
		vData, err := os.ReadFile(vPath)
		if err == nil {
			if strings.TrimSpace(string(vData)) == vidStr {
				pData, _ := os.ReadFile(filepath.Join(dir, "idProduct"))
				if strings.TrimSpace(string(pData)) == pidStr {
					devName := filepath.Base(sysPath)
					return "/dev/" + devName, true
				}
			}
			return "", false
		}
		dir = filepath.Dir(dir)
	}
	return "", false
}

// FindNetDevice scans /sys/class/net/ for a network interface backed by a
// USB device matching the given VID:PID. Returns the interface name (e.g.
// "usb0" or "eth1"). Retries for up to timeout.
func FindNetDevice(t *testing.T, vid, pid uint16, timeout time.Duration) string {
	t.Helper()
	vidStr := fmt.Sprintf("%04x", vid)
	pidStr := fmt.Sprintf("%04x", pid)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob("/sys/class/net/*")
		for _, sysPath := range matches {
			devName, ok := netDeviceNameForVIDPID(sysPath, vidStr, pidStr)
			if !ok {
				continue
			}

			// Network interfaces may appear briefly as "usb0" before udev renames
			// them to a persistent name such as "enx...". Wait for the name to
			// survive one more probe before returning it.
			time.Sleep(250 * time.Millisecond)
			stablePath := filepath.Join("/sys/class/net", devName)
			stableName, stillMatches := netDeviceNameForVIDPID(stablePath, vidStr, pidStr)
			if stillMatches && stableName == devName {
				return devName
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no network device for %04x:%04x found within %v", vid, pid, timeout)
	return ""
}

func netDeviceNameForVIDPID(sysPath, vidStr, pidStr string) (string, bool) {
	deviceLink := filepath.Join(sysPath, "device")
	realPath, err := filepath.EvalSymlinks(deviceLink)
	if err != nil {
		return "", false
	}
	dir := realPath
	for i := 0; i < 8; i++ {
		vData, err := os.ReadFile(filepath.Join(dir, "idVendor"))
		if err == nil {
			if strings.TrimSpace(string(vData)) != vidStr {
				return "", false
			}
			pData, err := os.ReadFile(filepath.Join(dir, "idProduct"))
			if err != nil || strings.TrimSpace(string(pData)) != pidStr {
				return "", false
			}
			return filepath.Base(sysPath), true
		}
		dir = filepath.Dir(dir)
	}
	return "", false
}

// ---------------------------------------------------------------------------
// USB device access via gousb (libusb-1.0)
// ---------------------------------------------------------------------------

// USBDevice wraps a gousb device with claimed interfaces.
type USBDevice struct {
	ctx   *gousb.Context
	dev   *gousb.Device
	cfg   *gousb.Config
	intfs map[int]*gousb.Interface
}

// OpenUSBDevice polls for a USB device by VID:PID using gousb, opens it,
// enables auto-detach of kernel drivers, and gets configuration 1.
// Retries for up to timeout.
func OpenUSBDevice(t *testing.T, vid, pid uint16, timeout time.Duration) *USBDevice {
	t.Helper()
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		ctx := gousb.NewContext()
		dev, err := ctx.OpenDeviceWithVIDPID(gousb.ID(vid), gousb.ID(pid))
		if err != nil {
			ctx.Close()
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if dev == nil {
			ctx.Close()
			time.Sleep(200 * time.Millisecond)
			continue
		}

		dev.SetAutoDetach(true)

		cfg, err := dev.Config(1)
		if err != nil {
			dev.Close()
			ctx.Close()
			time.Sleep(200 * time.Millisecond)
			continue
		}

		return &USBDevice{
			ctx:   ctx,
			dev:   dev,
			cfg:   cfg,
			intfs: make(map[int]*gousb.Interface),
		}
	}

	t.Fatalf("USB device %04x:%04x not found within %v", vid, pid, timeout)
	return nil
}

// ClaimInterface claims the given interface number (alternate setting 0).
func (d *USBDevice) ClaimInterface(t *testing.T, ifaceNum int) {
	t.Helper()
	d.ClaimInterfaceAlt(t, ifaceNum, 0)
}

// ClaimInterfaceAlt claims the given interface with the specified alternate
// setting. If the interface was previously claimed, it is released first.
func (d *USBDevice) ClaimInterfaceAlt(t *testing.T, ifaceNum, alt int) {
	t.Helper()
	if prev, ok := d.intfs[ifaceNum]; ok {
		prev.Close()
		delete(d.intfs, ifaceNum)
	}
	intf, err := d.cfg.Interface(ifaceNum, alt)
	if err != nil {
		t.Fatalf("claim interface %d alt %d: %v", ifaceNum, alt, err)
	}
	d.intfs[ifaceNum] = intf
}

// BulkWrite writes data to the OUT endpoint epNum on the given interface.
// Returns the number of bytes written.
func (d *USBDevice) BulkWrite(t *testing.T, ifaceNum, epNum int, data []byte) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	ep, err := intf.OutEndpoint(epNum)
	if err != nil {
		t.Fatalf("OutEndpoint(%d): %v", epNum, err)
	}
	n, err := ep.Write(data)
	if err != nil {
		t.Fatalf("bulk write ep %d: %v", epNum, err)
	}
	return n
}

// BulkRead reads data from the IN endpoint epNum on the given interface.
// Returns the number of bytes read.
func (d *USBDevice) BulkRead(t *testing.T, ifaceNum, epNum int, buf []byte) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	ep, err := intf.InEndpoint(epNum)
	if err != nil {
		t.Fatalf("InEndpoint(%d): %v", epNum, err)
	}
	n, err := ep.Read(buf)
	if err != nil {
		t.Fatalf("bulk read ep %d: %v", epNum, err)
	}
	return n
}

// FindOutEndpoint discovers the OUT bulk endpoint number for the given interface
// from the interface descriptor.
func (d *USBDevice) FindOutEndpoint(t *testing.T, ifaceNum int) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	for _, ep := range intf.Setting.Endpoints {
		if ep.Direction == gousb.EndpointDirectionOut && ep.TransferType == gousb.TransferTypeBulk {
			return ep.Number
		}
	}
	t.Fatalf("no OUT bulk endpoint found on interface %d", ifaceNum)
	return 0
}

// FindInEndpoint discovers the IN bulk endpoint number for the given interface
// from the interface descriptor.
func (d *USBDevice) FindInEndpoint(t *testing.T, ifaceNum int) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	for _, ep := range intf.Setting.Endpoints {
		if ep.Direction == gousb.EndpointDirectionIn && ep.TransferType == gousb.TransferTypeBulk {
			return ep.Number
		}
	}
	t.Fatalf("no IN bulk endpoint found on interface %d", ifaceNum)
	return 0
}

// FindIsoOutEndpoint discovers the OUT isochronous endpoint number for the
// given interface from the interface descriptor.
func (d *USBDevice) FindIsoOutEndpoint(t *testing.T, ifaceNum int) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	for _, ep := range intf.Setting.Endpoints {
		if ep.Direction == gousb.EndpointDirectionOut && ep.TransferType == gousb.TransferTypeIsochronous {
			return ep.Number
		}
	}
	t.Fatalf("no OUT isochronous endpoint found on interface %d", ifaceNum)
	return 0
}

// FindIsoInEndpoint discovers the IN isochronous endpoint number for the
// given interface from the interface descriptor.
func (d *USBDevice) FindIsoInEndpoint(t *testing.T, ifaceNum int) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	for _, ep := range intf.Setting.Endpoints {
		if ep.Direction == gousb.EndpointDirectionIn && ep.TransferType == gousb.TransferTypeIsochronous {
			return ep.Number
		}
	}
	t.Fatalf("no IN isochronous endpoint found on interface %d", ifaceNum)
	return 0
}

// IsoWrite writes data to an isochronous OUT endpoint on the given interface.
// Returns the number of bytes written.
func (d *USBDevice) IsoWrite(t *testing.T, ifaceNum, epNum int, data []byte) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	ep, err := intf.OutEndpoint(epNum)
	if err != nil {
		t.Fatalf("OutEndpoint(%d): %v", epNum, err)
	}
	n, err := ep.Write(data)
	if err != nil {
		t.Fatalf("iso write ep %d: %v", epNum, err)
	}
	return n
}

// IsoRead reads data from an isochronous IN endpoint on the given interface.
// Returns the number of bytes read.
func (d *USBDevice) IsoRead(t *testing.T, ifaceNum, epNum int, buf []byte) int {
	t.Helper()
	intf, ok := d.intfs[ifaceNum]
	if !ok {
		t.Fatalf("interface %d not claimed", ifaceNum)
	}
	ep, err := intf.InEndpoint(epNum)
	if err != nil {
		t.Fatalf("InEndpoint(%d): %v", epNum, err)
	}
	n, err := ep.Read(buf)
	if err != nil {
		t.Fatalf("iso read ep %d: %v", epNum, err)
	}
	return n
}

// GetStringDescriptor queries a USB string descriptor by index using a
// standard GET_DESCRIPTOR control transfer. Returns the decoded string,
// or an error if the descriptor doesn't exist or can't be read.
func (d *USBDevice) GetStringDescriptor(index int) (string, error) {
	buf := make([]byte, 256)
	n, err := d.dev.Control(
		0x80,                 // bmRequestType: IN, Standard, Device
		0x06,                 // bRequest: GET_DESCRIPTOR
		uint16(0x0300|index), // wValue: type=STRING (3), index
		0x0409,               // wIndex: English US
		buf,
	)
	if err != nil {
		return "", err
	}
	if n < 2 || buf[1] != 3 {
		return "", fmt.Errorf("invalid string descriptor at index %d", index)
	}
	bLen := int(buf[0])
	if bLen > n {
		bLen = n
	}
	var runes []rune
	for i := 2; i+1 < bLen; i += 2 {
		r := rune(buf[i]) | rune(buf[i+1])<<8
		runes = append(runes, r)
	}
	return string(runes), nil
}

// Close releases all claimed interfaces and closes the device and context.
func (d *USBDevice) Close() {
	for _, intf := range d.intfs {
		intf.Close()
	}
	if d.cfg != nil {
		d.cfg.Close()
	}
	if d.dev != nil {
		d.dev.Close()
	}
	if d.ctx != nil {
		d.ctx.Close()
	}
}
