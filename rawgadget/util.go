//go:build linux

package rawgadget

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

// ReexecWithAsyncPreemptOff re-executes the current process with
// GODEBUG=asyncpreemptoff=1 appended if it is not already present.
//
// This is intended for explicit use by tests or command binaries. Library code
// must not call it implicitly.
func ReexecWithAsyncPreemptOff() error {
	if os.Getenv("RAWGADGET_REEXEC") == "1" || godebugAsyncPreemptOff(os.Getenv("GODEBUG")) {
		return nil
	}

	// Re-exec only the verified image of the running process. os.Args[0] may
	// be a relative path (execve resolves it against the current working
	// directory, which may be attacker-writable while we run as root), so
	// resolve the binary via /proc/self/exe instead and fail closed if that
	// is not possible.
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("rawgadget: cannot resolve executable path for re-exec: %w", err)
	}

	godebugVal := appendRuntimeGoDebug(os.Getenv("GODEBUG"), "asyncpreemptoff=1")
	env := make([]string, 0, len(os.Environ())+2)
	godebugReplaced := false
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "GODEBUG=") {
			env = append(env, "GODEBUG="+godebugVal)
			godebugReplaced = true
		} else {
			env = append(env, e)
		}
	}
	if !godebugReplaced {
		env = append(env, "GODEBUG="+godebugVal)
	}
	env = append(env, "RAWGADGET_REEXEC=1")
	return syscall.Exec(exe, os.Args, env)
}
