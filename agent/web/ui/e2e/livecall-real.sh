#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Runs e2e/livecall-real.mjs in network and process namespaces of its own with a temporary folder, so the real network
# and a running Orbithread are never touched. Linux only. Build the dashboard first (npm run build).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
tmp=$(mktemp -d /tmp/olr.XXXXXX)
trap 'rm -rf "$tmp"' EXIT
(cd ../.. && GOPROXY=off go build -o "$tmp/orbit" ./cmd/orbit)
status=0
timeout --kill-after=10 180 unshare --user --map-root-user --net --mount --pid --fork --kill-child --mount-proc \
	env -i PATH="$(dirname "$(node -p process.execPath)"):/usr/sbin:/usr/bin:/sbin:/bin" HOME="$tmp" TMPDIR="$tmp" \
	LD_LIBRARY_PATH="${LD_LIBRARY_PATH:-}" PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-$HOME/.cache/ms-playwright}" \
	ORBIT_E2E_BIN="$tmp/orbit" ORBIT_E2E_DIR="$tmp/d" \
	sh -ec '
		for d in /run /mnt; do [ ! -d $d ] || mount -t tmpfs tmpfs $d; done
		ip link set lo up
		ip link add dummy0 type dummy
		ip addr add 192.168.77.1/24 dev dummy0
		ip link set dummy0 up
		ip route add default via 192.168.77.254
		exec node e2e/livecall-real.mjs
	' || status=$?
exit "$status"
