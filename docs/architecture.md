# Architecture

BusBip is a Go library for emulating USB devices. The project is split into three layers:

1. Shared USB model in the root `busbip` package
2. Device-class handlers in `handlers/*`
3. Backend transports such as `usbip` and `rawgadget`

## Shared API

The root package defines the USB-facing model used by every backend:

- `Handler` in [usb.go](../usb.go)
- `DeviceConfig` and descriptor types in [config.go](../config.go)

The important pieces are:

- `DeviceConfig`: USB identity, interfaces, extra descriptors, strings, and the handler instance
- `InterfaceDesc`: interface class codes, endpoints, and alternate settings
- `EndpointDesc`: endpoint number, direction, max packet size, transfer type, and interval
- `Handler`: receives non-standard control requests and endpoint traffic

Backends validate `DeviceConfig`, build descriptors, handle standard control requests, and delegate class-specific behavior to `Handler`.

## Control, Descriptor, And State Flow

Descriptor generation, standard request handling, and device state are shared internally:

- [internal/usbdesc/descriptors.go](../internal/usbdesc/descriptors.go): builds device, configuration, interface, endpoint, and string descriptors from `DeviceConfig`
- [internal/usbstd/control.go](../internal/usbstd/control.go): serves standard control requests such as `GET_DESCRIPTOR`, `GET_STATUS`, `SET_CONFIGURATION`, and `SET_INTERFACE`. Also manages the device's configuration and alternate-setting state under a shared mutex, so both backends share one source of truth

`usbstd.Control` owns the current configuration number and per-interface alt-setting map. Backends call `control.SetConfiguration()` / `control.SetAltSetting()` to update state and `control.Configuration()` / `control.AltSetting()` to read it. Validation helpers (`ValidateSetConfiguration`, `ValidateSetInterface`) let backends reject malformed packets before reaching user handlers.

This keeps USB/IP and rawgadget aligned around the same source of truth for USB state.

## USB Speed

`DeviceConfig.MaxSpeed` selects the emulated bus speed and is the single shared
input both backends read. The zero value defaults to `busbip.SpeedFull` (USB
1.1); `busbip.SpeedHigh` selects USB 2.0 high speed. The constants match the
kernel `usb_device_speed` enum, so the same value flows directly into the USB/IP
devlist record and Raw Gadget's `usb_raw_init.speed`.

The shared layers apply all speed-dependent behaviour so handlers stay
speed-agnostic:

- [config.go](../config.go): `AdjustEndpointForSpeed` forces high-speed bulk
  endpoints to a 512-byte max packet, and `WireInterval` re-encodes the
  millisecond `EndpointDesc.Interval` into the high-speed `2^(bInterval-1)`
  microframe form.
- [internal/usbdesc](../internal/usbdesc): emits `bcdUSB 0x0200` at high speed and
  builds the mandatory DEVICE_QUALIFIER (type 6) and OTHER_SPEED_CONFIGURATION
  (type 7) descriptors, which describe the device at the other speed.
- [internal/usbstd](../internal/usbstd): serves the qualifier/other-speed
  descriptors at high speed and STALLs them for a full-speed-only device.
- [internal/isopacer](../internal/isopacer): paces isochronous responses using
  125 us microframes at high speed instead of 1 ms frames.

The USB/IP backend advertises the speed in its devlist/import record; the
rawgadget backend passes it to `usb_raw_init` and enables endpoints with the
adjusted sizing.

## Handlers

Handlers implement USB class behavior and are backend-agnostic. Each handler provides:

- USB interface descriptors through helper methods such as `InterfaceDescriptors()`
- endpoint and control transfer behavior through the `Handler` interface

The main handler packages are:

- `handlers/hid`
- `handlers/cdc`
- `handlers/msc`
- `handlers/uvc`

## Shared Endpoint And ISO Packages

Two internal packages factor out endpoint-level logic shared across backends:

- [internal/eploop](../internal/eploop): provides `RunOUT` and `RunIN` worker loops for backends that use blocking I/O (one goroutine per endpoint). Handles EINTR retries, ISO ENODATA, context cancellation, and proper packet sizing. Used by rawgadget; not applicable to usbip (which uses a request/response model per URB)
- [internal/isopacer](../internal/isopacer): paces isochronous responses to prevent the host's timing reference from drifting. Without pacing, backends that process URBs faster than real-time (e.g. over TCP) cause audio glitches. Used by usbip; not needed by rawgadget (the kernel UDC handles timing)

## Backends

### `usbip`

The USB/IP backend exports one virtual device over TCP. It works anywhere a USB/IP client can connect.

Main package:

- [usbip](../usbip)

Entry point:

- `usbip.NewServer(cfg)`

### `rawgadget`

The rawgadget backend exports a virtual device through Linux Raw Gadget and a UDC such as `dummy_udc`.

Main package:

- [rawgadget](../rawgadget)

Entry point:

- `rawgadget.NewDevice(cfg, opts...)`

### Shared Code Between Backends

Both backends share all high-level USB logic. Backend-specific code is limited to the transport layer: how bytes move between the host and the device. Shared code includes:

- **Standard control requests**: `usbstd.Control` handles GET_DESCRIPTOR, GET/SET_CONFIGURATION, GET/SET_INTERFACE
- **Device state**: configuration number and alt-setting map live in `usbstd.Control`, not in either backend
- **Descriptor building**: `usbdesc` generates all USB descriptors from `DeviceConfig`
- **Handler dispatch**: both backends call the same `Handler.HandleData` / `Handler.HandleControl`
- **Endpoint loops**: `eploop` provides reusable RunOUT/RunIN (for blocking I/O backends)
- **ISO pacing**: `isopacer` provides timing control (for network-based backends)

`busbip.Backend` is a small runtime-selection interface used by generic callers that want to choose a backend without changing command source. Backend packages expose adapters such as `usbip.NewBackend(...)` and `rawgadget.NewBackend(...)`, and callers execute the selected backend with `backend.Run(ctx, cfg)`.

The main abstraction point for device behavior is still `busbip.Handler`, which is what makes handlers backend-agnostic. The backend interface is intentionally narrow and only covers startup/runtime selection; shared USB logic is still achieved through composition (calling shared internal packages), not through a large polymorphic backend contract. The `eploop.Reader`/`eploop.Writer` interfaces define the minimal transport contract that blocking-I/O backends implement.

## Repository Layout

- [config.go](../config.go): public USB descriptor model
- [backend.go](../backend.go): generic backend interface and backend registry (`RegisterBackend` / `NewBackend`)
- [usb.go](../usb.go): public handler interface
- [handlers](../handlers): device-class implementations
- [usbip](../usbip): USB/IP transport
- [rawgadget](../rawgadget): Linux Raw Gadget transport
- [internal/usbdesc](../internal/usbdesc): descriptor builder
- [internal/usbstd](../internal/usbstd): standard control handling and shared device state
- [internal/eploop](../internal/eploop): shared endpoint worker loops (for blocking-I/O backends)
- [internal/isopacer](../internal/isopacer): isochronous transfer timing control
- [internal/usbtest](../internal/usbtest): integration-test helpers
- [internal/hidhttp](../internal/hidhttp): HTTP API for HID gadget binaries (used by tests)
- [internal/cdchttp](../internal/cdchttp): HTTP API for CDC gadget binaries (used by tests)
- [cmd](../cmd): runnable example programs
- [scripts](../scripts): test orchestration scripts
