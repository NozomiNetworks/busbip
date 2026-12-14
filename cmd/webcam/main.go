// Command webcam runs a virtual UVC webcam device.
//
// It streams uncompressed YUY2 video, either from a raw YUY2 file or a
// generated color-bars test pattern.
//
// Usage:
//
//	go run ./cmd/webcam/ [-backend usbip|rawgadget] [-addr :3240] [-file video.raw] [-width 160] [-height 120] [-fps 5] [-iso] [-speed full|high]
//
// With the rawgadget backend, the default streaming endpoint is bulk (works on
// all UDCs including dummy_hcd). Pass -iso to use isochronous transfers
// (requires an ISO-capable UDC such as dwc2).
package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"

	"busbip"
	"busbip/handlers/uvc"
	"busbip/rawgadget"
	_ "busbip/usbip"
)

func main() {
	backendName := flag.String("backend", "usbip", "backend to use: usbip or rawgadget")
	addr := flag.String("addr", ":3240", "USB/IP listen address (usbip backend only)")
	udcDriver := flag.String("udc-driver", "", "rawgadget UDC driver override")
	udcDevice := flag.String("udc-device", "", "rawgadget UDC device override")
	rawDevice := flag.String("raw-device", "", "rawgadget device node override")
	file := flag.String("file", "", "raw YUY2 video file (optional)")
	width := flag.Int("width", 160, "frame width")
	height := flag.Int("height", 120, "frame height")
	fps := flag.Int("fps", 5, "frames per second")
	iso := flag.Bool("iso", false, "use isochronous endpoint (requires ISO-capable UDC)")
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

	handler := uvc.NewWebcamHandler(*width, *height, *fps)
	if *file != "" {
		handler.Source = uvc.NewFileSource(*file, handler.Width*handler.Height*2)
	}

	ifaces := handler.InterfaceDescriptors()

	if *backendName == "rawgadget" && !*iso {
		// Bulk: override the default isochronous endpoint to bulk for UDCs
		// that lack ISO-capable endpoints (e.g. dummy_hcd).
		ifaces[1].AlternateSettings[0].Endpoints[0].TransferType = busbip.TransferBulk
		ifaces[1].AlternateSettings[0].Endpoints[0].MaxPacketSize = 64
		handler.MaxPacketSize = 64
	} else if *iso {
		ifaces[1].AlternateSettings[0].Endpoints[0].IsoSyncType = busbip.IsoSyncAsync
	}

	mode := "isochronous"
	if *backendName == "rawgadget" && !*iso {
		mode = "bulk"
	}

	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5679,
		MaxSpeed:     maxSpeed,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Webcam",
		SerialNumber: "000000001",
		Interfaces:   ifaces,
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

	log.Printf("starting webcam device (backend: %s, %dx%d @ %d fps, %s)", *backendName, *width, *height, *fps, mode)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
