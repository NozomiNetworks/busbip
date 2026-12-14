package isopacer

import (
	"testing"
	"time"

	"busbip"
)

func TestFrameUnitBySpeed(t *testing.T) {
	if got := frameUnit(busbip.SpeedFull); got != time.Millisecond {
		t.Errorf("full-speed frame unit = %v, want 1ms", got)
	}
	if got := frameUnit(busbip.SpeedHigh); got != 125*time.Microsecond {
		t.Errorf("high-speed frame unit = %v, want 125us", got)
	}
	if got := frameUnit(0); got != time.Millisecond {
		t.Errorf("default frame unit = %v, want 1ms", got)
	}
}

func TestPaceHighSpeedShorterThanFullSpeed(t *testing.T) {
	// At high speed the same interval/packet count should pace ~8x faster
	// (125us microframes vs 1ms frames). Measure the elapsed time for the
	// second call, which must wait for the scheduled slot.
	measure := func(speed busbip.Speed) time.Duration {
		p := &Pacer{}
		p.Pace(8, 1, speed) // primes nextTime and returns ~immediately
		start := time.Now()
		p.Pace(8, 1, speed)
		return time.Since(start)
	}

	hs := measure(busbip.SpeedHigh)
	fs := measure(busbip.SpeedFull)
	if hs >= fs {
		t.Errorf("high-speed pacing (%v) should be shorter than full-speed pacing (%v)", hs, fs)
	}
}

func TestPaceNoOpWhenZero(t *testing.T) {
	p := &Pacer{}
	start := time.Now()
	p.Pace(0, 1, busbip.SpeedHigh)
	p.Pace(8, 0, busbip.SpeedHigh)
	if elapsed := time.Since(start); elapsed > 10*time.Millisecond {
		t.Errorf("zero-arg Pace should not sleep, took %v", elapsed)
	}
}

func TestPaceClampsWireControlledAdvance(t *testing.T) {
	// numPackets and interval flow unvalidated off the wire. A hostile peer
	// sending Interval=0xFFFFFFFF at full speed would otherwise schedule
	// nextTime ~49.7 days ahead, wedging the connection goroutine in an
	// uncancelable sleep on the next iso URB. The advance must be clamped.
	p := &Pacer{}
	before := time.Now()
	p.Pace(1, 0xFFFFFFFF, busbip.SpeedFull)
	if adv := p.nextTime.Sub(before); adv > maxPaceAdvance+100*time.Millisecond {
		t.Errorf("nextTime advanced %v after hostile interval, want <= %v", adv, maxPaceAdvance)
	}

	// numPackets*interval*frameUnit overflows int64 without widened
	// arithmetic; the result must still land within the clamp and never
	// behind now (a negative advance would silently disable pacing).
	p2 := &Pacer{}
	before = time.Now()
	p2.Pace(0xFFFFFFFF, 0xFFFFFFFF, busbip.SpeedFull)
	if adv := p2.nextTime.Sub(before); adv < 0 || adv > maxPaceAdvance+100*time.Millisecond {
		t.Errorf("nextTime advanced %v on overflowing inputs, want within [0, %v]", adv, maxPaceAdvance)
	}
}
