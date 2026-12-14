# 000 - dwc2 hard lockup with a high-speed, multi-bulk-IN device

| Field | Value |
|-------|-------|
| **ID** | 000 |
| **Title** | Raspberry Pi (dwc2 UDC) hard-locks when a high-speed device exposes two bulk IN endpoints and the host polls them |
| **Status** | Open - root cause understood, exact kernel stack not yet captured |
| **Severity** | High (whole-SoC hang -> forced reboot by hardware watchdog) |
| **Layer** | Linux kernel `dwc2` peripheral driver (NOT busbip data handling) |
| **busbip role** | Forwards a *legal* descriptor set; exposes a latent kernel-driver defect |
| **First seen** | `SIMU_BUG/` simulator, 2026-06 |
| **Reproduced** | Yes - intermittent (race), via a restart loop |
| **Related** | The `wMaxPacketSize == 0` lockup (see `config.go: WarnDeviceConfig`). That one is a *malformed-descriptor* bug; **this one is not** and must not be conflated. |

---

## 1. Summary

A virtual USB device that is

- **high-speed** (`MaxSpeed: busbip.SpeedHigh`), and
- exposes **two (or more) bulk IN endpoints**,

run through the **rawgadget** backend on a Raspberry Pi Zero 2 W (UDC `3f980000.usb`, `dwc2` driver), will **intermittently hard-lock the entire board** shortly after the USB host enumerates it at high speed and begins polling the IN endpoints.

The descriptors are fully valid; this is **not** a malformed-data bug. The lockup is a **silent, all-core hard hang**: no kernel oops, no panic, no RCU stall, nothing written to `pstore`. The system is recovered only by the independent **BCM2835 hardware watchdog** (~60 s), which reboots the Pi. From the user's point of view "the Pi just crashed/rebooted".

The failure is a **timing-sensitive race** in the dwc2 interrupt path (a heisenbug; see section 6), almost certainly a deadlock/spin while holding `hsotg->lock` with interrupts disabled, triggered when the host's first IN-token interrupts arrive on the freshly-enabled bulk IN endpoints.

---

## 2. Environment

| Component | Value |
|-----------|-------|
| Board | Raspberry Pi Zero 2 W |
| Kernel | `Linux 6.12.47+rpt-rpi-v8 #1 SMP PREEMPT Debian 1:6.12.47-1+rpt1 (2025-09-16) aarch64` |
| UDC | `3f980000.usb` - `dwc2`, reports `EPs: 8, dedicated fifos, 4080 entries in SPRAM` |
| Gadget interface | out-of-tree `raw_gadget` module (taints kernel) |
| Watchdog | `bcm2835-wdt`, driven by systemd, **hardware timeout 1 min** |
| Lockup detectors | **Absent** - `kernel.softlockup_panic` / `kernel.watchdog` / `kernel.hardlockup_panic` knobs do not exist (CONFIG not enabled) |
| pstore | `ramoops` @ `0xb000000`, 256 KiB, console region only (no ftrace region) |

### dwc2 FIFO capability (rules out simple FIFO exhaustion)

From `/sys/kernel/debug/usb/3f980000.usb/hw_params` and the device tree:

```
enable_dynamic_fifo : 1     en_multiple_tx_fifo : 1   (dedicated per-EP TX FIFOs)
total_fifo_size     : 4080 (words)
num_dev_ep          : 7     num_dev_perio_in_ep : 0
device-tree g-tx-fifo-size = [512,512,512,512,512,256,256] words  -> 7 IN TX FIFOs available
```

Two 512-byte high-speed bulk IN endpoints fit trivially (7 dedicated IN TX FIFOs, ample SPRAM). **The lockup is therefore not FIFO-size starvation**; it is a control-flow / IRQ-timing defect.

---

## 3. How to reproduce

### 3.1 The triggering device

`SIMU_BUG/main.go` (a stripped-down SR-2000 simulator). The relevant config:

```go
cfg := busbip.DeviceConfig{
    VendorID: 0x0720, ProductID: 0x301b, BcdDevice: 0x0200,
    MaxSpeed: busbip.SpeedHigh,                       // <-- high speed
    Manufacturer: "KEYENCE CORPORATION", Product: "KEYENCE SR-2000",
    SerialNumber: "SR2000SIM001",
    Interfaces: []busbip.InterfaceDesc{{
        Class: busbip.DeviceClassVendorSpecific, SubClass: busbip.DeviceSubClassNone, Protocol: busbip.DeviceProtocolNone,
        Endpoints: []busbip.EndpointDesc{
            {Number: 1, Direction: busbip.DirOut, MaxPacketSize: 512, TransferType: busbip.TransferBulk},
            {Number: 2, Direction: busbip.DirIn,  MaxPacketSize: 512, TransferType: busbip.TransferBulk}, // IN #1
            {Number: 3, Direction: busbip.DirIn,  MaxPacketSize: 512, TransferType: busbip.TransferBulk}, // IN #2
        },
    }},
    Handler: &handler{}, Verbose: true,
}
```

The handler returns an empty buffer for IN requests (`HandleData(..., DirIn, ...) -> []byte{}, nil`), i.e. it never queues data; the IN endpoints just sit there to be polled.

### 3.2 Run

On the Pi, with a USB host attached to the OTG port:

```sh
cd /home/user/keyence/NN-2026-9902      # deployed binary lives here
sudo ./sr2000-simulator -backend rawgadget
```

### 3.3 Intermittency

The crash is a **race**: a single run frequently *works* (device enumerates, stays up, IN endpoints get polled forever). It crashes on some fraction of fresh starts. To reproduce deterministically, **re-roll** in a loop: kill, restart, wait ~8-10 s, repeat. In testing it crashed within a handful of attempts (e.g. attempt 4) with no instrumentation, but could survive 30+ attempts when perturbed (see section 6).

Minimal re-roll loop (root):

```sh
cd /home/user/keyence/NN-2026-9902
while true; do
  pkill -9 -f sr2000-simulator; sleep 1
  ./sr2000-simulator -backend rawgadget >/tmp/simout.log 2>&1 &
  sleep 8
done
# ... until the board hangs and the hardware watchdog reboots it
```

---

## 4. Observed behaviour / evidence

### 4.1 Kernel log of a crash boot (persistent journald)

```
dwc2 3f980000.usb: bound driver raw-gadget.0
dwc2 3f980000.usb: new device is high-speed
dwc2 3f980000.usb: new address 35
            <- log ends here; ~60 s later the board reboots
```

The kernel log **stops** right after high-speed enumeration. No dwc2 error, no oops, no stall. Contrast with the `wMaxPacketSize==0` bug, which logs `dwc2_hsotg_ep_stop_xfr: timeout GOUTNAKEFF / EPDisable` and `txfifo_flush timeout` before dying; **this bug logs nothing**.

### 4.2 The host is hammering both IN endpoints (simulator stdout)

With `Verbose: true`, the simulator log fills with thousands of lines/second:

```
EP2 IN request
EP3 IN request
EP2 IN request
EP3 IN request
...
```

i.e. the high-speed host is issuing IN tokens on EP2 (`0x82`) and EP3 (`0x83`) at the microframe rate. busbip's `RunIN` worker returns empty (`internal/eploop/eploop.go:122-133`), queues nothing, and the gadget NAKs (normal behaviour that nonetheless drives the controller's IN-token interrupt path hard on two endpoints simultaneously).

### 4.3 Nothing is captured at crash time

`pstore` after the crash contains **only** a clean *next*-boot `console-ramoops` record, never a `dmesg-ramoops` (oops/panic) record. The crash leaves no trace on the device.

---

## 5. Investigation / instrumentation performed

| Step | Result |
|------|--------|
| Read busbip path (`config.go`, `rawgadget/device_linux.go`, `internal/eploop/eploop.go`) | Config is legal; IN worker has a 1 ms backoff (no userspace busy-loop); endpoint matching is sane. Not a busbip logic bug. |
| dwc2 FIFO map (`hw_params`, DT) | 7 dedicated IN TX FIFOs, 4080-word SPRAM -> **rules out FIFO exhaustion** (section 2). |
| `panic_on_rcu_stall=1` + `panic_on_oops=1`, `rcu_cpu_stall_timeout=7`, `panic=12` | **Nothing captured.** No RCU stall fired, no panic. -> the lockup wedges the very cores that would run the RCU/stall detector -> **all-core hard lockup with IRQs disabled**. |
| No soft/hard-lockup detector available | These kernel configs are not enabled on this RPi OS kernel, so the usual "panic on lockup -> backtrace to pstore" path does not exist. |
| Restart loop to defeat intermittency | Reproduced reliably given enough re-rolls. |
| `module dwc2 +p` + `module raw_gadget +p` dynamic debug, live `dmesg -w` streamed over SSH | **Heisenbug** (section 6): with verbose debug on, the board survived 30+ re-rolls. The added per-event logging perturbs IRQ timing and closes the race window. |
| netconsole (stream printk over UDP off-box) | **Not possible here**: the analysis container can reach the Pi but the Pi cannot reach the container (one-way NAT). Pi->container ping/UDP is 100% dropped. |

---

## 6. Why this is a (timing) race: the heisenbug

- **No instrumentation:** crashes within a few fresh starts.
- **`dwc2 +p` verbose dynamic debug:** survives 30+ fresh starts; turning debug back off restores the crash.

The only thing verbose debug changes is timing (extra work inside the dwc2 print/IRQ paths). That it suppresses the bug is strong evidence the defect is a **narrow timing window in the dwc2 interrupt/locking path**, not a deterministic logic error. This also explains the user-visible "it works once, then crashes" behaviour.

---

## 7. Root-cause analysis (current best understanding)

**Conclusion: a defect in the Linux `dwc2` peripheral driver, race-triggered by a legal device topology.**

Reconstruction:

1. busbip forwards a valid high-speed config and, at `SET_CONFIGURATION`, enables three endpoints, including **two bulk IN endpoints** (EP2, EP3), via `USB_RAW_IOCTL_EP_ENABLE` (`rawgadget/device_linux.go:382-412`).
2. The high-speed host enumerates and **immediately begins issuing IN tokens** on both IN endpoints (section 4.2).
3. There is a window between *enabling/arming an IN endpoint + its TX FIFO* and *the first IN-token interrupt arriving for that endpoint*. With two IN endpoints being polled at microframe rate, an IN-token / NAK / "IN token received when TxFIFO empty" interrupt can land on a half-set-up endpoint while `hsotg->lock` is held.
4. The dwc2 ISR then either deadlocks (lock taken with IRQs disabled, other cores spin trying to take the same lock) or enters a non-terminating loop, wedging all CPUs with interrupts disabled. No timer tick, no RCU progress, no printk -> **silent**. Only the hardware watchdog escapes it.

Symptoms that this explanation must (and does) satisfy:

- silent (no oops/stall/printk): IRQs off, all cores wedged
- all-core (RCU/panic can't run)
- intermittent / timing-sensitive: race window
- suppressed by verbose debug: timing perturbation
- recovered only by the hardware watchdog
- not FIFO-exhaustion: ample dedicated FIFOs

**Unconfirmed:** the exact function/lock. The leading suspects are dwc2's IN-endpoint IRQ handling (e.g. `dwc2_hsotg_epint` / IN-token + NAK handling) racing endpoint enable (`dwc2_hsotg_ep_enable` / FIFO init) under `hsotg->lock`. This needs a stack capture (section 9) to confirm.

---

## 8. Why this is *not* a busbip bug (and what busbip could still do)

- The descriptors are valid USB; `ValidateDeviceConfig` passes and *should* pass.
- `RunIN` does not busy-loop (1 ms backoff on empty, `internal/eploop/eploop.go:122-133`).
- Endpoint selection (`rawgadget/device_linux.go:850-913`) is correct.

The defect is in the kernel. However, busbip is the component that *exposes* it, and could offer **mitigations / guards** (see section 10) so the rig doesn't brick the board, and could grow a deliberate "trigger this dwc2 bug" mode for research.

---

## 9. How to capture the exact kernel stack (next session)

The remote, one-way-network constraints defeated every software-only capture (pstore, RCU-stall-panic, netconsole, live-stream+debug). To get the faulting stack, use one of:

1. **Serial console + kgdb/KDB (recommended).** Enable UART console (`enable_uart=1` in `config.txt`), add `kgdboc=ttyAMA0,115200 kgdbwait` (or `nokaslr` + `kgdboc`), attach a USB-serial adapter to a second machine, and `gdb`/KDB-break at the hang to dump `bt` on all CPUs. This is the definitive capture for a hard lockup. A `sysrq` over the serial line (`l` = backtrace all CPUs, `w` = blocked tasks) may also work if any CPU is still serviceable.
2. **Kernel with lockup detectors.** Rebuild / boot a kernel with `CONFIG_SOFTLOCKUP_DETECTOR` and (if the arch supports it) `CONFIG_HARDLOCKUP_DETECTOR`, then `kernel.hardlockup_panic=1`; the detector panics with a backtrace that lands in `pstore` across the reboot.
3. **netconsole to a reachable host.** On any machine the Pi *can* reach (not the NAT'd analysis container), run a UDP listener and `modprobe netconsole netconsole=@<pi>/,@<host>/`. Kernel printk (including a partial stall/oops) streams off-box before the freeze. Pair with `module dwc2 +p`, but beware the heisenbug (section 6); the added logging may hide the race, so try low-volume targeted dynamic-debug lines first.
4. **ftrace-to-pstore.** Reconfigure `ramoops` with an `ftrace_size` region (needs DT/boot change + reboot), enable function tracing of `dwc2_*`, and read the preserved function history after the reboot. The last recorded calls localise the hang even with no panic.

Recommended order: **(1)** for a definitive stack, falling back to **(3)** if a reachable listener host is available.

---

## 10. Mitigations / workarounds (for the rig, not a kernel fix)

- **Avoid the trigger:** at high speed, expose a single bulk IN endpoint, or run the device at full speed (`MaxSpeed: SpeedFull`); the crash was only ever seen high-speed with >=2 bulk IN endpoints. (Not verified exhaustively; see open questions.)
- **Pre-arm IN endpoints:** queue at least a zero-length / benign IN response immediately on configuration so the IN endpoints are never polled while completely unarmed, which may shrink or close the race window. Needs experiment.
- **Optional busbip guard / warning:** consider a `WarnDeviceConfig`-style notice when a config combines `SpeedHigh` with >=2 bulk IN endpoints on the rawgadget backend, pointing at this document. (Warn, do not reject; the rig must still be able to drive the case for research.)
- **Operational:** the BCM2835 hardware watchdog already auto-recovers the board in ~60 s; persistent journald + pstore are enabled, so post-mortem logs survive reboots.

---

## 11. Open questions / TODO

- [ ] Capture the actual dwc2 stack via serial+kgdb (section 9.1) and confirm the lock/loop.
- [ ] Bisect the trigger precisely: does it require **exactly >=2 bulk IN endpoints**? Does **full-speed** with 2 bulk IN endpoints crash, or is **high-speed** necessary? Does **2x interrupt IN** behave the same?
- [ ] Does pre-arming the IN endpoints (queueing data at configure time) eliminate the race?
- [ ] Is the host driver's polling pattern (driver in `NN-2026-9902/driver.zip`) relevant, or does any HS host that polls both IN endpoints trigger it?
- [ ] Reproduce on a mainline kernel / newer dwc2 to check whether it is already fixed upstream; if not, prepare an upstream `dwc2` bug report using sections 4 and 7.
- [ ] Estimate the crash probability per fresh start (helps confirm fixes statistically, given the intermittency).

---

## 12. Appendix: reference commands

```sh
# dwc2 FIFO / hw capability (read-only)
sudo cat /sys/kernel/debug/usb/3f980000.usb/hw_params
sudo cat /sys/kernel/debug/usb/3f980000.usb/fifo

# arm RCU-stall panic (best available on this kernel; did NOT capture this bug)
sudo sysctl -w kernel.panic_on_rcu_stall=1 kernel.panic_on_oops=1 kernel.panic=12
echo 7 | sudo tee /sys/module/rcupdate/parameters/rcu_cpu_stall_timeout

# dwc2 verbose dynamic debug (WARNING: suppresses this race; heisenbug)
echo 'module dwc2 +p'       | sudo tee /sys/kernel/debug/dynamic_debug/control
echo 'module raw_gadget +p' | sudo tee /sys/kernel/debug/dynamic_debug/control

# crash post-mortem
journalctl -k -b -1 -o short-monotonic | tail -40
sudo ls -la /sys/fs/pstore/ /var/lib/systemd/pstore/

# restore defaults
sudo sysctl -w kernel.panic_on_rcu_stall=0 kernel.panic_on_oops=0 kernel.panic=0
echo 21 | sudo tee /sys/module/rcupdate/parameters/rcu_cpu_stall_timeout
echo 'module dwc2 -p' | sudo tee /sys/kernel/debug/dynamic_debug/control
```
