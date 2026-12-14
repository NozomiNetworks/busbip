// Command microphone runs a virtual USB Audio Class microphone device.
//
// It sends PCM audio to the host via isochronous IN transfers. The audio is a
// generated sine tone, silence, or raw PCM read from a file (looped) or stdin.
//
// Usage:
//
//	go run ./cmd/microphone/ [-backend usbip|rawgadget] [-addr :3240] [-rate 48000] [-bits 16] [-channels 1] [-speed full|high] [-source sine|silence|file] [-freq 1000] [-input audio.raw|-]
package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"busbip"
	"busbip/handlers/audio"
	"busbip/rawgadget"
	_ "busbip/usbip"
)

// loopReader reads a file from the start again whenever it reaches EOF.
type loopReader struct {
	f *os.File
}

func (l *loopReader) Read(p []byte) (int, error) {
	n, err := l.f.Read(p)
	if errors.Is(err, io.EOF) {
		if _, serr := l.f.Seek(0, io.SeekStart); serr != nil {
			return n, serr
		}
		if n == 0 {
			return l.f.Read(p)
		}
		err = nil
	}
	return n, err
}

func main() {
	backendName := flag.String("backend", "usbip", "backend to use: usbip or rawgadget")
	addr := flag.String("addr", ":3240", "USB/IP listen address (usbip backend only)")
	udcDriver := flag.String("udc-driver", "", "rawgadget UDC driver override")
	udcDevice := flag.String("udc-device", "", "rawgadget UDC device override")
	rawDevice := flag.String("raw-device", "", "rawgadget device node override")
	rate := flag.Int("rate", 48000, "sample rate in Hz")
	bits := flag.Int("bits", 16, "bit depth")
	channels := flag.Int("channels", 1, "number of channels")
	speed := flag.String("speed", "full", "USB speed: full or high")
	source := flag.String("source", "sine", "audio source: sine, silence or file")
	freq := flag.Float64("freq", 1000, "sine tone frequency in Hz (-source sine)")
	input := flag.String("input", "", "raw PCM input file, looped, or - for stdin (-source file)")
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

	handler := audio.NewMicrophoneHandler(*rate, *bits, *channels)

	switch *source {
	case "sine":
		handler.Source = audio.NewSineSource(*freq, *rate, *bits, *channels)
	case "silence":
	case "file":
		var r io.Reader
		switch *input {
		case "":
			log.Fatal("-source file requires -input")
		case "-":
			r = os.Stdin
			log.Printf("reading PCM audio from stdin")
		default:
			f, err := os.Open(*input)
			if err != nil {
				log.Fatalf("open input file: %v", err)
			}
			defer f.Close()
			r = &loopReader{f: f}
			log.Printf("reading PCM audio from %s (looped)", *input)
		}
		frameSize := (*bits / 8) * *channels
		// Read ahead up to 100ms so a bursty reader does not cause dropouts.
		src := audio.NewReaderSource(r, frameSize, handler.MaxPacketSize*100)
		defer src.Close()
		handler.Source = src
	default:
		log.Fatalf("unknown -source %q (want sine, silence or file)", *source)
	}

	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5689,
		MaxSpeed:     maxSpeed,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Microphone",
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

	log.Printf("starting microphone device (backend: %s, speed: %s, %d Hz, %d-bit, %d ch, source: %s)", *backendName, *speed, *rate, *bits, *channels, *source)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
