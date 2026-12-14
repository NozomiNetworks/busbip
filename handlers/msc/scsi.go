package msc

import (
	"encoding/binary"
)

// SCSI command opcodes.
const (
	scsiTestUnitReady       = 0x00
	scsiRequestSense        = 0x03
	scsiInquiry             = 0x12
	scsiModeSense6          = 0x1A
	scsiPreventAllowRemoval = 0x1E
	scsiReadCapacity10      = 0x25
	scsiRead10              = 0x28
	scsiWrite10             = 0x2A
)

const blockSize = 512

// senseData holds the current sense state for error reporting.
type senseData struct {
	key uint8
	asc uint8
}

// scsiHandler processes SCSI commands against a StorageBackend.
type scsiHandler struct {
	backend StorageBackend
	sense   senseData
}

func newSCSIHandler(backend StorageBackend) *scsiHandler {
	return &scsiHandler{backend: backend}
}

// scsiResult describes the outcome of a SCSI command dispatch.
type scsiResult struct {
	data   []byte // data to send to host (IN phase), nil if none
	status uint8  // CSW status
}

// dispatch processes a SCSI CDB from the CBW. writeData is non-nil for
// DATA OUT commands (e.g. WRITE(10)) after the data phase completes.
func (s *scsiHandler) dispatch(cbw *CBW, writeData []byte) scsiResult {
	opcode := cbw.CB[0]
	switch opcode {
	case scsiTestUnitReady:
		return scsiResult{status: cswStatusPassed}

	case scsiRequestSense:
		return s.handleRequestSense(cbw)

	case scsiInquiry:
		return s.handleInquiry(cbw)

	case scsiModeSense6:
		return s.handleModeSense6(cbw)

	case scsiPreventAllowRemoval:
		return scsiResult{status: cswStatusPassed}

	case scsiReadCapacity10:
		return s.handleReadCapacity10()

	case scsiRead10:
		return s.handleRead10(cbw)

	case scsiWrite10:
		return s.handleWrite10(cbw, writeData)

	default:
		s.sense = senseData{key: 0x05, asc: 0x20} // ILLEGAL REQUEST, invalid command
		return scsiResult{status: cswStatusFailed}
	}
}

// needsDataOut returns true if the CBW describes a write command that
// requires a DATA OUT phase before the command can be completed.
func needsDataOut(cbw *CBW) bool {
	return cbw.CB[0] == scsiWrite10 && cbw.DataTransferLength > 0
}

func (s *scsiHandler) handleRequestSense(cbw *CBW) scsiResult {
	allocLen := int(cbw.CB[4])
	if allocLen == 0 {
		allocLen = 18
	}
	resp := make([]byte, 18)
	resp[0] = 0x70 // current errors, fixed format
	resp[2] = s.sense.key
	resp[7] = 10 // additional sense length
	resp[12] = s.sense.asc
	// Clear sense after reporting.
	s.sense = senseData{}
	if allocLen < 18 {
		resp = resp[:allocLen]
	}
	return scsiResult{data: resp, status: cswStatusPassed}
}

func (s *scsiHandler) handleInquiry(cbw *CBW) scsiResult {
	allocLen := int(binary.BigEndian.Uint16(cbw.CB[3:5]))
	if allocLen == 0 {
		allocLen = 36
	}
	resp := make([]byte, 36)
	resp[0] = 0x00 // direct access block device
	resp[1] = 0x80 // removable media
	resp[2] = 0x05 // SPC-3
	resp[3] = 0x02 // response data format
	resp[4] = 31   // additional length
	copy(resp[8:16], padRight("BusBip", 8))
	copy(resp[16:32], padRight("Virtual Disk", 16))
	copy(resp[32:36], padRight("1.0", 4))
	if allocLen < 36 {
		resp = resp[:allocLen]
	}
	return scsiResult{data: resp, status: cswStatusPassed}
}

func (s *scsiHandler) handleModeSense6(cbw *CBW) scsiResult {
	allocLen := int(cbw.CB[4])
	if allocLen == 0 {
		allocLen = 4
	}
	resp := make([]byte, 4)
	resp[0] = 3 // mode data length (excluding itself)
	// bytes 1-3 stay zero: medium type, device-specific param (no WP), block descriptor length
	if allocLen < 4 {
		resp = resp[:allocLen]
	}
	return scsiResult{data: resp, status: cswStatusPassed}
}

func (s *scsiHandler) handleReadCapacity10() scsiResult {
	totalBlocks := s.backend.Size() / blockSize
	if totalBlocks <= 0 {
		s.sense = senseData{key: 0x02, asc: 0x3A} // NOT READY, medium not present
		return scsiResult{status: cswStatusFailed}
	}
	lastLBA := totalBlocks - 1
	// Cap to uint32 max per READ CAPACITY (10) spec.
	if lastLBA > 0xFFFFFFFF {
		lastLBA = 0xFFFFFFFF
	}
	resp := make([]byte, 8)
	binary.BigEndian.PutUint32(resp[0:4], uint32(lastLBA))
	binary.BigEndian.PutUint32(resp[4:8], blockSize)
	return scsiResult{data: resp, status: cswStatusPassed}
}

// checkRange reports whether a transfer of blocks starting at lba lies
// entirely within the backend's capacity. Arithmetic is done in 64 bits:
// lba <= 0xFFFFFFFF and blocks <= 0xFFFF, so int64(lba)+int64(blocks)
// cannot overflow.
func (s *scsiHandler) checkRange(lba uint32, blocks uint16) bool {
	totalBlocks := s.backend.Size() / blockSize
	return int64(lba)+int64(blocks) <= totalBlocks
}

func (s *scsiHandler) handleRead10(cbw *CBW) scsiResult {
	lba := binary.BigEndian.Uint32(cbw.CB[2:6])
	blocks := binary.BigEndian.Uint16(cbw.CB[7:9])
	if !s.checkRange(lba, blocks) {
		s.sense = senseData{key: 0x05, asc: 0x21} // ILLEGAL REQUEST, LBA out of range
		return scsiResult{status: cswStatusFailed}
	}
	if blocks == 0 {
		return scsiResult{status: cswStatusPassed}
	}
	length := int(blocks) * blockSize
	off := int64(lba) * blockSize

	buf := make([]byte, length)
	n, err := s.backend.ReadAt(buf, off)
	if err != nil {
		s.sense = senseData{key: 0x03, asc: 0x11} // MEDIUM ERROR, unrecovered read
		return scsiResult{status: cswStatusFailed}
	}
	return scsiResult{data: buf[:n], status: cswStatusPassed}
}

func (s *scsiHandler) handleWrite10(cbw *CBW, writeData []byte) scsiResult {
	lba := binary.BigEndian.Uint32(cbw.CB[2:6])
	blocks := binary.BigEndian.Uint16(cbw.CB[7:9])
	if !s.checkRange(lba, blocks) {
		s.sense = senseData{key: 0x05, asc: 0x21} // ILLEGAL REQUEST, LBA out of range
		return scsiResult{status: cswStatusFailed}
	}
	if len(writeData) != int(blocks)*blockSize {
		s.sense = senseData{key: 0x05, asc: 0x24} // ILLEGAL REQUEST, invalid field in CDB
		return scsiResult{status: cswStatusFailed}
	}
	if blocks == 0 {
		return scsiResult{status: cswStatusPassed}
	}
	off := int64(lba) * blockSize

	_, err := s.backend.WriteAt(writeData, off)
	if err != nil {
		s.sense = senseData{key: 0x03, asc: 0x0C} // MEDIUM ERROR, write fault
		return scsiResult{status: cswStatusFailed}
	}
	return scsiResult{status: cswStatusPassed}
}

// padRight pads s with spaces to exactly length n.
func padRight(s string, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	copy(b, s)
	return b
}
