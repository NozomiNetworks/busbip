// Command massstorage runs a virtual USB Mass Storage device backed by an
// in-memory disk (default 10 MB) or an optional file.
//
// Usage:
//
//	go run ./cmd/massstorage/ [-backend usbip|rawgadget] [-addr :3240] [-size 10] [-file disk.img]
//
// The device will appear as /dev/sdX and can be partitioned, formatted, and mounted.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"busbip"
	"busbip/handlers/msc"
	"busbip/rawgadget"
	_ "busbip/usbip"
)

func main() {
	backendName := flag.String("backend", "usbip", "backend to use: usbip or rawgadget")
	addr := flag.String("addr", ":3240", "USB/IP listen address (usbip backend only)")
	udcDriver := flag.String("udc-driver", "", "rawgadget UDC driver override")
	udcDevice := flag.String("udc-device", "", "rawgadget UDC device override")
	rawDevice := flag.String("raw-device", "", "rawgadget device node override")
	sizeFlag := flag.Int("size", 10, "size of in-memory disk in MB")
	fileFlag := flag.String("file", "", "path to file/device for backing storage")
	flag.Parse()

	if *backendName == "rawgadget" {
		if err := rawgadget.ReexecWithAsyncPreemptOff(); err != nil {
			log.Fatal(err)
		}
	}

	var (
		storage     msc.StorageBackend
		storageDesc string
	)
	if *fileFlag != "" {
		f, err := os.OpenFile(*fileFlag, os.O_RDWR, 0)
		if err != nil {
			log.Fatalf("failed to open file: %v", err)
		}
		defer f.Close()

		info, err := f.Stat()
		if err != nil {
			log.Fatalf("failed to stat file: %v", err)
		}
		storage = msc.NewFileBackend(f, info.Size())
		storageDesc = *fileFlag
	} else {
		diskSize := int64(*sizeFlag) * 1024 * 1024
		storage = msc.NewMemoryBackend(diskSize)
		storageDesc = fmt.Sprintf("%d MB in-memory", *sizeFlag)
	}

	handler := msc.NewMassStorageHandler(storage)
	cfg := busbip.DeviceConfig{
		VendorID:     0x1234,
		ProductID:    0x5679,
		BcdDevice:    0x0100,
		Manufacturer: "BusBip",
		Product:      "Virtual Disk",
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

	log.Printf("starting mass storage device (backend: %s, storage: %s)", *backendName, storageDesc)
	if err := backend.Run(ctx, cfg); err != nil && err != context.Canceled {
		log.Fatalf("device error: %v", err)
	}
}
