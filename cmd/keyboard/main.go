// Command keyboard runs a virtual USB HID keyboard device.
//
// The keyboard can be controlled via HTTP API to send keystrokes.
//
// Usage:
//
//	go run ./cmd/keyboard/ [-backend usbip|rawgadget] [-addr :3240] [-http-addr :8080]
//
// The device will appear as /dev/input/eventX and can receive keystrokes via HTTP:
//
//	curl -X POST http://localhost:8080/type -d 'text=hello'
//	curl -X POST http://localhost:8080/key -d 'key=28'
//	curl -X POST http://localhost:8080/key -d 'key=4&mod=2'
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"

	"busbip"
	"busbip/handlers/hid"
	"busbip/internal/hidhttp"
	"busbip/rawgadget"
	_ "busbip/usbip"
)

func main() {
	backendName := flag.String("backend", "usbip", "backend to use: usbip or rawgadget")
	addr := flag.String("addr", ":3240", "USB/IP listen address (usbip backend only)")
	udcDriver := flag.String("udc-driver", "", "rawgadget UDC driver override")
	udcDevice := flag.String("udc-device", "", "rawgadget UDC device override")
	rawDevice := flag.String("raw-device", "", "rawgadget device node override")
	httpAddr := flag.String("http-addr", ":8080", "HTTP control listen address")
	speed := flag.String("speed", "full", "USB speed: full or high")
	flag.Parse()

	if *backendName == "rawgadget" {
		if err := rawgadget.ReexecWithAsyncPreemptOff(); err != nil {
			log.Fatal(err)
		}
	}

	maxSpeed := busbip.SpeedFull
	if *speed == "high" {
		maxSpeed = busbip.SpeedHigh
	}

	handler := hid.NewKeyboardHandler()
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567A,
		MaxSpeed:     maxSpeed,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Keyboard",
		SerialNumber: "000000001",
		Handler:      handler,
	}

	backend, err := busbip.NewBackend(
		*backendName,
		map[string]string{"addr": *addr, "udc-driver": *udcDriver, "udc-device": *udcDevice, "raw-device": *rawDevice})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	httpSrv := &http.Server{Addr: *httpAddr, Handler: hidhttp.NewKeyboardHandler(handler)}
	go func() {
		<-ctx.Done()
		_ = httpSrv.Shutdown(context.Background())
	}()
	go func() {
		log.Printf("HTTP control server listening on %s", *httpAddr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
			cancel()
		}
	}()

	log.Printf("starting keyboard device (backend: %s)", *backendName)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
