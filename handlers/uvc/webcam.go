// Package uvc implements a USB Video Class (UVC) webcam device handler.
// It streams uncompressed YUY2 video frames via isochronous transfers.

package uvc

import (
	"encoding/binary"
	"io"
	"os"
	"sync"

	"busbip"
)

// UVC class/subclass constants.
const (
	scVideoControl   = 0x01
	scVideoStreaming = 0x02
	pcProtocolUnused = 0x00
)

// UVC descriptor subtypes - Video Control.
const (
	vcHeader         = 0x01
	vcInputTerminal  = 0x02
	vcOutputTerminal = 0x03
)

// UVC descriptor subtypes - Video Streaming.
const (
	vsInputHeader        = 0x01
	vsFormatUncompressed = 0x04
	vsFrameUncompressed  = 0x05
)

// UVC control selectors.
const (
	vsProbeControl  = 0x01
	vsCommitControl = 0x02
)

// UVC request codes.
const (
	rcSetCur = 0x01
	rcGetCur = 0x81
	rcGetMin = 0x82
	rcGetMax = 0x83
	rcGetDef = 0x84
)

// CS_INTERFACE descriptor type.
const csInterface = 0x24

// Terminal types.
const (
	ttCamera    = 0x0201
	ttStreaming = 0x0101
)

// YUY2 GUID: 32595559-0000-0010-8000-00AA00389B71
var yuy2GUID = [16]byte{
	0x59, 0x55, 0x59, 0x32, 0x00, 0x00, 0x10, 0x00,
	0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71,
}

// FrameSource provides raw YUY2 frame data. Each call to Frame returns
// the pixel data for one complete frame (width*height*2 bytes).
type FrameSource interface {
	Frame() []byte
}

// FileSource reads sequential YUY2 frames from a raw file, looping at EOF.
type FileSource struct {
	path      string
	frameSize int
	file      *os.File
}

// NewFileSource creates a FileSource that reads frames of the given size.
func NewFileSource(path string, frameSize int) *FileSource {
	return &FileSource{path: path, frameSize: frameSize}
}

func (s *FileSource) Frame() []byte {
	if s.file == nil {
		f, err := os.Open(s.path)
		if err != nil {
			return makeColorBars(s.frameSize)
		}
		s.file = f
	}

	buf := make([]byte, s.frameSize)
	_, err := io.ReadFull(s.file, buf)
	if err != nil {
		// Loop: seek to start and try again.
		s.file.Seek(0, io.SeekStart)
		_, err = io.ReadFull(s.file, buf)
		if err != nil {
			return makeColorBars(s.frameSize)
		}
	}
	return buf
}

// GreenSource generates solid green YUY2 frames.
type GreenSource struct {
	frameSize int
}

// NewGreenSource creates a GreenSource for frames of the given size.
func NewGreenSource(frameSize int) *GreenSource {
	return &GreenSource{frameSize: frameSize}
}

func (s *GreenSource) Frame() []byte {
	buf := make([]byte, s.frameSize)
	// Green in YUY2: Y=149, Cb=43, Y=149, Cr=21
	for i := 0; i+3 < len(buf); i += 4 {
		buf[i] = 149   // Y0
		buf[i+1] = 43  // Cb
		buf[i+2] = 149 // Y1
		buf[i+3] = 21  // Cr
	}
	return buf
}

// WebcamHandler implements busbip.Handler for a UVC webcam device.
type WebcamHandler struct {
	Width         int
	Height        int
	FPS           int
	MaxPacketSize int
	Source        FrameSource

	mu        sync.Mutex
	streaming bool   // true when alt setting 1 is active
	framePos  int    // current position within frame
	fid       bool   // Frame ID toggle bit
	frame     []byte // current frame data
}

// NewWebcamHandler creates a WebcamHandler with the given parameters.
func NewWebcamHandler(width, height, fps int) *WebcamHandler {
	return &WebcamHandler{
		Width:         width,
		Height:        height,
		FPS:           fps,
		MaxPacketSize: 1023, // full-speed max
	}
}

func (h *WebcamHandler) frameSize() int {
	return h.Width * h.Height * 2 // YUY2: 2 bytes per pixel
}

func (h *WebcamHandler) loadFrame() {
	if h.Source != nil {
		h.frame = h.Source.Frame()
	} else {
		h.frame = makeColorBars(h.frameSize())
	}
	h.framePos = 0
}

// HandleData handles isochronous IN transfers for video streaming.
// Each call returns one packet: 2-byte UVC payload header + frame data.
func (h *WebcamHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	if dir != busbip.DirIn {
		return nil, nil
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.frame == nil {
		h.loadFrame()
	}

	maxPayload := h.MaxPacketSize - 2 // reserve 2 bytes for UVC header
	remaining := len(h.frame) - h.framePos

	n := remaining
	if n > maxPayload {
		n = maxPayload
	}

	// Build UVC payload header.
	var headerInfo byte
	if h.fid {
		headerInfo |= 0x01 // FID bit
	}

	isEOF := h.framePos+n >= len(h.frame)
	if isEOF {
		headerInfo |= 0x02 // EOF bit
	}

	pkt := make([]byte, 2+n)
	pkt[0] = 2 // header length
	pkt[1] = headerInfo
	copy(pkt[2:], h.frame[h.framePos:h.framePos+n])
	h.framePos += n

	if isEOF {
		h.fid = !h.fid
		h.loadFrame()
	}

	return pkt, nil
}

// HandleControl handles UVC class-specific control requests and SET_INTERFACE
// for alternate setting changes (streaming start/stop).
func (h *WebcamHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	// SET_INTERFACE: standard request forwarded by the library.
	if setup.BmRequestType == 0x01 && setup.BRequest == 0x0B {
		altSetting := setup.WValue
		h.mu.Lock()
		if altSetting == 0 {
			// Alt 0: stop streaming (zero bandwidth).
			h.streaming = false
		} else {
			// Alt 1: start streaming.
			h.streaming = true
			h.framePos = 0
			h.fid = false
			h.frame = nil
		}
		h.mu.Unlock()
		return nil, nil
	}

	// UVC requests target the streaming interface (index 1).
	ifaceIndex := setup.WIndex & 0xFF
	cs := setup.WValue >> 8

	if ifaceIndex == 1 && (cs == vsProbeControl || cs == vsCommitControl) {
		switch setup.BmRequestType {
		case 0xA1: // GET (class, interface, device-to-host)
			return h.probeCommitResponse(), nil
		case 0x21: // SET (class, interface, host-to-device)
			if cs == vsCommitControl {
				h.mu.Lock()
				h.framePos = 0
				h.fid = false
				h.frame = nil
				h.mu.Unlock()
			}
			return nil, nil
		}
	}

	return nil, nil
}

// probeCommitResponse returns the 34-byte UVC video probe/commit structure.
func (h *WebcamHandler) probeCommitResponse() []byte {
	resp := make([]byte, 34)

	// bmHint: no hints
	binary.LittleEndian.PutUint16(resp[0:2], 0x0001)
	// bFormatIndex
	resp[2] = 1
	// bFrameIndex
	resp[3] = 1
	// dwFrameInterval (100ns units)
	if h.FPS > 0 {
		binary.LittleEndian.PutUint32(resp[4:8], uint32(10000000/h.FPS))
	}
	// wKeyFrameRate
	binary.LittleEndian.PutUint16(resp[8:10], 0)
	// wPFrameRate
	binary.LittleEndian.PutUint16(resp[10:12], 0)
	// wCompQuality
	binary.LittleEndian.PutUint16(resp[12:14], 0)
	// wCompWindowSize
	binary.LittleEndian.PutUint16(resp[14:16], 0)
	// wDelay
	binary.LittleEndian.PutUint16(resp[16:18], 0)
	// dwMaxVideoFrameSize
	binary.LittleEndian.PutUint32(resp[18:22], uint32(h.frameSize()))
	// dwMaxPayloadTransferSize - for isochronous, this is the max payload
	// per isochronous packet (i.e. the endpoint max packet size).
	binary.LittleEndian.PutUint32(resp[22:26], uint32(h.MaxPacketSize))

	return resp
}

// ConfigDescriptors returns config-level extra descriptors (IAD).
func (h *WebcamHandler) ConfigDescriptors() []byte {
	return []byte{
		8,                  // bLength
		busbip.DescTypeIAD, // bDescriptorType
		0,                  // bFirstInterface
		2,                  // bInterfaceCount
		0x0E,               // bFunctionClass (Video)
		0x03,               // bFunctionSubClass (Video Interface Collection)
		0x00,               // bFunctionProtocol
		0,                  // iFunction
	}
}

// DeviceClassTriple returns the device-descriptor class code triple
// (misc / common / IAD) matching the IAD-based video function.
func (h *WebcamHandler) DeviceClassTriple() (busbip.DeviceClass, busbip.DeviceSubClass, busbip.DeviceProtocol) {
	return busbip.DeviceClassMisc, busbip.DeviceSubClassCommon, busbip.DeviceProtocolIAD
}

// InterfaceDescriptors returns the two UVC interfaces (Video Control + Video Streaming).
// The Video Streaming interface uses alternate settings: alt 0 has no endpoints
// (zero bandwidth), alt 1 has the isochronous IN endpoint for streaming.
func (h *WebcamHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return []busbip.InterfaceDesc{
		{
			Class:            busbip.DeviceClassVideo,
			SubClass:         busbip.DeviceSubClass(scVideoControl),
			Protocol:         busbip.DeviceProtocol(pcProtocolUnused),
			ExtraDescriptors: h.vcDescriptors(),
		},
		{
			Class:            busbip.DeviceClassVideo,
			SubClass:         busbip.DeviceSubClass(scVideoStreaming),
			Protocol:         busbip.DeviceProtocol(pcProtocolUnused),
			ExtraDescriptors: h.vsDescriptors(),
			// Alt 0: zero bandwidth (no endpoints)
			AlternateSettings: []busbip.InterfaceAltSetting{
				{
					// Alt 1: isochronous streaming endpoint
					Endpoints: []busbip.EndpointDesc{
						{
							Number:        1,
							Direction:     busbip.DirIn,
							MaxPacketSize: uint16(h.MaxPacketSize),
							TransferType:  busbip.TransferIsochronous,
							Interval:      1,
						},
					},
				},
			},
		},
	}
}

// vcDescriptors builds Video Control class-specific descriptors.
func (h *WebcamHandler) vcDescriptors() []byte {
	var d []byte

	// VC Header (13 bytes)
	vcHdr := make([]byte, 13)
	vcHdr[0] = 13                                     // bLength
	vcHdr[1] = csInterface                            // bDescriptorType (CS_INTERFACE)
	vcHdr[2] = vcHeader                               // bDescriptorSubtype
	binary.LittleEndian.PutUint16(vcHdr[3:5], 0x0110) // bcdUVC 1.1
	// wTotalLength: header(13) + input terminal(18) + output terminal(9) = 40
	binary.LittleEndian.PutUint16(vcHdr[5:7], 40)
	binary.LittleEndian.PutUint32(vcHdr[7:11], 6000000) // dwClockFrequency (6MHz)
	vcHdr[11] = 1                                       // bInCollection (1 streaming interface)
	vcHdr[12] = 1                                       // baInterfaceNr(1) - streaming interface index
	d = append(d, vcHdr...)

	// Camera Input Terminal (18 bytes)
	it := make([]byte, 18)
	it[0] = 18                                       // bLength
	it[1] = csInterface                              // bDescriptorType
	it[2] = vcInputTerminal                          // bDescriptorSubtype
	it[3] = 1                                        // bTerminalID
	binary.LittleEndian.PutUint16(it[4:6], ttCamera) // wTerminalType
	it[6] = 0                                        // bAssocTerminal
	it[7] = 0                                        // iTerminal
	binary.LittleEndian.PutUint16(it[8:10], 0)       // wObjectiveFocalLengthMin
	binary.LittleEndian.PutUint16(it[10:12], 0)      // wObjectiveFocalLengthMax
	binary.LittleEndian.PutUint16(it[12:14], 0)      // wOcularFocalLength
	it[14] = 3                                       // bControlSize
	it[15] = 0
	it[16] = 0
	it[17] = 0 // bmControls
	d = append(d, it...)

	// USB Output Terminal (9 bytes)
	ot := make([]byte, 9)
	ot[0] = 9                                           // bLength
	ot[1] = csInterface                                 // bDescriptorType
	ot[2] = vcOutputTerminal                            // bDescriptorSubtype
	ot[3] = 2                                           // bTerminalID
	binary.LittleEndian.PutUint16(ot[4:6], ttStreaming) // wTerminalType
	ot[6] = 0                                           // bAssocTerminal
	ot[7] = 1                                           // bSourceID (input terminal)
	ot[8] = 0                                           // iTerminal
	d = append(d, ot...)

	return d
}

// vsDescriptors builds Video Streaming class-specific descriptors.
func (h *WebcamHandler) vsDescriptors() []byte {
	var d []byte

	// VS Input Header (13 bytes)
	vsHdr := make([]byte, 13)
	vsHdr[0] = 13            // bLength
	vsHdr[1] = csInterface   // bDescriptorType (CS_INTERFACE)
	vsHdr[2] = vsInputHeader // bDescriptorSubtype
	vsHdr[3] = 1             // bNumFormats
	// wTotalLength: header(13) + format(27) + frame(30) = 70
	binary.LittleEndian.PutUint16(vsHdr[4:6], 70)
	vsHdr[6] = 0x81 // bEndpointAddress (EP1 IN)
	vsHdr[7] = 0    // bmInfo
	vsHdr[8] = 2    // bTerminalLink (output terminal)
	vsHdr[9] = 0    // bStillCaptureMethod
	vsHdr[10] = 0   // bTriggerSupport
	vsHdr[11] = 0   // bTriggerUsage
	vsHdr[12] = 1   // bControlSize
	d = append(d, vsHdr...)

	// Uncompressed Format descriptor (27 bytes)
	fmt := make([]byte, 27)
	fmt[0] = 27                   // bLength
	fmt[1] = csInterface          // bDescriptorType
	fmt[2] = vsFormatUncompressed // bDescriptorSubtype
	fmt[3] = 1                    // bFormatIndex
	fmt[4] = 1                    // bNumFrameDescriptors
	copy(fmt[5:21], yuy2GUID[:])  // guidFormat (YUY2)
	fmt[21] = 16                  // bBitsPerPixel
	fmt[22] = 1                   // bDefaultFrameIndex
	fmt[23] = 0                   // bAspectRatioX
	fmt[24] = 0                   // bAspectRatioY
	fmt[25] = 0                   // bmInterlaceFlags
	fmt[26] = 0                   // bCopyProtect
	d = append(d, fmt...)

	// Uncompressed Frame descriptor (30 bytes)
	frm := make([]byte, 30)
	frm[0] = 30                                               // bLength
	frm[1] = csInterface                                      // bDescriptorType
	frm[2] = vsFrameUncompressed                              // bDescriptorSubtype
	frm[3] = 1                                                // bFrameIndex
	frm[4] = 0x00                                             // bmCapabilities
	binary.LittleEndian.PutUint16(frm[5:7], uint16(h.Width))  // wWidth
	binary.LittleEndian.PutUint16(frm[7:9], uint16(h.Height)) // wHeight
	// dwMinBitRate, dwMaxBitRate
	bitRate := uint32(h.Width * h.Height * 16 * h.FPS)
	binary.LittleEndian.PutUint32(frm[9:13], bitRate)  // dwMinBitRate
	binary.LittleEndian.PutUint32(frm[13:17], bitRate) // dwMaxBitRate
	// dwMaxVideoFrameBufferSize
	binary.LittleEndian.PutUint32(frm[17:21], uint32(h.frameSize()))
	// dwDefaultFrameInterval (100ns units)
	var interval uint32
	if h.FPS > 0 {
		interval = uint32(10000000 / h.FPS)
	}
	binary.LittleEndian.PutUint32(frm[21:25], interval)
	frm[25] = 1 // bFrameIntervalType (1 = discrete)
	// dwFrameInterval(1)
	binary.LittleEndian.PutUint32(frm[26:30], interval)
	d = append(d, frm...)

	return d
}

// makeColorBars generates an SMPTE-style color bars test pattern in YUY2 format.
func makeColorBars(frameSize int) []byte {
	buf := make([]byte, frameSize)
	// Simple implementation: fill with a repeating set of color bars.
	// YUY2 is packed as Y0 Cb Y1 Cr for each 2-pixel macropixel.
	// SMPTE bars (approximate YCbCr values):
	bars := [][3]uint8{
		{180, 128, 128}, // White
		{162, 44, 142},  // Yellow
		{131, 156, 44},  // Cyan
		{112, 72, 58},   // Green
		{84, 184, 198},  // Magenta
		{65, 100, 212},  // Red
		{35, 212, 114},  // Blue
	}

	// We don't know width/height from frameSize alone, so just tile bars
	// across the entire buffer in 4-byte macropixel chunks.
	numMacropixels := frameSize / 4
	barWidth := numMacropixels / len(bars)
	if barWidth < 1 {
		barWidth = 1
	}

	for i := 0; i < numMacropixels; i++ {
		barIdx := i / barWidth
		if barIdx >= len(bars) {
			barIdx = len(bars) - 1
		}
		bar := bars[barIdx]
		off := i * 4
		if off+3 < len(buf) {
			buf[off] = bar[0]   // Y0
			buf[off+1] = bar[1] // Cb
			buf[off+2] = bar[0] // Y1
			buf[off+3] = bar[2] // Cr
		}
	}

	return buf
}
