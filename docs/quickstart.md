# Quickstart

This guide covers the whole path from an empty directory to a working emulated USB device:

1. prepare the system with Raw Gadget and a UDC (only needed for the rawgadget backend)
2. write a small USB emulator: a serial gadget that greets the host
3. attach it from a host with USB/IP, or run it directly on the Pi

When the host attaches the device, it shows up as a serial port (`/dev/ttyACM0`) that prints `Hello from busbip!` and answers every line you type with the same greeting.

## 1. Prepare the System With Raw Gadget (Optional)

This step is not mandatory: only the `rawgadget` backend needs it. To use the `usbip` backend, skip straight to step 2.

The `rawgadget` backend needs the `raw_gadget` kernel module, which provides the `/dev/raw-gadget` device node. Load it with `sudo modprobe raw_gadget`, or build and load it by following the instructions in the [raw-gadget repo](https://github.com/xairy/raw-gadget).

You also need a UDC. For local testing, `sudo modprobe dummy_hcd` provides the virtual `dummy_udc.0`. On a Raspberry Pi Zero 2 W, `dtoverlay=dwc2` in `config.txt` exposes the micro-USB data port as UDC `3f980000.usb`; see [rawgadget.md](rawgadget.md) for details.

## 2. Write a Simple USB Emulator

The device we build is a serial-port greeter. The CDC ACM handler from `busbip/handlers/cdc` provides everything the USB side needs (descriptors, class requests, buffered I/O); our code embeds it and adds a goroutine that greets the host and answers every received line.

A BusBip device has two parts:

- a `busbip.DeviceConfig`: USB identity (VID, PID, strings) plus interface and endpoint descriptors
- a `busbip.Handler`: your code, called for endpoint traffic and for control requests that are not standard. GET_DESCRIPTOR, SET_CONFIGURATION, and similar standard requests are served by the library

### Step 1: Set Up the Module

```sh
mkdir helodevice && cd helodevice
go mod init example.com/helodevice
go mod edit -replace busbip=/path/to/busbip
```

### Step 2: Write the Device

Create `main.go` with the complete device:

```go
package main

import (
	"bytes"
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	"busbip"
	"busbip/handlers/cdc"
	"busbip/rawgadget"
	_ "busbip/usbip"
)

// helloHandler embeds the CDC ACM serial handler and greets the host.
type helloHandler struct {
	*cdc.ACMHandler
}

// Run writes a first greeting, then answers every received line with the
// same greeting, until the context is cancelled.
func (h *helloHandler) Run(ctx context.Context) {
	h.Write([]byte("Hello from busbip!\r\n"))
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if data := h.ReadAll(); bytes.ContainsAny(data, "\r\n") {
				h.Write([]byte("Hello from busbip!\r\n> "))
			}
		}
	}
}

func main() {
	backendName := flag.String("backend", "usbip", "usbip or rawgadget")
	addr := flag.String("addr", ":3240", "USB/IP listen address (usbip backend only)")
	flag.Parse()

	// Raw Gadget ioctls misbehave under Go's asynchronous preemption, so the
	// process re-execs itself once with GODEBUG=asyncpreemptoff=1.
	if *backendName == "rawgadget" {
		if err := rawgadget.ReexecWithAsyncPreemptOff(); err != nil {
			log.Fatal(err)
		}
	}

	handler := &helloHandler{ACMHandler: cdc.NewACMHandler()}
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567D,
		Manufacturer: "BusBip",
		Product:      "Hello Device",
		Handler:      handler,
	}

	backend, err := busbip.NewBackend(*backendName, map[string]string{"addr": *addr})
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	go handler.Run(ctx)

	log.Printf("starting hello device (backend: %s)", *backendName)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
```

Notes:

- `helloHandler` embeds `*cdc.ACMHandler`, which implements `busbip.Handler` and buffers both directions of the serial port. It also handles the CDC class requests (line coding, DTR/RTS, break), so your code never sees them. Because the handler implements the optional `busbip.DeviceClassProvider`, `InterfaceDescriptorsProvider`, and `ConfigDescriptorsProvider` interfaces, the backends take the device-descriptor class triple (misc / common / IAD), the two CDC interfaces, and the IAD from it; set the corresponding `DeviceConfig` fields explicitly to override any of them.
- Data from the host arrives on bulk EP2 OUT; `h.ReadAll()` drains it. Data for the host goes into bulk EP3 IN via `h.Write()`, up to 64 bytes per transfer. An empty IN return makes the backend NAK, so nothing is sent until you write. The first greeting is written at startup and sits in that buffer until the host opens the port.
- The CDC classes in the descriptors make the host's `cdc_acm` driver claim the device automatically; no client-side libusb code is needed.

### Step 3: Build and Run

```sh
go mod tidy
go build -o hello-device .
```

The default is the USB/IP backend listening on port 3240:

```sh
./hello-device
```

To run through Raw Gadget locally instead:

```sh
sudo ./hello-device -backend rawgadget
```

The backend resolves the UDC on its own and prefers `dummy_udc` when present.

## 3. Attach the Device

### Option A: USB/IP From Another Machine

The emulator is the server; any machine with USB/IP client tools can attach the device. On the client, as root:

```sh
apt install usbip-utils      # client tools
sudo modprobe vhci_hcd       # virtual host controller
usbip list -r <server-ip>
usbip attach -r <server-ip> -b 1-1
```

BusBip exports exactly one device per server, always at bus ID `1-1`. After the attach, `lsusb` on the client shows `1234:567d` and `dmesg` reports `cdc_acm 1-1:1.0: ttyACM0: USB ACM device`. Open the port:

```sh
$ screen /dev/ttyACM0 115200
Hello from busbip!
> hi
Hello from busbip!
```

### Option B: Run It on the Raspberry Pi Zero 2 W

1. Cross-compile on your workstation:

```sh
GOOS=linux GOARCH=arm64 go build -o hello-device .
```

1. Copy the binary over and run it:

```sh
scp hello-device user@pi-zero:
ssh user@pi-zero sudo ./hello-device -backend rawgadget
```

3. Connect the Pi's USB port to the host with a data cable. The backend picks up UDC `3f980000.usb` (driver `dwc2`) automatically, and the host enumerates the device and creates `/dev/ttyACM0` as in Option A.

## Where to Go Next

- [handlers.md](handlers.md): ready-made keyboard, mouse, serial, ethernet, mass-storage, webcam, and audio handlers
- [usbip.md](usbip.md) and [rawgadget.md](rawgadget.md): backend internals and options
- [architecture.md](architecture.md): how descriptors, control requests, and device state are shared across backends
- [cmd/](../cmd): full example programs for every handler, including [cmd/serial](../cmd/serial) with an HTTP control API
