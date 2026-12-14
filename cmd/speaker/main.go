// Command speaker runs a virtual USB Audio Class speaker device.
//
// It receives PCM audio from the host via isochronous OUT transfers. The audio
// data is written to stdout (raw PCM) or to a file.
//
// Usage:
//
//	go run ./cmd/speaker/ [-backend usbip|rawgadget] [-addr :3240] [-rate 8000] [-bits 16] [-channels 1] [-speed full|high] [-output audio.raw]
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"busbip"
	"busbip/handlers/audio"
	"busbip/rawgadget"
	_ "busbip/usbip"
)

func main() {
	backendName := flag.String("backend", "usbip", "backend to use: usbip or rawgadget")
	addr := flag.String("addr", ":3240", "USB/IP listen address (usbip backend only)")
	udcDriver := flag.String("udc-driver", "", "rawgadget UDC driver override")
	udcDevice := flag.String("udc-device", "", "rawgadget UDC device override")
	rawDevice := flag.String("raw-device", "", "rawgadget device node override")
	rate := flag.Int("rate", 8000, "sample rate in Hz")
	bits := flag.Int("bits", 16, "bit depth")
	channels := flag.Int("channels", 1, "number of channels")
	speed := flag.String("speed", "full", "USB speed: full or high")
	output := flag.String("output", "", "output file for raw PCM (default: stdout)")
	flag.Parse()

	if *backendName == "rawgadget" {
		if err := rawgadget.ReexecWithAsyncPreemptOff(); err != nil {
			log.Fatal(err)
		}
	}

	var maxSpeed busbip.Speed
	switch *speed {
	case "full":
		maxSpeed = busbip.SpeedFull
	case "high":
		maxSpeed = busbip.SpeedHigh
	default:
		log.Fatalf("unknown -speed %q (want full or high)", *speed)
	}

	handler := audio.NewSpeakerHandler(*rate, *bits, *channels)

	var out *os.File
	if *output != "" {
		f, err := os.Create(*output)
		if err != nil {
			log.Fatalf("create output file: %v", err)
		}
		defer f.Close()
		out = f
		log.Printf("writing PCM audio to %s", *output)
	} else {
		out = os.Stdout
	}

	handler.OnAudio = func(samples []byte) {
		out.Write(samples)
	}

	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x567F,
		MaxSpeed:     maxSpeed,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Speaker",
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

	log.Printf("starting speaker device (backend: %s, speed: %s, %d Hz, %d-bit, %d ch)", *backendName, *speed, *rate, *bits, *channels)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
