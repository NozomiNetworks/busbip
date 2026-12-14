package msc

import (
	"encoding/binary"
	"os"
	"testing"
)

func newTestHandler() *scsiHandler {
	return newSCSIHandler(NewMemoryBackend(10 * blockSize)) // 10 blocks
}

func makeCBW(opcode byte, transferLen uint32, dirIn bool) CBW {
	cbw := CBW{
		Tag:                1,
		DataTransferLength: transferLen,
	}
	if dirIn {
		cbw.Flags = cbwDirectionIn
	}
	cbw.CB[0] = opcode
	return cbw
}

func TestTestUnitReady(t *testing.T) {
	h := newTestHandler()
	cbw := makeCBW(scsiTestUnitReady, 0, false)
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusPassed {
		t.Errorf("status = %d, want passed", result.status)
	}
	if result.data != nil {
		t.Errorf("data = %v, want nil", result.data)
	}
}

func TestInquiry(t *testing.T) {
	h := newTestHandler()
	cbw := makeCBW(scsiInquiry, 36, true)
	binary.BigEndian.PutUint16(cbw.CB[3:5], 36) // allocation length
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusPassed {
		t.Fatalf("status = %d, want passed", result.status)
	}
	if len(result.data) != 36 {
		t.Fatalf("inquiry data length = %d, want 36", len(result.data))
	}
	if result.data[0] != 0x00 {
		t.Errorf("peripheral device type = 0x%02X, want 0x00", result.data[0])
	}
	if result.data[1]&0x80 == 0 {
		t.Error("removable media bit not set")
	}
	vendor := string(result.data[8:16])
	if vendor != "BusBip  " {
		t.Errorf("vendor = %q, want %q", vendor, "BusBip  ")
	}
}

func TestRequestSense(t *testing.T) {
	h := newTestHandler()
	// Trigger an illegal request sense by sending an unknown command.
	unknown := makeCBW(0xFF, 0, false)
	h.dispatch(&unknown, nil)

	cbw := makeCBW(scsiRequestSense, 18, true)
	cbw.CB[4] = 18 // allocation length
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusPassed {
		t.Fatalf("status = %d, want passed", result.status)
	}
	if len(result.data) < 18 {
		t.Fatalf("sense data length = %d, want >= 18", len(result.data))
	}
	if result.data[0] != 0x70 {
		t.Errorf("response code = 0x%02X, want 0x70", result.data[0])
	}
	if result.data[2] != 0x05 {
		t.Errorf("sense key = 0x%02X, want 0x05 (ILLEGAL REQUEST)", result.data[2])
	}
	if result.data[12] != 0x20 {
		t.Errorf("ASC = 0x%02X, want 0x20 (invalid command)", result.data[12])
	}
}

func TestModeSense6(t *testing.T) {
	h := newTestHandler()
	cbw := makeCBW(scsiModeSense6, 4, true)
	cbw.CB[4] = 4
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusPassed {
		t.Fatalf("status = %d, want passed", result.status)
	}
	if len(result.data) != 4 {
		t.Fatalf("mode sense data length = %d, want 4", len(result.data))
	}
}

func TestReadCapacity10(t *testing.T) {
	h := newTestHandler()
	cbw := makeCBW(scsiReadCapacity10, 8, true)
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusPassed {
		t.Fatalf("status = %d, want passed", result.status)
	}
	if len(result.data) != 8 {
		t.Fatalf("read capacity data length = %d, want 8", len(result.data))
	}
	lastLBA := binary.BigEndian.Uint32(result.data[0:4])
	blkSize := binary.BigEndian.Uint32(result.data[4:8])
	if lastLBA != 9 { // 10 blocks, last LBA = 9
		t.Errorf("last LBA = %d, want 9", lastLBA)
	}
	if blkSize != blockSize {
		t.Errorf("block size = %d, want %d", blkSize, blockSize)
	}
}

func TestRead10(t *testing.T) {
	h := newTestHandler()
	// Write known data to backend.
	testData := make([]byte, blockSize)
	for i := range testData {
		testData[i] = 0xAB
	}
	h.backend.WriteAt(testData, 0)

	cbw := makeCBW(scsiRead10, uint32(blockSize), true)
	binary.BigEndian.PutUint32(cbw.CB[2:6], 0) // LBA 0
	binary.BigEndian.PutUint16(cbw.CB[7:9], 1) // 1 block
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusPassed {
		t.Fatalf("status = %d, want passed", result.status)
	}
	if len(result.data) != blockSize {
		t.Fatalf("read data length = %d, want %d", len(result.data), blockSize)
	}
	if result.data[0] != 0xAB {
		t.Errorf("data[0] = 0x%02X, want 0xAB", result.data[0])
	}
}

func TestWrite10(t *testing.T) {
	h := newTestHandler()
	writeData := make([]byte, blockSize)
	for i := range writeData {
		writeData[i] = 0xCD
	}

	cbw := makeCBW(scsiWrite10, uint32(blockSize), false)
	binary.BigEndian.PutUint32(cbw.CB[2:6], 2) // LBA 2
	binary.BigEndian.PutUint16(cbw.CB[7:9], 1) // 1 block
	result := h.dispatch(&cbw, writeData)
	if result.status != cswStatusPassed {
		t.Fatalf("write status = %d, want passed", result.status)
	}

	// Verify by reading back.
	readBuf := make([]byte, blockSize)
	h.backend.ReadAt(readBuf, 2*blockSize)
	if readBuf[0] != 0xCD {
		t.Errorf("readback[0] = 0x%02X, want 0xCD", readBuf[0])
	}
}

func TestUnknownCommand(t *testing.T) {
	h := newTestHandler()
	cbw := makeCBW(0xEE, 0, false)
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusFailed {
		t.Errorf("status = %d, want failed", result.status)
	}
}

func TestPreventAllowRemoval(t *testing.T) {
	h := newTestHandler()
	cbw := makeCBW(scsiPreventAllowRemoval, 0, false)
	result := h.dispatch(&cbw, nil)
	if result.status != cswStatusPassed {
		t.Errorf("status = %d, want passed", result.status)
	}
}

func TestPadRight(t *testing.T) {
	got := padRight("Hi", 8)
	want := "Hi      "
	if string(got) != want {
		t.Errorf("padRight(\"Hi\", 8) = %q, want %q", string(got), want)
	}
}

func TestWrite10LBAOutOfRange(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "disk")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	size := int64(10 * blockSize)
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	h := newSCSIHandler(NewFileBackend(f, size))

	writeData := make([]byte, blockSize)
	cbw := makeCBW(scsiWrite10, uint32(blockSize), false)
	binary.BigEndian.PutUint32(cbw.CB[2:6], 0xFFFFFFFF) // LBA far beyond the 10-block capacity
	binary.BigEndian.PutUint16(cbw.CB[7:9], 1)          // 1 block
	result := h.dispatch(&cbw, writeData)
	if result.status != cswStatusFailed {
		t.Fatalf("write status = %d, want failed", result.status)
	}
	if h.sense.key != 0x05 || h.sense.asc != 0x21 {
		t.Errorf("sense = key 0x%02X asc 0x%02X, want 0x05/0x21 (ILLEGAL REQUEST, LBA OUT OF RANGE)", h.sense.key, h.sense.asc)
	}
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != size {
		t.Errorf("medium extended: file size = %d, want %d", st.Size(), size)
	}
}
