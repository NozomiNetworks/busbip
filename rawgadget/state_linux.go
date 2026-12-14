//go:build linux

package rawgadget

import (
	"context"
	"sync/atomic"

	"busbip"
)

type enabledEndpoint struct {
	handle       uint16
	logical      uint8
	address      uint8
	direction    busbip.Direction
	transferType busbip.TransferType
	maxPacket    uint16
	interval     uint8
	iface        uint8
	alt          uint8
	rawIndex     int

	cancel context.CancelFunc
	done   chan struct{}
	tid    atomic.Int32 // OS thread ID of the worker goroutine (for signal delivery)
}

type deviceState struct {
	configured bool
	enabled    map[uint8]*enabledEndpoint
	usedRawEps map[int]bool
	epInfos    []rawEpInfo
}

func newDeviceState() deviceState {
	return deviceState{
		enabled:    make(map[uint8]*enabledEndpoint),
		usedRawEps: make(map[int]bool),
	}
}
