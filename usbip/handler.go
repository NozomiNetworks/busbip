package usbip

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"

	"busbip"
	"busbip/internal/isopacer"
	"busbip/internal/usbstd"
)

// Kept for existing tests; shared implementation lives in internal/usbstd.
const (
	reqGetStatus        = usbstd.ReqGetStatus
	reqGetDescriptor    = usbstd.ReqGetDescriptor
	reqSetConfiguration = usbstd.ReqSetConfiguration
	reqSetInterface     = usbstd.ReqSetInterface
)

// maxIsoPackets bounds the wire-supplied NumberOfPackets in CMD_SUBMIT.
// Descriptor arrays and per-packet loops are sized by that count, so an
// unvalidated value lets a single small message force a multi-gigabyte
// allocation. Real hosts stay far below this: the Linux kernel caps
// isochronous packets per URB well under 1024.
const maxIsoPackets = 1024

// ECONNRESET for unlink responses.
const econnreset = -104

// maxTransferBufferLen caps the wire-supplied TransferBufferLen before any
// buffer is allocated. 32 MiB is comfortably above what the Linux vhci
// client submits for real URBs; larger claims are treated as protocol abuse.
const maxTransferBufferLen = 32 << 20

// busID is the fixed bus ID for our single virtual device.
var busID = [32]byte{'1', '-', '1', 0}

// deviceSpeed: USB 1.1 Full Speed. Kept for tests; the advertised speed now
// derives from the configured DeviceConfig.MaxSpeed.
const deviceSpeedFull = 2

// handleControl dispatches a control transfer. Standard device requests
// (GET_DESCRIPTOR, SET_CONFIGURATION, SET_INTERFACE) are handled by the
// library. All other requests are forwarded to the user's Handler.
func (s *Server) handleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	if setup.BmRequestType&0x60 == 0x00 {
		switch setup.BRequest {
		case usbstd.ReqSetConfiguration:
			cfg, err := s.control.ValidateSetConfiguration(setup.WValue)
			if err != nil {
				return nil, err
			}
			if err := s.control.SetConfiguration(cfg); err != nil {
				return nil, err
			}
			return nil, nil
		case usbstd.ReqSetInterface:
			iface, alt, err := s.control.ValidateSetInterface(setup.WIndex, setup.WValue)
			if err != nil {
				return nil, err
			}
			resp, err := s.control.Handle(setup, data)
			if err != nil {
				return nil, err
			}
			if s.control.Configuration() != 0 {
				_ = s.control.SetAltSetting(iface, alt)
			}
			return resp, nil
		}
	}
	return s.control.Handle(setup, data)
}

func handleConnection(conn net.Conn, s *Server) {
	defer conn.Close()

	// Command phase: process OP_REQ_DEVLIST or OP_REQ_IMPORT.
	for {
		hdr, err := readOpHeader(conn)
		if err != nil {
			if err != io.EOF {
				s.logger.Printf("busbip: read op header: %v", err)
			}
			return
		}

		switch hdr.Command {
		case opReqDevlist:
			if err := handleDevlist(conn, s); err != nil {
				s.logger.Printf("busbip: devlist: %v", err)
				return
			}
			// After devlist, client may issue another command or disconnect.

		case opReqImport:
			imported, err := handleImport(conn, s)
			if err != nil {
				s.logger.Printf("busbip: import: %v", err)
				return
			}
			if !imported {
				// Import was rejected; the error reply has been sent.
				return
			}
			// After successful import, enter URB phase.
			handleURBPhase(conn, s)
			s.releaseImporter()
			return

		default:
			s.logger.Printf("busbip: unknown op command 0x%04x", hdr.Command)
			return
		}
	}
}

func makeDeviceRecord(cfg *busbip.DeviceConfig) devlistDevice {
	var dev devlistDevice
	copy(dev.Path[:], "/sys/devices/pci0000:00/0000:00:01.2/usb1/1-1")
	dev.BusID = busID
	dev.BusNum = 1
	dev.DevNum = 1
	dev.Speed = uint32(cfg.MaxSpeed.OrDefault())
	dev.VendorID = cfg.VendorID
	dev.ProductID = cfg.ProductID
	dev.BcdDevice = cfg.BcdDevice
	dev.DeviceClass = uint8(cfg.DeviceClass)
	dev.DeviceSubClass = uint8(cfg.DeviceSubClass)
	dev.DeviceProtocol = uint8(cfg.DeviceProtocol)
	dev.ConfigNum = 1
	dev.CurrentConfig = 1
	dev.NumInterfaces = uint8(len(cfg.Interfaces))
	return dev
}

func handleDevlist(conn net.Conn, s *Server) error {
	// Reply header
	if err := writeOpHeader(conn, opRepDevlist, 0); err != nil {
		return err
	}

	// Number of exported devices (1)
	if err := binary.Write(conn, binary.BigEndian, uint32(1)); err != nil {
		return err
	}

	// Device record
	dev := makeDeviceRecord(&s.config)
	if err := binary.Write(conn, binary.BigEndian, &dev); err != nil {
		return err
	}

	// Interface records
	for _, ifDesc := range s.config.Interfaces {
		iface := devlistInterface{
			InterfaceClass:    uint8(ifDesc.Class),
			InterfaceSubClass: uint8(ifDesc.SubClass),
			InterfaceProtocol: uint8(ifDesc.Protocol),
		}
		if err := binary.Write(conn, binary.BigEndian, &iface); err != nil {
			return err
		}
	}

	return nil
}

// handleImport processes an OP_REQ_IMPORT. It reports whether the import
// succeeded and the connection should enter the URB phase; the caller must
// call s.releaseImporter once that session ends.
func handleImport(conn net.Conn, s *Server) (bool, error) {
	req, err := readImportRequest(conn)
	if err != nil {
		return false, err
	}

	// Check that the requested bus ID matches ours.
	if req.BusID != busID {
		// Reply with error status.
		return false, writeOpHeader(conn, opRepImport, 1)
	}

	// Allow at most one importer at a time, matching usbipd, which rejects
	// importing an already-attached device.
	if !s.acquireImporter() {
		return false, writeOpHeader(conn, opRepImport, 1)
	}

	// Reply header (success)
	if err := writeOpHeader(conn, opRepImport, 0); err != nil {
		s.releaseImporter()
		return false, err
	}

	// Device record
	dev := makeDeviceRecord(&s.config)
	if err := binary.Write(conn, binary.BigEndian, &dev); err != nil {
		s.releaseImporter()
		return false, err
	}

	return true, nil
}

func handleURBPhase(conn net.Conn, s *Server) {
	var writeMu sync.Mutex
	pacer := &isopacer.Pacer{}

	for {
		var hdr usbipHeader
		if err := binary.Read(conn, binary.BigEndian, &hdr); err != nil {
			if err != io.EOF {
				s.logger.Printf("busbip: read urb header: %v", err)
			}
			return
		}

		switch hdr.Command {
		case usbipCmdSubmit:
			if err := handleCmdSubmit(conn, s, &hdr, &writeMu, pacer); err != nil {
				s.logger.Printf("busbip: cmd_submit: %v", err)
				return
			}

		case usbipCmdUnlink:
			if err := handleCmdUnlink(conn, &hdr, &writeMu); err != nil {
				s.logger.Printf("busbip: cmd_unlink: %v", err)
				return
			}

		default:
			s.logger.Printf("busbip: unknown urb command %d", hdr.Command)
			return
		}
	}
}

func handleCmdSubmit(conn net.Conn, s *Server, hdr *usbipHeader, writeMu *sync.Mutex, pacer *isopacer.Pacer) error {
	var body cmdSubmitBody
	if err := binary.Read(conn, binary.BigEndian, &body); err != nil {
		return fmt.Errorf("read submit body: %w", err)
	}

	// Bound the wire-supplied buffer length before anything is allocated
	// for it (both here and in the iso OUT path, which reuses this body).
	if body.TransferBufferLen > maxTransferBufferLen {
		return fmt.Errorf("transfer buffer length %d exceeds maximum %d", body.TransferBufferLen, maxTransferBufferLen)
	}

	// Read transfer buffer for OUT transfers.
	var transferBuf []byte
	dir := busbip.Direction(hdr.Direction)
	if dir == busbip.DirOut && body.TransferBufferLen > 0 {
		transferBuf = make([]byte, body.TransferBufferLen)
		if _, err := io.ReadFull(conn, transferBuf); err != nil {
			return fmt.Errorf("read transfer buffer: %w", err)
		}
	}

	endpoint := uint8(hdr.Endpoint)

	// Detect isochronous transfer by NumberOfPackets.
	if body.NumberOfPackets != 0xFFFFFFFF && body.NumberOfPackets != 0 && endpoint != 0 {
		return handleIsoSubmit(conn, s, hdr, &body, dir, transferBuf, writeMu, pacer)
	}

	var respData []byte
	var status int32

	if endpoint == 0 {
		// Control transfer
		setup := parseSetupPacket(body.Setup)
		if s.config.Verbose {
			s.logger.Printf("[USBIP] CONTROL: bmRequestType=0x%02x bRequest=0x%02x wValue=0x%04x wIndex=0x%04x wLength=%d setup=%x",
				setup.BmRequestType, setup.BRequest, setup.WValue, setup.WIndex, setup.WLength, body.Setup)
		}
		var controlData []byte
		// For control OUT with data phase, the data is in transferBuf.
		if setup.BmRequestType&0x80 == 0 && len(transferBuf) > 0 {
			controlData = transferBuf
		}
		result, err := s.handleControl(setup, controlData)
		if err != nil {
			s.logger.Printf("busbip: control error: %v", err)
			status = -32 // EPIPE
			if s.config.Verbose {
				s.logger.Printf("[USBIP]   -> ERROR (EPIPE): %v", err)
			}
		} else {
			respData = result
			if s.config.Verbose {
				s.logger.Printf("[USBIP]   -> SUCCESS, respData=%d bytes", len(respData))
			}
		}
	} else {
		// Bulk or interrupt transfer
		result, err := s.config.Handler.HandleData(endpoint, dir, transferBuf)
		if err != nil {
			s.logger.Printf("busbip: data error on ep%d: %v", endpoint, err)
			status = -32 // EPIPE
		} else {
			respData = result
		}
	}

	// Send RET_SUBMIT
	writeMu.Lock()
	defer writeMu.Unlock()
	retHdr := usbipHeader{
		Command:   usbipRetSubmit,
		SeqNum:    hdr.SeqNum,
		DevID:     hdr.DevID,
		Direction: 0,
		Endpoint:  hdr.Endpoint,
	}
	if err := binary.Write(conn, binary.BigEndian, &retHdr); err != nil {
		return fmt.Errorf("write ret header: %w", err)
	}

	// Truncate IN response to the host's buffer size.
	if dir == busbip.DirIn && uint32(len(respData)) > body.TransferBufferLen {
		respData = respData[:body.TransferBufferLen]
	}

	// For IN transfers, ActualLength is the response size.
	// For OUT transfers, ActualLength is the number of bytes received.
	actualLength := uint32(len(respData))
	if dir == busbip.DirOut {
		actualLength = uint32(len(transferBuf))
	}

	retBody := retSubmitBody{
		Status:       status,
		ActualLength: actualLength,
	}
	if err := binary.Write(conn, binary.BigEndian, &retBody); err != nil {
		return fmt.Errorf("write ret body: %w", err)
	}

	// Send response data for IN transfers.
	if dir == busbip.DirIn && len(respData) > 0 {
		if _, err := conn.Write(respData); err != nil {
			return fmt.Errorf("write response data: %w", err)
		}
	}

	return nil
}

func handleIsoSubmit(conn net.Conn, s *Server, hdr *usbipHeader, body *cmdSubmitBody, dir busbip.Direction, transferBuf []byte, writeMu *sync.Mutex, pacer *isopacer.Pacer) error {
	numPackets := body.NumberOfPackets
	if numPackets > maxIsoPackets {
		return fmt.Errorf("iso packet count %d exceeds cap %d", numPackets, maxIsoPackets)
	}
	endpoint := uint8(hdr.Endpoint)
	// Read iso_packet_descriptors from wire (big-endian, like the header).
	isoDescs := make([]isoPacketDescriptor, numPackets)
	if err := binary.Read(conn, binary.BigEndian, &isoDescs); err != nil {
		return fmt.Errorf("read iso descriptors: %w", err)
	}

	if dir == busbip.DirIn {
		// For IN: call handler for each packet, collect responses.
		var allData []byte
		retDescs := make([]isoPacketDescriptor, numPackets)
		offset := uint32(0)

		for i := uint32(0); i < numPackets; i++ {
			resp, err := s.config.Handler.HandleData(endpoint, busbip.DirIn, nil)
			if err != nil {
				s.logger.Printf("busbip: iso IN ep%d packet %d error: %v", endpoint, i, err)
				retDescs[i] = isoPacketDescriptor{
					Offset:       offset,
					Length:       isoDescs[i].Length,
					ActualLength: 0,
					Status:       0xFFFFFFE0, // -EPIPE as unsigned
				}
				continue
			}
			retDescs[i] = isoPacketDescriptor{
				Offset:       offset,
				Length:       isoDescs[i].Length,
				ActualLength: uint32(len(resp)),
				Status:       0,
			}
			allData = append(allData, resp...)
			offset += uint32(len(resp))
		}

		// Send entire response as a single write to avoid TCP fragmentation.
		retHdr := usbipHeader{
			Command:   usbipRetSubmit,
			SeqNum:    hdr.SeqNum,
			DevID:     hdr.DevID,
			Direction: 0,
			Endpoint:  hdr.Endpoint,
		}
		retBody := retSubmitBody{
			Status:          0,
			ActualLength:    uint32(len(allData)),
			NumberOfPackets: numPackets,
		}

		// Wire order: header + body + transfer_buffer + iso_packet_descriptors.
		// The vhci kernel module reads xbuff before iso descriptors.
		var buf bytes.Buffer
		binary.Write(&buf, binary.BigEndian, &retHdr)
		binary.Write(&buf, binary.BigEndian, &retBody)
		buf.Write(allData)
		binary.Write(&buf, binary.BigEndian, &retDescs)

		pacer.Pace(body.NumberOfPackets, body.Interval, s.config.MaxSpeed)
		if _, err := func() (int, error) {
			writeMu.Lock()
			defer writeMu.Unlock()
			return conn.Write(buf.Bytes())
		}(); err != nil {
			return fmt.Errorf("write iso IN response: %w", err)
		}
	} else {
		// For OUT: read transfer buffer, slice per descriptor, call handler.
		if transferBuf == nil && body.TransferBufferLen > 0 {
			transferBuf = make([]byte, body.TransferBufferLen)
			if _, err := io.ReadFull(conn, transferBuf); err != nil {
				return fmt.Errorf("read iso transfer buffer: %w", err)
			}
		}

		retDescs := make([]isoPacketDescriptor, numPackets)
		for i := uint32(0); i < numPackets; i++ {
			desc := isoDescs[i]
			// Compute bounds in uint64 so hostile Offset/Length values cannot
			// wrap uint32 and yield start > end (slice-bounds panic).
			start := uint64(desc.Offset)
			end := start + uint64(desc.Length)
			if end > uint64(len(transferBuf)) {
				s.logger.Printf("busbip: iso OUT ep%d packet %d descriptor out of range: offset=%d length=%d buflen=%d", endpoint, i, desc.Offset, desc.Length, len(transferBuf))
				retDescs[i] = isoPacketDescriptor{
					Offset:       desc.Offset,
					Length:       desc.Length,
					ActualLength: 0,
					Status:       0xFFFFFFE0, // -EPIPE as unsigned
				}
				continue
			}
			pktData := transferBuf[start:end]

			_, err := s.config.Handler.HandleData(endpoint, busbip.DirOut, pktData)
			if err != nil {
				s.logger.Printf("busbip: iso OUT ep%d packet %d error: %v", endpoint, i, err)
				retDescs[i] = isoPacketDescriptor{
					Offset:       desc.Offset,
					Length:       desc.Length,
					ActualLength: 0,
					Status:       0xFFFFFFE0,
				}
				continue
			}
			retDescs[i] = isoPacketDescriptor{
				Offset:       desc.Offset,
				Length:       desc.Length,
				ActualLength: uint32(len(pktData)),
				Status:       0,
			}
		}

		// Batch the response and apply pacing so the host sees realistic USB
		// frame timing (prevents audio time tracking drift).
		retHdr := usbipHeader{
			Command:   usbipRetSubmit,
			SeqNum:    hdr.SeqNum,
			DevID:     hdr.DevID,
			Direction: 0,
			Endpoint:  hdr.Endpoint,
		}
		retBody := retSubmitBody{
			Status:          0,
			ActualLength:    body.TransferBufferLen,
			NumberOfPackets: numPackets,
		}

		var buf bytes.Buffer
		binary.Write(&buf, binary.BigEndian, &retHdr)
		binary.Write(&buf, binary.BigEndian, &retBody)
		binary.Write(&buf, binary.BigEndian, &retDescs)

		pacer.Pace(body.NumberOfPackets, body.Interval, s.config.MaxSpeed)
		writeMu.Lock()
		_, err := conn.Write(buf.Bytes())
		writeMu.Unlock()
		if err != nil {
			return fmt.Errorf("write iso OUT response: %w", err)
		}
	}

	return nil
}

func handleCmdUnlink(conn net.Conn, hdr *usbipHeader, writeMu *sync.Mutex) error {
	var body cmdUnlinkBody
	if err := binary.Read(conn, binary.BigEndian, &body); err != nil {
		return fmt.Errorf("read unlink body: %w", err)
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	retHdr := usbipHeader{
		Command:   usbipRetUnlink,
		SeqNum:    hdr.SeqNum,
		DevID:     hdr.DevID,
		Direction: 0,
		Endpoint:  hdr.Endpoint,
	}
	if err := binary.Write(conn, binary.BigEndian, &retHdr); err != nil {
		return fmt.Errorf("write unlink ret header: %w", err)
	}

	retBody := retUnlinkBody{
		Status: econnreset,
	}
	if err := binary.Write(conn, binary.BigEndian, &retBody); err != nil {
		return fmt.Errorf("write unlink ret body: %w", err)
	}

	return nil
}
