package uvc

import (
	"testing"

	"busbip"
)

func TestHandleDataReturnsUVCHeader(t *testing.T) {
	h := NewWebcamHandler(4, 2, 5) // 4x2 = 16 bytes per frame in YUY2
	// MaxPacketSize large enough to fit entire frame + header
	h.MaxPacketSize = 1023

	pkt, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData: %v", err)
	}
	if len(pkt) < 2 {
		t.Fatalf("packet too short: %d bytes", len(pkt))
	}
	// Header length byte
	if pkt[0] != 2 {
		t.Errorf("header length = %d, want 2", pkt[0])
	}
}

func TestHandleDataFIDToggle(t *testing.T) {
	h := NewWebcamHandler(4, 2, 5) // 16 bytes per frame
	h.MaxPacketSize = 1023         // fits entire frame in one packet

	// First frame: single packet with EOF
	pkt1, _ := h.HandleData(1, busbip.DirIn, nil)
	fid1 := pkt1[1] & 0x01
	eof1 := pkt1[1] & 0x02

	if eof1 == 0 {
		t.Error("expected EOF on first packet (entire frame fits)")
	}

	// Second frame: FID should toggle
	pkt2, _ := h.HandleData(1, busbip.DirIn, nil)
	fid2 := pkt2[1] & 0x01

	if fid1 == fid2 {
		t.Errorf("FID did not toggle: frame1=%d, frame2=%d", fid1, fid2)
	}
}

func TestHandleDataTotalPayloadMatchesFrameSize(t *testing.T) {
	h := NewWebcamHandler(8, 4, 5) // 64 bytes per frame
	h.MaxPacketSize = 20           // forces multiple packets per frame

	frameSize := h.frameSize()
	totalPayload := 0
	sawEOF := false

	for i := 0; i < 1000; i++ { // safety limit
		pkt, err := h.HandleData(1, busbip.DirIn, nil)
		if err != nil {
			t.Fatalf("HandleData: %v", err)
		}
		totalPayload += len(pkt) - 2 // subtract header

		if pkt[1]&0x02 != 0 {
			sawEOF = true
			break
		}
	}

	if !sawEOF {
		t.Fatal("never saw EOF")
	}
	if totalPayload != frameSize {
		t.Errorf("total payload = %d, want %d (frame size)", totalPayload, frameSize)
	}
}

func TestHandleControlProbeResponse(t *testing.T) {
	h := NewWebcamHandler(160, 120, 5)

	// GET_CUR on VS_PROBE_CONTROL, interface 1
	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      rcGetCur,
		WValue:        vsProbeControl << 8,
		WIndex:        1,
		WLength:       34,
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl: %v", err)
	}
	if len(resp) != 34 {
		t.Errorf("probe response length = %d, want 34", len(resp))
	}

	// Check bFormatIndex
	if resp[2] != 1 {
		t.Errorf("bFormatIndex = %d, want 1", resp[2])
	}
	// Check bFrameIndex
	if resp[3] != 1 {
		t.Errorf("bFrameIndex = %d, want 1", resp[3])
	}
}

func TestHandleControlCommitResetsState(t *testing.T) {
	h := NewWebcamHandler(4, 2, 5)
	h.MaxPacketSize = 1023

	// Generate one frame to advance state
	h.HandleData(1, busbip.DirIn, nil)

	// SET_CUR on VS_COMMIT_CONTROL
	setup := busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      rcSetCur,
		WValue:        vsCommitControl << 8,
		WIndex:        1,
		WLength:       34,
	}
	_, err := h.HandleControl(setup, make([]byte, 34))
	if err != nil {
		t.Fatalf("HandleControl: %v", err)
	}

	// After commit, FID should be reset to false (0)
	pkt, _ := h.HandleData(1, busbip.DirIn, nil)
	fid := pkt[1] & 0x01
	if fid != 0 {
		t.Errorf("FID after commit = %d, want 0", fid)
	}
}

func TestHandleControlGetMinMaxDef(t *testing.T) {
	h := NewWebcamHandler(160, 120, 5)

	requests := []uint8{rcGetMin, rcGetMax, rcGetDef}
	for _, req := range requests {
		setup := busbip.SetupPacket{
			BmRequestType: 0xA1,
			BRequest:      req,
			WValue:        vsProbeControl << 8,
			WIndex:        1,
			WLength:       34,
		}
		resp, err := h.HandleControl(setup, nil)
		if err != nil {
			t.Fatalf("HandleControl(0x%02x): %v", req, err)
		}
		if len(resp) != 34 {
			t.Errorf("response length for 0x%02x = %d, want 34", req, len(resp))
		}
	}
}

func TestGreenSource(t *testing.T) {
	s := NewGreenSource(16)
	frame := s.Frame()
	if len(frame) != 16 {
		t.Fatalf("frame size = %d, want 16", len(frame))
	}
	// Check first macropixel
	if frame[0] != 149 || frame[1] != 43 || frame[2] != 149 || frame[3] != 21 {
		t.Errorf("green macropixel = [%d,%d,%d,%d], want [149,43,149,21]",
			frame[0], frame[1], frame[2], frame[3])
	}
}

func TestMakeColorBars(t *testing.T) {
	frameSize := 64 // must be multiple of 4
	buf := makeColorBars(frameSize)
	if len(buf) != frameSize {
		t.Fatalf("length = %d, want %d", len(buf), frameSize)
	}
	// Check that it's not all zeros
	allZero := true
	for _, b := range buf {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		t.Error("color bars buffer is all zeros")
	}
}

func TestInterfaceDescriptors(t *testing.T) {
	h := NewWebcamHandler(160, 120, 5)
	ifaces := h.InterfaceDescriptors()

	if len(ifaces) != 2 {
		t.Fatalf("interface count = %d, want 2", len(ifaces))
	}

	// Interface 0: Video Control
	if ifaces[0].Class != busbip.DeviceClassVideo {
		t.Errorf("iface0 class = %d, want %d", ifaces[0].Class, busbip.DeviceClassVideo)
	}
	if ifaces[0].SubClass != busbip.DeviceSubClass(scVideoControl) {
		t.Errorf("iface0 subclass = %d, want %d", ifaces[0].SubClass, scVideoControl)
	}
	if len(ifaces[0].Endpoints) != 0 {
		t.Errorf("iface0 endpoints = %d, want 0", len(ifaces[0].Endpoints))
	}
	if len(ifaces[0].ExtraDescriptors) == 0 {
		t.Error("iface0 missing VC extra descriptors")
	}

	// Interface 1: Video Streaming
	if ifaces[1].Class != busbip.DeviceClassVideo {
		t.Errorf("iface1 class = %d, want %d", ifaces[1].Class, busbip.DeviceClassVideo)
	}
	// Alt 0: no endpoints (zero bandwidth)
	if len(ifaces[1].Endpoints) != 0 {
		t.Errorf("iface1 alt0 endpoints = %d, want 0", len(ifaces[1].Endpoints))
	}
	// Alt 1: isochronous streaming endpoint
	if len(ifaces[1].AlternateSettings) != 1 {
		t.Fatalf("iface1 alt settings = %d, want 1", len(ifaces[1].AlternateSettings))
	}
	alt1 := ifaces[1].AlternateSettings[0]
	if len(alt1.Endpoints) != 1 {
		t.Fatalf("iface1 alt1 endpoints = %d, want 1", len(alt1.Endpoints))
	}
	ep := alt1.Endpoints[0]
	if ep.TransferType != busbip.TransferIsochronous {
		t.Errorf("ep transfer type = %d, want %d", ep.TransferType, busbip.TransferIsochronous)
	}
	if ep.Direction != busbip.DirIn {
		t.Errorf("ep direction = %d, want DirIn", ep.Direction)
	}
	if ep.Interval != 1 {
		t.Errorf("ep interval = %d, want 1", ep.Interval)
	}
}

func TestConfigDescriptors(t *testing.T) {
	h := NewWebcamHandler(160, 120, 5)
	iad := h.ConfigDescriptors()

	if len(iad) != 8 {
		t.Fatalf("IAD length = %d, want 8", len(iad))
	}
	if iad[0] != 8 {
		t.Errorf("bLength = %d, want 8", iad[0])
	}
	if iad[1] != busbip.DescTypeIAD {
		t.Errorf("bDescriptorType = 0x%02x, want 0x%02x", iad[1], busbip.DescTypeIAD)
	}
	if iad[4] != 0x0E {
		t.Errorf("bFunctionClass = 0x%02x, want 0x0E", iad[4])
	}
}

func TestWebcamHandlerWithGreenSource(t *testing.T) {
	h := NewWebcamHandler(4, 2, 5)
	h.MaxPacketSize = 1023
	h.Source = NewGreenSource(h.frameSize())

	pkt, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData: %v", err)
	}

	// Should get header(2) + frame(16) = 18 bytes
	if len(pkt) != 18 {
		t.Errorf("packet length = %d, want 18", len(pkt))
	}
	// First pixel should be green
	if pkt[2] != 149 {
		t.Errorf("first Y = %d, want 149 (green)", pkt[2])
	}
}

func TestHandleDataOUTIgnored(t *testing.T) {
	h := NewWebcamHandler(4, 2, 5)
	resp, err := h.HandleData(1, busbip.DirOut, []byte{0x01, 0x02})
	if err != nil {
		t.Fatalf("HandleData OUT: %v", err)
	}
	if resp != nil {
		t.Errorf("OUT response should be nil, got %v", resp)
	}
}

func TestSetInterfaceStreamingControl(t *testing.T) {
	h := NewWebcamHandler(4, 2, 5)
	h.MaxPacketSize = 1023

	// SET_INTERFACE alt 1 -> start streaming
	setup := busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      0x0B,
		WValue:        1, // alt setting 1
		WIndex:        1, // interface 1
	}
	_, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("SET_INTERFACE alt 1: %v", err)
	}
	if !h.streaming {
		t.Error("expected streaming=true after SET_INTERFACE alt 1")
	}

	// Should produce data
	pkt, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData: %v", err)
	}
	if len(pkt) < 2 {
		t.Fatalf("packet too short: %d", len(pkt))
	}

	// SET_INTERFACE alt 0 -> stop streaming
	setup.WValue = 0
	_, err = h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("SET_INTERFACE alt 0: %v", err)
	}
	if h.streaming {
		t.Error("expected streaming=false after SET_INTERFACE alt 0")
	}
}

func TestProbeCommitMaxPayloadSize(t *testing.T) {
	h := NewWebcamHandler(160, 120, 5)

	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      rcGetCur,
		WValue:        vsProbeControl << 8,
		WIndex:        1,
		WLength:       34,
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("HandleControl: %v", err)
	}

	// dwMaxPayloadTransferSize at offset 22 should be MaxPacketSize (1023)
	maxPayload := uint32(resp[22]) | uint32(resp[23])<<8 | uint32(resp[24])<<16 | uint32(resp[25])<<24
	if maxPayload != uint32(h.MaxPacketSize) {
		t.Errorf("dwMaxPayloadTransferSize = %d, want %d", maxPayload, h.MaxPacketSize)
	}
}
