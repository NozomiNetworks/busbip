package usbip

import (
	"bytes"
	"encoding/binary"
	"testing"

	"busbip"
)

func TestReadWriteOpHeader(t *testing.T) {
	var buf bytes.Buffer

	if err := writeOpHeader(&buf, opRepDevlist, 0); err != nil {
		t.Fatalf("writeOpHeader: %v", err)
	}

	hdr, err := readOpHeader(&buf)
	if err != nil {
		t.Fatalf("readOpHeader: %v", err)
	}

	if hdr.Version != protocolVersion {
		t.Errorf("version = 0x%04x, want 0x%04x", hdr.Version, protocolVersion)
	}
	if hdr.Command != opRepDevlist {
		t.Errorf("command = 0x%04x, want 0x%04x", hdr.Command, opRepDevlist)
	}
	if hdr.Status != 0 {
		t.Errorf("status = %d, want 0", hdr.Status)
	}
}

func TestWriteOpHeaderBigEndian(t *testing.T) {
	var buf bytes.Buffer
	if err := writeOpHeader(&buf, 0x8005, 0); err != nil {
		t.Fatalf("writeOpHeader: %v", err)
	}

	b := buf.Bytes()
	// Version: 0x0111 big-endian -> [0x01, 0x11]
	if b[0] != 0x01 || b[1] != 0x11 {
		t.Errorf("version bytes = [%02x %02x], want [01 11]", b[0], b[1])
	}
	// Command: 0x8005 big-endian -> [0x80, 0x05]
	if b[2] != 0x80 || b[3] != 0x05 {
		t.Errorf("command bytes = [%02x %02x], want [80 05]", b[2], b[3])
	}
}

func TestReadOpHeaderError(t *testing.T) {
	// Too short input should fail.
	buf := bytes.NewReader([]byte{0x01, 0x11})
	_, err := readOpHeader(buf)
	if err == nil {
		t.Error("expected error for short input")
	}
}

func TestReadOpHeaderWithStatus(t *testing.T) {
	var buf bytes.Buffer
	if err := writeOpHeader(&buf, opRepImport, 1); err != nil {
		t.Fatalf("writeOpHeader: %v", err)
	}

	hdr, err := readOpHeader(&buf)
	if err != nil {
		t.Fatalf("readOpHeader: %v", err)
	}
	if hdr.Status != 1 {
		t.Errorf("status = %d, want 1", hdr.Status)
	}
}

func TestReadImportRequest(t *testing.T) {
	var expected importRequest
	copy(expected.BusID[:], "1-1")

	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.BigEndian, &expected); err != nil {
		t.Fatalf("write: %v", err)
	}

	got, err := readImportRequest(&buf)
	if err != nil {
		t.Fatalf("readImportRequest: %v", err)
	}
	if got.BusID != expected.BusID {
		t.Errorf("BusID mismatch")
	}
}

func TestReadImportRequestError(t *testing.T) {
	buf := bytes.NewReader([]byte{0x01})
	_, err := readImportRequest(buf)
	if err == nil {
		t.Error("expected error for short input")
	}
}

func TestParseSetupPacket(t *testing.T) {
	tests := []struct {
		name string
		raw  [8]byte
		want busbip.SetupPacket
	}{
		{
			name: "GET_DESCRIPTOR device",
			raw:  [8]byte{0x80, 0x06, 0x00, 0x01, 0x00, 0x00, 0x12, 0x00},
			want: busbip.SetupPacket{
				BmRequestType: 0x80,
				BRequest:      0x06,
				WValue:        0x0100, // device descriptor, little-endian in setup
				WIndex:        0x0000,
				WLength:       0x0012,
			},
		},
		{
			name: "SET_CONFIGURATION",
			raw:  [8]byte{0x00, 0x09, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00},
			want: busbip.SetupPacket{
				BmRequestType: 0x00,
				BRequest:      0x09,
				WValue:        0x0001,
				WIndex:        0x0000,
				WLength:       0x0000,
			},
		},
		{
			name: "GET_DESCRIPTOR string index 2",
			raw:  [8]byte{0x80, 0x06, 0x02, 0x03, 0x09, 0x04, 0xFF, 0x00},
			want: busbip.SetupPacket{
				BmRequestType: 0x80,
				BRequest:      0x06,
				WValue:        0x0302,
				WIndex:        0x0409,
				WLength:       0x00FF,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseSetupPacket(tt.raw)
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestOpHeaderSize(t *testing.T) {
	// opHeader should serialize to exactly 8 bytes.
	var buf bytes.Buffer
	if err := writeOpHeader(&buf, 0, 0); err != nil {
		t.Fatalf("writeOpHeader: %v", err)
	}
	if buf.Len() != 8 {
		t.Errorf("op header size = %d, want 8", buf.Len())
	}
}

func TestUsbipHeaderSize(t *testing.T) {
	var buf bytes.Buffer
	hdr := usbipHeader{}
	if err := binary.Write(&buf, binary.BigEndian, &hdr); err != nil {
		t.Fatalf("write: %v", err)
	}
	if buf.Len() != 20 {
		t.Errorf("usbip header size = %d, want 20", buf.Len())
	}
}

func TestCmdSubmitBodySize(t *testing.T) {
	var buf bytes.Buffer
	body := cmdSubmitBody{}
	if err := binary.Write(&buf, binary.BigEndian, &body); err != nil {
		t.Fatalf("write: %v", err)
	}
	// 5 uint32 fields (20 bytes) + 8 byte setup = 28 bytes
	if buf.Len() != 28 {
		t.Errorf("cmd submit body size = %d, want 28", buf.Len())
	}
}

func TestRetSubmitBodySize(t *testing.T) {
	var buf bytes.Buffer
	body := retSubmitBody{}
	if err := binary.Write(&buf, binary.BigEndian, &body); err != nil {
		t.Fatalf("write: %v", err)
	}
	// int32 + 4*uint32 + [8]byte padding = 28 bytes (matches kernel union size)
	if buf.Len() != 28 {
		t.Errorf("ret submit body size = %d, want 28", buf.Len())
	}
}

func TestCmdUnlinkBodySize(t *testing.T) {
	var buf bytes.Buffer
	body := cmdUnlinkBody{}
	if err := binary.Write(&buf, binary.BigEndian, &body); err != nil {
		t.Fatalf("write: %v", err)
	}
	// uint32 + [24]byte = 28 bytes
	if buf.Len() != 28 {
		t.Errorf("cmd unlink body size = %d, want 28", buf.Len())
	}
}

func TestRetUnlinkBodySize(t *testing.T) {
	var buf bytes.Buffer
	body := retUnlinkBody{}
	if err := binary.Write(&buf, binary.BigEndian, &body); err != nil {
		t.Fatalf("write: %v", err)
	}
	// int32 + [24]byte = 28 bytes
	if buf.Len() != 28 {
		t.Errorf("ret unlink body size = %d, want 28", buf.Len())
	}
}
