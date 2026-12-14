package msc

import (
	"encoding/binary"
	"testing"
)

func TestParseCBW_Valid(t *testing.T) {
	data := make([]byte, cbwSize)
	binary.LittleEndian.PutUint32(data[0:4], cbwSignature)
	binary.LittleEndian.PutUint32(data[4:8], 0x12345678) // tag
	binary.LittleEndian.PutUint32(data[8:12], 512)       // transfer length
	data[12] = cbwDirectionIn                            // flags
	data[13] = 0                                         // LUN
	data[14] = 10                                        // CB length
	data[15] = scsiRead10                                // opcode

	cbw, err := parseCBW(data)
	if err != nil {
		t.Fatalf("parseCBW: %v", err)
	}
	if cbw.Tag != 0x12345678 {
		t.Errorf("tag = 0x%08X, want 0x12345678", cbw.Tag)
	}
	if cbw.DataTransferLength != 512 {
		t.Errorf("transfer length = %d, want 512", cbw.DataTransferLength)
	}
	if !cbw.DirectionIn() {
		t.Error("DirectionIn() = false, want true")
	}
	if cbw.CBLength != 10 {
		t.Errorf("CB length = %d, want 10", cbw.CBLength)
	}
}

func TestParseCBW_TooShort(t *testing.T) {
	_, err := parseCBW(make([]byte, 10))
	if err == nil {
		t.Fatal("expected error for short data")
	}
}

func TestParseCBW_BadSignature(t *testing.T) {
	data := make([]byte, cbwSize)
	binary.LittleEndian.PutUint32(data[0:4], 0xDEADBEEF)
	_, err := parseCBW(data)
	if err == nil {
		t.Fatal("expected error for bad signature")
	}
}

func TestBuildCSW(t *testing.T) {
	csw := buildCSW(0xAABBCCDD, 100, cswStatusFailed)
	if len(csw) != cswSize {
		t.Fatalf("CSW length = %d, want %d", len(csw), cswSize)
	}
	sig := binary.LittleEndian.Uint32(csw[0:4])
	if sig != cswSignature {
		t.Errorf("signature = 0x%08X, want 0x%08X", sig, cswSignature)
	}
	tag := binary.LittleEndian.Uint32(csw[4:8])
	if tag != 0xAABBCCDD {
		t.Errorf("tag = 0x%08X, want 0xAABBCCDD", tag)
	}
	residue := binary.LittleEndian.Uint32(csw[8:12])
	if residue != 100 {
		t.Errorf("residue = %d, want 100", residue)
	}
	if csw[12] != cswStatusFailed {
		t.Errorf("status = %d, want %d", csw[12], cswStatusFailed)
	}
}

func TestCBWDirectionOut(t *testing.T) {
	data := make([]byte, cbwSize)
	binary.LittleEndian.PutUint32(data[0:4], cbwSignature)
	data[12] = cbwDirectionOut
	cbw, err := parseCBW(data)
	if err != nil {
		t.Fatalf("parseCBW: %v", err)
	}
	if cbw.DirectionIn() {
		t.Error("DirectionIn() = true, want false")
	}
}
