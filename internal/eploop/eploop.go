// Package eploop provides shared endpoint read/write loops for USB device
// backends that use blocking I/O (one goroutine per endpoint). It handles
// EINTR retries, context cancellation, proper ISO packet sizing, and handler
// dispatch - centralising logic that would otherwise be duplicated across
// backends like rawgadget and functionfs.
//
// Backends that use a request/response model (e.g. usbip) handle data
// transfers inline and do not need this package.
package eploop

import (
	"busbip"
	"context"
	"errors"
	"log"
	"os"
	"syscall"
	"time"
)

// Reader provides blocking read access to a USB endpoint.
type Reader interface {
	// Read blocks until data is available and returns up to maxSize bytes.
	// For isochronous endpoints each call returns one packet.
	Read(maxSize int) ([]byte, error)
}

// Writer provides blocking write access to a USB endpoint.
type Writer interface {
	// Write sends data to the host. For isochronous endpoints, data must
	// not exceed the endpoint's MaxPacketSize.
	Write(data []byte) error
}

// EndpointInfo describes the endpoint being served.
type EndpointInfo struct {
	Number       uint8               // logical endpoint number (1-15)
	Address      uint8               // wire address (for logging)
	TransferType busbip.TransferType // bulk, interrupt, or isochronous
	MaxPacket    int                 // maximum packet size in bytes
}

// Options configures the endpoint loop behaviour.
type Options struct {
	// IsShutdown reports whether err indicates a normal device shutdown
	// (e.g. ESHUTDOWN, ENODEV, fd closed). The loop exits silently when
	// this returns true. If nil, only ESHUTDOWN is treated as shutdown.
	IsShutdown func(error) bool

	Logger *log.Logger
}

func (o *Options) isShutdown(err error) bool {
	if o.IsShutdown != nil {
		return o.IsShutdown(err)
	}
	return errors.Is(err, syscall.ESHUTDOWN)
}

func (o *Options) logf(format string, args ...any) {
	if o.Logger != nil {
		o.Logger.Printf(format, args...)
	}
}

// RunOUT reads data from the endpoint and delivers it to the handler.
// It returns when ctx is cancelled or a fatal I/O error occurs.
func RunOUT(ctx context.Context, r Reader, handler busbip.Handler, ep EndpointInfo, opts Options) {
	readSize := ep.MaxPacket

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		data, err := r.Read(readSize)
		if err != nil {
			if errors.Is(err, syscall.EINTR) && ctx.Err() == nil {
				continue
			}
			// ENODATA is normal for ISO OUT endpoints when no data has
			// arrived yet - retry instead of treating it as fatal.
			if errors.Is(err, syscall.ENODATA) && ctx.Err() == nil {
				continue
			}
			if opts.isShutdown(err) || ctx.Err() != nil {
				return
			}
			opts.logf("OUT ep0x%02x read error: %v", ep.Address, err)
			return
		}
		if len(data) == 0 {
			continue
		}
		if _, err := handler.HandleData(ep.Number, busbip.DirOut, data); err != nil {
			opts.logf("OUT ep0x%02x handler error: %v", ep.Address, err)
		}
	}
}

// RunIN polls the handler for data and writes it to the endpoint.
// For isochronous endpoints data is chunked at MaxPacket; for bulk and
// interrupt endpoints larger chunks (page-sized) are used.
// It returns when ctx is cancelled or a fatal I/O error occurs.
func RunIN(ctx context.Context, w Writer, handler busbip.Handler, ep EndpointInfo, opts Options) {
	chunkSize := os.Getpagesize()
	if ep.TransferType == busbip.TransferIsochronous {
		chunkSize = ep.MaxPacket
	}

	var pending []byte

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if len(pending) == 0 {
			resp, err := handler.HandleData(ep.Number, busbip.DirIn, nil)
			if err != nil {
				time.Sleep(1 * time.Millisecond)
				continue
			}
			if len(resp) == 0 {
				time.Sleep(1 * time.Millisecond)
				continue
			}
			pending = resp
		}

		chunk := pending
		if len(chunk) > chunkSize {
			chunk = chunk[:chunkSize]
		}
		if err := w.Write(chunk); err != nil {
			if errors.Is(err, syscall.EINTR) && ctx.Err() == nil {
				continue
			}
			// ENODATA: the host hasn't started ISO transfers yet (common
			// for ISO IN when the host driver is still initialising).
			// Retry after a short sleep rather than aborting the worker.
			if errors.Is(err, syscall.ENODATA) && ctx.Err() == nil {
				time.Sleep(1 * time.Millisecond)
				continue
			}
			if opts.isShutdown(err) || ctx.Err() != nil {
				return
			}
			opts.logf("IN ep0x%02x write error: %v", ep.Address, err)
			return
		}
		pending = pending[len(chunk):]
	}
}
