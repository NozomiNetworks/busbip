// Command mouse runs a virtual USB HID mouse device.
//
// The mouse can be controlled via HTTP API to move, click, and scroll.
//
// Usage:
//
//	go run ./cmd/mouse/ [-backend usbip|rawgadget] [-addr :3240] [-http-addr :8080]
//
// The device will appear as /dev/input/eventX and can receive input via HTTP:
//
//	curl -X POST http://localhost:8080/move -d 'x=100&y=50'
//	curl -X POST http://localhost:8080/click -d 'button=left'
//	curl -X POST http://localhost:8080/scroll -d 'delta=-3'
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
	flag.Parse()

	if *backendName == "rawgadget" {
		if err := rawgadget.ReexecWithAsyncPreemptOff(); err != nil {
			log.Fatal(err)
		}
	}

	handler := hid.NewMouseHandler()
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567B,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Mouse",
		SerialNumber: "000000002",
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

	httpSrv := &http.Server{Addr: *httpAddr, Handler: hidhttp.NewMouseHandler(handler)}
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

	log.Printf("starting mouse device (backend: %s)", *backendName)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
