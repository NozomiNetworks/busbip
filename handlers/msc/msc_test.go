package msc

import (
	"encoding/binary"
	"testing"

	"busbip"
)

func buildCBWBytes(tag uint32, transferLen uint32, flags uint8, cdb []byte) []byte {
	data := make([]byte, cbwSize)
	binary.LittleEndian.PutUint32(data[0:4], cbwSignature)
	binary.LittleEndian.PutUint32(data[4:8], tag)
	binary.LittleEndian.PutUint32(data[8:12], transferLen)
	data[12] = flags
	data[13] = 0 // LUN
	data[14] = uint8(len(cdb))
	copy(data[15:], cdb)
	return data
}

func TestHandleData_TestUnitReady(t *testing.T) {
	h := NewMassStorageHandler(NewMemoryBackend(5 * blockSize))

	// Send CBW with TEST UNIT READY.
	cdb := make([]byte, 6)
	cdb[0] = scsiTestUnitReady
	cbwData := buildCBWBytes(1, 0, cbwDirectionOut, cdb)

	_, err := h.HandleData(1, busbip.DirOut, cbwData)
	if err != nil {
		t.Fatalf("CBW OUT: %v", err)
	}

	// State should be status; read CSW.
	csw, err := h.HandleData(2, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("CSW IN: %v", err)
	}
	if len(csw) != cswSize {
		t.Fatalf("CSW length = %d, want %d", len(csw), cswSize)
	}
	status := csw[12]
	if status != cswStatusPassed {
		t.Errorf("CSW status = %d, want passed", status)
	}
}

func TestHandleData_Inquiry(t *testing.T) {
	h := NewMassStorageHandler(NewMemoryBackend(5 * blockSize))

	cdb := make([]byte, 6)
	cdb[0] = scsiInquiry
	binary.BigEndian.PutUint16(cdb[3:5], 36)
	cbwData := buildCBWBytes(2, 36, cbwDirectionIn, cdb)

	_, err := h.HandleData(1, busbip.DirOut, cbwData)
	if err != nil {
		t.Fatalf("CBW OUT: %v", err)
	}

	// Read data phase.
	data, err := h.HandleData(2, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("Data IN: %v", err)
	}
	if len(data) != 36 {
		t.Fatalf("inquiry data length = %d, want 36", len(data))
	}

	// Read CSW.
	csw, err := h.HandleData(2, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("CSW IN: %v", err)
	}
	if csw[12] != cswStatusPassed {
		t.Errorf("CSW status = %d, want passed", csw[12])
	}
}

func TestHandleData_WriteAndRead(t *testing.T) {
	h := NewMassStorageHandler(NewMemoryBackend(5 * blockSize))

	// WRITE(10) to LBA 0, 1 block.
	writeCDB := make([]byte, 10)
	writeCDB[0] = scsiWrite10
	binary.BigEndian.PutUint32(writeCDB[2:6], 0) // LBA
	binary.BigEndian.PutUint16(writeCDB[7:9], 1) // blocks
	cbwData := buildCBWBytes(10, uint32(blockSize), cbwDirectionOut, writeCDB)

	_, err := h.HandleData(1, busbip.DirOut, cbwData)
	if err != nil {
		t.Fatalf("WRITE CBW OUT: %v", err)
	}

	// Send write data.
	writePayload := make([]byte, blockSize)
	for i := range writePayload {
		writePayload[i] = 0x42
	}
	_, err = h.HandleData(1, busbip.DirOut, writePayload)
	if err != nil {
		t.Fatalf("WRITE data OUT: %v", err)
	}

	// Read CSW for write.
	csw, err := h.HandleData(2, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("WRITE CSW IN: %v", err)
	}
	if csw[12] != cswStatusPassed {
		t.Errorf("WRITE CSW status = %d, want passed", csw[12])
	}

	// READ(10) from LBA 0, 1 block.
	readCDB := make([]byte, 10)
	readCDB[0] = scsiRead10
	binary.BigEndian.PutUint32(readCDB[2:6], 0)
	binary.BigEndian.PutUint16(readCDB[7:9], 1)
	cbwData = buildCBWBytes(11, uint32(blockSize), cbwDirectionIn, readCDB)

	_, err = h.HandleData(1, busbip.DirOut, cbwData)
	if err != nil {
		t.Fatalf("READ CBW OUT: %v", err)
	}

	readData, err := h.HandleData(2, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("READ data IN: %v", err)
	}
	if len(readData) != blockSize {
		t.Fatalf("read data length = %d, want %d", len(readData), blockSize)
	}
	if readData[0] != 0x42 {
		t.Errorf("read data[0] = 0x%02X, want 0x42", readData[0])
	}

	// Read CSW for read.
	csw, err = h.HandleData(2, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("READ CSW IN: %v", err)
	}
	if csw[12] != cswStatusPassed {
		t.Errorf("READ CSW status = %d, want passed", csw[12])
	}
}

func TestHandleControl_GetMaxLUN(t *testing.T) {
	h := NewMassStorageHandler(NewMemoryBackend(blockSize))

	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      0xFE,
		WValue:        0,
		WIndex:        0,
		WLength:       1,
	}
	data, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl: %v", err)
	}
	if len(data) != 1 || data[0] != 0 {
		t.Errorf("GET MAX LUN response = %v, want [0]", data)
	}
}

func TestHandleControl_Reset(t *testing.T) {
	h := NewMassStorageHandler(NewMemoryBackend(blockSize))

	setup := busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      0xFF,
		WValue:        0,
		WIndex:        0,
		WLength:       0,
	}
	_, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl: %v", err)
	}
}

func TestHandleData_UnexpectedState(t *testing.T) {
	h := NewMassStorageHandler(NewMemoryBackend(blockSize))

	// IN transfer while idle should fail.
	_, err := h.HandleData(2, busbip.DirIn, nil)
	if err == nil {
		t.Error("expected error for IN while idle")
	}
}

func TestHandleData_Write10OversizedTransferLengthRejected(t *testing.T) {
	h := NewMassStorageHandler(NewMemoryBackend(5 * blockSize))

	// WRITE(10) claiming 1 block (512 bytes) in the CDB but a wildly larger
	// DataTransferLength in the CBW. The handler must fail the command
	// immediately instead of entering the DATA OUT phase and buffering up
	// to ~4 GiB of host-controlled data.
	writeCDB := make([]byte, 10)
	writeCDB[0] = scsiWrite10
	binary.BigEndian.PutUint32(writeCDB[2:6], 0) // LBA
	binary.BigEndian.PutUint16(writeCDB[7:9], 1) // blocks
	cbwData := buildCBWBytes(20, 0xFFFFFFFF, cbwDirectionOut, writeCDB)

	_, err := h.HandleData(1, busbip.DirOut, cbwData)
	if err != nil {
		t.Fatalf("WRITE CBW OUT: %v", err)
	}

	// The handler should have gone straight to the status phase with a
	// failed CSW rather than waiting for DATA OUT bytes.
	csw, err := h.HandleData(2, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("CSW IN: %v", err)
	}
	if len(csw) != cswSize {
		t.Fatalf("CSW length = %d, want %d", len(csw), cswSize)
	}
	if csw[12] != cswStatusFailed {
		t.Errorf("CSW status = %d, want failed", csw[12])
	}
}
