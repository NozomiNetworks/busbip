package busbip

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Backend runs a virtual USB device using a specific transport backend.
//
// Implementations live in backend packages such as busbip/usbip and
// busbip/rawgadget.
type Backend interface {
	Run(context.Context, DeviceConfig) error
}

var (
	backendMu        sync.RWMutex
	backendFactories = map[string]func(map[string]string) (Backend, error){}
)

// RegisterBackend registers a backend factory by name.
func RegisterBackend(name string, factory func(map[string]string) (Backend, error)) {
	backendMu.Lock()
	defer backendMu.Unlock()
	if name == "" {
		panic("busbip: backend name must not be empty")
	}
	if factory == nil {
		panic("busbip: backend factory must not be nil")
	}
	if _, exists := backendFactories[name]; exists {
		panic("busbip: backend already registered: " + name)
	}
	backendFactories[name] = factory
}

// NewBackend returns a backend by name configured with string options.
func NewBackend(name string, opts map[string]string) (Backend, error) {
	backendMu.RLock()
	factory, ok := backendFactories[name]
	backendMu.RUnlock()
	if ok {
		return factory(opts)
	}

	backendMu.RLock()
	names := make([]string, 0, len(backendFactories))
	for name := range backendFactories {
		names = append(names, name)
	}
	backendMu.RUnlock()
	sort.Strings(names)
	return nil, fmt.Errorf("unknown backend %q (want %s)", name, strings.Join(names, " or "))
}
