//go:build linux

package rawgadget

import (
	"bytes"
	"errors"
	stdio "io"
	"log"
	"sync"
	"syscall"
	"testing"

	"busbip"
	"busbip/internal/usbdesc"
	"busbip/internal/usbstd"
)

type fakeRuntime struct {
	epInfos       []rawEpInfo
	ep0Reads      [][]byte
	ep0ReadCalls  []int
	ep0Writes     [][]byte
	ep0WriteZLP   []bool
	ep0WriteErr   error
	ep0StallErr   error
	stalls        int
	configures    int
	enabledDescs  []endpointDescriptor
	enabledHandle []uint16
	disabled      []uint16
	nextHandle    uint16
	lastInit      rawInit
	initCalls     int
}

func (f *fakeRuntime) Init(init rawInit) error {
	f.lastInit = init
	f.initCalls++
	return nil
}
func (f *fakeRuntime) Run() error                    { return nil }
func (f *fakeRuntime) EventFetch() (rawEvent, error) { return rawEvent{}, stdio.EOF }
func (f *fakeRuntime) EpsInfo() ([]rawEpInfo, error) {
	return append([]rawEpInfo(nil), f.epInfos...), nil
}
func (f *fakeRuntime) EP0Stall() error  { f.stalls++; return f.ep0StallErr }
func (f *fakeRuntime) Configure() error { f.configures++; return nil }
func (f *fakeRuntime) Close() error     { return nil }
func (f *fakeRuntime) EPRead(handle uint16, length int) ([]byte, error) {
	return nil, syscall.ESHUTDOWN
}
func (f *fakeRuntime) EPWrite(handle uint16, data []byte) error { return syscall.ESHUTDOWN }
func (f *fakeRuntime) EP0Write(data []byte, zlp bool) error {
	f.ep0Writes = append(f.ep0Writes, append([]byte(nil), data...))
	f.ep0WriteZLP = append(f.ep0WriteZLP, zlp)
	return f.ep0WriteErr
}
func (f *fakeRuntime) EP0Read(length int) ([]byte, error) {
	f.ep0ReadCalls = append(f.ep0ReadCalls, length)
	if len(f.ep0Reads) == 0 {
		if length == 0 {
			return nil, nil
		}
		return nil, errors.New("unexpected ep0 read")
	}
	data := f.ep0Reads[0]
	f.ep0Reads = f.ep0Reads[1:]
	if len(data) > length {
		data = data[:length]
	}
	return append([]byte(nil), data...), nil
}
func (f *fakeRuntime) EPEnable(desc endpointDescriptor) (uint16, error) {
	f.enabledDescs = append(f.enabledDescs, desc)
	f.nextHandle++
	f.enabledHandle = append(f.enabledHandle, f.nextHandle)
	return f.nextHandle, nil
}
func (f *fakeRuntime) EPDisable(handle uint16) error {
	f.disabled = append(f.disabled, handle)
	return nil
}

func discardTestLogger() *log.Logger {
	return log.New(stdio.Discard, "", 0)
}

type nopHandler struct{ busbip.DefaultHandler }

type countingHandler struct {
	busbip.DefaultHandler
	mu           sync.Mutex
	controlCalls int
}

func (h *countingHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.controlCalls++
	return nil, nil
}

func (h *countingHandler) Calls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.controlCalls
}

func basicConfig(handler busbip.Handler) busbip.DeviceConfig {
	return busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5678,
		BcdDevice:    0x0100,
		Manufacturer: "Test",
		Product:      "Raw Gadget",
		SerialNumber: "RG001",
		Logger:       discardTestLogger(),
		Interfaces: []busbip.InterfaceDesc{{
			Class:    busbip.DeviceClassVendorSpecific,
			SubClass: busbip.DeviceSubClassVendorSpecific,
			Protocol: busbip.DeviceProtocolVendorSpecific,
			Endpoints: []busbip.EndpointDesc{{
				Number:        1,
				Direction:     busbip.DirIn,
				MaxPacketSize: 8,
				TransferType:  busbip.TransferInterrupt,
				Interval:      10,
			}},
		}},
		Handler: handler,
	}
}

func makeSetup(bmRequestType, bRequest uint8, wValue, wIndex, wLength uint16) rawEvent {
	buf := make([]byte, 8)
	buf[0] = bmRequestType
	buf[1] = bRequest
	buf[2] = byte(wValue)
	buf[3] = byte(wValue >> 8)
	buf[4] = byte(wIndex)
	buf[5] = byte(wIndex >> 8)
	buf[6] = byte(wLength)
	buf[7] = byte(wLength >> 8)
	return rawEvent{Type: rawEventControl, Length: uint32(len(buf)), Data: buf}
}

func fakeEpInfo(addr uint32, dir busbip.Direction, transfer busbip.TransferType, maxPacket uint16) rawEpInfo {
	info := rawEpInfo{Addr: addr}
	info.Limits.MaxPacketLimit = maxPacket
	switch dir {
	case busbip.DirIn:
		info.Caps |= 1 << 4
	default:
		info.Caps |= 1 << 5
	}
	switch transfer {
	case busbip.TransferInterrupt:
		info.Caps |= 1 << 3
	case busbip.TransferIsochronous:
		info.Caps |= 1 << 1
	default:
		info.Caps |= 1 << 2
	}
	return info
}

func TestNewDeviceAcceptsHighSpeed(t *testing.T) {
	cfg := basicConfig(&nopHandler{})
	cfg.MaxSpeed = busbip.SpeedHigh
	dev, err := NewDevice(cfg)
	if err != nil {
		t.Fatalf("NewDevice with high speed: %v", err)
	}
	if got := dev.effectiveSpeed(); got != busbip.SpeedHigh {
		t.Fatalf("effectiveSpeed = %d, want %d", got, busbip.SpeedHigh)
	}
}

func TestEffectiveSpeedDefaultsToFull(t *testing.T) {
	dev, err := NewDevice(basicConfig(&nopHandler{}))
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	if got := dev.effectiveSpeed(); got != busbip.SpeedFull {
		t.Fatalf("effectiveSpeed = %d, want %d", got, busbip.SpeedFull)
	}
}

func TestHighSpeedBulkEndpointEnabledWith512(t *testing.T) {
	cfg := basicConfig(&nopHandler{})
	cfg.MaxSpeed = busbip.SpeedHigh
	cfg.Interfaces[0].Endpoints = []busbip.EndpointDesc{{
		Number:        1,
		Direction:     busbip.DirIn,
		MaxPacketSize: 64, // full-speed size; must be bumped to 512 at high speed
		TransferType:  busbip.TransferBulk,
	}}
	dev, err := NewDevice(cfg)
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	rt := &fakeRuntime{
		epInfos: []rawEpInfo{
			fakeEpInfo(rawEPAddrAny, busbip.DirIn, busbip.TransferBulk, 512),
		},
	}
	if err := dev.handleConnect(rt); err != nil {
		t.Fatalf("handleConnect: %v", err)
	}
	if err := dev.setConfiguration(rt, 1); err != nil {
		t.Fatalf("setConfiguration: %v", err)
	}
	if len(rt.enabledDescs) != 1 {
		t.Fatalf("enabled endpoints = %d, want 1", len(rt.enabledDescs))
	}
	if got := rt.enabledDescs[0].MaxPacketSize; got != 512 {
		t.Fatalf("enabled bulk MaxPacketSize = %d, want 512", got)
	}
}

func TestHandleControlEventDeviceDescriptor(t *testing.T) {
	dev, err := NewDevice(basicConfig(&nopHandler{}))
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	rt := &fakeRuntime{}

	setup := makeSetup(0x80, usbstd.ReqGetDescriptor, uint16(usbdesc.DescTypeDevice)<<8, 0, 18)
	if err := dev.handleControlEvent(rt, setup); err != nil {
		t.Fatalf("handleControlEvent: %v", err)
	}
	if len(rt.ep0Writes) != 1 {
		t.Fatalf("ep0 writes = %d, want 1", len(rt.ep0Writes))
	}
	if !bytes.Equal(rt.ep0Writes[0], dev.descriptors.Device) {
		t.Fatalf("device descriptor mismatch: got %v want %v", rt.ep0Writes[0], dev.descriptors.Device)
	}
}

func TestSetConfigurationEnablesEndpoints(t *testing.T) {
	dev, err := NewDevice(basicConfig(&nopHandler{}))
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	rt := &fakeRuntime{
		epInfos: []rawEpInfo{
			fakeEpInfo(rawEPAddrAny, busbip.DirIn, busbip.TransferInterrupt, 64),
		},
	}
	if err := dev.handleConnect(rt); err != nil {
		t.Fatalf("handleConnect: %v", err)
	}

	if err := dev.handleControlEvent(rt, makeSetup(0x00, usbstd.ReqSetConfiguration, 1, 0, 0)); err != nil {
		t.Fatalf("handleControlEvent: %v", err)
	}
	if rt.configures != 1 {
		t.Fatalf("configure calls = %d, want 1", rt.configures)
	}
	if len(rt.enabledDescs) != 1 {
		t.Fatalf("enabled endpoints = %d, want 1", len(rt.enabledDescs))
	}
	if rt.enabledDescs[0].EndpointAddress != 0x81 {
		t.Fatalf("enabled endpoint address = 0x%02x, want 0x81", rt.enabledDescs[0].EndpointAddress)
	}
	if len(rt.ep0ReadCalls) != 1 || rt.ep0ReadCalls[0] != 0 {
		t.Fatalf("set configuration ack reads = %v, want single zero-length read", rt.ep0ReadCalls)
	}
}

func TestSetInterfaceReconfiguresEndpoints(t *testing.T) {
	cfg := basicConfig(&nopHandler{})
	cfg.Interfaces[0].AlternateSettings = []busbip.InterfaceAltSetting{{
		Endpoints: []busbip.EndpointDesc{{
			Number:        2,
			Direction:     busbip.DirIn,
			MaxPacketSize: 8,
			TransferType:  busbip.TransferInterrupt,
			Interval:      10,
		}},
	}}

	dev, err := NewDevice(cfg)
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	rt := &fakeRuntime{
		epInfos: []rawEpInfo{
			fakeEpInfo(rawEPAddrAny, busbip.DirIn, busbip.TransferInterrupt, 64),
			fakeEpInfo(rawEPAddrAny, busbip.DirIn, busbip.TransferInterrupt, 64),
		},
	}
	if err := dev.handleConnect(rt); err != nil {
		t.Fatalf("handleConnect: %v", err)
	}
	if err := dev.setConfiguration(rt, 1); err != nil {
		t.Fatalf("setConfiguration: %v", err)
	}

	if err := dev.handleControlEvent(rt, makeSetup(0x01, usbstd.ReqSetInterface, 1, 0, 0)); err != nil {
		t.Fatalf("handleControlEvent: %v", err)
	}
	if len(rt.disabled) == 0 {
		t.Fatal("expected old endpoint to be disabled")
	}
	if got := rt.enabledDescs[len(rt.enabledDescs)-1].EndpointAddress; got != 0x82 {
		t.Fatalf("reconfigured endpoint address = 0x%02x, want 0x82", got)
	}
}

func TestSetConfigurationRejectsHighByte(t *testing.T) {
	dev, err := NewDevice(basicConfig(&nopHandler{}))
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	rt := &fakeRuntime{}

	if err := dev.handleControlEvent(rt, makeSetup(0x00, usbstd.ReqSetConfiguration, 0x0100, 0, 0)); err != nil {
		t.Fatalf("handleControlEvent: %v", err)
	}
	if rt.stalls != 1 {
		t.Fatalf("stall count = %d, want 1", rt.stalls)
	}
	if len(rt.ep0ReadCalls) != 0 {
		t.Fatalf("ep0 read calls = %v, want none", rt.ep0ReadCalls)
	}
}

func TestSetInterfaceRejectsHighBytesBeforeDelegating(t *testing.T) {
	handler := &countingHandler{}
	dev, err := NewDevice(basicConfig(handler))
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	rt := &fakeRuntime{}

	if err := dev.handleControlEvent(rt, makeSetup(0x01, usbstd.ReqSetInterface, 0x0100, 0x0100, 0)); err != nil {
		t.Fatalf("handleControlEvent: %v", err)
	}
	if rt.stalls != 1 {
		t.Fatalf("stall count = %d, want 1", rt.stalls)
	}
	if got := handler.Calls(); got != 0 {
		t.Fatalf("handler call count = %d, want 0", got)
	}
}

func TestBuildRuntimeDescriptorsAllowsAltReuseOfRawEndpoint(t *testing.T) {
	cfg := basicConfig(&nopHandler{})
	cfg.Interfaces[0].Endpoints = []busbip.EndpointDesc{{
		Number:        1,
		Direction:     busbip.DirIn,
		MaxPacketSize: 8,
		TransferType:  busbip.TransferInterrupt,
		Interval:      10,
	}}
	cfg.Interfaces[0].AlternateSettings = []busbip.InterfaceAltSetting{{
		Endpoints: []busbip.EndpointDesc{{
			Number:        1,
			Direction:     busbip.DirIn,
			MaxPacketSize: 8,
			TransferType:  busbip.TransferInterrupt,
			Interval:      10,
		}},
	}}

	dev, err := NewDevice(cfg)
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}

	_, err = dev.buildRuntimeDescriptors([]rawEpInfo{
		fakeEpInfo(rawEPAddrAny, busbip.DirIn, busbip.TransferInterrupt, 64),
	})
	if err != nil {
		t.Fatalf("buildRuntimeDescriptors: %v", err)
	}
}

// fixedRespHandler returns a caller-controlled payload for any control request,
// letting a test pin the exact control-IN response length.
type fixedRespHandler struct {
	busbip.DefaultHandler
	resp []byte
}

func (h *fixedRespHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	return append([]byte(nil), h.resp...), nil
}

// TestControlInShortMultipleNeedsZLP is the regression test for the missing
// zero-length packet on raw-gadget (issue-2). A control-IN response that is a
// nonzero multiple of bMaxPacketSize0 AND shorter than wLength must be
// terminated with a ZLP; otherwise a real host keeps waiting for the rest of
// wLength, times out, and resets the port, so enumeration never reaches
// SET_CONFIGURATION and the driver under test never binds. (Invisible over
// USB/IP, which frames transfers by length rather than packets.)
func TestControlInShortMultipleNeedsZLP(t *testing.T) {
	h := &fixedRespHandler{}
	dev, err := NewDevice(basicConfig(h))
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	mp := dev.ep0MaxPacket()
	if mp <= 0 {
		t.Fatalf("ep0MaxPacket = %d, want > 0", mp)
	}

	cases := []struct {
		name    string
		respLen int
		wLength uint16
		wantZLP bool
	}{
		{"short one-packet multiple", mp, uint16(mp) * 4, true},
		{"short two-packet multiple", mp * 2, uint16(mp) * 4, true},
		{"exact length, not short", mp, uint16(mp), false},
		{"short but not a multiple", mp + 1, uint16(mp) * 4, false},
		{"short non-boundary", mp - 1, uint16(mp) * 4, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.resp = make([]byte, tc.respLen)
			rt := &fakeRuntime{}
			// Vendor-class IN request (bmRequestType bits 5-6 set) is delegated
			// verbatim to the handler, so respLen drives the data-stage length.
			setup := makeSetup(0xC0, 0x01, 0, 0, tc.wLength)
			if err := dev.handleControlEvent(rt, setup); err != nil {
				t.Fatalf("handleControlEvent: %v", err)
			}
			if len(rt.ep0WriteZLP) != 1 {
				t.Fatalf("ep0 writes = %d, want 1", len(rt.ep0WriteZLP))
			}
			if rt.ep0WriteZLP[0] != tc.wantZLP {
				t.Fatalf("zlp = %v, want %v (respLen=%d wLength=%d mp=%d)",
					rt.ep0WriteZLP[0], tc.wantZLP, tc.respLen, tc.wLength, mp)
			}
		})
	}
}

// TestControlTransferToleratesHostReset is the regression test for treating a
// host-initiated ep0 teardown mid control transfer (the port reset Windows does
// between enumeration passes) as non-fatal, while still surfacing genuine
// errors. Without this, the simulator exits before the host re-enumerates.
func TestControlTransferToleratesHostReset(t *testing.T) {
	devSetup := makeSetup(0x80, usbstd.ReqGetDescriptor, uint16(usbdesc.DescTypeDevice)<<8, 0, 18)

	t.Run("shutdown error is non-fatal", func(t *testing.T) {
		dev, err := NewDevice(basicConfig(&nopHandler{}))
		if err != nil {
			t.Fatalf("NewDevice: %v", err)
		}
		rt := &fakeRuntime{ep0WriteErr: syscall.ESHUTDOWN}
		if err := dev.handleControlEvent(rt, devSetup); err != nil {
			t.Fatalf("host reset should be non-fatal, got: %v", err)
		}
	})

	t.Run("genuine error still propagates", func(t *testing.T) {
		dev, err := NewDevice(basicConfig(&nopHandler{}))
		if err != nil {
			t.Fatalf("NewDevice: %v", err)
		}
		boom := errors.New("boom")
		rt := &fakeRuntime{ep0WriteErr: boom}
		if err := dev.handleControlEvent(rt, devSetup); !errors.Is(err, boom) {
			t.Fatalf("genuine error should propagate, got: %v", err)
		}
	})
}

// rejectingHandler refuses every delegated control request, the way a class
// handler (e.g. MSC) does for an unknown bRequest.
type rejectingHandler struct{ busbip.DefaultHandler }

func (h *rejectingHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	return nil, errors.New("unsupported request")
}

// TestHostileControlTransferIsNotFatal is the regression test for the EP0
// mis-staging bug: staging that diverged from the raw_gadget kernel driver's
// pending-direction bookkeeping (ep0_in_pending only for IN requests with
// wLength > 0, ep0_out_pending otherwise) let a single hostile setup packet
// surface EBUSY out of handleControlEvent, which is fatal to Device.Run.
func TestHostileControlTransferIsNotFatal(t *testing.T) {
	t.Run("rejected OUT with consumed data stage", func(t *testing.T) {
		// Control-OUT with wLength>0: the data-stage EP0Read consumes the
		// kernel's ep0_out_pending flag, so once the handler rejects the
		// request a stall ioctl can only fail with EBUSY.
		dev, err := NewDevice(basicConfig(&rejectingHandler{}))
		if err != nil {
			t.Fatalf("NewDevice: %v", err)
		}
		rt := &fakeRuntime{
			ep0Reads:    [][]byte{make([]byte, 8)},
			ep0StallErr: syscall.EBUSY,
		}
		if err := dev.handleControlEvent(rt, makeSetup(0x40, 0x01, 0, 0, 8)); err != nil {
			t.Fatalf("rejected control-OUT should be non-fatal, got: %v", err)
		}
	})

	t.Run("IN with wLength zero acks via status read, not EP0Write", func(t *testing.T) {
		// IN direction with wLength==0 (e.g. setup 80 00 00 00 00 00 00 00)
		// leaves the kernel with ep0_out_pending armed; an EP0Write there
		// returns EBUSY. The transfer must be acknowledged with EP0Read(0).
		dev, err := NewDevice(basicConfig(&fixedRespHandler{}))
		if err != nil {
			t.Fatalf("NewDevice: %v", err)
		}
		rt := &fakeRuntime{ep0WriteErr: syscall.EBUSY}
		if err := dev.handleControlEvent(rt, makeSetup(0xC0, 0x01, 0, 0, 0)); err != nil {
			t.Fatalf("IN request with wLength==0 should be non-fatal, got: %v", err)
		}
		if len(rt.ep0Writes) != 0 {
			t.Fatalf("EP0Write calls = %d, want 0 for IN with wLength==0", len(rt.ep0Writes))
		}
		if len(rt.ep0ReadCalls) != 1 || rt.ep0ReadCalls[0] != 0 {
			t.Fatalf("status reads = %v, want single zero-length read", rt.ep0ReadCalls)
		}
	})

	t.Run("SET_CONFIGURATION with IN bit stalls before side effects", func(t *testing.T) {
		dev, err := NewDevice(basicConfig(&nopHandler{}))
		if err != nil {
			t.Fatalf("NewDevice: %v", err)
		}
		rt := &fakeRuntime{
			epInfos: []rawEpInfo{
				fakeEpInfo(rawEPAddrAny, busbip.DirIn, busbip.TransferInterrupt, 64),
			},
		}
		if err := dev.handleConnect(rt); err != nil {
			t.Fatalf("handleConnect: %v", err)
		}
		if err := dev.handleControlEvent(rt, makeSetup(0x80, usbstd.ReqSetConfiguration, 1, 0, 0)); err != nil {
			t.Fatalf("malformed SET_CONFIGURATION should be non-fatal, got: %v", err)
		}
		if rt.stalls != 1 {
			t.Fatalf("stall count = %d, want 1", rt.stalls)
		}
		if rt.configures != 0 || len(rt.enabledDescs) != 0 {
			t.Fatalf("side effects ran: configures=%d enabled=%d, want none", rt.configures, len(rt.enabledDescs))
		}
	})
}

// stuckDisableRuntime simulates a raw_gadget device whose EPDisable keeps
// failing with EINVAL because a URB is still queued (e.g. the cancellation
// signal was consumed in userspace before the worker entered the ioctl).
type stuckDisableRuntime struct {
	fakeRuntime
}

func (f *stuckDisableRuntime) EPDisable(handle uint16) error {
	f.disabled = append(f.disabled, handle)
	return syscall.EINVAL
}

// TestResetSurvivesStuckEPDisable is the regression test for the fatal half
// of the teardown race (finding f012): when EPDisable never stops returning
// EINVAL during a host-triggered RESET/DISCONNECT, retryEPDisable times out
// and that error used to propagate out of reset() and make Run return, which
// cmd binaries treat as fatal. reset() must instead log the degradation and
// continue - the endpoint state has already been dropped, matching the dwc2
// soft-teardown end state - so the event loop survives to the host's next
// enumeration pass. The signal-loss race itself (SIGUSR1 consumed between
// the worker's ctx.Done() check and the blocking ioctl) is inherently
// nondeterministic and is closed by interruptAndWaitWorkers re-signalling;
// it cannot be pinned down in a unit test.
func TestResetSurvivesStuckEPDisable(t *testing.T) {
	dev, err := NewDevice(basicConfig(&nopHandler{}))
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	rt := &stuckDisableRuntime{}
	rt.epInfos = []rawEpInfo{
		fakeEpInfo(rawEPAddrAny, busbip.DirIn, busbip.TransferInterrupt, 64),
	}
	if err := dev.handleConnect(rt); err != nil {
		t.Fatalf("handleConnect: %v", err)
	}
	if err := dev.setConfiguration(rt, 1); err != nil {
		t.Fatalf("setConfiguration: %v", err)
	}
	if err := dev.reset(rt); err != nil {
		t.Fatalf("reset must tolerate a stuck EPDisable during host teardown, got: %v", err)
	}
	if len(rt.disabled) == 0 {
		t.Fatal("expected EPDisable to be attempted")
	}
}
