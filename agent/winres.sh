#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Writes cmd/orbit/rsrc_windows_{amd64,arm64}.syso: Orbit.exe's icon, version resource and application manifest
# (asInvoker, Windows 10+, per-monitor DPI, common controls v6). Used by build.sh (Orbit.exe) and
# ../packaging/windows/msix/build.sh (the Microsoft Store package). Usage: winres.sh <scratch dir>
# Env: VERSION, ORBIT_URL, WINRES (go-winres).
set -euo pipefail
cd "$(dirname "$0")"
res="$1"
VERSION="${VERSION:-2.0.0}"
ORBIT_URL="${ORBIT_URL:-https://github.com/pyANSH/Orbit}"
WINRES="${WINRES:-$(command -v go-winres || echo "$HOME/.local/go-tools/go-winres")}"

# Version resource + application manifest (asInvoker, Windows 10+, per-monitor DPI, common controls v6).
NUMVER="${VERSION%%[-+]*}" # the fixed (numeric) version fields take no "-beta" suffix
cp assets/icon.ico "$res/icon.ico" # every size drawn for its pixel grid (design/gen-logo.py)
cat >"$res/winres.json" <<EOF
{
  "RT_GROUP_ICON": {"APP": {"0000": "icon.ico"}},
  "RT_MANIFEST": {"#1": {"0409": {
    "identity": {"name": "Orbit", "version": "$NUMVER"},
    "description": "Orbithread — control your own devices",
    "minimum-os": "win10",
    "execution-level": "as invoker",
    "ui-access": false,
    "auto-elevate": false,
    "dpi-awareness": "per monitor v2",
    "disable-theming": false,
    "disable-window-filtering": false,
    "high-resolution-scrolling-aware": false,
    "ultra-high-resolution-scrolling-aware": false,
    "long-path-aware": false,
    "printer-driver-isolation": false,
    "gdi-scaling": false,
    "segment-heap": false,
    "use-common-controls-v6": true
  }}},
  "RT_VERSION": {"#1": {"0000": {
    "fixed": {"file_version": "$NUMVER", "product_version": "$NUMVER"},
    "info": {"0409": {
      "Comments": "Open source: $ORBIT_URL",
      "CompanyName": "Orbithread (open source project)",
      "FileDescription": "Orbithread — control your own devices",
      "FileVersion": "$VERSION",
      "InternalName": "orbit",
      "LegalCopyright": "Copyright (c) Orbithread contributors. Open source, see $ORBIT_URL",
      "OriginalFilename": "Orbit.exe",
      "ProductName": "Orbithread",
      "ProductVersion": "$VERSION"
    }}
  }}}
}
EOF
"$WINRES" make --in "$res/winres.json" --arch amd64,arm64 --out cmd/orbit/rsrc
