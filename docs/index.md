# BusBip Docs

This directory documents the parts of BusBip that are meant to stay:

- [Quickstart](quickstart.md): step-by-step tutorial, from raw-gadget setup to a running a CDC/ACM serial device
- [Architecture](architecture.md): shared API, descriptor flow, and package layout
- [Handlers](handlers.md): built-in device handlers and their example commands
- [USB/IP Backend](usbip.md): how the network backend is structured and used
- [Raw Gadget Backend](rawgadget.md): how to build the Linux Raw Gadget module and run the backend

## Known bugs

- [000 - dwc2 hard lockup with a high-speed, multi-bulk-IN device](known_bugs/000_dwc2-highspeed-multi-bulk-in-hard-lockup.md): a kernel `dwc2` race triggered by a legal high-speed device exposing two bulk IN endpoints; silent all-core hang -> hardware-watchdog reboot
