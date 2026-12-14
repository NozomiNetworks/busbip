package audio

import (
	"encoding/binary"
	"sync"
	"testing"

	"busbip"
)

func TestNewSpeakerHandlerDefaults(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	if h.SampleRate != 48000 {
		t.Errorf("SampleRate = %d, want 48000", h.SampleRate)
	}
	if h.BitDepth != 16 {
		t.Errorf("BitDepth = %d, want 16", h.BitDepth)
	}
	if h.Channels != 1 {
		t.Errorf("Channels = %d, want 1", h.Channels)
	}
	if h.MaxPacketSize != 96 {
		t.Errorf("MaxPacketSize = %d, want 96", h.MaxPacketSize)
	}
}

func TestMaxBytesPerPacket(t *testing.T) {
	tests := []struct {
		rate, bits, ch, want int
	}{
		{48000, 16, 1, 96},
		{48000, 16, 2, 192},
		{44100, 16, 2, 180}, // ceil(44.1) = 45 samples -> 45*4
		{16000, 16, 1, 32},
		{8000, 16, 1, 16},
	}
	for _, tt := range tests {
		got := maxBytesPerPacket(tt.rate, tt.bits, tt.ch)
		if got != tt.want {
			t.Errorf("maxBytesPerPacket(%d, %d, %d) = %d, want %d", tt.rate, tt.bits, tt.ch, got, tt.want)
		}
	}
}

func TestInterfaceDescriptors(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	ifaces := h.InterfaceDescriptors()

	if len(ifaces) != 2 {
		t.Fatalf("interface count = %d, want 2", len(ifaces))
	}

	// Interface 0: AudioControl
	if ifaces[0].Class != busbip.DeviceClassAudio {
		t.Errorf("iface0 class = %d, want %d", ifaces[0].Class, busbip.DeviceClassAudio)
	}
	if ifaces[0].SubClass != busbip.DeviceSubClass(scAudioControl) {
		t.Errorf("iface0 subclass = %d, want %d", ifaces[0].SubClass, scAudioControl)
	}
	if len(ifaces[0].Endpoints) != 0 {
		t.Errorf("iface0 endpoints = %d, want 0", len(ifaces[0].Endpoints))
	}
	if len(ifaces[0].ExtraDescriptors) == 0 {
		t.Error("iface0 missing AC extra descriptors")
	}

	// Interface 1: AudioStreaming
	if ifaces[1].Class != busbip.DeviceClassAudio {
		t.Errorf("iface1 class = %d, want %d", ifaces[1].Class, busbip.DeviceClassAudio)
	}
	if ifaces[1].SubClass != busbip.DeviceSubClass(scAudioStreaming) {
		t.Errorf("iface1 subclass = %d, want %d", ifaces[1].SubClass, scAudioStreaming)
	}
	// Alt 0: no endpoints, no class descriptors (zero bandwidth)
	if len(ifaces[1].Endpoints) != 0 {
		t.Errorf("iface1 alt0 endpoints = %d, want 0", len(ifaces[1].Endpoints))
	}
	if len(ifaces[1].ExtraDescriptors) != 0 {
		t.Errorf("iface1 alt0 extra descriptors = %d, want 0", len(ifaces[1].ExtraDescriptors))
	}
	// Alt 1: AS class descriptors + isochronous OUT endpoint
	if len(ifaces[1].AlternateSettings) != 1 {
		t.Fatalf("iface1 alt settings = %d, want 1", len(ifaces[1].AlternateSettings))
	}
	alt1 := ifaces[1].AlternateSettings[0]
	if len(alt1.ExtraDescriptors) == 0 {
		t.Error("iface1 alt1 missing AS extra descriptors")
	}
	if len(alt1.Endpoints) != 1 {
		t.Fatalf("iface1 alt1 endpoints = %d, want 1", len(alt1.Endpoints))
	}
	ep := alt1.Endpoints[0]
	if ep.TransferType != busbip.TransferIsochronous {
		t.Errorf("ep transfer type = %d, want %d", ep.TransferType, busbip.TransferIsochronous)
	}
	if ep.Direction != busbip.DirOut {
		t.Errorf("ep direction = %d, want DirOut", ep.Direction)
	}
	if ep.Interval != 1 {
		t.Errorf("ep interval = %d, want 1", ep.Interval)
	}
	if ep.MaxPacketSize != 96 {
		t.Errorf("ep MaxPacketSize = %d, want 96", ep.MaxPacketSize)
	}
}

func TestConfigDescriptors(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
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
	if iad[4] != 0x01 {
		t.Errorf("bFunctionClass = 0x%02x, want 0x01 (Audio)", iad[4])
	}
}

func TestHandleDataOUTCallsCallback(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	h.streaming = true
	h.BufferSize = 1 // flush immediately for testing

	var mu sync.Mutex
	var received []byte
	h.OnAudio = func(samples []byte) {
		mu.Lock()
		received = append(received, samples...)
		mu.Unlock()
	}

	audio := []byte{0x01, 0x02, 0x03, 0x04}
	_, err := h.HandleData(1, busbip.DirOut, audio)
	if err != nil {
		t.Fatalf("HandleData: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 4 {
		t.Fatalf("received %d bytes, want 4", len(received))
	}
	for i, b := range audio {
		if received[i] != b {
			t.Errorf("received[%d] = 0x%02x, want 0x%02x", i, received[i], b)
		}
	}
}

func TestHandleDataBuffering(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	h.streaming = true
	h.BufferSize = 100 // require 100 bytes before flushing

	var calls int
	var totalBytes int
	h.OnAudio = func(samples []byte) {
		calls++
		totalBytes += len(samples)
		if len(samples) < 100 {
			t.Errorf("callback received %d bytes, want >= 100", len(samples))
		}
	}

	// Send 10 packets of 20 bytes each = 200 bytes total.
	for i := 0; i < 10; i++ {
		h.HandleData(1, busbip.DirOut, make([]byte, 20))
	}

	if calls != 2 {
		t.Errorf("callback called %d times, want 2 (200 bytes / 100 threshold)", calls)
	}
	if totalBytes != 200 {
		t.Errorf("total bytes = %d, want 200", totalBytes)
	}
}

func TestHandleDataFlushOnStop(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	h.streaming = true
	h.BufferSize = 1000 // large threshold

	var received []byte
	h.OnAudio = func(samples []byte) {
		received = append(received, samples...)
	}

	// Send a small packet (won't reach threshold).
	h.HandleData(1, busbip.DirOut, []byte{0x01, 0x02, 0x03})
	if len(received) != 0 {
		t.Fatalf("expected no callback yet, got %d bytes", len(received))
	}

	// Stop streaming via SET_INTERFACE alt 0 -> should flush.
	setup := busbip.SetupPacket{
		BmRequestType: 0x01,
		BRequest:      0x0B,
		WValue:        0,
	}
	h.HandleControl(setup, nil)

	if len(received) != 3 {
		t.Errorf("after stop: received %d bytes, want 3", len(received))
	}
}

func TestHandleDataINIgnored(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	resp, err := h.HandleData(1, busbip.DirIn, nil)
	if err != nil {
		t.Fatalf("HandleData IN: %v", err)
	}
	if resp != nil {
		t.Errorf("IN response should be nil, got %v", resp)
	}
}

func TestHandleDataNoCallbackWhenNotStreaming(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	h.BufferSize = 1 // flush immediately
	// streaming is false by default

	called := false
	h.OnAudio = func(samples []byte) {
		called = true
	}

	h.HandleData(1, busbip.DirOut, []byte{0x01, 0x02})
	if called {
		t.Error("OnAudio called when not streaming")
	}
}

func TestHandleControlSetInterface(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)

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

func TestHandleControlMuteControl(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)

	// SET mute on Feature Unit (ID=2), AudioControl interface (0)
	setMute := busbip.SetupPacket{
		BmRequestType: 0x21, // SET, class, interface
		BRequest:      setCur,
		WValue:        fuMuteControl << 8, // CS=mute, CN=0 (master)
		WIndex:        2 << 8,             // unitID=2, interface=0
	}
	_, err := h.HandleControl(setMute, []byte{1})
	if err != nil {
		t.Fatalf("SET mute: %v", err)
	}
	if !h.GetMute() {
		t.Error("expected muted=true after SET mute")
	}

	// GET mute
	getMute := busbip.SetupPacket{
		BmRequestType: 0xA1, // GET, class, interface
		BRequest:      getCur,
		WValue:        fuMuteControl << 8,
		WIndex:        2 << 8,
	}
	resp, err := h.HandleControl(getMute, nil)
	if err != nil {
		t.Fatalf("GET mute: %v", err)
	}
	if len(resp) != 1 || resp[0] != 1 {
		t.Errorf("GET mute response = %v, want [1]", resp)
	}

	// Unmute
	_, err = h.HandleControl(setMute, []byte{0})
	if err != nil {
		t.Fatalf("SET unmute: %v", err)
	}
	if h.GetMute() {
		t.Error("expected muted=false after SET unmute")
	}
}

func TestHandleControlVolumeControl(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)

	// SET volume to -10 dB (= -2560 in 1/256 dB)
	vol := int16(-2560)
	volBytes := make([]byte, 2)
	binary.LittleEndian.PutUint16(volBytes, uint16(vol))

	setVol := busbip.SetupPacket{
		BmRequestType: 0x21,
		BRequest:      setCur,
		WValue:        fuVolumeControl << 8,
		WIndex:        2 << 8,
	}
	_, err := h.HandleControl(setVol, volBytes)
	if err != nil {
		t.Fatalf("SET volume: %v", err)
	}
	if h.GetVolume() != vol {
		t.Errorf("volume = %d, want %d", h.GetVolume(), vol)
	}

	// GET_CUR volume
	getVol := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      getCur,
		WValue:        fuVolumeControl << 8,
		WIndex:        2 << 8,
	}
	resp, err := h.HandleControl(getVol, nil)
	if err != nil {
		t.Fatalf("GET_CUR volume: %v", err)
	}
	gotVol := int16(binary.LittleEndian.Uint16(resp))
	if gotVol != vol {
		t.Errorf("GET_CUR volume = %d, want %d", gotVol, vol)
	}

	// GET_MIN
	getMinSetup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      getMin,
		WValue:        fuVolumeControl << 8,
		WIndex:        2 << 8,
	}
	resp, err = h.HandleControl(getMinSetup, nil)
	if err != nil {
		t.Fatalf("GET_MIN volume: %v", err)
	}
	minVol := int16(binary.LittleEndian.Uint16(resp))
	if minVol != -32768 {
		t.Errorf("GET_MIN volume = %d, want -32768", minVol)
	}

	// GET_MAX
	getMaxSetup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      getMax,
		WValue:        fuVolumeControl << 8,
		WIndex:        2 << 8,
	}
	resp, err = h.HandleControl(getMaxSetup, nil)
	if err != nil {
		t.Fatalf("GET_MAX volume: %v", err)
	}
	maxVol := int16(binary.LittleEndian.Uint16(resp))
	if maxVol != 0 {
		t.Errorf("GET_MAX volume = %d, want 0", maxVol)
	}

	// GET_RES
	getResSetup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      getRes,
		WValue:        fuVolumeControl << 8,
		WIndex:        2 << 8,
	}
	resp, err = h.HandleControl(getResSetup, nil)
	if err != nil {
		t.Fatalf("GET_RES volume: %v", err)
	}
	resVol := binary.LittleEndian.Uint16(resp)
	if resVol != 256 {
		t.Errorf("GET_RES volume = %d, want 256", resVol)
	}
}

func TestHandleControlGetCurSampleRate(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)

	// GET_CUR on streaming interface
	setup := busbip.SetupPacket{
		BmRequestType: 0xA1,
		BRequest:      getCur,
		WValue:        0,
		WIndex:        1, // streaming interface
	}
	resp, err := h.HandleControl(setup, nil)
	if err != nil {
		t.Fatalf("GET_CUR sample rate: %v", err)
	}
	if len(resp) != 3 {
		t.Fatalf("response length = %d, want 3", len(resp))
	}
	rate := int(resp[0]) | int(resp[1])<<8 | int(resp[2])<<16
	if rate != 48000 {
		t.Errorf("sample rate = %d, want 48000", rate)
	}
}

func TestSetVolumeAndMute(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)

	h.SetVolume(-5120)
	if h.GetVolume() != -5120 {
		t.Errorf("volume = %d, want -5120", h.GetVolume())
	}

	h.SetMute(true)
	if !h.GetMute() {
		t.Error("expected muted=true")
	}
	h.SetMute(false)
	if h.GetMute() {
		t.Error("expected muted=false")
	}
}

func TestACDescriptorsTotalLength(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 1)
	d := h.acDescriptors()

	// Verify wTotalLength in header matches actual length
	if len(d) < 7 {
		t.Fatalf("AC descriptors too short: %d bytes", len(d))
	}
	wTotalLength := binary.LittleEndian.Uint16(d[5:7])
	if int(wTotalLength) != len(d) {
		t.Errorf("wTotalLength = %d, actual = %d", wTotalLength, len(d))
	}
}

func TestACDescriptorsStereo(t *testing.T) {
	h := NewSpeakerHandler(48000, 16, 2)
	d := h.acDescriptors()

	// Feature unit for stereo should be 1 byte larger (11 vs 10)
	// Total: header(9) + IT(12) + FU(11) + OT(9) = 41
	wTotalLength := binary.LittleEndian.Uint16(d[5:7])
	if wTotalLength != 41 {
		t.Errorf("stereo wTotalLength = %d, want 41", wTotalLength)
	}
}
