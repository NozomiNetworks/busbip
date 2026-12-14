package audio

import (
	"sync"

	"busbip"
)

// SampleSource produces PCM audio for a MicrophoneHandler. Read fills p with
// little-endian PCM samples and returns the number of bytes written, which
// must be a multiple of the frame size (BitDepth/8 * Channels). Read must not
// block: it is called once per isochronous packet, and any bytes it does not
// fill are sent as silence.
type SampleSource interface {
	Read(p []byte) int
}

// MicrophoneHandler implements busbip.Handler for a USB Audio Class 1.0
// microphone. It sends PCM audio to the host via isochronous IN transfers,
// one packet per 1ms USB frame. Audio is taken from Source; when Source is
// nil, runs dry, or the microphone is muted, silence is sent instead.
type MicrophoneHandler struct {
	SampleRate    int
	BitDepth      int
	Channels      int
	MaxPacketSize int
	Source        SampleSource

	featureUnit

	mu        sync.Mutex
	streaming bool
	remainder int // accumulated SampleRate % 1000 across packets
}

// NewMicrophoneHandler creates a MicrophoneHandler with the given audio format.
func NewMicrophoneHandler(sampleRate, bitDepth, channels int) *MicrophoneHandler {
	return &MicrophoneHandler{
		SampleRate:    sampleRate,
		BitDepth:      bitDepth,
		Channels:      channels,
		MaxPacketSize: maxBytesPerPacket(sampleRate, bitDepth, channels),
	}
}

// frameSize returns the number of bytes per sample frame (all channels).
func (h *MicrophoneHandler) frameSize() int {
	return (h.BitDepth / 8) * h.Channels
}

// nextPacketSize returns the size in bytes of the next 1ms packet. Sample
// rates that are not a multiple of 1000 carry the fractional sample over to
// later packets, so 44100 Hz yields nine 44-sample packets then one of 45 and
// the average rate matches SampleRate exactly. Must be called with h.mu held.
func (h *MicrophoneHandler) nextPacketSize() int {
	h.remainder += h.SampleRate
	samples := h.remainder / 1000
	h.remainder %= 1000
	size := samples * h.frameSize()
	if size > h.MaxPacketSize {
		size = h.MaxPacketSize - h.MaxPacketSize%h.frameSize()
	}
	return size
}

// HandleData returns one isochronous IN packet of audio. It returns nil while
// the streaming interface is in alt setting 0 (zero bandwidth).
func (h *MicrophoneHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	if dir != busbip.DirIn {
		return nil, nil
	}

	h.mu.Lock()
	if !h.streaming || h.frameSize() == 0 {
		h.mu.Unlock()
		return nil, nil
	}
	pkt := make([]byte, h.nextPacketSize())
	src := h.Source
	h.mu.Unlock()

	if src != nil {
		// Consume the source even when muted so that a live input does not
		// back up while the host has the microphone muted.
		n := min(max(src.Read(pkt), 0), len(pkt))
		if h.GetMute() {
			n = 0
		}
		clear(pkt[n:])
	}

	return pkt, nil
}

// HandleControl handles SET_INTERFACE (alt setting) and audio class requests.
func (h *MicrophoneHandler) HandleControl(setup busbip.SetupPacket, data []byte) ([]byte, error) {
	// SET_INTERFACE: standard request forwarded by the library.
	if setup.BmRequestType == 0x01 && setup.BRequest == 0x0B {
		h.mu.Lock()
		h.streaming = setup.WValue != 0
		h.remainder = 0
		h.mu.Unlock()
		return nil, nil
	}

	return handleClassRequest(&h.featureUnit, h.SampleRate, setup, data)
}

// ConfigDescriptors returns the IAD (Interface Association Descriptor).
func (h *MicrophoneHandler) ConfigDescriptors() []byte {
	return iadDescriptor()
}

// DeviceClassTriple returns the device-descriptor class code triple
// (misc / common / IAD) matching the IAD-based audio function.
func (h *MicrophoneHandler) DeviceClassTriple() (busbip.DeviceClass, busbip.DeviceSubClass, busbip.DeviceProtocol) {
	return busbip.DeviceClassMisc, busbip.DeviceSubClassCommon, busbip.DeviceProtocolIAD
}

// InterfaceDescriptors returns the AudioControl and AudioStreaming interfaces.
func (h *MicrophoneHandler) InterfaceDescriptors() []busbip.InterfaceDesc {
	return interfaceDescriptors(h.acDescriptors(), h.asDescriptors(), busbip.EndpointDesc{
		Number:        1,
		Direction:     busbip.DirIn,
		MaxPacketSize: uint16(h.MaxPacketSize),
		TransferType:  busbip.TransferIsochronous,
		IsoSyncType:   busbip.IsoSyncAsync,
		Interval:      1,
	})
}

// acDescriptors builds Audio Control class-specific descriptors:
// Microphone -> Feature Unit -> USB Streaming.
func (h *MicrophoneHandler) acDescriptors() []byte {
	return acDescriptors(ttMicrophone, ttUSBStreaming, h.Channels)
}

// asDescriptors builds Audio Streaming class-specific descriptors. The
// streaming interface is fed by the USB Streaming output terminal.
func (h *MicrophoneHandler) asDescriptors() []byte {
	return asDescriptors(outputTerminalID, h.SampleRate, h.BitDepth, h.Channels)
}
