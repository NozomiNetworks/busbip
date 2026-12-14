package usbip

import (
	"encoding/binary"
	"fmt"
	"io"

	"busbip"
)

// USB/IP operation codes (command phase).
const (
	opReqDevlist uint16 = 0x8005
	opRepDevlist uint16 = 0x0005
	opReqImport  uint16 = 0x8003
	opRepImport  uint16 = 0x0003
)

// USB/IP URB command codes (URB phase).
const (
	usbipCmdSubmit uint32 = 1
	usbipRetSubmit uint32 = 3
	usbipCmdUnlink uint32 = 2
	usbipRetUnlink uint32 = 4
)

// USB/IP protocol version.
const protocolVersion uint16 = 0x0111

// opHeader is the common header for command-phase messages.
type opHeader struct {
	Version uint16
	Command uint16
	Status  uint32
}

func readOpHeader(r io.Reader) (opHeader, error) {
	var h opHeader
	if err := binary.Read(r, binary.BigEndian, &h); err != nil {
		return h, fmt.Errorf("read op header: %w", err)
	}
	return h, nil
}

func writeOpHeader(w io.Writer, cmd uint16, status uint32) error {
	h := opHeader{Version: protocolVersion, Command: cmd, Status: status}
	return binary.Write(w, binary.BigEndian, &h)
}

// devlistDevice is the per-device record in a DEVLIST reply.
type devlistDevice struct {
	Path           [256]byte
	BusID          [32]byte
	BusNum         uint32
	DevNum         uint32
	Speed          uint32
	VendorID       uint16
	ProductID      uint16
	BcdDevice      uint16
	DeviceClass    uint8
	DeviceSubClass uint8
	DeviceProtocol uint8
	ConfigNum      uint8
	CurrentConfig  uint8
	NumInterfaces  uint8
}

// devlistInterface is the per-interface record in a DEVLIST reply.
type devlistInterface struct {
	InterfaceClass    uint8
	InterfaceSubClass uint8
	InterfaceProtocol uint8
	Padding           uint8
}

// importRequest is the body of OP_REQ_IMPORT (after the op header).
type importRequest struct {
	BusID [32]byte
}

func readImportRequest(r io.Reader) (importRequest, error) {
	var req importRequest
	if err := binary.Read(r, binary.BigEndian, &req); err != nil {
		return req, fmt.Errorf("read import request: %w", err)
	}
	return req, nil
}

// importReplyDevice is the device record in OP_REP_IMPORT.
// Same layout as devlistDevice.
type importReplyDevice = devlistDevice

// usbipHeader is the common header for URB-phase messages.
type usbipHeader struct {
	Command   uint32
	SeqNum    uint32
	DevID     uint32
	Direction uint32 // 0=out, 1=in
	Endpoint  uint32
}

// cmdSubmitBody follows usbipHeader for CMD_SUBMIT.
type cmdSubmitBody struct {
	TransferFlags     uint32
	TransferBufferLen uint32
	StartFrame        uint32
	NumberOfPackets   uint32
	Interval          uint32
	Setup             [8]byte
}

// retSubmitBody follows usbipHeader for RET_SUBMIT.
// The padding field aligns this to 28 bytes (matching the USB/IP header union
// size used by the kernel, which is the size of the largest member: cmdSubmitBody).
type retSubmitBody struct {
	Status          int32
	ActualLength    uint32
	StartFrame      uint32
	NumberOfPackets uint32
	ErrorCount      uint32
	Padding         [8]byte
}

// cmdUnlinkBody follows usbipHeader for CMD_UNLINK.
type cmdUnlinkBody struct {
	UnlinkSeqNum uint32
	Padding      [24]byte
}

// retUnlinkBody follows usbipHeader for RET_UNLINK.
type retUnlinkBody struct {
	Status  int32
	Padding [24]byte
}

// isoPacketDescriptor describes a single isochronous packet in a USB/IP transfer.
type isoPacketDescriptor struct {
	Offset       uint32
	Length       uint32
	ActualLength uint32
	Status       uint32
}

func parseSetupPacket(b [8]byte) busbip.SetupPacket {
	return busbip.SetupPacket{
		BmRequestType: b[0],
		BRequest:      b[1],
		WValue:        uint16(b[2]) | uint16(b[3])<<8,
		WIndex:        uint16(b[4]) | uint16(b[5])<<8,
		WLength:       uint16(b[6]) | uint16(b[7])<<8,
	}
}
