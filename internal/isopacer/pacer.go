// Package isopacer provides timing control for isochronous USB transfers.
// It paces responses to simulate real-time audio/video consumption, preventing
// the host's timing reference from drifting. Without pacing, backends that
// process URBs faster than real-time (e.g. over TCP) cause audio glitches.
package isopacer

import (
	"sync"
	"time"

	"busbip"
)

// Pacer tracks expected timing for isochronous responses.
type Pacer struct {
	mu       sync.Mutex
	nextTime time.Time
}

// frameUnit returns the duration of a single URB interval tick for the given
// speed. At full speed the URB interval is expressed in 1 ms frames; at high
// speed it is expressed in 125 us microframes.
func frameUnit(speed busbip.Speed) time.Duration {
	if speed.OrDefault() == busbip.SpeedHigh {
		return 125 * time.Microsecond
	}
	return time.Millisecond
}

// maxPaceAdvance bounds how far a single Pace call may advance nextTime (and
// therefore how long a single Pace call may sleep). Legitimate isochronous
// URBs describe far less than a second of bus time; numPackets and interval
// are wire-controlled and must not be able to pin the connection goroutine
// in a multi-day uncancelable sleep or to overflow time.Duration.
const maxPaceAdvance = time.Second

// Pace sleeps until the next isochronous response should be sent. numPackets is
// the count of ISO packets in the URB. interval is the URB's Interval field
// (full-speed frames, or high-speed microframes; 1 for bInterval=1). speed
// selects the per-tick duration. If interval is 0 (e.g. in unit tests), no
// pacing is performed.
func (p *Pacer) Pace(numPackets, interval uint32, speed busbip.Speed) {
	if interval == 0 || numPackets == 0 {
		return
	}

	p.mu.Lock()
	now := time.Now()

	if p.nextTime.IsZero() || now.Sub(p.nextTime) > 50*time.Millisecond {
		p.nextTime = now
	}

	target := p.nextTime
	// Widen to uint64 so numPackets*interval cannot overflow, and clamp the
	// advance so wire-controlled fields cannot schedule a far-future nextTime.
	unit := frameUnit(speed)
	advance := maxPaceAdvance
	if ticks := uint64(numPackets) * uint64(interval); ticks <= uint64(maxPaceAdvance/unit) {
		advance = time.Duration(ticks) * unit
	}
	p.nextTime = p.nextTime.Add(advance)
	if p.nextTime.Sub(now) > maxPaceAdvance {
		p.nextTime = now.Add(maxPaceAdvance)
	}
	p.mu.Unlock()

	if delay := time.Until(target); delay > 0 {
		if delay > maxPaceAdvance {
			delay = maxPaceAdvance
		}
		time.Sleep(delay)
	}
}
