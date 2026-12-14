// Package msc implements a USB Mass Storage Class device using SCSI
// commands over Bulk-Only Transport (BOT).
package msc

import (
	"errors"
	"io"
	"os"
)

// StorageBackend is the interface for block-level storage.
type StorageBackend interface {
	ReadAt(p []byte, off int64) (int, error)
	WriteAt(p []byte, off int64) (int, error)
	Size() int64
}

// MemoryBackend is an in-memory implementation of StorageBackend.
type MemoryBackend struct {
	data []byte
}

// NewMemoryBackend creates a MemoryBackend of the given size in bytes.
func NewMemoryBackend(size int64) *MemoryBackend {
	return &MemoryBackend{data: make([]byte, size)}
}

func (m *MemoryBackend) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m.data)) {
		return 0, errors.New("read out of range")
	}
	n := copy(p, m.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (m *MemoryBackend) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m.data)) {
		return 0, errors.New("write out of range")
	}
	n := copy(m.data[off:], p)
	return n, nil
}

func (m *MemoryBackend) Size() int64 {
	return int64(len(m.data))
}

// FileBackend is a file-based implementation of StorageBackend.
type FileBackend struct {
	file *os.File
	size int64
}

// NewFileBackend creates a FileBackend using the given file.
func NewFileBackend(file *os.File, size int64) *FileBackend {
	return &FileBackend{file: file, size: size}
}

func (f *FileBackend) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= f.size {
		return 0, errors.New("read out of range")
	}
	if remain := f.size - off; int64(len(p)) > remain {
		n, err := f.file.ReadAt(p[:remain], off)
		if err == nil {
			err = io.EOF
		}
		return n, err
	}
	return f.file.ReadAt(p, off)
}

func (f *FileBackend) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= f.size {
		return 0, errors.New("write out of range")
	}
	if remain := f.size - off; int64(len(p)) > remain {
		p = p[:remain]
	}
	return f.file.WriteAt(p, off)
}

func (f *FileBackend) Size() int64 {
	return f.size
}
