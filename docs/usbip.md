# USB/IP Backend

Package:

- [usbip](../usbip)

The USB/IP backend exposes one virtual USB device over TCP. A remote host attaches to it with the standard `usbip` client tools.

## Entry Point

Create a server with [usbip.NewServer](../usbip/server.go):

```go
srv, err := usbip.NewServer(cfg, usbip.WithListenAddress(":3240"))
if err != nil {
	return err
}
return srv.ListenAndServe()
```

`cfg` is a normal `busbip.DeviceConfig`, so the same handler logic can be reused by other backends.

Set `cfg.MaxSpeed = busbip.SpeedHigh` to export a USB 2.0 high-speed device; the
backend advertises the speed in its devlist/import record so vhci-hcd enumerates
at 480 Mbit/s, and the shared descriptor layer emits the high-speed descriptors.
See [docs/architecture.md](architecture.md#usb-speed).

## Structure

Main files:

- [usbip/server.go](../usbip/server.go): listener, connection lifecycle, shutdown
- [usbip/protocol.go](../usbip/protocol.go): USB/IP wire protocol
- [usbip/descriptors.go](../usbip/descriptors.go): descriptor serialization helpers
- [usbip/handler.go](../usbip/handler.go): request dispatch and transfer handling

## Typical Workflow

1. Start one of the examples from `cmd/`
2. On a client machine, list exported devices with `usbip list -r <server>`
3. Attach with `usbip attach -r <server> -b <busid>`

## Example Commands

- [cmd/bulk](../cmd/bulk)
- [cmd/keyboard](../cmd/keyboard)
- [cmd/mouse](../cmd/mouse)
- [cmd/serial](../cmd/serial)
- [cmd/ethernet](../cmd/ethernet)
- [cmd/massstorage](../cmd/massstorage)
- [cmd/webcam](../cmd/webcam)
- [cmd/speaker](../cmd/speaker)

## Tests

USB/IP has both protocol-level tests and end-to-end integration tests in:

- [usbip/server_test.go](../usbip/server_test.go)
- [usbip/handler_test.go](../usbip/handler_test.go)
- [usbip/integration_test.go](../usbip/integration_test.go)
