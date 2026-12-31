#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# From WSL: builds this tree's Orbit.exe as build.sh does, installs it when another one is installed, and runs
# TestInstalled on it (installed_windows_test.go). It quits and starts the user's Orbithread, and leaves it running with
# the glass shell off. Usage: installed.sh <folder on a Windows drive> [another test of it]
set -euo pipefail
cd "$(dirname "$0")/../.."
agent="$PWD"
dir="$1"
test="${2:-TestInstalled}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"
VERSION="$(tr -d '[:space:]' <../VERSION)"
res="$(mktemp -d)"
trap 'rm -rf "$res"; rm -f "$agent"/cmd/orbit/rsrc_windows_*.syso' EXIT
mkdir -p "$dir"
(cd web/ui && npm run build --silent)
VERSION="$VERSION" ./winres.sh "$res"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false -ldflags "-w -H windowsgui -X main.version=$VERSION" -o "$dir/Orbithread.exe" ./cmd/orbit
GOOS=windows CGO_ENABLED=0 "$GO" test -c -o "$dir/installed.test.exe" ./cmd/orbit-shell
cd "$dir"
export ORBIT_INSTALLED_TEST; ORBIT_INSTALLED_TEST="$(wslpath -w "$PWD/Orbithread.exe")"
export WSLENV="ORBIT_INSTALLED_TEST:ORBIT_SLOW_STYLE:ORBIT_SLOW_PLAIN${WSLENV:+:$WSLENV}"
if ! ./installed.test.exe -test.run '^TestSameExe$' -test.v; then
  ./Orbithread.exe install --quiet
  sleep 8 # it runs
fi
./installed.test.exe -test.run "^$test\$" -test.v -test.timeout 1380s
