#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Builds <dist>/Orbit-<version>-<x86_64|aarch64>.AppImage: the same static agent as the .deb in an AppImage, for
# distributions without dpkg. Same environment as ../build-deb.sh (VERSION, SOURCE_DATE_EPOCH, GO).
#
#   packaging/linux/appimage/build-appimage.sh [dist] [amd64] [arm64]     (defaults: ../../../dist, both arches)
#
# Needs appimagetool: APPIMAGETOOL=/path/to/appimagetool-x86_64.AppImage, or `appimagetool` on PATH. It's an
# AppImage itself, no install or sudo needed: download it from https://github.com/AppImage/appimagetool/releases
# and chmod +x it. Without FUSE (WSL, containers) it runs with APPIMAGE_EXTRACT_AND_RUN=1, set here. appimagetool
# fetches the AppImage runtime for the target arch from https://github.com/AppImage/type2-runtime/releases unless
# APPIMAGE_RUNTIME_DIR holds runtime-x86_64 / runtime-aarch64.
#
# What an AppImage doesn't do (the .deb does): no systemd user unit, no tel: handler, no ufw rule, no udev rule.
# No self-update either: a new version is a new download.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=../sherpa-onnx.sh
. "$here/../sherpa-onnx.sh"
DIST="${1:-$here/../../../dist}"
[ $# -gt 0 ] && shift
ARCHES=("$@")
[ ${#ARCHES[@]} -gt 0 ] || ARCHES=(amd64 arm64)
mkdir -p "$DIST"
DIST="$(cd "$DIST" && pwd)"
cd "$here/../../../agent"

VERSION="${VERSION:-$(tr -d '[:space:]' <../VERSION)}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1767225600}" # 2026-01-01T00:00:00Z
TOOL="${APPIMAGETOOL:-$(command -v appimagetool || true)}"
[ -n "$TOOL" ] && [ -x "$TOOL" ] || { echo "appimagetool not found: set APPIMAGETOOL (see the top of $0)" >&2; exit 1; }
export APPIMAGE_EXTRACT_AND_RUN=1

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

for arch in "${ARCHES[@]}"; do
  case "$arch" in
    amd64) aarch=x86_64 ;;
    arm64) aarch=aarch64 ;;
    *) echo "unsupported arch: $arch (amd64, arm64)" >&2; exit 2 ;;
  esac
  app="$work/Orbit-$arch.AppDir"
  mkdir -p "$app/usr/bin" "$app/usr/share/applications" "$app/usr/share/icons/hicolor/256x256/apps"
  # Same flags as ../build-deb.sh and the Windows/Mac builds.
  GOOS=linux GOARCH=$arch CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false \
    -ldflags "-w -X main.version=$VERSION" \
    -o "$app/usr/bin/orbit" ./cmd/orbit
  # The speech runtime, where the agent looks for it next to usr/bin (voice.PackagedRuntime).
  sherpa_onnx_libs "$arch" "$app/usr/lib/orbit/sherpa-onnx"
  install -m 0755 "$here/AppRun" "$app/AppRun"
  install -m 0644 "$here/../orbit.desktop" "$app/orbit.desktop"
  install -m 0644 "$here/../orbit.desktop" "$app/usr/share/applications/orbit.desktop"
  install -m 0644 assets/icon.png "$app/orbit.png"
  install -m 0644 assets/icon.png "$app/usr/share/icons/hicolor/256x256/apps/orbit.png"
  # Orbit's licence and the licences of what the binary contains.
  install -Dm 0644 ../LICENSE "$app/usr/share/doc/orbit/LICENSE"
  install -Dm 0644 ../THIRD_PARTY_NOTICES.md "$app/usr/share/doc/orbit/THIRD_PARTY_NOTICES.md"
  ln -s orbit.png "$app/.DirIcon"
  find "$app" -type d -exec chmod 0755 {} +
  find "$app" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +

  runtime=()
  if [ -n "${APPIMAGE_RUNTIME_DIR:-}" ]; then runtime=(--runtime-file "$APPIMAGE_RUNTIME_DIR/runtime-$aarch"); fi
  out="$DIST/Orbithread-$VERSION-$aarch.AppImage"
  rm -f "$out"
  ARCH=$aarch "$TOOL" --no-appstream "${runtime[@]}" "$app" "$out" >"$work/appimagetool-$arch.log" 2>&1 ||
    { cat "$work/appimagetool-$arch.log" >&2; exit 1; }
  echo "built $out"
done
