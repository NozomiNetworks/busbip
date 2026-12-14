# Handlers

BusBip ships backend-agnostic handlers for common USB device classes.

All example commands accept `-backend usbip` (default) or `-backend rawgadget` to choose the transport.

## HID

Package:

- [handlers/hid](../handlers/hid)

Implemented devices:

- keyboard
- mouse

Example commands:

- [cmd/keyboard](../cmd/keyboard)
- [cmd/mouse](../cmd/mouse)

Notes:

- the examples expose small HTTP helpers from `internal/hidhttp` for injecting input events

## CDC

Package:

- [handlers/cdc](../handlers/cdc)

Implemented devices:

- ACM serial (`/dev/ttyACM*` on the host)
- ECM Ethernet (`usbX` network interface on the host)

Example commands:

- [cmd/serial](../cmd/serial)
- [cmd/ethernet](../cmd/ethernet)

Notes:

- `internal/cdchttp` contains small HTTP helpers used by examples and manual testing

## Mass Storage

Package:

- [handlers/msc](../handlers/msc)

Features:

- Bulk-Only Transport
- SCSI command handling
- in-memory and file-backed storage backends

Example commands:

- [cmd/massstorage](../cmd/massstorage)

## Webcam

Package:

- [handlers/uvc](../handlers/uvc)

Features:

- UVC control handling
- frame production for simple virtual webcam scenarios

Example commands:

- [cmd/webcam](../cmd/webcam)

## Audio

Package:

- [handlers/audio](../handlers/audio)

Implemented devices:

- USB Audio Class (UAC) speaker - receives isochronous audio data from the host
- USB Audio Class (UAC) microphone - sends isochronous audio data to the host

Example commands:

- [cmd/speaker](../cmd/speaker)
- [cmd/microphone](../cmd/microphone)

Notes:

- Both handlers use isochronous endpoints for real-time audio. On the usbip backend, `internal/isopacer` paces responses to prevent host timing drift. On raw-gadget, the kernel UDC handles timing natively
- Audio format (sample rate, bit depth, channels) is configurable via the handler
- The speaker appears as an ALSA audio output on the host, the microphone as an ALSA capture device
- The microphone takes audio from a `SampleSource`: `SineSource` (test tone), `ReaderSource` (raw PCM from a file or stdin), or silence when none is set. It also sends silence while muted or when the source runs dry, so the host always receives a full packet every frame
- For sample rates that are not a multiple of 1000 (e.g. 44100 Hz) the microphone varies packet sizes (44 or 45 samples) so the average rate is exact
- `dummy_hcd` does not support isochronous transfers, so the raw-gadget integration tests switch the audio endpoints to bulk
- Both example commands accept `-speed full|high`. At high speed the audio endpoints keep a 1 ms period (bInterval 4, i.e. every 8 microframes), so packet sizes and bandwidth are the same as at full speed (at most 1 KB per millisecond). Sub-millisecond intervals for higher-bandwidth formats are not supported yet

## Minimal Custom Handler

Custom devices implement [busbip.Handler](../usb.go):

```go
type myHandler struct {
	busbip.DefaultHandler
}

func (h *myHandler) HandleData(endpoint uint8, dir busbip.Direction, data []byte) ([]byte, error) {
	return nil, nil
}
```

The handler is then attached to a `busbip.DeviceConfig` and passed to a backend.
