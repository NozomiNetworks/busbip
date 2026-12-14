//go:build !linux

package rawgadget

// ReexecWithAsyncPreemptOff is unsupported on non-Linux platforms.
func ReexecWithAsyncPreemptOff() error { return nil }
