#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Runs the Linux desktop integration's live tests (agent/internal/platform/linuxlive_test.go) in a clean Ubuntu
# container: a real session bus (dbus-run-session, dconf for gsettings), a second dbus-daemon standing in for the
# system bus (GeoClue, fprintd and BlueZ stand-ins own their names there), Xvfb with xdotool and xclip.
#
#   packaging/linux/live-test.sh [ubuntu:24.04]
set -euo pipefail
image="${1:-ubuntu:24.04}"
here="$(cd "$(dirname "$0")" && pwd)"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
chmod 755 "$out"
(cd "$here/../../agent" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o "$out/platform.test" ./internal/platform/)
docker run --rm -v "$out:/t:ro" "$image" bash -c '
set -e
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq >/dev/null
apt-get install -y -qq dbus dbus-user-session xvfb xdotool xclip libglib2.0-bin gsettings-desktop-schemas \
  dconf-gsettings-backend dconf-service >/dev/null
useradd -m tester
su tester -c "
set -e
cd ~
export XDG_RUNTIME_DIR=\$(mktemp -d)
dbus-daemon --config-file=/usr/share/dbus-1/session.conf --address=unix:path=\$XDG_RUNTIME_DIR/system --fork --print-pid >/dev/null
export DBUS_SYSTEM_BUS_ADDRESS=unix:path=\$XDG_RUNTIME_DIR/system
Xvfb :99 -nolisten tcp >/dev/null 2>&1 &
export DISPLAY=:99
sleep 1
ORBIT_LINUX_LIVE=1 dbus-run-session -- /t/platform.test -test.run Live -test.v -test.count=1
"'
