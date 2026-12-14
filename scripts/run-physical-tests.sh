#!/usr/bin/env bash

set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/run-physical-tests.sh -ssh USER@HOST [-pass PASSWORD] [-test PATTERN] [-v] [-insecure]

Runs physical integration tests against a real USB gadget device (e.g. Raspberry
Pi Zero 2W) connected to this host via USB cable.

Required:
  -ssh USER@HOST   SSH target for the gadget device.

Optional:
  -pass PASSWORD   SSH/sudo password for the target. Prefer setting the
                   BUSBIP_PHYSICAL_SSH_PASS environment variable instead to
                   avoid the password appearing in shell history or the
                   process list. If neither is provided, key-based SSH auth
                   is used.
  -test PATTERN    Go test -run pattern (default: ^TestPhysical).
  -v               Verbose test output.
  -insecure        Disable SSH host key verification (StrictHostKeyChecking=no).
                   Use only in isolated test environments.
                   By default, StrictHostKeyChecking=accept-new is used: new
                   host keys are accepted automatically on first connection
                   but known-host mismatches are rejected. Note that
                   accept-new does not protect against MITM on first
                   connection; use pre-populated known_hosts for full
                   protection.
  -h, --help       Show this help.

Environment:
  BUSBIP_PHYSICAL_SSH_PASS   SSH/sudo password (preferred over -pass).

  The script sets BUSBIP_PHYSICAL_SSH and BUSBIP_PHYSICAL_SSH_PASS for the
  tests, then runs them as root with 'go test'. Requires:
    - sshpass (when a password is supplied; apt install sshpass)
    - root or sudo access on this host
    - USB cable connecting host to the gadget device
    - raw-gadget kernel module loaded on the gadget device

Examples:
  # Run all physical tests against Pi at 192.168.1.195 using SSH key auth:
  scripts/run-physical-tests.sh -ssh user@192.168.1.195

  # Supply password via environment variable (avoids history exposure):
  BUSBIP_PHYSICAL_SSH_PASS=secret scripts/run-physical-tests.sh -ssh user@192.168.1.195

  # Run only the speaker ISO test:
  BUSBIP_PHYSICAL_SSH_PASS=secret scripts/run-physical-tests.sh \
      -ssh user@192.168.1.195 -test TestPhysicalSpeakerISO

  # Run only the microphone ISO test:
  BUSBIP_PHYSICAL_SSH_PASS=secret scripts/run-physical-tests.sh \
      -ssh user@192.168.1.195 -test TestPhysicalMicrophoneISO
EOF
}

ssh_target=""
ssh_pass="${BUSBIP_PHYSICAL_SSH_PASS:-}"
test_pattern="^TestPhysical"
verbose=""
insecure=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    -ssh)
      ssh_target="$2"
      shift 2
      ;;
    -pass)
      ssh_pass="$2"
      shift 2
      ;;
    -test)
      test_pattern="$2"
      shift 2
      ;;
    -v)
      verbose="-v"
      shift
      ;;
    -insecure)
      insecure="yes"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ -z "$ssh_target" ]]; then
  echo "error: -ssh is required" >&2
  usage >&2
  exit 1
fi

strict_host_checking="StrictHostKeyChecking=accept-new"
if [[ -n "$insecure" ]]; then
  strict_host_checking="StrictHostKeyChecking=no"
fi

# Build the SSH command prefix: use sshpass only when a password is given.
ssh_cmd() {
  if [[ -n "$ssh_pass" ]]; then
    sshpass -p "$ssh_pass" ssh -o "$strict_host_checking" -o ConnectTimeout=5 "$@"
  else
    ssh -o "$strict_host_checking" -o ConnectTimeout=5 "$@"
  fi
}

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

go_bin="${GO_BIN:-$(command -v go || true)}"
if [[ -z "$go_bin" && -x /usr/local/go/bin/go ]]; then
  go_bin=/usr/local/go/bin/go
fi
if [[ -z "$go_bin" ]]; then
  echo "go binary not found in PATH" >&2
  exit 1
fi

if [[ -n "$ssh_pass" ]] && ! command -v sshpass >/dev/null 2>&1; then
  echo "error: sshpass is required when a password is supplied (apt install sshpass)" >&2
  exit 1
fi

# Verify connectivity to the gadget device.
echo "==> Checking SSH connectivity to $ssh_target..."
if ! ssh_cmd "$ssh_target" "echo ok" >/dev/null 2>&1; then
  echo "error: cannot reach $ssh_target via SSH" >&2
  exit 1
fi
echo "    SSH OK"

# Verify raw-gadget module is loaded on the device.
echo "==> Checking raw-gadget on device..."
if ! ssh_cmd "$ssh_target" "ls /dev/raw-gadget" >/dev/null 2>&1; then
  echo "error: /dev/raw-gadget not found on device (load raw_gadget module)" >&2
  exit 1
fi
echo "    raw-gadget OK"

export BUSBIP_PHYSICAL_SSH="$ssh_target"
export BUSBIP_PHYSICAL_SSH_PASS="$ssh_pass"

echo "==> Running physical tests (pattern: $test_pattern)..."

run_test() {
  if [[ ${EUID:-$(id -u)} -eq 0 ]]; then
    "$go_bin" test $verbose -timeout 300s -run "$test_pattern" busbip/rawgadget
  elif command -v sudo >/dev/null 2>&1; then
    sudo -E "$go_bin" test $verbose -timeout 300s -run "$test_pattern" busbip/rawgadget
  else
    echo "error: physical tests require root or sudo" >&2
    exit 1
  fi
}

run_test
echo "==> All physical tests passed"
