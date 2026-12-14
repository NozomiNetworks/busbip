package msc

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	cbwSignature = 0x43425355
	cswSignature = 0x53425355
	cbwSize      = 31
	cswSize      = 13
)

// CBW direction flag.
const (
	cbwDirectionOut = 0x00
	cbwDirectionIn  = 0x80
)

// CSW status codes.
const (
	cswStatusPassed = 0x00
	cswStatusFailed = 0x01
)

// CBW represents a Command Block Wrapper.
type CBW struct {
	Tag                uint32
	DataTransferLength uint32
	Flags              uint8
	LUN                uint8
	CBLength           uint8
	CB                 [16]byte
}

// DirectionIn returns true if the host expects data from the device.
func (c *CBW) DirectionIn() bool {
	return c.Flags&0x80 != 0
}

// parseCBW parses a 31-byte Command Block Wrapper.
func parseCBW(data []byte) (CBW, error) {
	if len(data) < cbwSize {
		return CBW{}, fmt.Errorf("CBW too short: %d bytes", len(data))
	}
	sig := binary.LittleEndian.Uint32(data[0:4])
	if sig != cbwSignature {
		return CBW{}, errors.New("invalid CBW signature")
	}
	cbw := CBW{
		Tag:                binary.LittleEndian.Uint32(data[4:8]),
		DataTransferLength: binary.LittleEndian.Uint32(data[8:12]),
		Flags:              data[12],
		LUN:                data[13] & 0x0F,
		CBLength:           data[14] & 0x1F,
	}
	copy(cbw.CB[:], data[15:31])
	return cbw, nil
}

// buildCSW builds a 13-byte Command Status Wrapper.
func buildCSW(tag uint32, residue uint32, status uint8) []byte {
	buf := make([]byte, cswSize)
	binary.LittleEndian.PutUint32(buf[0:4], cswSignature)
	binary.LittleEndian.PutUint32(buf[4:8], tag)
	binary.LittleEndian.PutUint32(buf[8:12], residue)
	buf[12] = status
	return buf
}
