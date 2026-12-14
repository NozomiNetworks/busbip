// Package audio implements USB Audio Class 1.0 device handlers.
// It provides a speaker (audio sink) handler that receives PCM audio from the
// host via isochronous OUT transfers, and a microphone (audio source) handler
// that sends PCM audio to the host via isochronous IN transfers.
package audio

import (
	"encoding/binary"
	"sync"

	"busbip"
)

// Audio class/subclass constants.
const (
	scAudioControl   = 0x01
	scAudioStreaming = 0x02
	pcProtocolUnused = 0x00
)

// Class-specific descriptor types.
const (
	csInterface = 0x24
	csEndpoint  = 0x25
)

// CS_ENDPOINT subtypes.
const epGeneral = 0x01

// Audio Control descriptor subtypes.
const (
	acHeader         = 0x01
	acInputTerminal  = 0x02
	acOutputTerminal = 0x03
	acFeatureUnit    = 0x06
)

// Audio Streaming descriptor subtypes.
const (
	asGeneral    = 0x01
	asFormatType = 0x02
)

// Terminal types.
const (
	ttUSBStreaming = 0x0101
	ttMicrophone   = 0x0201
	ttSpeaker      = 0x0301
)

// Terminal and unit IDs. Both handlers use the same topology:
// Input Terminal (1) -> Feature Unit (2) -> Output Terminal (3).
const (
	inputTerminalID  = 1
	featureUnitID    = 2
	outputTerminalID = 3
)

// Audio class request codes.
const (
	setCur = 0x01
	getCur = 0x81
	getMin = 0x82
	getMax = 0x83
	getRes = 0x84
)

// Feature Unit control selectors.
const (
	fuMuteControl   = 0x01
	fuVolumeControl = 0x02
)

// PCM format tag.
const fmtPCM = 0x0001

// maxBytesPerPacket returns the maximum number of bytes in a single 1ms USB
// isochronous packet. It uses ceiling division so that non-round sample rates
// like 44100 Hz (44.1 samples/ms) get an extra sample of headroom.
func maxBytesPerPacket(sampleRate, bitDepth, channels int) int {
	samplesPerFrame := (sampleRate + 999) / 1000
	return samplesPerFrame * (bitDepth / 8) * channels
}

// channelConfig returns the USB Audio wChannelConfig bitmap for the given channel count.
func channelConfig(channels int) uint16 {
	switch channels {
	case 1:
		return 0x0000 // mono (no spatial info)
	case 2:
		return 0x0003 // left + right
	default:
		return 0x0000
	}
}

// featureUnit holds the state of the master Mute and Volume controls of the
// Feature Unit. Handlers embed it to expose SetVolume/SetMute/GetVolume/GetMute.
type featureUnit struct {
	mu     sync.Mutex
	muted  bool
	volume int16 // in 1/256 dB units
}

// SetVolume sets the volume in 1/256 dB units.
func (f *featureUnit) SetVolume(vol int16) {
	f.mu.Lock()
	f.volume = vol
	f.mu.Unlock()
}

// SetMute sets the mute state.
func (f *featureUnit) SetMute(muted bool) {
	f.mu.Lock()
	f.muted = muted
	f.mu.Unlock()
}

// GetVolume returns the current volume in 1/256 dB units.
func (f *featureUnit) GetVolume() int16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.volume
}

// GetMute returns the current mute state.
func (f *featureUnit) GetMute() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.muted
}

func (f *featureUnit) handleRequest(bmRequestType, bRequest uint8, cs uint16, ch uint16, data []byte) ([]byte, error) {
	switch cs {
	case fuMuteControl:
		switch bmRequestType {
		case 0x21: // SET (class, interface, host-to-device)
			if len(data) >= 1 {
				f.SetMute(data[0] != 0)
			}
			return nil, nil
		case 0xA1: // GET (class, interface, device-to-host)
			resp := []byte{0}
			if f.GetMute() {
				resp[0] = 1
			}
			return resp, nil
		}
	case fuVolumeControl:
		switch bmRequestType {
		case 0x21: // SET_CUR
			if len(data) >= 2 {
				f.SetVolume(int16(binary.LittleEndian.Uint16(data[:2])))
			}
			return nil, nil
		case 0xA1: // GET
			resp := make([]byte, 2)
			switch bRequest {
			case getCur:
				binary.LittleEndian.PutUint16(resp, uint16(f.GetVolume()))
			case getMin:
				binary.LittleEndian.PutUint16(resp, 0x8000) // -128 dB (-32768)
			case getMax:
				binary.LittleEndian.PutUint16(resp, 0) // 0 dB
			case getRes:
				binary.LittleEndian.PutUint16(resp, 256) // 1 dB steps
			}
			return resp, nil
		}
	}
	return nil, nil
}

// handleClassRequest dispatches audio class requests that are common to all
// handlers: Feature Unit controls on the AudioControl interface and sample
// rate requests on the AudioStreaming interface or its endpoint.
// SET_INTERFACE must be handled by the caller before delegating here.
func handleClassRequest(fu *featureUnit, sampleRate int, setup busbip.SetupPacket, data []byte) ([]byte, error) {
	ifaceIndex := setup.WIndex & 0xFF
	controlSelector := setup.WValue >> 8
	channelNumber := setup.WValue & 0xFF

	unitID := setup.WIndex >> 8

	// AudioControl interface, Feature Unit
	if ifaceIndex == 0 && unitID == featureUnitID {
		return fu.handleRequest(setup.BmRequestType, setup.BRequest, controlSelector, channelNumber, data)
	}

	// AudioStreaming interface (index 1) - sample rate requests
	if ifaceIndex == 1 {
		if setup.BmRequestType == 0xA1 {
			return sampleRateBytes(sampleRate), nil
		}
		return nil, nil
	}

	// Endpoint sample rate control (bmRequestType targets endpoint)
	if setup.BmRequestType == 0xA2 { // GET
		return sampleRateBytes(sampleRate), nil
	}

	return nil, nil
}

// sampleRateBytes encodes a sample rate as a 3-byte little-endian value.
func sampleRateBytes(sampleRate int) []byte {
	return []byte{byte(sampleRate), byte(sampleRate >> 8), byte(sampleRate >> 16)}
}

// iadDescriptor returns the Interface Association Descriptor grouping the
// AudioControl and AudioStreaming interfaces.
func iadDescriptor() []byte {
	return []byte{
		8,                  // bLength
		busbip.DescTypeIAD, // bDescriptorType
		0,                  // bFirstInterface
		2,                  // bInterfaceCount
		0x01,               // bFunctionClass (Audio)
		0x00,               // bFunctionSubClass
		0x00,               // bFunctionProtocol
		0,                  // iFunction
	}
}

// interfaceDescriptors returns the AudioControl interface and an
// AudioStreaming interface whose alt setting 1 carries the given isochronous
// endpoint. Alt setting 0 (zero bandwidth) is generated by the library.
func interfaceDescriptors(acDesc, asDesc []byte, ep busbip.EndpointDesc) []busbip.InterfaceDesc {
	ep.ExtraDescriptors = []byte{
		7,          // bLength
		csEndpoint, // bDescriptorType (CS_ENDPOINT)
		epGeneral,  // bDescriptorSubtype (EP_GENERAL)
		0x01,       // bmAttributes (sampling frequency control)
		0x00,       // bLockDelayUnits (undefined)
		0x00, 0x00, // wLockDelay
	}
	return []busbip.InterfaceDesc{
		{
			Class:            busbip.DeviceClassAudio,
			SubClass:         busbip.DeviceSubClass(scAudioControl),
			Protocol:         busbip.DeviceProtocol(pcProtocolUnused),
			ExtraDescriptors: acDesc,
		},
		{
			Class:    busbip.DeviceClassAudio,
			SubClass: busbip.DeviceSubClass(scAudioStreaming),
			Protocol: busbip.DeviceProtocol(pcProtocolUnused),
			AlternateSettings: []busbip.InterfaceAltSetting{
				{
					ExtraDescriptors: asDesc,
					Endpoints:        []busbip.EndpointDesc{ep},
				},
			},
		},
	}
}

// acDescriptors builds Audio Control class-specific descriptors for the
// Input Terminal -> Feature Unit -> Output Terminal topology.
func acDescriptors(inputTerminalType, outputTerminalType uint16, channels int) []byte {
	var d []byte

	// AC Header (9 bytes for 1 streaming interface)
	acHdr := make([]byte, 9)
	acHdr[0] = 9
	acHdr[1] = csInterface
	acHdr[2] = acHeader
	binary.LittleEndian.PutUint16(acHdr[3:5], 0x0100) // bcdADC 1.0
	fuLen := 7 + (channels+1)*1 + 1
	wTotalLength := uint16(9 + 12 + fuLen + 9) // header + IT + FU + OT
	binary.LittleEndian.PutUint16(acHdr[5:7], wTotalLength)
	acHdr[7] = 1 // bInCollection
	acHdr[8] = 1 // baInterfaceNr(1)
	d = append(d, acHdr...)

	// Input Terminal (12 bytes)
	it := make([]byte, 12)
	it[0] = 12
	it[1] = csInterface
	it[2] = acInputTerminal
	it[3] = inputTerminalID                                   // bTerminalID
	binary.LittleEndian.PutUint16(it[4:6], inputTerminalType) // wTerminalType
	it[6] = 0                                                 // bAssocTerminal
	it[7] = uint8(channels)                                   // bNrChannels
	binary.LittleEndian.PutUint16(it[8:10], channelConfig(channels))
	it[10] = 0 // iChannelNames
	it[11] = 0 // iTerminal
	d = append(d, it...)

	// Feature Unit: bLength = 7 + (Channels+1)*bControlSize + iFeature
	fu := make([]byte, fuLen)
	fu[0] = byte(fuLen)
	fu[1] = csInterface
	fu[2] = acFeatureUnit
	fu[3] = featureUnitID   // bUnitID
	fu[4] = inputTerminalID // bSourceID
	fu[5] = 1               // bControlSize (1 byte per channel)
	fu[6] = 0x03            // bmaControls(0) - master: Mute + Volume
	for i := 0; i < channels; i++ {
		fu[7+i] = 0x00 // bmaControls(ch) - per-channel: none
	}
	fu[fuLen-1] = 0 // iFeature
	d = append(d, fu...)

	// Output Terminal (9 bytes)
	ot := make([]byte, 9)
	ot[0] = 9
	ot[1] = csInterface
	ot[2] = acOutputTerminal
	ot[3] = outputTerminalID                                   // bTerminalID
	binary.LittleEndian.PutUint16(ot[4:6], outputTerminalType) // wTerminalType
	ot[6] = 0                                                  // bAssocTerminal
	ot[7] = featureUnitID                                      // bSourceID
	ot[8] = 0                                                  // iTerminal
	d = append(d, ot...)

	return d
}

// asDescriptors builds Audio Streaming class-specific descriptors.
// terminalLink is the ID of the USB Streaming terminal the interface connects to.
func asDescriptors(terminalLink uint8, sampleRate, bitDepth, channels int) []byte {
	var d []byte

	// AS General (7 bytes)
	gen := make([]byte, 7)
	gen[0] = 7
	gen[1] = csInterface
	gen[2] = asGeneral
	gen[3] = terminalLink                           // bTerminalLink
	gen[4] = 1                                      // bDelay (1 frame)
	binary.LittleEndian.PutUint16(gen[5:7], fmtPCM) // wFormatTag (PCM)
	d = append(d, gen...)

	// Format Type I (11 bytes for 1 discrete sample rate)
	ft := make([]byte, 11)
	ft[0] = 11
	ft[1] = csInterface
	ft[2] = asFormatType
	ft[3] = 1                   // bFormatType (FORMAT_TYPE_I)
	ft[4] = uint8(channels)     // bNrChannels
	ft[5] = uint8(bitDepth / 8) // bSubFrameSize
	ft[6] = uint8(bitDepth)     // bBitResolution
	ft[7] = 1                   // bSamFreqType (1 discrete frequency)
	copy(ft[8:11], sampleRateBytes(sampleRate))
	d = append(d, ft...)

	return d
}
