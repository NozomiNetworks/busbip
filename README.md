# busbip

[![CI](https://github.com/nozominetworks/secres-busbip/actions/workflows/ci.yml/badge.svg)](https://github.com/nozominetworks/secres-busbip/actions/workflows/ci.yml)

BusBip is a Go library for emulating USB devices with a shared handler model across two backends:

- `busbip/usbip` for exposing a virtual USB device over TCP with the USB/IP protocol
- `busbip/rawgadget` for exposing a virtual USB device through Linux Raw Gadget

The root package defines the USB-facing model: `DeviceConfig`, interface and endpoint descriptors, setup packets, and the `Handler` interface used by both backends. Handler code works unchanged on either backend.

Detailed backend, handler, and architecture documentation lives in [docs/](docs/index.md).

## Compatibility

| Backend | Platform | Requirements |
| --- | --- | --- |
| `busbip/usbip` | all platforms supported by Go | none; hosts attach with a `usbip` client |
| `busbip/rawgadget` | Linux only | root, the `raw_gadget` module (`/dev/raw-gadget`), and a UDC (`dummy_udc` for local testing) |

We tested the following `usbip` clients:

- Linux: kernel virtual HCI driver (vhci-hcd.ko), in the kernel tree
- Windows: [usbip-win2](https://github.com/vadimgrn/usbip-win2)

## Quick Start

Look [here](./docs/quickstart.md) for a complete quick-start guide.

Write a USB/IP simulator:

```go
...

cfg := busbip.DeviceConfig{
	VendorID:  0x1234,
	ProductID: 0x5678,
	// MaxSpeed defaults to SpeedFull (USB 1.1); set busbip.SpeedHigh for USB 2.0.
	Interfaces: []busbip.InterfaceDesc{
		{
			Class: busbip.DeviceClassVendorSpecific,
			Endpoints: []busbip.EndpointDesc{
				{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64},
				{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64},
			},
		},
	},
	Handler: myHandler,
}

backend := usbip.NewBackend(
	usbip.WithListenAddress(":3240"),
)
if err := backend.Run(context.Background(), cfg); err != nil {
	panic(err)
}

...
```

Compile and run it:

```sh
go build -o device .
./device
```

Attach from a client with standard `usbip` tooling:

```sh
usbip list -r <server-ip>
usbip attach -r <server-ip> -b 1-1
```

## Testing

- **Unit tests**: run on every push and PR by [CI](.github/workflows/ci.yml) and need no privileges:

  ```sh
  go test -skip '^TestIntegration' ./...
  # or: scripts/run-tests.sh -unit
  ```

- **Integration tests**: exercise the USB/IP and Raw Gadget backends end to end. They need root or sudo on this host, and the Raw Gadget tests require the `dummy_hcd` module, which provides the `dummy_udc` device used for local testing:

  ```sh
  sudo modprobe dummy_hcd
  scripts/run-tests.sh -integration
  ```

- **Physical tests**: run against a real USB gadget device (e.g. a Raspberry Pi Zero 2W) connected to this host over USB. The script needs root or sudo on this host, SSH access to the device, and the `raw_gadget` module loaded on it; with password auth it also needs `sshpass` (prefer the `BUSBIP_PHYSICAL_SSH_PASS` environment variable over `-pass`):

  ```sh
  scripts/run-physical-tests.sh -ssh user@<gadget-ip>
  ```

  Select individual tests with `-test TestPhysicalSpeakerISO` and `-v`; see `scripts/run-physical-tests.sh -h` for all options.
