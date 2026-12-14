package msc

import (
	"encoding/binary"
	"fmt"
	"sync"

	"busbip"
)

// BOT state machine states.
type botState int

const (
	stateIdle    botState = iota
	stateDataIn           // device has data to send to host
	stateDataOut          // device is waiting for data from host
	stateStatus           // device has CSW ready to send
)

// MassStorageHandler implements busbip.Handler for a USB Mass Storage Class
// device using Bulk-Only Transport.
type MassStorageHandler struct {
	busbip.DefaultHandler
	mu      sync.Mutex
	scsi    *scsiHandler
	state   botState
	pending []byte // pending data for IN transfer (response data or CSW)
	csw     []byte // CSW to send after data phase
	cbw     CBW    // stored CBW for DATA OUT phase
	outBuf  []byte // accumulated DATA OUT bytes
}

// NewMassStorageHandler creates a handler backed by the given storage.
func NewMassStorageHandler(backend StorageBackend) *MassStorageHandler {
	return &MassStorageHandler{
		scsi:  newSCSIHandler(backend),
		state: stateIdle,
	}
}

// InterfaceDescriptors returns the interface descriptors for the Mass Storage device.
func (h *MassStorageHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return []busbip.InterfaceDesc{
		{
			Class:    busbip.DeviceClassMassStorage,
			SubClass: busbip.DeviceSubClass(0x06), // SCSI
			Protocol: busbip.DeviceProtocol(0x50), // BOT
			Endpoints: []busbip.EndpointDesc{
				{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64},
				{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64},
			},
		},
	}
}

// HandleData processes bulk transfers for the mass storage BOT protocol.
func (h *MassStorageHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	switch {
	case h.state == stateIdle && dir == busbip.DirOut:
		return nil, h.handleCBW(data)

	case h.state == stateDataIn && dir == busbip.DirIn:
		resp := h.pending
		h.pending = h.csw
		h.csw = nil
		h.state = stateStatus
		return resp, nil

	case h.state == stateDataOut && dir == busbip.DirOut:
		return nil, h.handleDataOut(data)

	case h.state == stateStatus && dir == busbip.DirIn:
		csw := h.pending
		h.pending = nil
		h.state = stateIdle
		return csw, nil

	default:
		return nil, fmt.Errorf("unexpected transfer: state=%d dir=%d", h.state, dir)
	}
}

// handleCBW processes an incoming Command Block Wrapper.
func (h *MassStorageHandler) handleCBW(data []byte) error {
	cbw, err := parseCBW(data)
	if err != nil {
		return err
	}

	if needsDataOut(&cbw) {
		// Validate the host-supplied transfer length against the number of
		// bytes the WRITE(10) CDB can actually consume (blocks * block size)
		// before buffering anything. Otherwise a hostile host could declare
		// an arbitrarily large (up to 4 GiB) DataTransferLength and force
		// unbounded DATA OUT buffering.
		expected := uint32(binary.BigEndian.Uint16(cbw.CB[7:9])) * blockSize
		if cbw.DataTransferLength > expected {
			h.scsi.sense = senseData{key: 0x05, asc: 0x24} // ILLEGAL REQUEST, invalid field in CDB
			h.pending = buildCSW(cbw.Tag, cbw.DataTransferLength, cswStatusFailed)
			h.state = stateStatus
			return nil
		}
		// Need DATA OUT phase before executing the command.
		h.cbw = cbw
		h.outBuf = nil
		h.state = stateDataOut
		return nil
	}

	result := h.scsi.dispatch(&cbw, nil)
	residue := cbw.DataTransferLength
	if result.data != nil && cbw.DataTransferLength >= uint32(len(result.data)) {
		residue = cbw.DataTransferLength - uint32(len(result.data))
	}
	csw := buildCSW(cbw.Tag, residue, result.status)

	if len(result.data) > 0 {
		// DATA IN phase needed.
		h.pending = result.data
		h.csw = csw
		h.state = stateDataIn
	} else {
		// No data phase, go straight to status.
		h.pending = csw
		h.state = stateStatus
	}
	return nil
}

// handleDataOut processes the DATA OUT phase (e.g. for WRITE(10)).
// Data may arrive in multiple chunks (e.g. FFS delivers each USB transfer
// separately). We accumulate until we have all expected bytes.
func (h *MassStorageHandler) handleDataOut(data []byte) error {
	h.outBuf = append(h.outBuf, data...)
	// Compare without truncating len(h.outBuf) to uint32: a truncating
	// comparison could skip past DataTransferLength and leave the state
	// machine stuck in stateDataOut, accumulating data forever.
	if uint64(len(h.outBuf)) < uint64(h.cbw.DataTransferLength) {
		return nil // need more data
	}

	// Never hand the command more bytes than the CBW declared.
	result := h.scsi.dispatch(&h.cbw, h.outBuf[:h.cbw.DataTransferLength])
	h.pending = buildCSW(h.cbw.Tag, 0, result.status)
	h.outBuf = nil
	h.state = stateStatus
	return nil
}

// HandleControl handles class-specific control requests for mass storage.
func (h *MassStorageHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	switch setup.BRequest {
	case 0xFE: // GET MAX LUN
		return []byte{0x00}, nil
	case 0xFF: // Bulk-Only Mass Storage Reset
		h.mu.Lock()
		h.state = stateIdle
		h.pending = nil
		h.csw = nil
		h.cbw = CBW{}
		h.outBuf = nil
		h.mu.Unlock()
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown mass storage control request: 0x%02X", setup.BRequest)
	}
}
