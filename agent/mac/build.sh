#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Builds <dist>/Orbithread-mac.zip and <dist>/Orbithread.dmg (default dist ../dist): Orbit.app with one universal (arm64 +
# x86_64) binary, cross-built here with CGO_ENABLED=0, reproducible like the Windows exes (same VERSION and
# SOURCE_DATE_EPOCH = same zip and dmg). The dmg is an ISO 9660 image (Rock Ridge keeps the exec bit and the
# Applications link; macOS mounts it on double-click) made with genisoimage. agent/build.sh runs this; the app is
# signed ad hoc (below) until agent/mac/sign.sh signs and notarizes it on a Mac (which also makes a proper UDZO dmg).
# On a Mac it also runs without genisoimage: the dmg is then a UDZO image from hdiutil (not reproducible).
set -euo pipefail
DIST="${1:-$(dirname "$0")/../../dist}"
mkdir -p "$DIST"
DIST="$(cd "$DIST" && pwd)"
cd "$(dirname "$0")/.." # agent/
VERSION="${VERSION:-$(tr -d '[:space:]' <../VERSION)}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1767225600}" # 2026-01-01T00:00:00Z
release() { env -u GOOS -u GOARCH "$GO" run ./cmd/orbit-release "$@"; }

tools="genisoimage unzip"
[ "$(uname -s)" = Darwin ] && tools="hdiutil unzip"
for tool in $tools; do
  command -v "$tool" >/dev/null || { echo "$tool not found (apt install $tool)" >&2; exit 1; }
done

bin="$(mktemp -d)"
trap 'rm -rf "$bin"' EXIT
# Same flags as the Windows build minus -H windowsgui (see agent/build.sh for why each is there).
for arch in arm64 amd64; do
  GOOS=darwin GOARCH=$arch CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false \
    -ldflags "-w -X main.version=$VERSION" -o "$bin/orbit-$arch" ./cmd/orbit
done
mkdir -p "$DIST"
ORBIT_URL="${ORBIT_URL:-}" release macapp "$bin/orbit-arm64" "$bin/orbit-amd64" "$VERSION" "$DIST/Orbithread-mac.zip"

# Ad-hoc signature of the whole bundle (no certificate, no Apple account). Go's linker signs only the executable,
# as "a.out", with Info.plist unbound: macOS then can't tie Accessibility, Screen Recording and Notifications to
# dev.orbit.mac, so a grant in System Settings shows on but Orbit stays untrusted, and notification requests are
# refused without a prompt. codesign on a Mac, rcodesign (apple-codesign, RCODESIGN=path) anywhere else; both sign
# without a timestamp, so the zip stays reproducible. agent/mac/sign.sh replaces this with a Developer ID signature.
signer=""
if [ "$(uname -s)" = Darwin ] && command -v codesign >/dev/null; then
  signer=codesign
elif command -v "${RCODESIGN:-rcodesign}" >/dev/null; then
  signer="${RCODESIGN:-rcodesign}"
fi
if [ -n "$signer" ]; then
  signdir="$bin/sign"
  mkdir -p "$signdir"
  unzip -q "$DIST/Orbithread-mac.zip" -d "$signdir"
  if [ "$signer" = codesign ]; then
    codesign --force --deep --sign - --entitlements mac/Orbit.entitlements "$signdir/Orbit.app"
    codesign --verify --deep --strict "$signdir/Orbit.app"
  else
    "$signer" sign --entitlements-xml-file mac/Orbit.entitlements "$signdir/Orbit.app" >/dev/null
  fi
  release zipapp "$signdir/Orbit.app" "$DIST/Orbithread-mac.zip"
  echo "Orbit.app: signed ad hoc as dev.orbit.mac ($signer)"
else
  echo "warning: Orbit.app is not signed as a bundle (no codesign or rcodesign): on macOS, Accessibility, Screen" >&2
  echo "         Recording and Notifications won't take. Install rcodesign (apple-codesign) or build on a Mac." >&2
fi

# Orbithread.dmg: the zipped app plus an Applications link, with fixed modes; isotimes pins the volume and file dates
# (genisoimage writes the build time and each file's ctime).
stage="$bin/dmg"
mkdir -p "$stage"
unzip -q "$DIST/Orbithread-mac.zip" -d "$stage"
find "$stage" -type d -exec chmod 755 {} + && find "$stage" -type f -exec chmod 644 {} +
chmod 755 "$stage/Orbit.app/Contents/MacOS/Orbit"
ln -s /Applications "$stage/Applications"
if [ "$(uname -s)" = Darwin ]; then
  rm -f "$DIST/Orbithread.dmg"
  hdiutil create -quiet -volname Orbithread -srcfolder "$stage" -ov -format UDZO -fs HFS+ "$DIST/Orbithread.dmg"
  exit 0
fi
TZ=UTC genisoimage -quiet -V Orbithread -R -J -joliet-long -iso-level 3 -uid 0 -gid 0 -o "$DIST/Orbithread.dmg.tmp" "$stage"
release isotimes "$DIST/Orbithread.dmg.tmp"
mv -f "$DIST/Orbithread.dmg.tmp" "$DIST/Orbithread.dmg"
