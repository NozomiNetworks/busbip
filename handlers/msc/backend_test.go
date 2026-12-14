package msc

import (
	"io"
	"testing"
)

func TestMemoryBackendReadWrite(t *testing.T) {
	b := NewMemoryBackend(512)

	data := []byte{0xDE, 0xAD, 0xBE, 0xEF}
	n, err := b.WriteAt(data, 0)
	if err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
	if n != len(data) {
		t.Errorf("WriteAt n = %d, want %d", n, len(data))
	}

	buf := make([]byte, len(data))
	n, err = b.ReadAt(buf, 0)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if n != len(data) {
		t.Errorf("ReadAt n = %d, want %d", n, len(data))
	}
	for i, v := range data {
		if buf[i] != v {
			t.Errorf("buf[%d] = %02x, want %02x", i, buf[i], v)
		}
	}
}

func TestMemoryBackendSize(t *testing.T) {
	b := NewMemoryBackend(1024)
	if b.Size() != 1024 {
		t.Errorf("Size() = %d, want 1024", b.Size())
	}
}

func TestMemoryBackendReadOutOfRange(t *testing.T) {
	b := NewMemoryBackend(256)

	// Negative offset
	_, err := b.ReadAt(make([]byte, 1), -1)
	if err == nil {
		t.Error("ReadAt(-1) should return error")
	}

	// Past end
	_, err = b.ReadAt(make([]byte, 1), 256)
	if err == nil {
		t.Error("ReadAt(256) should return error")
	}
}

func TestMemoryBackendWriteOutOfRange(t *testing.T) {
	b := NewMemoryBackend(256)

	// Negative offset
	_, err := b.WriteAt([]byte{0x01}, -1)
	if err == nil {
		t.Error("WriteAt(-1) should return error")
	}

	// Past end
	_, err = b.WriteAt([]byte{0x01}, 256)
	if err == nil {
		t.Error("WriteAt(256) should return error")
	}
}

func TestMemoryBackendPartialRead(t *testing.T) {
	b := NewMemoryBackend(8)

	// Write some data
	b.WriteAt([]byte{1, 2, 3, 4, 5, 6, 7, 8}, 0)

	// Read starting near the end - buffer larger than remaining data
	buf := make([]byte, 4)
	n, err := b.ReadAt(buf, 6)
	if err != io.EOF {
		t.Errorf("expected io.EOF, got %v", err)
	}
	if n != 2 {
		t.Errorf("n = %d, want 2", n)
	}
	if buf[0] != 7 || buf[1] != 8 {
		t.Errorf("buf = %v, want [7 8 ...]", buf)
	}
}

func TestMemoryBackendWriteAtOffset(t *testing.T) {
	b := NewMemoryBackend(16)

	// Write at an offset
	data := []byte{0xAA, 0xBB}
	n, err := b.WriteAt(data, 8)
	if err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
	if n != 2 {
		t.Errorf("WriteAt n = %d, want 2", n)
	}

	// Verify the data at offset
	buf := make([]byte, 2)
	b.ReadAt(buf, 8)
	if buf[0] != 0xAA || buf[1] != 0xBB {
		t.Errorf("read back = %v, want [AA BB]", buf)
	}

	// Verify preceding bytes are still zero
	buf2 := make([]byte, 8)
	b.ReadAt(buf2, 0)
	for i, v := range buf2 {
		if v != 0 {
			t.Errorf("buf[%d] = %02x, want 0", i, v)
		}
	}
}
