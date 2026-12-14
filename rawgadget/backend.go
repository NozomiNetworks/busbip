//go:build linux

package rawgadget

import (
	"context"
	"fmt"
	"os"
	"strings"

	"busbip"
)

type backend struct {
	opts []Option
}

func init() {
	busbip.RegisterBackend("rawgadget", func(opts map[string]string) (busbip.Backend, error) {
		var backendOpts []Option
		if opts["udc-driver"] != "" || opts["udc-device"] != "" {
			backendOpts = append(backendOpts, WithUDC(opts["udc-driver"], opts["udc-device"]))
		}
		if device := opts["raw-device"]; device != "" {
			backendOpts = append(backendOpts, WithDevicePath(device))
		}
		return NewBackend(backendOpts...), nil
	})
}

// NewBackend returns a generic busbip backend wrapper for Raw Gadget.
func NewBackend(opts ...Option) busbip.Backend {
	copied := append([]Option(nil), opts...)
	return &backend{opts: copied}
}

func (b *backend) Run(ctx context.Context, cfg busbip.DeviceConfig) error {
	if err := EnsureAsyncPreemptOff(); err != nil {
		return err
	}
	cfg = busbip.ApplyHandlerDefaults(cfg)
	dev, err := NewDevice(cfg, b.opts...)
	if err != nil {
		return err
	}
	return dev.Run(ctx)
}

// EnsureAsyncPreemptOff reports an error unless async preemption has been
// disabled via GODEBUG. Raw Gadget ioctls are sensitive to the SIGURG-based
// async preemption used by Go.
func EnsureAsyncPreemptOff() error {
	if godebugAsyncPreemptOff(os.Getenv("GODEBUG")) {
		return nil
	}
	return fmt.Errorf("rawgadget: requires GODEBUG=%s (current GODEBUG=%q); set it before starting the process", appendRuntimeGoDebug(os.Getenv("GODEBUG"), "asyncpreemptoff=1"), os.Getenv("GODEBUG"))
}

// godebugAsyncPreemptOff reports whether the GODEBUG value disables async
// preemption. GODEBUG is a comma-separated list of key=value settings and the
// last occurrence of a key wins, so a plain substring match is not enough
// (e.g. "asyncpreemptoff=10" must not count as "asyncpreemptoff=1").
func godebugAsyncPreemptOff(godebug string) bool {
	off := false
	for _, tok := range strings.Split(godebug, ",") {
		if v, ok := strings.CutPrefix(tok, "asyncpreemptoff="); ok {
			off = v == "1"
		}
	}
	return off
}

func appendRuntimeGoDebug(current, setting string) string {
	if current == "" {
		return setting
	}
	for _, tok := range strings.Split(current, ",") {
		if tok == setting {
			return current
		}
	}
	return current + "," + setting
}
