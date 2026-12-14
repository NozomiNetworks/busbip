package audio

import (
	"sync"

	"busbip"
)

// SpeakerHandler implements busbip.Handler for a USB Audio Class 1.0 speaker.
// It receives PCM audio data from the host via isochronous OUT transfers.
// Audio data is buffered internally and delivered to OnAudio in chunks of
// at least BufferSize bytes (default: ~10ms of audio).
type SpeakerHandler struct {
	SampleRate    int
	BitDepth      int
	Channels      int
	MaxPacketSize int
	BufferSize    int // minimum bytes per OnAudio call (0 = use default ~10ms)
	OnAudio       func(samples []byte)

	featureUnit

	mu        sync.Mutex
	streaming bool
	buf       []byte
}

// NewSpeakerHandler creates a SpeakerHandler with the given audio format.
func NewSpeakerHandler(sampleRate, bitDepth, channels int) *SpeakerHandler {
	maxPkt := maxBytesPerPacket(sampleRate, bitDepth, channels)
	return &SpeakerHandler{
		SampleRate:    sampleRate,
		BitDepth:      bitDepth,
		Channels:      channels,
		MaxPacketSize: maxPkt,
		BufferSize:    maxPkt * 10, // ~10ms of audio
	}
}

// HandleData receives audio data on isochronous OUT transfers.
// Data is buffered and delivered to OnAudio in chunks of at least BufferSize bytes.
func (h *SpeakerHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	if dir != busbip.DirOut {
		return nil, nil
	}

	h.mu.Lock()
	cb := h.OnAudio
	streaming := h.streaming
	if streaming && len(data) > 0 {
		h.buf = append(h.buf, data...)
	}
	var flush []byte
	threshold := h.BufferSize
	if threshold <= 0 {
		threshold = 1
	}
	if len(h.buf) >= threshold {
		flush = h.buf
		h.buf = nil
	}
	h.mu.Unlock()

	if cb != nil && len(flush) > 0 {
		cb(flush)
	}

	return nil, nil
}

// Flush delivers any buffered audio data to the OnAudio callback immediately.
func (h *SpeakerHandler) Flush() {
	h.mu.Lock()
	cb := h.OnAudio
	flush := h.buf
	h.buf = nil
	h.mu.Unlock()

	if cb != nil && len(flush) > 0 {
		cb(flush)
	}
}

// HandleControl handles SET_INTERFACE (alt setting) and audio class requests.
func (h *SpeakerHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	// SET_INTERFACE: standard request forwarded by the library.
	if setup.BmRequestType == 0x01 && setup.BRequest == 0x0B {
		altSetting := setup.WValue
		h.mu.Lock()
		if altSetting == 0 {
			h.streaming = false
			flush := h.buf
			h.buf = nil
			cb := h.OnAudio
			h.mu.Unlock()
			if cb != nil && len(flush) > 0 {
				cb(flush)
			}
		} else {
			h.streaming = true
			h.mu.Unlock()
		}
		return nil, nil
	}

	return handleClassRequest(&h.featureUnit, h.SampleRate, setup, data)
}

// ConfigDescriptors returns the IAD (Interface Association Descriptor).
func (h *SpeakerHandler) ConfigDescriptors() []byte {
	return iadDescriptor()
}

// DeviceClassTriple returns the device-descriptor class code triple
// (misc / common / IAD) matching the IAD-based audio function.
func (h *SpeakerHandler) DeviceClassTriple() (busbip.DeviceClass, busbip.DeviceSubClass, busbip.DeviceProtocol) {
	return busbip.DeviceClassMisc, busbip.DeviceSubClassCommon, busbip.DeviceProtocolIAD
}

// InterfaceDescriptors returns the AudioControl and AudioStreaming interfaces.
func (h *SpeakerHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return interfaceDescriptors(h.acDescriptors(), h.asDescriptors(), busbip.EndpointDesc{
		Number:        1,
		Direction:     busbip.DirOut,
		MaxPacketSize: uint16(h.MaxPacketSize),
		TransferType:  busbip.TransferIsochronous,
		IsoSyncType:   busbip.IsoSyncAdaptive,
		Interval:      1,
	})
}

// acDescriptors builds Audio Control class-specific descriptors:
// USB Streaming -> Feature Unit -> Speaker.
func (h *SpeakerHandler) acDescriptors() []byte {
	return acDescriptors(ttUSBStreaming, ttSpeaker, h.Channels)
}

// asDescriptors builds Audio Streaming class-specific descriptors. The
// streaming interface feeds the USB Streaming input terminal.
func (h *SpeakerHandler) asDescriptors() []byte {
	return asDescriptors(inputTerminalID, h.SampleRate, h.BitDepth, h.Channels)
}
