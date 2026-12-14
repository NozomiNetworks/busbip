package cdchttp

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"busbip/handlers/cdc"
)

type ethernetServer struct {
	port cdc.EthernetPort
}

// NewEthernetHandler returns an http.Handler that exposes HTTP API endpoints
// for controlling a CDC ECM ethernet port:
//
//	POST /send    - send an Ethernet frame to host (hex-encoded body)
//	GET  /receive - receive next Ethernet frame from host (hex-encoded)
//	GET  /status  - get device status (MAC, packet filter, queue depths)
//	POST /flush   - clear both frame buffers
//	POST /carrier - set carrier state (up/down via "state" form param)
func NewEthernetHandler(port cdc.EthernetPort) http.Handler {
	s := &ethernetServer{port: port}
	mux := http.NewServeMux()
	mux.HandleFunc("/send", s.handleSend)
	mux.HandleFunc("/receive", s.handleReceive)
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/flush", s.handleFlush)
	mux.HandleFunc("/carrier", s.handleCarrier)
	return mux
}

// maxSendBodyBytes caps the hex-encoded /send body. Ethernet frames are at
// most 1514 bytes (3028 hex characters), so 4096 leaves room without allowing
// a control request to retain an unnecessarily large body.
const maxSendBodyBytes = 4096

func (s *ethernetServer) handleSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSendBodyBytes))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	frame, err := hex.DecodeString(string(body))
	if err != nil {
		http.Error(w, "invalid hex: "+err.Error(), http.StatusBadRequest)
		return
	}

	s.port.SendFrame(frame)
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "queued %d byte frame\n", len(frame))
}

func (s *ethernetServer) handleReceive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	frame := s.port.ReceiveFrame()
	if frame == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	fmt.Fprint(w, hex.EncodeToString(frame))
}

func (s *ethernetServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	status := map[string]interface{}{
		"rx_frames": s.port.Available(),
	}

	if es, ok := s.port.(cdc.EthernetStatus); ok {
		mac := es.MAC()
		status["mac"] = fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x",
			mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
		status["packet_filter"] = es.PacketFilter()
		status["tx_pending"] = es.TxPending()
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func (s *ethernetServer) handleFlush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.port.Flush()
	w.WriteHeader(http.StatusOK)
	io.WriteString(w, "flushed\n")
}

func (s *ethernetServer) handleCarrier(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	es, ok := s.port.(cdc.EthernetStatus)
	if !ok {
		http.Error(w, "carrier control not supported", http.StatusNotImplemented)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	state := r.FormValue("state")
	switch state {
	case "up":
		es.SetCarrier(true)
		io.WriteString(w, "carrier up\n")
	case "down":
		es.SetCarrier(false)
		io.WriteString(w, "carrier down\n")
	default:
		http.Error(w, "state must be 'up' or 'down'", http.StatusBadRequest)
	}
}
