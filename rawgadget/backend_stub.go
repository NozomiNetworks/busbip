//go:build !linux

package rawgadget

import (
	"context"
	"errors"

	"busbip"
)

func init() {
	busbip.RegisterBackend("rawgadget", func(opts map[string]string) (busbip.Backend, error) {
		return NewBackend(), nil
	})
}

type backend struct {
	opts []Option
}

var errBackendUnsupported = errors.New("rawgadget: unsupported on this platform (linux only)")

// NewBackend returns a stub backend on non-Linux platforms.
func NewBackend(opts ...Option) busbip.Backend {
	copied := append([]Option(nil), opts...)
	return &backend{opts: copied}
}

func (b *backend) Run(ctx context.Context, cfg busbip.DeviceConfig) error {
	return errBackendUnsupported
}

// EnsureAsyncPreemptOff is a no-op on non-Linux platforms.
func EnsureAsyncPreemptOff() error { return nil }
