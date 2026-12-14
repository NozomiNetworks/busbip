//go:build linux

package rawgadget

import (
	"busbip"
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	udcNameLengthMax = 128
	rawIOFlagsZero   = 0x0001
	rawEPSNumMax     = 30
	rawEPNameMax     = 16
	rawEPAddrAny     = 0xff

	rawEventInvalid    = 0
	rawEventConnect    = 1
	rawEventControl    = 2
	rawEventSuspend    = 3
	rawEventResume     = 4
	rawEventReset      = 5
	rawEventDisconnect = 6
)

type rawInit struct {
	DriverName [udcNameLengthMax]byte
	DeviceName [udcNameLengthMax]byte
	Speed      uint8
}

type rawEvent struct {
	Type   uint32
	Length uint32
	Data   []byte
}

type rawEpCaps uint32

type rawEpLimits struct {
	MaxPacketLimit uint16
	MaxStreams     uint16
	Reserved       uint32
}

type rawEpInfo struct {
	Name   [rawEPNameMax]byte
	Addr   uint32
	Caps   rawEpCaps
	Limits rawEpLimits
}

type rawEpsInfo struct {
	Eps [rawEPSNumMax]rawEpInfo
}

type rawRuntime interface {
	Init(init rawInit) error
	Run() error
	EventFetch() (rawEvent, error)
	EpsInfo() ([]rawEpInfo, error)
	EP0Write(data []byte, zlp bool) error
	EP0Read(length int) ([]byte, error)
	EP0Stall() error
	Configure() error
	EPEnable(desc endpointDescriptor) (uint16, error)
	EPDisable(handle uint16) error
	EPWrite(handle uint16, data []byte) error
	EPRead(handle uint16, length int) ([]byte, error)
	Close() error
}

type linuxRuntime struct {
	fd int
}

func openLinuxRuntime(path string) (rawRuntime, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &linuxRuntime{fd: fd}, nil
}

func (r *linuxRuntime) Close() error {
	if r.fd < 0 {
		return nil
	}
	err := syscall.Close(r.fd)
	r.fd = -1
	return err
}

func (r *linuxRuntime) Init(init rawInit) error {
	return r.ioctlPtr(iocInit, unsafe.Pointer(&init))
}

func (r *linuxRuntime) Run() error {
	return r.ioctlNoArg(iocRun)
}

func (r *linuxRuntime) EventFetch() (rawEvent, error) {
	buf := make([]byte, 8+256)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(buf)-8))
	n, err := r.ioctlBuffer(iocEventFetch, buf)
	if err != nil {
		return rawEvent{}, err
	}
	length := binary.LittleEndian.Uint32(buf[4:8])
	if int(length) > len(buf)-8 {
		length = uint32(len(buf) - 8)
	}
	ev := rawEvent{
		Type:   binary.LittleEndian.Uint32(buf[0:4]),
		Length: length,
		Data:   append([]byte(nil), buf[8:8+length]...),
	}
	if n < 0 {
		return ev, nil
	}
	return ev, nil
}

func (r *linuxRuntime) EpsInfo() ([]rawEpInfo, error) {
	var info rawEpsInfo
	n, err := r.ioctlPtrRet(iocEpsInfo, unsafe.Pointer(&info))
	if err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, fmt.Errorf("rawgadget: invalid endpoint count %d", n)
	}
	if n > rawEPSNumMax {
		n = rawEPSNumMax
	}
	return append([]rawEpInfo(nil), info.Eps[:n]...), nil
}

func (r *linuxRuntime) EP0Write(data []byte, zlp bool) error {
	var flags uint16
	if zlp {
		flags = rawIOFlagsZero
	}
	_, err := r.epIO(iocEP0Write, 0, flags, data, false)
	return err
}

func (r *linuxRuntime) EP0Read(length int) ([]byte, error) {
	return r.epIO(iocEP0Read, 0, 0, make([]byte, length), true)
}

func (r *linuxRuntime) EP0Stall() error {
	return r.ioctlNoArg(iocEP0Stall)
}

func (r *linuxRuntime) Configure() error {
	return r.ioctlNoArg(iocConfigure)
}

func (r *linuxRuntime) EPEnable(desc endpointDescriptor) (uint16, error) {
	n, err := r.ioctlPtrRet(iocEPEnable, unsafe.Pointer(&desc))
	return uint16(n), err
}

func (r *linuxRuntime) EPDisable(handle uint16) error {
	// USB_RAW_IOCTL_EP_DISABLE takes the endpoint index directly as the
	// ioctl argument value, not as a pointer to a __u32.
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(r.fd), iocEPDisable, uintptr(handle))
	if errno != 0 {
		return errno
	}
	return nil
}

func (r *linuxRuntime) EPWrite(handle uint16, data []byte) error {
	_, err := r.epIOInterruptible(iocEPWrite, handle, 0, data, false)
	return err
}

func (r *linuxRuntime) EPRead(handle uint16, length int) ([]byte, error) {
	return r.epIOInterruptible(iocEPRead, handle, 0, make([]byte, length), true)
}

func (r *linuxRuntime) epIO(req uintptr, handle, flags uint16, data []byte, read bool) ([]byte, error) {
	return r.doEpIO(req, handle, flags, data, read, true)
}

// epIOInterruptible is like epIO but does NOT retry on EINTR, allowing
// the caller to observe signal-based cancellation.
func (r *linuxRuntime) epIOInterruptible(req uintptr, handle, flags uint16, data []byte, read bool) ([]byte, error) {
	return r.doEpIO(req, handle, flags, data, read, false)
}

func (r *linuxRuntime) doEpIO(req uintptr, handle, flags uint16, data []byte, read bool, retryEINTR bool) ([]byte, error) {
	if data == nil {
		data = []byte{}
	}
	buf := make([]byte, 8+len(data))
	binary.LittleEndian.PutUint16(buf[0:2], handle)
	binary.LittleEndian.PutUint16(buf[2:4], flags)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(data)))
	copy(buf[8:], data)

	var (
		n   int
		err error
	)
	if retryEINTR {
		n, err = r.ioctlBuffer(req, buf)
	} else {
		n, err = r.ioctlBufferOnce(req, buf)
	}
	if err != nil {
		return nil, err
	}
	if !read {
		return nil, nil
	}
	if n < 0 {
		n = 0
	}
	if n > len(data) {
		n = len(data)
	}
	return append([]byte(nil), buf[8:8+n]...), nil
}

func (r *linuxRuntime) ioctlNoArg(req uintptr) error {
	for {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(r.fd), req, 0)
		if errno == 0 {
			return nil
		}
		if errno != syscall.EINTR {
			return errno
		}
	}
}

func (r *linuxRuntime) ioctlPtr(req uintptr, ptr unsafe.Pointer) error {
	for {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(r.fd), req, uintptr(ptr))
		if errno == 0 {
			return nil
		}
		if errno != syscall.EINTR {
			return errno
		}
	}
}

func (r *linuxRuntime) ioctlPtrRet(req uintptr, ptr unsafe.Pointer) (int, error) {
	for {
		n, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(r.fd), req, uintptr(ptr))
		if errno == 0 {
			return int(n), nil
		}
		if errno != syscall.EINTR {
			return 0, errno
		}
	}
}

func (r *linuxRuntime) ioctlBuffer(req uintptr, buf []byte) (int, error) {
	var ptr uintptr
	if len(buf) > 0 {
		ptr = uintptr(unsafe.Pointer(&buf[0]))
	}
	for {
		n, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(r.fd), req, ptr)
		if errno == 0 {
			return int(n), nil
		}
		if errno != syscall.EINTR {
			return 0, errno
		}
	}
}

// ioctlBufferOnce is like ioctlBuffer but does NOT retry on EINTR.
// Used for endpoint I/O so that signal-based cancellation can interrupt
// a blocked EPRead/EPWrite and return control to the caller.
func (r *linuxRuntime) ioctlBufferOnce(req uintptr, buf []byte) (int, error) {
	var ptr uintptr
	if len(buf) > 0 {
		ptr = uintptr(unsafe.Pointer(&buf[0]))
	}
	n, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(r.fd), req, ptr)
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}

type endpointDescriptor struct {
	Length          uint8
	DescriptorType  uint8
	EndpointAddress uint8
	Attributes      uint8
	MaxPacketSize   uint16
	Interval        uint8
	Refresh         uint8
	SynchAddress    uint8
}

func makeEndpointDescriptor(addr uint8, ep busbip.EndpointDesc, speed busbip.Speed) endpointDescriptor {
	ep = busbip.AdjustEndpointForSpeed(ep, speed)
	return endpointDescriptor{
		Length:          7,
		DescriptorType:  busbip.WireDescTypeEndpoint,
		EndpointAddress: addr,
		Attributes:      busbip.WireEndpointAttributes(ep),
		MaxPacketSize:   ep.MaxPacketSize,
		Interval:        busbip.WireInterval(ep, speed),
	}
}

func stringToKernelBytes(dst []byte, s string) {
	if len(dst) == 0 {
		return
	}
	for i := range dst {
		dst[i] = 0
	}
	copy(dst[:len(dst)-1], s)
}

func isRawGadgetAvailable(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (c rawEpCaps) hasTypeIso() bool  { return uint32(c)&(1<<1) != 0 }
func (c rawEpCaps) hasTypeBulk() bool { return uint32(c)&(1<<2) != 0 }
func (c rawEpCaps) hasTypeInt() bool  { return uint32(c)&(1<<3) != 0 }
func (c rawEpCaps) hasDirIn() bool    { return uint32(c)&(1<<4) != 0 }
func (c rawEpCaps) hasDirOut() bool   { return uint32(c)&(1<<5) != 0 }

var (
	iocInit       = uintptr(0x41015500)
	iocRun        = uintptr(0x00005501)
	iocEventFetch = uintptr(0x80085502)
	iocEP0Write   = uintptr(0x40085503)
	iocEP0Read    = uintptr(0xc0085504)
	iocEPEnable   = uintptr(0x40095505)
	iocEPDisable  = uintptr(0x40045506)
	iocEPWrite    = uintptr(0x40085507)
	iocEPRead     = uintptr(0xc0085508)
	iocConfigure  = uintptr(0x00005509)
	iocEpsInfo    = uintptr(0x83c0550b)
	iocEP0Stall   = uintptr(0x0000550c)
)
