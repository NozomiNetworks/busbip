// Command serial runs a virtual USB CDC ACM serial port (/dev/ttyACM*).
//
// The device can be controlled via HTTP API to send and receive data.
//
// Usage:
//
//	go run ./cmd/serial/ [-backend usbip|rawgadget] [-addr :3240] [-http-addr :8080]
//
// The device will appear as /dev/ttyACM0 and can be controlled via HTTP:
//
//	curl -X POST http://localhost:8080/write -d 'data=hello'
//	curl http://localhost:8080/read
//	curl http://localhost:8080/status
//	curl -X POST http://localhost:8080/flush
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"

	"busbip"
	"busbip/handlers/cdc"
	"busbip/internal/cdchttp"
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

	handler := cdc.NewACMHandler()
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567D,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Serial Port",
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

	httpSrv := &http.Server{Addr: *httpAddr, Handler: cdchttp.NewSerialHandler(handler)}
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

	log.Printf("starting serial device (backend: %s)", *backendName)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
