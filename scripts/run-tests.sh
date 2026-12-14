#!/usr/bin/env bash

set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/run-tests.sh [-unit] [-integration] [-compile]

Runs the repo test suite.

Options:
  -unit          Run unit tests only.
  -integration   Run integration tests only.
  -compile       Run cross-platform compilation checks only.

If no option is provided, unit tests, integration tests, and compilation checks are run.
EOF
}

run_unit=false
run_integration=false
run_compile=false

if [[ $# -eq 0 ]]; then
  run_unit=true
  run_integration=true
  run_compile=true
fi

while [[ $# -gt 0 ]]; do
  case "$1" in
    -unit)
      run_unit=true
      ;;
    -integration)
      run_integration=true
      ;;
    -compile)
      run_compile=true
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
  shift
done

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

mapfile -t all_packages < <("$go_bin" list ./...)

if [[ ${#all_packages[@]} -eq 0 ]]; then
  echo "no packages found" >&2
  exit 1
fi

integration_packages=(
  busbip/rawgadget
  busbip/usbip
)

run_go_test() {
  local label="$1"
  shift
  echo "==> $label"
  "$go_bin" test "$@"
}

run_root_go_test() {
  local label="$1"
  shift
  echo "==> $label"
  if [[ ${EUID:-$(id -u)} -eq 0 ]]; then
    "$go_bin" test "$@"
    return
  fi
  if command -v sudo >/dev/null 2>&1; then
    sudo -S "$go_bin" test "$@"
    return
  fi
  echo "integration tests require root or sudo" >&2
  exit 1
}

ensure_rawgadget_test_deps() {
  echo "==> Ensuring rawgadget integration-test dependencies"
  if [[ ${EUID:-$(id -u)} -eq 0 ]]; then
    modprobe dummy_hcd
    return
  fi
  if command -v sudo >/dev/null 2>&1; then
    sudo -S modprobe dummy_hcd
    return
  fi
  echo "rawgadget integration tests require root or sudo to load dummy_hcd" >&2
  exit 1
}

run_integration_packages() {
  local pkg
  for pkg in "${integration_packages[@]}"; do
    if [[ "$pkg" == "busbip/rawgadget" ]]; then
      ensure_rawgadget_test_deps
    fi
    run_root_go_test "Running integration tests for ${pkg}" -count=1 -run '^TestIntegration' "$pkg"
  done
}

run_compile_checks() {
  echo "==> Running cross-platform compilation checks"
  GOOS=windows GOARCH=amd64 "$go_bin" build ./...
  GOOS=darwin GOARCH=amd64 "$go_bin" build ./...
}

if [[ "$run_unit" == true ]]; then
  run_go_test "Running unit tests" -skip '^TestIntegration' "${all_packages[@]}"
fi

if [[ "$run_integration" == true ]]; then
  run_integration_packages
fi

if [[ "$run_compile" == true ]]; then
  run_compile_checks
fi
