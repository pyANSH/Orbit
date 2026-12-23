#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Builds dist/Orbithread.exe (Windows x64), dist/Orbithread-arm64.exe, dist/Orbithread-mac.zip and dist/Orbithread.dmg (macOS,
# universal; see mac/build.sh) from WSL/Linux. Needs Go, go-winres, unzip and genisoimage.
#
# The build is plain and reproducible on purpose (docs/TRANSPARENCY.md, "The binary"): no packer, no obfuscation,
# no embedded payloads; full version info and an asInvoker manifest; same source + same Go + same VERSION and
# SOURCE_DATE_EPOCH = byte-identical Orbit.exe (check against dist/SHA256SUMS).
#
# Optional Authenticode signing: set ORBIT_SIGN_CERT (a .pfx/.p12) or ORBIT_SIGN_CERT_BASE64 (CI), and
# ORBIT_SIGN_PASS, and have osslsigncode on PATH. Without them the exes are left unsigned. The Microsoft Store package builds separately: ../packaging/windows/msix/build.sh.
set -euo pipefail
cd "$(dirname "$0")"
VERSION="${VERSION:-$(tr -d '[:space:]' <../VERSION)}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"
WINRES="${WINRES:-$(command -v go-winres || echo "$HOME/.local/go-tools/go-winres")}"
# Fixed build time (only the version resource's notion of "now" could depend on it; Go itself writes no timestamp).
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1767225600}" # 2026-01-01T00:00:00Z
# Open-source home shown in the version info; forks set their own.
ORBIT_URL="${ORBIT_URL:-https://github.com/pyANSH/Orbit}"

# Version resource + application manifest (winres.sh; the Microsoft Store build uses the same).
res="$(mktemp -d)"
trap 'rm -rf "$res"' EXIT
VERSION="$VERSION" ORBIT_URL="$ORBIT_URL" WINRES="$WINRES" ./winres.sh "$res"

# Dashboard (Svelte, agent/web/ui) builds into web/static (build output, not committed): Node is required.
command -v npm >/dev/null || { echo "npm not found: Node.js is needed to build the dashboard (agent/web/ui)" >&2; exit 1; }
(cd web/ui && npm ci --silent --no-audit --no-fund && npm run build --silent)
mkdir -p ../dist
rm -f ../dist/orbit-update.json ../dist/orbit-update.sig ../dist/SHA256SUMS # would describe the previous build (no update manifest since 4.7)
# -trimpath: no build-machine paths; -buildvcs=false: no git state (the tree may be dirty); CGO_ENABLED=0: no C
# toolchain in the output. -w drops DWARF debug info only; the symbol table stays (no -s), so the exe looks like
# what it is - an ordinary Go program - to anyone (or any scanner) inspecting it.
for arch in amd64 arm64; do
  out=../dist/Orbithread.exe; [ "$arch" = arm64 ] && out=../dist/Orbithread-arm64.exe
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false \
    -ldflags "-w -H windowsgui -X main.version=$VERSION" -o "$out" ./cmd/orbit
done

# Optional Authenticode signature (never required). Before the hashes: they cover the
# signed file. CI can pass the certificate itself as ORBIT_SIGN_CERT_BASE64 (base64 of the .pfx, a secret): it is
# written to the temporary build folder (removed on exit) and used as ORBIT_SIGN_CERT.
if [ -z "${ORBIT_SIGN_CERT:-}" ] && [ -n "${ORBIT_SIGN_CERT_BASE64:-}" ]; then
  (umask 077 && printf '%s' "$ORBIT_SIGN_CERT_BASE64" | base64 -d >"$res/sign.pfx")
  ORBIT_SIGN_CERT="$res/sign.pfx"
fi
if [ -n "${ORBIT_SIGN_CERT:-}" ]; then
  if command -v osslsigncode >/dev/null; then
    for exe in ../dist/Orbithread.exe ../dist/Orbithread-arm64.exe; do
      osslsigncode sign -pkcs12 "$ORBIT_SIGN_CERT" -pass "${ORBIT_SIGN_PASS:-}" -h sha256 \
        -n "Orbithread" -i "$ORBIT_URL" -t "${ORBIT_SIGN_TIMESTAMP:-http://timestamp.digicert.com}" \
        -in "$exe" -out "$exe.signed"
      mv "$exe.signed" "$exe"
    done
    echo "Authenticode: signed with $ORBIT_SIGN_CERT"
  else
    echo "Authenticode: ORBIT_SIGN_CERT is set but osslsigncode isn't installed; exes left unsigned" >&2
  fi
else
  echo "Authenticode: skipped (set ORBIT_SIGN_CERT and ORBIT_SIGN_PASS to sign; see docs/TRANSPARENCY.md)"
fi

# macOS: Orbit.app (universal arm64 + x86_64) as a zip and a dmg, unsigned; mac/sign.sh signs and notarizes them
# on a Mac.
VERSION="$VERSION" ORBIT_URL="$ORBIT_URL" GO="$GO" ./mac/build.sh ../dist

(cd ../dist && sha256sum Orbithread.exe Orbithread-arm64.exe Orbithread-mac.zip Orbithread.dmg >SHA256SUMS)
ls -lh ../dist/Orbithread*.exe ../dist/Orbithread-mac.zip ../dist/Orbithread.dmg
cat ../dist/SHA256SUMS
