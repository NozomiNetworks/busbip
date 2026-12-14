//go:build linux

package rawgadget

import "testing"

func TestGodebugAsyncPreemptOff(t *testing.T) {
	tests := []struct {
		godebug string
		want    bool
	}{
		{"", false},
		{"asyncpreemptoff=1", true},
		{"gctrace=1,asyncpreemptoff=1", true},
		{"asyncpreemptoff=1,gctrace=1", true},
		{"asyncpreemptoff=10", false}, // substring of the value must not match
		{"xasyncpreemptoff=1", false}, // different key
		{"asyncpreemptoff=0", false},
		{"asyncpreemptoff=1,asyncpreemptoff=0", false}, // last occurrence wins
		{"asyncpreemptoff=0,asyncpreemptoff=1", true},
	}
	for _, tt := range tests {
		if got := godebugAsyncPreemptOff(tt.godebug); got != tt.want {
			t.Errorf("godebugAsyncPreemptOff(%q) = %v, want %v", tt.godebug, got, tt.want)
		}
	}
}

func TestAppendRuntimeGoDebug(t *testing.T) {
	tests := []struct {
		current, setting, want string
	}{
		{"", "asyncpreemptoff=1", "asyncpreemptoff=1"},
		{"gctrace=1", "asyncpreemptoff=1", "gctrace=1,asyncpreemptoff=1"},
		{"asyncpreemptoff=1", "asyncpreemptoff=1", "asyncpreemptoff=1"},
		{"gctrace=1,asyncpreemptoff=1", "asyncpreemptoff=1", "gctrace=1,asyncpreemptoff=1"},
		// A substring hit must not suppress the append; the trailing
		// occurrence wins at runtime.
		{"asyncpreemptoff=10", "asyncpreemptoff=1", "asyncpreemptoff=10,asyncpreemptoff=1"},
	}
	for _, tt := range tests {
		if got := appendRuntimeGoDebug(tt.current, tt.setting); got != tt.want {
			t.Errorf("appendRuntimeGoDebug(%q, %q) = %q, want %q", tt.current, tt.setting, got, tt.want)
		}
	}
}
