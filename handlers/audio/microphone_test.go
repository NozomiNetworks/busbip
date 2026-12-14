package audio

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"
	"time"

	"busbip"
)

// startMicStreaming selects alt setting 1 on the streaming interface.
func startMicStreaming(t *testing.T, h *MicrophoneHandler) {
	t.Helper()
	setup := busbip.SetupPacket{BmRequestType: 0x01, BRequest: 0x0B, WValue: 1, WIndex: 1}
	if _, err := h.HandleControl(setup, nil); err != nil {
		t.Fatalf("SET_INTERFACE alt 1: %v", err)
	}
}

func readMicPacket(t *testing.T, h *MicrophoneHandler) []byte {
	t.Helper()
	pkt, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData: %v", err)
	}
	return pkt
}

// fixedSource returns a constant byte pattern, or only avail bytes per Read.
type fixedSource struct {
	fill  byte
	avail int // -1 = unlimited
}

func (s *fixedSource) Read(p []byte) int {
	n := len(p)
	if s.avail >= 0 && s.avail < n {
		n = s.avail
	}
	for i := 0; i < n; i++ {
		p[i] = s.fill
	}
	return n
}

func TestNewMicrophoneHandlerDefaults(t *testing.T) {
	h := NewMicrophoneHandler(48000, 16, 2)
	if h.SampleRate != 48000 || h.BitDepth != 16 || h.Channels != 2 {
		t.Errorf("format = %d/%d/%d, want 48000/16/2", h.SampleRate, h.BitDepth, h.Channels)
	}
	if h.MaxPacketSize != 192 {
		t.Errorf("MaxPacketSize = %d, want 192", h.MaxPacketSize)
	}
}

func TestMicrophoneInterfaceDescriptors(t *testing.T) {
	h := NewMicrophoneHandler(48000, 16, 1)
	ifaces := h.InterfaceDescriptors()

	if len(ifaces) != 2 {
		t.Fatalf("interface count = %d, want 2", len(ifaces))
	}
	if ifaces[0].SubClass != busbip.DeviceSubClass(scAudioControl) {
		t.Errorf("iface0 subclass = %d, want %d", ifaces[0].SubClass, scAudioControl)
	}
	if ifaces[1].SubClass != busbip.DeviceSubClass(scAudioStreaming) {
		t.Errorf("iface1 subclass = %d, want %d", ifaces[1].SubClass, scAudioStreaming)
	}
	if len(ifaces[1].Endpoints) != 0 {
		t.Errorf("iface1 alt0 endpoints = %d, want 0", len(ifaces[1].Endpoints))
	}
	if len(ifaces[1].AlternateSettings) != 1 {
		t.Fatalf("iface1 alt settings = %d, want 1", len(ifaces[1].AlternateSettings))
	}
	alt1 := ifaces[1].AlternateSettings[0]
	if len(alt1.Endpoints) != 1 {
		t.Fatalf("iface1 alt1 endpoints = %d, want 1", len(alt1.Endpoints))
	}
	ep := alt1.Endpoints[0]
	if ep.Direction != busbip.DirIn {
		t.Errorf("ep direction = %d, want DirIn", ep.Direction)
	}
	if ep.TransferType != busbip.TransferIsochronous {
		t.Errorf("ep transfer type = %d, want isochronous", ep.TransferType)
	}
	if ep.IsoSyncType != busbip.IsoSyncAsync {
		t.Errorf("ep sync type = %d, want async", ep.IsoSyncType)
	}
	if ep.MaxPacketSize != 96 {
		t.Errorf("ep MaxPacketSize = %d, want 96", ep.MaxPacketSize)
	}
	if len(ep.ExtraDescriptors) != 7 || ep.ExtraDescriptors[1] != csEndpoint {
		t.Errorf("ep missing CS_ENDPOINT descriptor: %x", ep.ExtraDescriptors)
	}

	// AS General must link to the USB Streaming output terminal.
	as := alt1.ExtraDescriptors
	if as[2] != asGeneral || as[3] != outputTerminalID {
		t.Errorf("AS general bTerminalLink = %d, want %d", as[3], outputTerminalID)
	}
}

func TestMicrophoneACDescriptors(t *testing.T) {
	for _, ch := range []int{1, 2} {
		h := NewMicrophoneHandler(48000, 16, ch)
		d := h.acDescriptors()

		if got := int(binary.LittleEndian.Uint16(d[5:7])); got != len(d) {
			t.Errorf("ch=%d: wTotalLength = %d, actual = %d", ch, got, len(d))
		}

		it := d[9:21]
		if it[2] != acInputTerminal || binary.LittleEndian.Uint16(it[4:6]) != ttMicrophone {
			t.Errorf("ch=%d: input terminal = %x, want microphone (0x%04x)", ch, it, ttMicrophone)
		}
		if it[7] != byte(ch) {
			t.Errorf("ch=%d: input terminal bNrChannels = %d", ch, it[7])
		}

		ot := d[len(d)-9:]
		if ot[2] != acOutputTerminal || binary.LittleEndian.Uint16(ot[4:6]) != ttUSBStreaming {
			t.Errorf("ch=%d: output terminal = %x, want USB streaming (0x%04x)", ch, ot, ttUSBStreaming)
		}
		if ot[3] != outputTerminalID || ot[7] != featureUnitID {
			t.Errorf("ch=%d: output terminal ID/source = %d/%d", ch, ot[3], ot[7])
		}
	}
}

func TestMicrophoneNotStreamingReturnsNil(t *testing.T) {
	h := NewMicrophoneHandler(48000, 16, 1)
	h.Source = &fixedSource{fill: 0x55, avail: -1}
	if pkt := readMicPacket(t, h); pkt != nil {
		t.Errorf("packet before SET_INTERFACE = %d bytes, want nil", len(pkt))
	}

	startMicStreaming(t, h)
	if pkt := readMicPacket(t, h); len(pkt) != 96 {
		t.Fatalf("packet while streaming = %d bytes, want 96", len(pkt))
	}

	stop := busbip.SetupPacket{BmRequestType: 0x01, BRequest: 0x0B, WValue: 0, WIndex: 1}
	if _, err := h.HandleControl(stop, nil); err != nil {
		t.Fatalf("SET_INTERFACE alt 0: %v", err)
	}
	if pkt := readMicPacket(t, h); pkt != nil {
		t.Errorf("packet after alt 0 = %d bytes, want nil", len(pkt))
	}
}

func TestMicrophoneOUTIgnored(t *testing.T) {
	h := NewMicrophoneHandler(48000, 16, 1)
	startMicStreaming(t, h)
	resp, err := h.HandleData(1, busbip.DirOut, []byte{1, 2, 3})
	if resp != nil || err != nil {
		t.Errorf("OUT HandleData = %v, %v; want nil, nil", resp, err)
	}
}

func TestMicrophonePacketSizing(t *testing.T) {
	tests := []struct {
		rate, bits, ch int
		sizes          []int // allowed packet sizes in bytes
	}{
		{48000, 16, 1, []int{96}},
		{48000, 16, 2, []int{192}},
		{44100, 16, 2, []int{176, 180}},
		{22050, 16, 1, []int{44, 46}},
		{8000, 16, 1, []int{16}},
		{48000, 24, 2, []int{288}},
	}
	for _, tt := range tests {
		h := NewMicrophoneHandler(tt.rate, tt.bits, tt.ch)
		startMicStreaming(t, h)

		// One second of packets must carry exactly one second of audio.
		total := 0
		for i := 0; i < 1000; i++ {
			pkt := readMicPacket(t, h)
			total += len(pkt)
			if !containsInt(tt.sizes, len(pkt)) {
				t.Fatalf("%d/%d/%d: packet %d size %d, want one of %v", tt.rate, tt.bits, tt.ch, i, len(pkt), tt.sizes)
			}
			if len(pkt) > h.MaxPacketSize {
				t.Fatalf("%d/%d/%d: packet %d size %d exceeds MaxPacketSize %d", tt.rate, tt.bits, tt.ch, i, len(pkt), h.MaxPacketSize)
			}
		}
		want := tt.rate * tt.bits / 8 * tt.ch
		if total != want {
			t.Errorf("%d/%d/%d: 1000 packets = %d bytes, want %d", tt.rate, tt.bits, tt.ch, total, want)
		}
	}
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestMicrophoneSetInterfaceResetsRemainder(t *testing.T) {
	h := NewMicrophoneHandler(44100, 16, 1)
	startMicStreaming(t, h)
	for i := 0; i < 5; i++ {
		readMicPacket(t, h)
	}
	startMicStreaming(t, h)

	// After a reset the 45-sample packet comes 10th, as on a fresh stream.
	for i := 1; i <= 10; i++ {
		want := 88
		if i == 10 {
			want = 90
		}
		if got := len(readMicPacket(t, h)); got != want {
			t.Fatalf("packet %d after reset = %d bytes, want %d", i, got, want)
		}
	}
}

func TestMicrophoneNilSourceIsSilence(t *testing.T) {
	h := NewMicrophoneHandler(48000, 16, 1)
	startMicStreaming(t, h)
	pkt := readMicPacket(t, h)
	if len(pkt) != 96 || !bytes.Equal(pkt, make([]byte, 96)) {
		t.Errorf("packet = %x, want 96 zero bytes", pkt)
	}
}

func TestMicrophoneUnderrunPadsWithSilence(t *testing.T) {
	h := NewMicrophoneHandler(48000, 16, 1)
	h.Source = &fixedSource{fill: 0x55, avail: 10}
	startMicStreaming(t, h)

	pkt := readMicPacket(t, h)
	if len(pkt) != 96 {
		t.Fatalf("packet = %d bytes, want 96", len(pkt))
	}
	if !bytes.Equal(pkt[:10], bytes.Repeat([]byte{0x55}, 10)) {
		t.Errorf("source bytes = %x, want 0x55", pkt[:10])
	}
	if !bytes.Equal(pkt[10:], make([]byte, 86)) {
		t.Errorf("padding = %x, want zeros", pkt[10:])
	}
}

func TestMicrophoneMuteSendsSilence(t *testing.T) {
	h := NewMicrophoneHandler(48000, 16, 1)
	src := &fixedSource{fill: 0x55, avail: -1}
	h.Source = src
	startMicStreaming(t, h)

	// SET_CUR mute via the Feature Unit, as the host does.
	mute := busbip.SetupPacket{BmRequestType: 0x21, BRequest: setCur, WValue: fuMuteControl << 8, WIndex: featureUnitID << 8}
	if _, err := h.HandleControl(mute, []byte{1}); err != nil {
		t.Fatalf("SET_CUR mute: %v", err)
	}
	if !h.GetMute() {
		t.Fatal("expected muted after SET_CUR")
	}
	if pkt := readMicPacket(t, h); !bytes.Equal(pkt, make([]byte, 96)) {
		t.Errorf("muted packet = %x, want zeros", pkt)
	}

	h.SetMute(false)
	if pkt := readMicPacket(t, h); !bytes.Equal(pkt, bytes.Repeat([]byte{0x55}, 96)) {
		t.Errorf("unmuted packet = %x, want 0x55", pkt)
	}
}

func TestMicrophoneClassRequests(t *testing.T) {
	h := NewMicrophoneHandler(44100, 16, 1)

	setVol := busbip.SetupPacket{BmRequestType: 0x21, BRequest: setCur, WValue: fuVolumeControl << 8, WIndex: featureUnitID << 8}
	vol := make([]byte, 2)
	binary.LittleEndian.PutUint16(vol, uint16(0xF600)) // -10 dB
	if _, err := h.HandleControl(setVol, vol); err != nil {
		t.Fatalf("SET_CUR volume: %v", err)
	}
	if h.GetVolume() != -2560 {
		t.Errorf("volume = %d, want -2560", h.GetVolume())
	}

	for _, setup := range []busbip.SetupPacket{
		{BmRequestType: 0xA1, BRequest: getCur, WIndex: 1},    // streaming interface
		{BmRequestType: 0xA2, BRequest: getCur, WIndex: 0x81}, // endpoint
	} {
		resp, err := h.HandleControl(setup, nil)
		if err != nil {
			t.Fatalf("GET_CUR sample rate: %v", err)
		}
		if len(resp) != 3 {
			t.Fatalf("response length = %d, want 3", len(resp))
		}
		if rate := int(resp[0]) | int(resp[1])<<8 | int(resp[2])<<16; rate != 44100 {
			t.Errorf("sample rate = %d, want 44100", rate)
		}
	}
}

func TestMicrophoneConfigDescriptors(t *testing.T) {
	iad := NewMicrophoneHandler(48000, 16, 1).ConfigDescriptors()
	if len(iad) != 8 || iad[1] != busbip.DescTypeIAD || iad[4] != 0x01 {
		t.Errorf("IAD = %x, want 8-byte audio IAD", iad)
	}
}

func TestSineSourceContinuousAcrossReads(t *testing.T) {
	const rate, freq = 48000, 1000.0
	src := NewSineSource(freq, rate, 16, 1)

	// Read in odd-sized chunks; the result must match one long generation.
	var got []byte
	for _, n := range []int{96, 94, 2, 200, 88} {
		p := make([]byte, n)
		if m := src.Read(p); m != n {
			t.Fatalf("Read(%d) = %d", n, m)
		}
		got = append(got, p...)
	}

	fullScale := float64(math.MaxInt16)
	for i := 0; i < len(got)/2; i++ {
		v := int16(binary.LittleEndian.Uint16(got[2*i:]))
		want := math.Round(0.5 * fullScale * math.Sin(2*math.Pi*freq*float64(i)/rate))
		if math.Abs(float64(v)-want) > 1 {
			t.Fatalf("sample %d = %d, want %.0f", i, v, want)
		}
	}
}

func TestSineSourceStereoAndPartialFrames(t *testing.T) {
	src := NewSineSource(440, 48000, 16, 2)
	p := make([]byte, 4*10+3) // 10 frames plus a partial one
	if n := src.Read(p); n != 40 {
		t.Fatalf("Read = %d, want 40 (whole frames only)", n)
	}
	for i := 0; i < 10; i++ {
		if !bytes.Equal(p[4*i:4*i+2], p[4*i+2:4*i+4]) {
			t.Errorf("frame %d: left %x != right %x", i, p[4*i:4*i+2], p[4*i+2:4*i+4])
		}
	}
}

func TestSineSource24Bit(t *testing.T) {
	src := NewSineSource(1000, 48000, 24, 1)
	src.Amplitude = 1
	p := make([]byte, 3*48) // one full period
	src.Read(p)
	peak := int32(0)
	for i := 0; i < 48; i++ {
		v := int32(p[3*i]) | int32(p[3*i+1])<<8 | int32(int8(p[3*i+2]))<<16
		peak = max(peak, v)
	}
	if peak != 1<<23-1 {
		t.Errorf("24-bit peak = %d, want %d", peak, 1<<23-1)
	}
}

func TestReaderSourceWholeFramesAndEOF(t *testing.T) {
	data := make([]byte, 101) // 25 stereo 16-bit frames plus one stray byte
	for i := range data {
		data[i] = byte(i + 1)
	}
	src := NewReaderSource(bytes.NewReader(data), 4, 1024)
	defer src.Close()

	waitFor(t, func() bool { return src.Err() == io.EOF })

	p := make([]byte, 30)
	if n := src.Read(p); n != 28 {
		t.Fatalf("first Read = %d, want 28 (7 frames)", n)
	}
	if !bytes.Equal(p[:28], data[:28]) {
		t.Errorf("first Read data = %x", p[:28])
	}
	rest := make([]byte, 200)
	if n := src.Read(rest); n != 72 {
		t.Fatalf("second Read = %d, want 72", n)
	}
	if !bytes.Equal(rest[:72], data[28:100]) {
		t.Errorf("second Read data mismatch")
	}
	if n := src.Read(rest); n != 0 {
		t.Errorf("Read after EOF = %d, want 0", n)
	}
}

func TestReaderSourceBoundedReadAhead(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	src := NewReaderSource(r, 2, 8)
	defer src.Close()

	// The writer blocks once the 8-byte buffer is full and resumes as the
	// consumer drains it.
	go w.Write(make([]byte, 64))
	total := 0
	deadline := time.Now().Add(2 * time.Second)
	for total < 64 && time.Now().Before(deadline) {
		src.mu.Lock()
		if len(src.buf) > 8 {
			t.Errorf("buffered %d bytes, limit 8", len(src.buf))
		}
		src.mu.Unlock()
		total += src.Read(make([]byte, 4))
		time.Sleep(time.Millisecond)
	}
	if total != 64 {
		t.Errorf("read %d bytes through source, want 64", total)
	}
}

func TestMicrophoneWithReaderSource(t *testing.T) {
	data := bytes.Repeat([]byte{0x12, 0x34}, 48)
	src := NewReaderSource(bytes.NewReader(data), 2, 1024)
	defer src.Close()
	waitFor(t, func() bool { return src.Err() != nil })

	h := NewMicrophoneHandler(48000, 16, 1)
	h.Source = src
	startMicStreaming(t, h)
	if pkt := readMicPacket(t, h); !bytes.Equal(pkt, data) {
		t.Errorf("first packet = %x, want file data", pkt)
	}
	if pkt := readMicPacket(t, h); !bytes.Equal(pkt, make([]byte, 96)) {
		t.Errorf("packet after EOF = %x, want silence", pkt)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met within 2s")
		}
		time.Sleep(time.Millisecond)
	}
}
