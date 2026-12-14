// Package cdchttp provides an HTTP control server for CDC ACM device handlers.
package cdchttp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"busbip/handlers/cdc"
)

type serialServer struct {
	port cdc.SerialPort
}

// NewSerialHandler returns an http.Handler that exposes HTTP API endpoints
// for controlling a CDC serial port:
//
//	POST /write  - write data to device (host reads it)
//	GET  /read   - read data from host
//	GET  /status - get device status (line coding, DTR, RTS, etc.)
//	POST /flush  - clear both buffers
func NewSerialHandler(port cdc.SerialPort) http.Handler {
	s := &serialServer{port: port}
	mux := http.NewServeMux()
	mux.HandleFunc("/write", s.handleWrite)
	mux.HandleFunc("/read", s.handleRead)
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/flush", s.handleFlush)
	return mux
}

func (s *serialServer) handleWrite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data := r.FormValue("data")
	if data == "" {
		http.Error(w, "missing 'data' parameter", http.StatusBadRequest)
		return
	}

	n, err := s.port.Write([]byte(data))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "wrote %d bytes\n", n)
}

func (s *serialServer) handleRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	data := s.port.ReadAll()
	w.Header().Set("Content-Type", "text/plain")
	w.Write(data)
}

func (s *serialServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	status := map[string]interface{}{
		"rx_available": s.port.Available(),
	}

	if ss, ok := s.port.(cdc.SerialStatus); ok {
		lc := ss.LineCoding()
		status["line_coding"] = map[string]interface{}{
			"baud_rate": lc.BaudRate,
			"data_bits": lc.DataBits,
			"stop_bits": lc.StopBits,
			"parity":    lc.Parity,
		}
		status["dtr"] = ss.DTR()
		status["rts"] = ss.RTS()
		status["break_active"] = ss.IsBreakActive()
		status["tx_pending"] = ss.TxPending()
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func (s *serialServer) handleFlush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.port.Flush()
	w.WriteHeader(http.StatusOK)
	io.WriteString(w, "flushed\n")
}
