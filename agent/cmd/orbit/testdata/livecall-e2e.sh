#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Runs TestLiveCallE2E: the real Orbithread program, `mcp` and `hook` included, with a phone and an agent played by the test.
# Linux only. Everything happens in namespaces of its own (network, processes) and a temporary folder, so the real
# network, Tailscale, a running Orbithread and its data are never touched. From agent/: bash cmd/orbit/testdata/livecall-e2e.sh
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
tmp=$(mktemp -d /tmp/olc.XXXXXX) # short: a Unix socket's path has 108 characters at most
trap 'rm -rf "$tmp"' EXIT
export GOPROXY=off
go build -o "$tmp/orbit" ./cmd/orbit
go test -c -o "$tmp/e2e.test" ./cmd/orbit
# --kill-child and the process namespace: when the test ends, however it ends, nothing it started lives on
status=0
timeout --kill-after=10 180 unshare --user --map-root-user --net --mount --pid --fork --kill-child --mount-proc \
	env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME="$tmp" TMPDIR="$tmp" ORBIT_E2E=1 ORBIT_E2E_BIN="$tmp/orbit" ORBIT_E2E_DIR="$tmp/d" \
	sh -ec '
		for d in /run /mnt; do [ ! -d $d ] || mount -t tmpfs tmpfs $d; done # no session bus, no Windows drives
		ip link set lo up
		ip link add dummy0 type dummy
		ip addr add 192.168.77.1/24 dev dummy0
		ip link set dummy0 up
		ip route add default via 192.168.77.254
		cd "$1/cmd/orbit"
		"$2/e2e.test" -test.v -test.count=1 -test.timeout=170s -test.run "^TestLiveCallE2E$"
	' sh "$PWD" "$tmp" || status=$?
exit "$status"
