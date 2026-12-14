// Command bulk runs a multi-interface loopback device.
// Data written to any OUT endpoint is buffered and returned on the next IN read.
//
// The device exposes two vendor-specific interfaces with bulk endpoints.
//
// Usage:
//
//	go run ./cmd/bulk/ [-backend usbip|rawgadget] [-addr :3240]
//
// Then from a Linux host:
//
//	usbip list -r <server-ip>
//	usbip attach -r <server-ip> -b 1-1
package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"

	"busbip"
	"busbip/internal/loopback"
	"busbip/rawgadget"
	_ "busbip/usbip"
)

func main() {
	backendName := flag.String("backend", "usbip", "backend to use: usbip or rawgadget")
	addr := flag.String("addr", ":3240", "USB/IP listen address (usbip backend only)")
	udcDriver := flag.String("udc-driver", "", "rawgadget UDC driver override")
	udcDevice := flag.String("udc-device", "", "rawgadget UDC device override")
	rawDevice := flag.String("raw-device", "", "rawgadget device node override")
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

	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5678,
		MaxSpeed:     maxSpeed,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Loopback Device",
		SerialNumber: "000000001",
		Interfaces: []busbip.InterfaceDesc{
			{
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 1, Direction: busbip.DirOut, MaxPacketSize: 64},
					{Number: 2, Direction: busbip.DirIn, MaxPacketSize: 64},
				},
			},
			{
				Class:    busbip.DeviceClassVendorSpecific,
				SubClass: busbip.DeviceSubClassNone,
				Protocol: busbip.DeviceProtocolNone,
				Endpoints: []busbip.EndpointDesc{
					{Number: 3, Direction: busbip.DirOut, MaxPacketSize: 64},
					{Number: 4, Direction: busbip.DirIn, MaxPacketSize: 64},
				},
			},
		},
		Handler: loopback.NewHandler(),
	}

	backend, err := busbip.NewBackend(
		*backendName,
		map[string]string{"addr": *addr, "udc-driver": *udcDriver, "udc-device": *udcDevice, "raw-device": *rawDevice})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	log.Printf("starting bulk loopback device (backend: %s)", *backendName)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
