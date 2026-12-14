//go:build linux

// Package rawgadget implements a Linux USB gadget backend based on Raw Gadget.
//
// The intended model is lower-level:
// userspace serves EP0 requests directly, enables endpoints after
// configuration, and handles reset and altsetting changes explicitly.
package rawgadget

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"busbip"
	"busbip/internal/eploop"
	"busbip/internal/usbdesc"
	"busbip/internal/usbstd"
)

// Device exposes a virtual USB device through Linux Raw Gadget.
type Device struct {
	config      busbip.DeviceConfig
	opts        options
	logger      *log.Logger
	descriptors usbdesc.Set
	control     *usbstd.Control

	openRuntime func(string) (rawRuntime, error)

	resolvedUDCDriver string
	resolvedUDCDevice string

	mu    sync.Mutex
	state deviceState
}

// NewDevice validates the provided configuration and prepares a Raw Gadget
// backend instance.
func NewDevice(cfg busbip.DeviceConfig, opts ...Option) (*Device, error) {
	if cfg.Handler == nil {
		return nil, errors.New("busbip: Handler must not be nil")
	}
	if len(cfg.Interfaces) == 0 {
		return nil, errors.New("busbip: at least one interface is required")
	}
	if err := busbip.ValidateDeviceConfig(cfg); err != nil {
		return nil, err
	}

	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}

	logger := cfg.Logger
	if logger == nil {
		logger = log.New(os.Stdout, "rawgadget: ", log.LstdFlags)
	}
	busbip.WarnDeviceConfig(cfg, logger)

	descriptors := usbdesc.Build(&cfg)

	dev := &Device{
		config:      cfg,
		opts:        o,
		logger:      logger,
		descriptors: descriptors,
		openRuntime: openLinuxRuntime,
		state:       newDeviceState(),
	}
	dev.control = usbstd.New(dev.config.Handler, &dev.config, descriptors) // use &dev.config so Control references the Device-owned copy, not the stack-allocated parameter
	if cfg.Verbose {
		dev.control.SetVerbose(logger)
	}
	return dev, nil
}

// Run starts the Raw Gadget backend.
func (d *Device) Run(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	driver, device, err := d.resolveUDC()
	if err != nil {
		return err
	}
	d.resolvedUDCDriver = driver
	d.resolvedUDCDevice = device
	if !isRawGadgetAvailable(d.opts.device) {
		return fmt.Errorf("rawgadget: device node %s not found", d.opts.device)
	}

	rt, err := d.openRuntime(d.opts.device)
	if err != nil {
		return fmt.Errorf("rawgadget: open %s: %w", d.opts.device, err)
	}
	defer d.stopEndpointWorkers()
	defer rt.Close()

	init := rawInit{Speed: uint8(d.effectiveSpeed())}
	stringToKernelBytes(init.DriverName[:], driver)
	stringToKernelBytes(init.DeviceName[:], device)
	if err := rt.Init(init); err != nil {
		return fmt.Errorf("rawgadget: init: %w", err)
	}
	if err := rt.Run(); err != nil {
		return fmt.Errorf("rawgadget: run: %w", err)
	}

	for {
		type eventResult struct {
			event rawEvent
			err   error
		}
		eventCh := make(chan eventResult, 1)
		go func() {
			ev, err := rt.EventFetch()
			eventCh <- eventResult{event: ev, err: err}
		}()

		var ev rawEvent
		select {
		case <-ctx.Done():
			_ = rt.Close()
			return ctx.Err()
		case result := <-eventCh:
			if result.err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if errors.Is(result.err, syscall.EINTR) {
					continue
				}
				return fmt.Errorf("rawgadget: fetch event: %w", result.err)
			}
			ev = result.event
		}

		switch ev.Type {
		case rawEventConnect:
			if d.config.Verbose {
				d.logger.Printf("[EVENT] CONNECT")
			}
			if err := d.handleConnect(rt); err != nil {
				if errors.Is(err, syscall.EINTR) && ctx.Err() == nil {
					continue
				}
				return err
			}
		case rawEventControl:
			if err := d.handleControlEvent(rt, ev); err != nil {
				if errors.Is(err, syscall.EINTR) && ctx.Err() == nil {
					continue
				}
				return err
			}
		case rawEventReset, rawEventDisconnect:
			if d.config.Verbose {
				var evName string
				switch ev.Type {
				case rawEventDisconnect:
					evName = "DISCONNECT"
				default:
					evName = "RESET"
				}
				d.logger.Printf("[EVENT] %s", evName)
			}
			if err := d.reset(rt); err != nil {
				if errors.Is(err, syscall.EINTR) && ctx.Err() == nil {
					continue
				}
				return err
			}
		case rawEventSuspend, rawEventResume, rawEventInvalid:
			if d.config.Verbose {
				var evName string
				switch ev.Type {
				case rawEventResume:
					evName = "RESUME"
				case rawEventInvalid:
					evName = "INVALID"
				default:
					evName = "SUSPEND"
				}
				d.logger.Printf("[EVENT] %s", evName)
			}
		default:
			d.logger.Printf("ignoring raw-gadget event type %d", ev.Type)
		}
	}
}

func (d *Device) handleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	return d.control.Handle(setup, data)
}

// effectiveSpeed resolves the bus speed to emulate. An explicit WithSpeed option
// (non-zero) takes precedence; otherwise the DeviceConfig.MaxSpeed is used.
func (d *Device) effectiveSpeed() busbip.Speed {
	if d.opts.usbSpeed != 0 {
		return busbip.Speed(d.opts.usbSpeed)
	}
	return d.config.MaxSpeed.OrDefault()
}

func (d *Device) handleConnect(rt rawRuntime) error {
	epInfos, err := rt.EpsInfo()
	if err != nil {
		return fmt.Errorf("rawgadget: query endpoints: %w", err)
	}

	if d.config.Verbose {
		d.logger.Printf("[CONNECT] UDC reported %d hardware endpoints:", len(epInfos))
		for i, ep := range epInfos {
			name := strings.TrimRight(string(ep.Name[:]), "\x00")
			d.logger.Printf("[CONNECT]   [%d] name=%q addr=0x%02x caps=0x%08x maxpkt=%d",
				i, name, ep.Addr, uint32(ep.Caps), ep.Limits.MaxPacketLimit)
		}
	}

	descriptors, err := d.buildRuntimeDescriptors(epInfos)
	if err != nil {
		return err
	}

	if d.config.Verbose {
		d.logger.Printf("[CONNECT] device descriptor (%d bytes): %x", len(descriptors.Device), descriptors.Device)
		d.logger.Printf("[CONNECT] config descriptor (%d bytes): %x", len(descriptors.Config), descriptors.Config)
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.state = newDeviceState()
	d.state.epInfos = epInfos
	d.descriptors = descriptors
	d.control = usbstd.New(d.config.Handler, &d.config, descriptors)
	if d.config.Verbose {
		d.control.SetVerbose(d.logger)
	}
	return nil
}

func (d *Device) handleControlEvent(rt rawRuntime, ev rawEvent) error {
	if len(ev.Data) < 8 {
		return fmt.Errorf("rawgadget: short control event: %d bytes", len(ev.Data))
	}
	setup := parseSetupPacket(ev.Data[:8])

	if d.config.Verbose {
		d.logger.Printf("[EP0] CONTROL EVENT: bmRequestType=0x%02x bRequest=0x%02x wValue=0x%04x wIndex=0x%04x wLength=%d raw=%x",
			setup.BmRequestType, setup.BRequest, setup.WValue, setup.WIndex, setup.WLength, ev.Data[:8])
	}

	var data []byte
	var err error
	// dataConsumed tracks whether the wLength>0 OUT data stage has been read.
	// The raw_gadget kernel driver arms exactly one pending ep0 direction per
	// setup packet (ep0_in_pending only for IN requests with wLength > 0,
	// ep0_out_pending otherwise) and fails any further ep0 ioctl with EBUSY
	// once that flag has been consumed, so after this read neither a stall
	// nor a status-stage read is possible for the current setup packet.
	dataConsumed := false
	if setup.BmRequestType&0x80 == 0 && setup.WLength > 0 {
		data, err = rt.EP0Read(int(setup.WLength))
		if err != nil {
			if d.config.Verbose {
				d.logger.Printf("[EP0]   EP0Read(%d) failed: %v -> STALL", setup.WLength, err)
			}
			if stallErr := rt.EP0Stall(); stallErr != nil && !isShutdownErr(stallErr) && !errors.Is(stallErr, syscall.EBUSY) {
				return fmt.Errorf("rawgadget: stall after ep0 read error: %w", stallErr)
			}
			return nil
		}
		dataConsumed = true
		if d.config.Verbose {
			d.logger.Printf("[EP0]   EP0Read(%d) -> %d bytes: %x", setup.WLength, len(data), data)
		}
	}

	if setup.BmRequestType&0x60 == 0x00 {
		switch setup.BRequest {
		case usbstd.ReqSetConfiguration:
			if d.config.Verbose {
				d.logger.Printf("[EP0]   SET_CONFIGURATION(%d)", setup.WValue)
			}
			// USB 2.0 9.4.7: SET_CONFIGURATION is a no-data OUT request.
			// Reject deviations before executing any side effects; staging
			// the status read below against a mismatched kernel pending
			// direction would fail with EBUSY.
			if setup.BmRequestType != 0x00 || setup.WLength != 0 {
				return d.stallControl(rt, dataConsumed, fmt.Errorf("malformed SET_CONFIGURATION: bmRequestType=0x%02x wLength=%d", setup.BmRequestType, setup.WLength))
			}
			cfg, err := d.control.ValidateSetConfiguration(setup.WValue)
			if err != nil {
				return d.stallControl(rt, dataConsumed, err)
			}
			if err := d.setConfiguration(rt, cfg); err != nil {
				return d.stallControl(rt, dataConsumed, err)
			}
			_, err = rt.EP0Read(0)
			return d.completeControl(err)
		case usbstd.ReqSetInterface:
			if d.config.Verbose {
				d.logger.Printf("[EP0]   SET_INTERFACE(iface=%d, alt=%d)", setup.WIndex, setup.WValue)
			}
			// USB 2.0 9.4.10: SET_INTERFACE is a no-data OUT request.
			if setup.BmRequestType != 0x01 || setup.WLength != 0 {
				return d.stallControl(rt, dataConsumed, fmt.Errorf("malformed SET_INTERFACE: bmRequestType=0x%02x wLength=%d", setup.BmRequestType, setup.WLength))
			}
			iface, alt, err := d.control.ValidateSetInterface(setup.WIndex, setup.WValue)
			if err != nil {
				return d.stallControl(rt, dataConsumed, err)
			}
			if _, err := d.handleControl(setup, data); err != nil {
				return d.stallControl(rt, dataConsumed, err)
			}
			if err := d.setInterface(rt, iface, alt); err != nil {
				return d.stallControl(rt, dataConsumed, err)
			}
			_, err = rt.EP0Read(0)
			return d.completeControl(err)
		}
	}

	resp, err := d.handleControl(setup, data)
	if err != nil {
		if d.config.Verbose {
			d.logger.Printf("[EP0]   handleControl returned error: %v -> STALL", err)
		}
		return d.stallControl(rt, dataConsumed, err)
	}

	// Mirror the kernel's staging: EP0Write is only valid while ep0_in_pending
	// is armed, which requires both the IN direction bit and wLength > 0.
	if setup.BmRequestType&0x80 != 0 && setup.WLength > 0 {
		if len(resp) > int(setup.WLength) {
			resp = resp[:int(setup.WLength)]
		}
		if d.config.Verbose {
			d.logger.Printf("[EP0]   IN transfer -> EP0Write(%d bytes)", len(resp))
			if len(resp) > 0 && len(resp) <= 64 {
				d.logger.Printf("[EP0]     data: %x", resp)
			}
		}
		// A short control-IN response whose length is a nonzero multiple of
		// bMaxPacketSize0 needs a terminating zero-length packet, otherwise the
		// host keeps waiting for the rest of wLength and times out (then resets).
		zlp := len(resp) > 0 && int(setup.WLength) > len(resp) && len(resp)%d.ep0MaxPacket() == 0
		return d.completeControl(rt.EP0Write(resp, zlp))
	}
	// Everything else (an OUT request, or an IN request with wLength == 0)
	// leaves the kernel holding ep0_out_pending, unless the wLength>0 data
	// stage read above already consumed it. Acknowledge with the zero-length
	// status read only while that flag is still armed.
	if !dataConsumed {
		if d.config.Verbose {
			d.logger.Printf("[EP0]   no-data control -> EP0Read(0) for status")
		}
		_, err := rt.EP0Read(0)
		return d.completeControl(err)
	}
	return nil
}

func (d *Device) stallControl(rt rawRuntime, dataConsumed bool, cause error) error {
	d.logger.Printf("stalling control request: %v", cause)
	if dataConsumed {
		// The data-stage read already consumed the kernel's ep0 pending flag
		// for this setup packet, so a stall ioctl now can only fail with
		// EBUSY. Drop the transfer and move on to the next event.
		return nil
	}
	if err := rt.EP0Stall(); err != nil && !isShutdownErr(err) && !errors.Is(err, syscall.EBUSY) {
		return fmt.Errorf("rawgadget: ep0 stall: %w", err)
	}
	return nil
}

// completeControl converts a host-initiated teardown of endpoint 0 during a
// control transfer into a non-fatal outcome. Real xHCI hosts (notably Windows)
// reset the port between enumeration passes, which aborts the in-flight ep0
// transfer with ESHUTDOWN/ECONNRESET/ENODEV. Treating that as fatal kills the
// simulator before the host reaches SET_CONFIGURATION, so the function driver
// never binds and StartDevice-time descriptor parsing is never exercised.
// Instead we log and return nil, letting the event loop continue to the next
// CONNECT/RESET and the host's subsequent enumeration pass.
//
// EBUSY is likewise non-fatal: it means the ep0 ioctl was staged against a
// pending direction the kernel does not hold (a hostile or malformed setup
// packet desynced the transfer). One bad control transfer must never take
// down the device, so drop it and keep serving events.
func (d *Device) completeControl(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, syscall.EBUSY) {
		d.logger.Printf("rawgadget: dropping control transfer staged against wrong ep0 direction (EBUSY)")
		return nil
	}
	if isShutdownErr(err) {
		if d.config.Verbose {
			d.logger.Printf("[EP0]   control transfer interrupted by host reset/teardown: %v (continuing)", err)
		}
		return nil
	}
	return err
}

// ep0MaxPacket returns bMaxPacketSize0 (the control-endpoint max packet size)
// from the active device descriptor, defaulting to 64. It is used to decide
// when a short control-IN response requires a terminating zero-length packet.
func (d *Device) ep0MaxPacket() int {
	if len(d.descriptors.Device) > 7 && d.descriptors.Device[7] > 0 {
		return int(d.descriptors.Device[7])
	}
	return 64
}

func (d *Device) setConfiguration(rt rawRuntime, cfg uint8) error {
	if d.config.Verbose {
		d.logger.Printf("[CONFIG] setConfiguration(%d)", cfg)
	}
	if err := d.disableAllEndpoints(rt); err != nil {
		return err
	}
	// Update shared state (validates and clears alt settings).
	if err := d.control.SetConfiguration(cfg); err != nil {
		return err
	}
	if cfg == 0 {
		d.mu.Lock()
		d.state = newDeviceStateWithInfos(d.state.epInfos)
		d.mu.Unlock()
		return nil
	}

	endpoints, used, err := d.collectConfigEndpoints()
	if err != nil {
		return err
	}
	if d.config.Verbose {
		d.logger.Printf("[CONFIG] collected %d endpoints to enable", len(endpoints))
	}
	enabled := make(map[uint8]*enabledEndpoint, len(endpoints))
	for _, ep := range endpoints {
		cfgDesc := makeEndpointDescriptor(ep.address, ep.desc, d.effectiveSpeed())
		handle, err := rt.EPEnable(cfgDesc)
		if err != nil {
			for _, enabledEP := range enabled {
				_ = rt.EPDisable(enabledEP.handle)
			}
			return fmt.Errorf("rawgadget: enable endpoint 0x%02x: %w", ep.address, err)
		}
		if d.config.Verbose {
			dir := "OUT"
			if ep.desc.Direction == busbip.DirIn {
				dir = "IN"
			}
			d.logger.Printf("[CONFIG]   enabled EP 0x%02x (%s, %s, maxpkt=%d) -> handle=%d",
				ep.address, dir, transferTypeName(ep.desc.TransferType), ep.desc.MaxPacketSize, handle)
		}
		enabled[ep.address] = &enabledEndpoint{
			handle:       handle,
			logical:      ep.desc.Number,
			address:      ep.address,
			direction:    ep.desc.Direction,
			transferType: ep.desc.TransferType,
			maxPacket:    ep.desc.MaxPacketSize,
			interval:     ep.desc.Interval,
			iface:        ep.iface,
			alt:          ep.alt,
			rawIndex:     ep.rawIndex,
		}
	}
	if err := rt.Configure(); err != nil {
		for _, enabledEP := range enabled {
			_ = rt.EPDisable(enabledEP.handle)
		}
		return fmt.Errorf("rawgadget: configure: %w", err)
	}

	d.mu.Lock()
	d.state.configured = true
	d.state.enabled = enabled
	d.state.usedRawEps = used
	d.mu.Unlock()

	if d.config.Verbose {
		d.logger.Printf("[CONFIG] device configured, %d endpoints active, starting workers", len(enabled))
	}
	for _, ep := range enabled {
		d.startEndpointWorker(rt, ep)
	}
	return nil
}

func transferTypeName(t busbip.TransferType) string {
	switch t {
	case busbip.TransferBulk:
		return "BULK"
	case busbip.TransferInterrupt:
		return "INTERRUPT"
	case busbip.TransferIsochronous:
		return "ISOCHRONOUS"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", t)
	}
}

func (d *Device) setInterface(rt rawRuntime, ifaceNum, alt uint8) error {
	if int(ifaceNum) >= len(d.config.Interfaces) {
		return fmt.Errorf("rawgadget: interface %d out of range", ifaceNum)
	}
	if !d.control.IsValidAltSetting(ifaceNum, alt) {
		return fmt.Errorf("rawgadget: invalid alt setting %d for interface %d", alt, ifaceNum)
	}

	d.mu.Lock()
	configured := d.state.configured
	d.mu.Unlock()
	if !configured {
		return nil
	}

	// Tear down only the endpoints belonging to this interface.
	// Cancel workers, then interrupt any blocked EP I/O via signal so the
	// kernel dequeues the URB and the worker can exit. Once workers have
	// exited, EPDisable succeeds because urb_queued is false.
	oldEps := d.takeInterfaceEndpoints(ifaceNum)
	for _, ep := range oldEps {
		if ep.cancel != nil {
			ep.cancel()
		}
	}
	interruptAndWaitWorkers(oldEps, 500*time.Millisecond)
	for _, ep := range oldEps {
		if err := retryEPDisable(rt, ep, 100*time.Millisecond); err != nil {
			return fmt.Errorf("rawgadget: disable endpoint 0x%02x: %w", ep.address, err)
		}
	}
	d.releaseUsedRawEps(oldEps)

	endpoints, _, err := d.planEndpointsForInterface(ifaceNum, alt)
	if err != nil {
		return err
	}
	var newlyEnabled []*enabledEndpoint
	for _, ep := range endpoints {
		handle, err := rt.EPEnable(makeEndpointDescriptor(ep.address, ep.desc, d.effectiveSpeed()))
		if err != nil {
			for _, enabledEP := range newlyEnabled {
				_ = rt.EPDisable(enabledEP.handle)
			}
			return fmt.Errorf("rawgadget: enable endpoint 0x%02x: %w", ep.address, err)
		}
		newlyEnabled = append(newlyEnabled, &enabledEndpoint{
			handle:       handle,
			logical:      ep.desc.Number,
			address:      ep.address,
			direction:    ep.desc.Direction,
			transferType: ep.desc.TransferType,
			maxPacket:    ep.desc.MaxPacketSize,
			interval:     ep.desc.Interval,
			iface:        ep.iface,
			alt:          ep.alt,
			rawIndex:     ep.rawIndex,
		})
	}

	d.mu.Lock()
	for _, ep := range newlyEnabled {
		d.state.enabled[ep.address] = ep
		d.state.usedRawEps[ep.rawIndex] = true
	}
	d.mu.Unlock()
	_ = d.control.SetAltSetting(ifaceNum, alt)

	for _, ep := range newlyEnabled {
		d.startEndpointWorker(rt, ep)
	}
	return nil
}

func (d *Device) reset(rt rawRuntime) error {
	if d.useSoftResetTeardown() {
		if d.config.Verbose {
			d.logger.Printf("[RESET] using soft endpoint teardown for UDC driver %q", d.currentUDCDriver())
		}
		d.control.Reset()
		d.stopEndpointWorkersAndForgetState()
		return nil
	}
	d.control.Reset()
	if err := d.disableAllEndpoints(rt); err != nil {
		// Host-triggered teardown must always converge without making Run
		// return: disableAllEndpoints has already cancelled the workers and
		// dropped the userspace endpoint state (the same end state as the
		// dwc2 soft teardown above), so a lingering EPDisable failure only
		// means the kernel is still unwinding a queued URB, which the UDC
		// cleans up as part of the bus reset. Propagating the error would
		// kill the event loop (cmd binaries treat a Run error as fatal),
		// turning a recoverable host reset into a device crash.
		d.logger.Printf("[RESET] endpoint teardown incomplete: %v (continuing)", err)
	}
	return nil
}

func (d *Device) currentUDCDriver() string {
	if d.resolvedUDCDriver != "" {
		return d.resolvedUDCDriver
	}
	return d.opts.udcDriver
}

func (d *Device) useSoftResetTeardown() bool {
	// Raspberry Pi's dwc2 UDC is noticeably more fragile than dummy_udc here:
	// after host crashes/resets, forcing EPDisable immediately after interrupting
	// blocked endpoint I/O can wedge the controller. On RESET/DISCONNECT, prefer
	// a softer teardown that stops workers and drops userspace state, letting the
	// UDC clean up queued requests in-kernel.
	return strings.EqualFold(d.currentUDCDriver(), "dwc2")
}

func (d *Device) stopEndpointWorkersAndForgetState() {
	d.mu.Lock()
	enabled := make([]*enabledEndpoint, 0, len(d.state.enabled))
	for _, ep := range d.state.enabled {
		enabled = append(enabled, ep)
	}
	epInfos := append([]rawEpInfo(nil), d.state.epInfos...)
	d.state = newDeviceState()
	d.state.epInfos = epInfos
	d.mu.Unlock()

	for _, ep := range enabled {
		if ep.cancel != nil {
			ep.cancel()
		}
	}

	// On dwc2, even signal-interrupting blocked EP I/O during RESET/DISCONNECT
	// appears capable of wedging the controller. Be maximally conservative here:
	// drop userspace state and let the kernel/UDC unwind outstanding requests on
	// its own. Some worker goroutines may linger until the old endpoint handles
	// naturally fail, but that is preferable to hard-locking the whole device.
	if d.useSoftResetTeardown() {
		return
	}

	interruptAndWaitWorkers(enabled, 500*time.Millisecond)
}

func (d *Device) disableAllEndpoints(rt rawRuntime) error {
	d.mu.Lock()
	enabled := make([]*enabledEndpoint, 0, len(d.state.enabled))
	for _, ep := range d.state.enabled {
		enabled = append(enabled, ep)
	}
	epInfos := append([]rawEpInfo(nil), d.state.epInfos...)
	d.state = newDeviceState()
	d.state.epInfos = epInfos
	d.mu.Unlock()

	for _, ep := range enabled {
		if ep.cancel != nil {
			ep.cancel()
		}
	}
	interruptAndWaitWorkers(enabled, 500*time.Millisecond)
	for _, ep := range enabled {
		if err := retryEPDisable(rt, ep, 100*time.Millisecond); err != nil {
			return fmt.Errorf("rawgadget: disable endpoint 0x%02x: %w", ep.address, err)
		}
	}
	return nil
}

func (d *Device) stopEndpointWorkers() {
	d.mu.Lock()
	enabled := make([]*enabledEndpoint, 0, len(d.state.enabled))
	for _, ep := range d.state.enabled {
		enabled = append(enabled, ep)
	}
	d.mu.Unlock()

	for _, ep := range enabled {
		if ep.cancel != nil {
			ep.cancel()
		}
	}
	interruptAndWaitWorkers(enabled, 500*time.Millisecond)
}

// rawTransport adapts a rawRuntime endpoint to eploop.Reader / eploop.Writer.
type rawTransport struct {
	rt     rawRuntime
	handle uint16
}

func (t *rawTransport) Read(maxSize int) ([]byte, error) { return t.rt.EPRead(t.handle, maxSize) }
func (t *rawTransport) Write(data []byte) error          { return t.rt.EPWrite(t.handle, data) }

func (d *Device) startEndpointWorker(rt rawRuntime, ep *enabledEndpoint) {
	ctx, cancel := context.WithCancel(context.Background())
	ep.cancel = cancel
	ep.done = make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		ep.tid.Store(int32(syscall.Gettid()))
		defer ep.tid.Store(0)
		defer close(ep.done)

		transport := &rawTransport{rt: rt, handle: ep.handle}
		info := eploop.EndpointInfo{
			Number:       ep.logical,
			Address:      ep.address,
			TransferType: ep.transferType,
			MaxPacket:    int(ep.maxPacket),
		}
		opts := eploop.Options{
			IsShutdown: isShutdownErr,
			Logger:     d.logger,
		}

		if ep.direction == busbip.DirOut {
			eploop.RunOUT(ctx, transport, d.config.Handler, info, opts)
		} else {
			eploop.RunIN(ctx, transport, d.config.Handler, info, opts)
		}
	}()
}

// interruptAndWaitWorkers interrupts blocked endpoint I/O and waits for the
// worker goroutines to exit, re-sending SIGUSR1 every 10ms until each
// worker's done channel closes or the per-endpoint timeout expires. A single
// one-shot signal can be lost: if it is delivered while the worker thread is
// still in userspace (between its ctx.Done() check and the next
// EPRead/EPWrite ioctl), Go's handler consumes it as a no-op and the worker
// then blocks in the kernel with nothing left to wake it.
func interruptAndWaitWorkers(eps []*enabledEndpoint, timeout time.Duration) {
	interruptWorkers(eps)
	for _, ep := range eps {
		if ep.done == nil {
			continue
		}
		deadline := time.Now().Add(timeout)
	wait:
		for {
			select {
			case <-ep.done:
				break wait
			case <-time.After(10 * time.Millisecond):
				if time.Now().After(deadline) {
					break wait
				}
				interruptWorkers([]*enabledEndpoint{ep})
			}
		}
	}
}

// interruptWorkers sends SIGUSR1 to each worker's OS thread, causing
// the kernel's wait_for_completion_interruptible inside EPRead/EPWrite
// to dequeue the pending URB and return EINTR to userspace.
func interruptWorkers(eps []*enabledEndpoint) {
	installSIGUSR1Handler()
	pid := syscall.Getpid()
	for _, ep := range eps {
		tid := int(ep.tid.Load())
		if tid != 0 {
			_ = syscall.Tgkill(pid, tid, syscall.SIGUSR1)
		}
	}
}

var sigusr1Once sync.Once

// installSIGUSR1Handler ensures SIGUSR1 has a real signal handler (not
// SIG_IGN). signal.Notify installs Go's sighandler, so the kernel
// actually delivers the signal to the thread, interrupting
// wait_for_completion_interruptible inside EPRead/EPWrite. Without this,
// signal.Ignore would set SIG_IGN and the kernel would silently discard
// the signal, making tgkill useless.
//
// WARNING: this installs a process-global SIGUSR1 handler. Applications that
// already use SIGUSR1 for their own purposes will have their handler replaced
// by this one. The rawgadget package requires exclusive use of SIGUSR1 for
// endpoint worker cancellation.
func installSIGUSR1Handler() {
	sigusr1Once.Do(func() {
		ch := make(chan os.Signal, 64)
		signal.Notify(ch, syscall.SIGUSR1)
		go func() {
			for range ch {
			}
		}()
	})
}

// retryEPDisable retries EPDisable until it succeeds or the timeout expires.
// The raw_gadget kernel module refuses EPDisable while a URB is queued
// (returns EINVAL). After interruptWorkers, the URB is being dequeued; this
// retry loop waits for the dequeue to complete.
func retryEPDisable(rt rawRuntime, ep *enabledEndpoint, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		err := rt.EPDisable(ep.handle)
		if err == nil {
			return nil
		}
		if isShutdownErr(err) {
			return nil
		}
		if !errors.Is(err, syscall.EINVAL) {
			return err
		}
		lastErr = err
		if time.Now().After(deadline) {
			return fmt.Errorf("rawgadget: EPDisable timed out after %v: %w", timeout, lastErr)
		}
		time.Sleep(1 * time.Millisecond)
	}
}

func (d *Device) takeInterfaceEndpoints(ifaceNum uint8) []*enabledEndpoint {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []*enabledEndpoint
	for addr, ep := range d.state.enabled {
		if ep.iface == ifaceNum {
			out = append(out, ep)
			delete(d.state.enabled, addr)
		}
	}
	return out
}

func (d *Device) releaseUsedRawEps(eps []*enabledEndpoint) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, ep := range eps {
		delete(d.state.usedRawEps, ep.rawIndex)
	}
}

type plannedEndpoint struct {
	desc     busbip.EndpointDesc
	address  uint8
	iface    uint8
	alt      uint8
	rawIndex int
}

func (d *Device) collectConfigEndpoints() ([]plannedEndpoint, map[int]bool, error) {
	return d.collectEndpointsWithAltOverride(0xff, 0)
}

func (d *Device) collectEndpointsWithAltOverride(ifaceOverride, altOverride uint8) ([]plannedEndpoint, map[int]bool, error) {
	d.mu.Lock()
	epInfos := append([]rawEpInfo(nil), d.state.epInfos...)
	d.mu.Unlock()

	used := make(map[int]bool)
	var endpoints []plannedEndpoint
	for ifNum, iface := range d.config.Interfaces {
		alt := d.control.AltSetting(uint8(ifNum))
		if uint8(ifNum) == ifaceOverride {
			alt = altOverride
		}
		descs := iface.Endpoints
		if alt > 0 {
			descs = iface.AlternateSettings[alt-1].Endpoints
		}
		for _, ep := range descs {
			ep = busbip.AdjustEndpointForSpeed(ep, d.effectiveSpeed())
			addr, rawIndex, err := matchEndpoint(epInfos, used, ep)
			if err != nil {
				return nil, nil, fmt.Errorf("interface %d endpoint %d: %w", ifNum, ep.Number, err)
			}
			used[rawIndex] = true
			endpoints = append(endpoints, plannedEndpoint{
				desc:     ep,
				address:  addr,
				iface:    uint8(ifNum),
				alt:      alt,
				rawIndex: rawIndex,
			})
		}
	}
	return endpoints, used, nil
}

// planEndpointsForInterface produces the endpoints that should be enabled for a
// single interface at a given altsetting, respecting raw endpoints already in
// use by other interfaces.
func (d *Device) planEndpointsForInterface(ifaceNum, alt uint8) ([]plannedEndpoint, map[int]bool, error) {
	d.mu.Lock()
	epInfos := append([]rawEpInfo(nil), d.state.epInfos...)
	used := make(map[int]bool, len(d.state.usedRawEps))
	for k, v := range d.state.usedRawEps {
		used[k] = v
	}
	d.mu.Unlock()

	if int(ifaceNum) >= len(d.config.Interfaces) {
		return nil, nil, fmt.Errorf("rawgadget: interface %d out of range", ifaceNum)
	}
	iface := d.config.Interfaces[ifaceNum]
	descs := iface.Endpoints
	if alt > 0 {
		descs = iface.AlternateSettings[alt-1].Endpoints
	}

	var endpoints []plannedEndpoint
	for _, ep := range descs {
		ep = busbip.AdjustEndpointForSpeed(ep, d.effectiveSpeed())
		addr, rawIndex, err := matchEndpoint(epInfos, used, ep)
		if err != nil {
			return nil, nil, fmt.Errorf("interface %d endpoint %d: %w", ifaceNum, ep.Number, err)
		}
		used[rawIndex] = true
		endpoints = append(endpoints, plannedEndpoint{
			desc:     ep,
			address:  addr,
			iface:    ifaceNum,
			alt:      alt,
			rawIndex: rawIndex,
		})
	}
	return endpoints, used, nil
}

func matchEndpoint(epInfos []rawEpInfo, used map[int]bool, ep busbip.EndpointDesc) (uint8, int, error) {
	wantAddr := busbip.WireEndpointAddress(ep.Number, ep.Direction)
	var fixedAddr uint8
	bestFixed := -1
	bestAny := -1

	for i, info := range epInfos {
		if used[i] || !matchesEndpointInfo(info, ep) {
			continue
		}
		switch info.Addr {
		case uint32(wantAddr):
			return wantAddr, i, nil
		case rawEPAddrAny:
			if bestAny == -1 {
				bestAny = i
			}
		default:
			if bestFixed == -1 {
				bestFixed = i
				fixedAddr = busbip.WireEndpointAddress(uint8(info.Addr), ep.Direction)
			}
		}
	}

	if bestFixed >= 0 {
		return fixedAddr, bestFixed, nil
	}
	if bestAny >= 0 {
		return wantAddr, bestAny, nil
	}
	return 0, -1, fmt.Errorf("no compatible raw endpoint")
}

func matchesEndpointInfo(info rawEpInfo, ep busbip.EndpointDesc) bool {
	if ep.MaxPacketSize > info.Limits.MaxPacketLimit {
		return false
	}
	switch ep.Direction {
	case busbip.DirIn:
		if !info.Caps.hasDirIn() {
			return false
		}
	default:
		if !info.Caps.hasDirOut() {
			return false
		}
	}

	switch ep.TransferType {
	case busbip.TransferInterrupt:
		return info.Caps.hasTypeInt()
	case busbip.TransferIsochronous:
		return info.Caps.hasTypeIso()
	default:
		return info.Caps.hasTypeBulk()
	}
}

func parseSetupPacket(data []byte) busbip.SetupPacket {
	return busbip.SetupPacket{
		BmRequestType: data[0],
		BRequest:      data[1],
		WValue:        binary.LittleEndian.Uint16(data[2:4]),
		WIndex:        binary.LittleEndian.Uint16(data[4:6]),
		WLength:       binary.LittleEndian.Uint16(data[6:8]),
	}
}

func (d *Device) resolveUDC() (string, string, error) {
	if d.opts.udcDriver != "" && d.opts.udcDevice != "" {
		return d.opts.udcDriver, d.opts.udcDevice, nil
	}

	entries, err := os.ReadDir("/sys/class/udc")
	if err != nil {
		return "", "", fmt.Errorf("rawgadget: list UDCs: %w", err)
	}

	var chosen string
	for _, entry := range entries {
		name := entry.Name()
		if strings.Contains(name, "dummy") {
			chosen = name
			break
		}
		if chosen == "" {
			chosen = name
		}
	}
	if chosen == "" {
		return "", "", errors.New("rawgadget: no UDCs available")
	}

	driver := d.opts.udcDriver
	if driver == "" {
		ueventPath := filepath.Join("/sys/class/udc", chosen, "uevent")
		data, err := os.ReadFile(ueventPath)
		if err != nil {
			return "", "", fmt.Errorf("rawgadget: read %s: %w", ueventPath, err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "USB_UDC_NAME=") {
				driver = strings.TrimPrefix(line, "USB_UDC_NAME=")
				break
			}
		}
		if driver == "" {
			return "", "", fmt.Errorf("rawgadget: UDC driver name not found for %s", chosen)
		}
	}

	device := d.opts.udcDevice
	if device == "" {
		device = chosen
	}
	return driver, device, nil
}

func isShutdownErr(err error) bool {
	return errors.Is(err, syscall.EINTR) ||
		errors.Is(err, syscall.EBADF) ||
		errors.Is(err, syscall.ENODEV) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ESHUTDOWN)
}

func newDeviceStateWithInfos(epInfos []rawEpInfo) deviceState {
	state := newDeviceState()
	state.epInfos = append([]rawEpInfo(nil), epInfos...)
	return state
}

func (d *Device) buildRuntimeDescriptors(epInfos []rawEpInfo) (usbdesc.Set, error) {
	cfg := d.config
	cfg.Interfaces = append([]busbip.InterfaceDesc(nil), d.config.Interfaces...)

	used := make(map[int]bool)
	for i, iface := range d.config.Interfaces {
		clone := iface
		clone.Endpoints = append([]busbip.EndpointDesc(nil), iface.Endpoints...)
		usedByOtherIfaces := cloneUsedMap(used)
		ifaceUsed := cloneUsedMap(usedByOtherIfaces)
		for j, ep := range clone.Endpoints {
			addr, rawIndex, err := matchEndpoint(epInfos, ifaceUsed, ep)
			if err != nil {
				return usbdesc.Set{}, fmt.Errorf("rawgadget: map interface %d alt0 endpoint %d: %w", i, ep.Number, err)
			}
			ifaceUsed[rawIndex] = true
			used[rawIndex] = true
			clone.Endpoints[j].Number = addr & 0x0f
			if addr&0x80 != 0 {
				clone.Endpoints[j].Direction = busbip.DirIn
			} else {
				clone.Endpoints[j].Direction = busbip.DirOut
			}
		}

		clone.AlternateSettings = append([]busbip.InterfaceAltSetting(nil), iface.AlternateSettings...)
		for altIdx, alt := range iface.AlternateSettings {
			altClone := alt
			altClone.Endpoints = append([]busbip.EndpointDesc(nil), alt.Endpoints...)
			altUsed := cloneUsedMap(usedByOtherIfaces)
			for j, ep := range altClone.Endpoints {
				addr, rawIndex, err := matchEndpoint(epInfos, altUsed, ep)
				if err != nil {
					return usbdesc.Set{}, fmt.Errorf("rawgadget: map interface %d alt%d endpoint %d: %w", i, altIdx+1, ep.Number, err)
				}
				altUsed[rawIndex] = true
				altClone.Endpoints[j].Number = addr & 0x0f
				if addr&0x80 != 0 {
					altClone.Endpoints[j].Direction = busbip.DirIn
				} else {
					altClone.Endpoints[j].Direction = busbip.DirOut
				}
			}
			clone.AlternateSettings[altIdx] = altClone
		}
		cfg.Interfaces[i] = clone
	}

	return usbdesc.Build(&cfg), nil
}

func cloneUsedMap(src map[int]bool) map[int]bool {
	dst := make(map[int]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
