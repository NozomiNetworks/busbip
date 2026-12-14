# Raw Gadget Backend

Package:

- [rawgadget](../rawgadget)

The rawgadget backend exposes a virtual USB device through the Linux Raw Gadget interface. It needs:

- Linux
- root privileges
- `/dev/raw-gadget`
- a UDC, typically `dummy_udc` for local testing

## Build The Raw Gadget Module

The backend needs the `raw_gadget` kernel module, which provides the `/dev/raw-gadget` device node. On most distros, load it with `sudo modprobe raw_gadget`. If your kernel does not ship it, follow the instructions in the [raw-gadget repo](https://github.com/xairy/raw-gadget) to build and load it.

## Dummy UDC

For local testing, load `dummy_hcd`:

```sh
sudo modprobe dummy_hcd
ls /sys/class/udc
```

The examples and integration tests use `dummy_udc.0`.

## Entry Point

Create a device with [rawgadget.NewDevice](../rawgadget/device_linux.go):

```go
dev, err := rawgadget.NewDevice(
	cfg,
	rawgadget.WithUDC("dummy_udc", "dummy_udc.0"),
)
if err != nil {
	return err
}
return dev.Run(ctx)
```

Supported options are defined in [rawgadget/options_linux.go](../rawgadget/options_linux.go):

- `rawgadget.WithUDC(driver, device)`
- `rawgadget.WithDevicePath(path)`
- `rawgadget.WithSpeed(speed)` - overrides the speed; normally set `DeviceConfig.MaxSpeed` instead

## USB Speed

Set `DeviceConfig.MaxSpeed` to choose the emulated bus speed; the zero value
defaults to `busbip.SpeedFull` (USB 1.1). Set `busbip.SpeedHigh` to emulate a
USB 2.0 high-speed device. High speed requires a UDC that supports it (e.g.
`dummy_udc` or a real `dwc2` controller). The library then advertises
`bcdUSB 0x0200`, serves the device-qualifier and other-speed-configuration
descriptors, forces bulk endpoints to the high-speed 512-byte max packet, and
re-encodes interrupt/isochronous `bInterval` for 125 us microframes. See
[docs/architecture.md](architecture.md#usb-speed) for the shared model.

## Example Commands

All example commands accept `-backend rawgadget` to use the Raw Gadget transport:

- [cmd/bulk](../cmd/bulk) `-backend rawgadget`
- [cmd/serial](../cmd/serial) `-backend rawgadget`
- [cmd/ethernet](../cmd/ethernet) `-backend rawgadget`
- [cmd/massstorage](../cmd/massstorage) `-backend rawgadget`
- [cmd/webcam](../cmd/webcam) `-backend rawgadget`
- [cmd/keyboard](../cmd/keyboard) `-backend rawgadget`
- [cmd/mouse](../cmd/mouse) `-backend rawgadget`
- [cmd/speaker](../cmd/speaker) `-backend rawgadget`

The backend selection is done via `busbip.NewBackend("rawgadget", opts)`. Rawgadget-specific setup (async-preemption workaround, UDC flags) is handled inside the registered backend implementation. See the example commands in [cmd](../cmd) for how to wire backend selection and flags in a binary.

## Isochronous Transfer Support

The rawgadget backend supports isochronous endpoints (e.g. for the USB Audio speaker handler). Key implementation details:

- **Endpoint lifecycle**: when the host sends `SET_INTERFACE` to switch alt settings, existing endpoint workers must be stopped before disabling endpoints in the kernel. The backend uses signal-based cancellation (`SIGUSR1` via `tgkill`) to interrupt blocking EPRead ioctls, since the kernel's `raw_ioctl_ep_disable` returns `EINVAL` when a read URB is queued
- **ENODATA handling**: ISO OUT endpoints may return `ENODATA` immediately after enable, before the host starts streaming. The shared `eploop` package retries transparently
- **Packet sizing**: `eploop.RunIN` chunks data at `MaxPacketSize` for isochronous endpoints (vs. page-sized for bulk)

Note: `dummy_udc` does not support isochronous transfers, so ISO functionality can only be tested on physical hardware (see Physical Tests below).

## Tests

Raw Gadget coverage lives in:

- [rawgadget/device_linux_test.go](../rawgadget/device_linux_test.go)
- [rawgadget/integration_test.go](../rawgadget/integration_test.go)
- [rawgadget/integration_highspeed_test.go](../rawgadget/integration_highspeed_test.go)
- [rawgadget/physical_test.go](../rawgadget/physical_test.go)
- [rawgadget/physical_highspeed_test.go](../rawgadget/physical_highspeed_test.go)

### Integration Tests (dummy_udc)

The integration tests run locally using `dummy_udc` and exercise:

- loopback bulk transfers
- mass-storage block I/O and filesystem mounting
- HID keyboard and mouse
- CDC ACM and ECM
- webcam enumeration
- speaker handler via forced-bulk (since dummy_udc doesn't support ISO)
- USB 2.0 high-speed loopback, keyboard, and mass-storage paths

### Physical Tests

Physical tests run against real USB hardware (e.g. a Raspberry Pi Zero 2W connected via USB cable). They cover everything the integration tests do, plus real isochronous audio/video transfers and USB 2.0 high-speed enumeration/streaming on real hardware. They are gated on two environment variables:

- `BUSBIP_PHYSICAL_SSH`: SSH target in `user@host` format
- `BUSBIP_PHYSICAL_SSH_PASS`: SSH and sudo password

Physical tests require root on the host (for USB device access) and the `raw-gadget` kernel module on the device. A convenience script is provided:

```sh
scripts/run-physical-tests.sh -ssh user@192.168.1.195 -pass verydifficultpass
```

The 14 physical tests are:

| Test | What it exercises |
|------|------------------|
| BulkLoopback | Bulk OUT+IN round-trip |
| MassStorageIO | Block device read/write via SCSI |
| MassStorageFilesystem | FAT filesystem mount + file I/O |
| KeyboardHidraw | HID keyboard reports via hidraw |
| MouseHidraw | HID mouse button + movement reports |
| ACMReadWrite | CDC ACM serial bidirectional I/O |
| ECM | CDC ECM network interface bring-up |
| WebcamISO | Full-speed UVC isochronous capture |
| WebcamBulk | Full-speed UVC bulk-mode enumeration |
| SpeakerISO | Real isochronous audio via aplay |
| HighSpeedBulkLoopback | USB 2.0 high-speed bulk round-trip |
| HighSpeedKeyboard | USB 2.0 high-speed HID keyboard enumeration |
| HighSpeedWebcamISO | USB 2.0 high-speed UVC isochronous capture |
| HighSpeedWebcamISOHSOnly | High-speed-only UVC streaming mode (bandwidth above full-speed ISO limits) |
