// Package loopback provides a USB loopback handler for testing.
// Data written to any OUT endpoint is buffered and returned on the
// next IN read from the paired endpoint (OUT N -> IN N+1).
package loopback

import (
	"fmt"
	"sync"

	"busbip"
)

// Handler buffers data from OUT and returns it on IN, per endpoint pair.
// Each OUT endpoint is paired with the next IN endpoint (EP1 OUT -> EP2 IN, etc.).
type Handler struct {
	busbip.DefaultHandler
	mu   sync.Mutex
	bufs map[uint8][]byte // keyed by OUT endpoint number
}

// NewHandler creates a new loopback handler.
func NewHandler() *Handler {
	return &Handler{bufs: make(map[uint8][]byte)}
}

// maxBufferedBytes bounds each endpoint's loopback buffer. The handler is
// reachable from the network via the usbip backend (cmd/bulk), so a client
// that only sends OUT transfers must not grow the buffer without limit.
// Excess data is dropped, like a full hardware FIFO.
const maxBufferedBytes = 1 << 20 // 1 MiB

func (h *Handler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	switch dir {
	case busbip.DirOut:
		if avail := maxBufferedBytes - len(h.bufs[endpoint]); avail < len(data) {
			if avail < 0 {
				avail = 0
			}
			data = data[:avail]
		}
		h.bufs[endpoint] = append(h.bufs[endpoint], data...)
		return nil, nil
	case busbip.DirIn:
		// IN endpoint N reads from OUT endpoint N-1 (e.g., EP2 IN <- EP1 OUT).
		outEP := endpoint - 1
		buf := h.bufs[outEP]
		if len(buf) == 0 {
			return []byte{}, nil
		}
		h.bufs[outEP] = nil
		return buf, nil
	default:
		return nil, fmt.Errorf("unknown direction %d", dir)
	}
}
