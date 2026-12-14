package hidhttp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"busbip/handlers/hid"
)

type mouseServer struct {
	handler *hid.MouseHandler
	mu      sync.Mutex
}

// NewMouseHandler returns an http.Handler that exposes HTTP API endpoints
// for controlling a mouse handler:
//
//	POST /move    - move mouse (params: x, y)
//	POST /click   - click button (param: button, default "left")
//	POST /press   - press button (param: button)
//	POST /release - release button or all (param: button, optional)
//	POST /scroll  - scroll (param: delta)
//	GET  /status  - get mouse state
func NewMouseHandler(handler *hid.MouseHandler) http.Handler {
	s := &mouseServer{handler: handler}
	mux := http.NewServeMux()
	mux.HandleFunc("/move", s.handleMove)
	mux.HandleFunc("/click", s.handleClick)
	mux.HandleFunc("/press", s.handlePress)
	mux.HandleFunc("/release", s.handleRelease)
	mux.HandleFunc("/scroll", s.handleScroll)
	mux.HandleFunc("/status", s.handleStatus)
	return mux
}

func (s *mouseServer) handleMove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	xStr := r.FormValue("x")
	yStr := r.FormValue("y")

	var x, y int
	var err error

	if xStr != "" {
		x, err = strconv.Atoi(xStr)
		if err != nil {
			http.Error(w, "invalid x value", http.StatusBadRequest)
			return
		}
	}

	if yStr != "" {
		y, err = strconv.Atoi(yStr)
		if err != nil {
			http.Error(w, "invalid y value", http.StatusBadRequest)
			return
		}
	}

	s.mu.Lock()
	s.handler.Move(x, y)
	s.mu.Unlock()

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "moved mouse by (%d, %d)\n", x, y)
}

func (s *mouseServer) handleClick(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	buttonStr := r.FormValue("button")
	if buttonStr == "" {
		buttonStr = "left"
	}

	button, err := parseButton(buttonStr)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.handler.PressButton(button)
	s.mu.Unlock()

	time.Sleep(50 * time.Millisecond)

	s.mu.Lock()
	s.handler.ReleaseButton(button)
	s.mu.Unlock()

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "clicked %s button\n", buttonStr)
}

func (s *mouseServer) handlePress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	buttonStr := r.FormValue("button")
	if buttonStr == "" {
		http.Error(w, "missing 'button' parameter", http.StatusBadRequest)
		return
	}

	button, err := parseButton(buttonStr)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.handler.PressButton(button)
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "pressed %s button\n", buttonStr)
}

func (s *mouseServer) handleRelease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	buttonStr := r.FormValue("button")
	if buttonStr == "" {
		s.handler.ReleaseAll()
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "released all buttons")
		return
	}

	button, err := parseButton(buttonStr)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.handler.ReleaseButton(button)
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "released %s button\n", buttonStr)
}

func (s *mouseServer) handleScroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	deltaStr := r.FormValue("delta")
	if deltaStr == "" {
		http.Error(w, "missing 'delta' parameter", http.StatusBadRequest)
		return
	}

	delta, err := strconv.Atoi(deltaStr)
	if err != nil {
		http.Error(w, "invalid delta value", http.StatusBadRequest)
		return
	}

	s.handler.Scroll(delta)
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "scrolled by %d\n", delta)
}

func (s *mouseServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	report := s.handler.GetReport()
	buttons := s.handler.GetButtons()

	status := map[string]interface{}{
		"buttons": map[string]bool{
			"left":   buttons&hid.ButtonLeft != 0,
			"right":  buttons&hid.ButtonRight != 0,
			"middle": buttons&hid.ButtonMiddle != 0,
		},
		"raw_report": []int{int(report[0]), int(report[1]), int(report[2]), int(report[3])},
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func parseButton(s string) (uint8, error) {
	switch strings.ToLower(s) {
	case "left", "1":
		return hid.ButtonLeft, nil
	case "right", "2":
		return hid.ButtonRight, nil
	case "middle", "3":
		return hid.ButtonMiddle, nil
	default:
		return 0, fmt.Errorf("invalid button: %s (use 'left', 'right', or 'middle')", s)
	}
}
