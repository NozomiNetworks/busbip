package usbip

import (
	"context"

	"busbip"
)

type backend struct {
	opts []Option
}

func init() {
	busbip.RegisterBackend("usbip", func(opts map[string]string) (busbip.Backend, error) {
		var backendOpts []Option
		if addr := opts["addr"]; addr != "" {
			backendOpts = append(backendOpts, WithListenAddress(addr))
		}
		return NewBackend(backendOpts...), nil
	})
}

// NewBackend returns a generic busbip backend wrapper for USB/IP.
func NewBackend(opts ...Option) busbip.Backend {
	copied := append([]Option(nil), opts...)
	return &backend{opts: copied}
}

func (b *backend) Run(ctx context.Context, cfg busbip.DeviceConfig) error {
	cfg = busbip.ApplyHandlerDefaults(cfg)
	srv, err := NewServer(cfg, b.opts...)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	return srv.ListenAndServe()
}
