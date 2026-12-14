// Package hidhttp provides HTTP control servers for HID device handlers.
package hidhttp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"busbip/handlers/hid"
)

type keyboardServer struct {
	handler *hid.KeyboardHandler
	mu      sync.Mutex
}

// maxTypeTextLen bounds the /type text parameter. Typing runs at 40 ms per
// character while holding the server mutex, so an uncapped value lets one
// request wedge the control API for days.
const maxTypeTextLen = 1024

// NewKeyboardHandler returns an http.Handler that exposes HTTP API endpoints
// for controlling a keyboard handler:
//
//	POST /type      - type text (param: text)
//	POST /key       - press and release key (params: key, mod)
//	POST /press     - press key without release (param: key)
//	POST /release   - release key or all keys (param: key, optional)
//	POST /modifiers - set modifier keys (param: mod)
//	GET  /status    - get keyboard state
func NewKeyboardHandler(handler *hid.KeyboardHandler) http.Handler {
	s := &keyboardServer{handler: handler}
	mux := http.NewServeMux()
	mux.HandleFunc("/type", s.handleType)
	mux.HandleFunc("/key", s.handleKey)
	mux.HandleFunc("/press", s.handlePress)
	mux.HandleFunc("/release", s.handleRelease)
	mux.HandleFunc("/modifiers", s.handleModifiers)
	mux.HandleFunc("/status", s.handleStatus)
	return mux
}

func (s *keyboardServer) handleType(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	text := r.FormValue("text")
	if text == "" {
		http.Error(w, "missing 'text' parameter", http.StatusBadRequest)
		return
	}
	if len(text) > maxTypeTextLen {
		http.Error(w, fmt.Sprintf("'text' too long (max %d bytes)", maxTypeTextLen), http.StatusRequestEntityTooLarge)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, c := range []byte(text) {
		// Stop typing when the client goes away instead of holding the
		// mutex for the remainder of the text.
		select {
		case <-r.Context().Done():
			return
		default:
		}
		keyCode, mods, ok := hid.CharToKeyCode(c)
		if !ok {
			continue
		}
		s.handler.TypeKey(keyCode, mods)
		time.Sleep(20 * time.Millisecond)
		s.handler.TypeKey(hid.KeyNone, 0)
		time.Sleep(20 * time.Millisecond)
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "typed %d characters\n", len(text))
}

func (s *keyboardServer) handleKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	keyStr := r.FormValue("key")
	if keyStr == "" {
		http.Error(w, "missing 'key' parameter", http.StatusBadRequest)
		return
	}

	key, err := strconv.ParseUint(keyStr, 10, 8)
	if err != nil {
		http.Error(w, "invalid key code", http.StatusBadRequest)
		return
	}

	var mods uint8
	if modStr := r.FormValue("mod"); modStr != "" {
		m, err := strconv.ParseUint(modStr, 10, 8)
		if err != nil {
			http.Error(w, "invalid modifier", http.StatusBadRequest)
			return
		}
		mods = uint8(m)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.handler.TypeKey(uint8(key), mods)
	time.Sleep(50 * time.Millisecond)
	s.handler.TypeKey(hid.KeyNone, 0)

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "pressed key %d with mods %d\n", key, mods)
}

func (s *keyboardServer) handlePress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	keyStr := r.FormValue("key")
	if keyStr == "" {
		http.Error(w, "missing 'key' parameter", http.StatusBadRequest)
		return
	}

	key, err := strconv.ParseUint(keyStr, 10, 8)
	if err != nil {
		http.Error(w, "invalid key code", http.StatusBadRequest)
		return
	}

	s.handler.PressKey(uint8(key))
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "pressed key %d\n", key)
}

func (s *keyboardServer) handleRelease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	keyStr := r.FormValue("key")
	if keyStr == "" {
		s.handler.ReleaseAll()
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "released all keys")
		return
	}

	key, err := strconv.ParseUint(keyStr, 10, 8)
	if err != nil {
		http.Error(w, "invalid key code", http.StatusBadRequest)
		return
	}

	s.handler.ReleaseKey(uint8(key))
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "released key %d\n", key)
}

func (s *keyboardServer) handleModifiers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	modStr := r.FormValue("mod")
	if modStr == "" {
		http.Error(w, "missing 'mod' parameter", http.StatusBadRequest)
		return
	}

	mods, err := strconv.ParseUint(modStr, 10, 8)
	if err != nil {
		http.Error(w, "invalid modifier", http.StatusBadRequest)
		return
	}

	s.handler.SetModifiers(uint8(mods))
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "set modifiers to %d\n", mods)
}

func (s *keyboardServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	report := s.handler.GetReport()
	ledState := s.handler.GetLEDState()

	keys := []int{int(report[2]), int(report[3]), int(report[4]), int(report[5]), int(report[6]), int(report[7])}

	status := map[string]interface{}{
		"modifiers": int(report[0]),
		"keys":      keys,
		"leds": map[string]bool{
			"num_lock":    ledState&hid.LEDNumLock != 0,
			"caps_lock":   ledState&hid.LEDCapsLock != 0,
			"scroll_lock": ledState&hid.LEDScrollLock != 0,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}
