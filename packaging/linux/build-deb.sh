#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Builds <dist>/orbit_<version>_<arch>.deb for Ubuntu 22.04/24.04 (and Debian): the agent cross-built here with
# CGO_ENABLED=0 (static, so the package depends on almost nothing), its systemd user unit, menu entries, icon, the
# optional udev rules (uinput, keyboards for Dictation) and the speech runtime of Voice and Dictation (sherpa-onnx.sh). See packaging/linux/README.md for what's inside.
#
#   packaging/linux/build-deb.sh [dist] [amd64] [arm64]     (defaults: ../../dist, both arches)
#
# Environment: VERSION (default: the repo's VERSION file; "-" becomes "~" in the Debian version, so 4.6.0-beta sorts before 4.6.0),
# SOURCE_DATE_EPOCH, GO, ORBIT_URL (Homepage), MAINTAINER. The root ./build.sh linux builds the dashboard first, then runs this.
#
# Reproducible like the other builds (docs/TRANSPARENCY.md): same source + Go + VERSION + SOURCE_DATE_EPOCH = same
# .deb (fixed mtimes, fixed modes, root:root owners, sorted archive, no build paths). The extra icon sizes come from
# ImageMagick when it's installed; without it the package carries the 256x256 icon only.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
DIST="${1:-$here/../../dist}"
[ $# -gt 0 ] && shift
ARCHES=("$@")
[ ${#ARCHES[@]} -gt 0 ] || ARCHES=(amd64 arm64)
mkdir -p "$DIST"
DIST="$(cd "$DIST" && pwd)"
cd "$here/../../agent"

VERSION="${VERSION:-$(tr -d '[:space:]' <../VERSION)}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1767225600}" # 2026-01-01T00:00:00Z
ORBIT_URL="${ORBIT_URL:-https://github.com/pyANSH/Orbit}"
# PLACEHOLDER maintainer: forks and distributors set MAINTAINER="Name <email>".
MAINTAINER="${MAINTAINER:-Orbithread contributors <orbit@localhost>}"

DEBVERSION="${VERSION//-/\~}"
case "$DEBVERSION" in
  [0-9]*) ;;
  *) echo "VERSION must start with a digit (got '$VERSION')" >&2; exit 1 ;;
esac
# shellcheck source=sherpa-onnx.sh
. "$here/sherpa-onnx.sh"
for tool in dpkg-deb gzip md5sum curl tar; do
  command -v "$tool" >/dev/null || { echo "$tool not found (apt install dpkg coreutils gzip)" >&2; exit 1; }
done

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
sub() { sed -e "s|@ORBIT_URL@|$ORBIT_URL|g" -e "s|@MAINTAINER@|$MAINTAINER|g" "$1"; }

# Icons (arch-independent): hicolor sizes from the 256x256 PNG, or icon.ico's own image where it has the size (16 to
# 64 px, drawn for their pixel grid by design/gen-logo.py).
icons="$work/icons"
mkdir -p "$icons/256x256"
cp assets/icon.png "$icons/256x256/orbit.png"
if command -v convert >/dev/null; then
  convert assets/icon.ico "$work/ico-%d.png"
  for s in 16 22 24 32 48 64 128; do
    mkdir -p "$icons/${s}x$s"
    src=assets/icon.png
    for f in "$work"/ico-*.png; do
      if [ "$(identify -format '%w' "$f")" = "$s" ]; then src="$f"; fi
    done
    # -strip and no date/time chunks: the PNGs carry no build time.
    convert "$src" -resize "${s}x$s" -strip -define png:exclude-chunks=date,time "$icons/${s}x$s/orbit.png"
  done
else
  echo "ImageMagick (convert) not found: icon in 256x256 only"
fi

changelog() {
  cat <<EOF
orbit ($DEBVERSION) stable; urgency=medium

  * Orbithread $VERSION. Release notes: $ORBIT_URL/releases

 -- $MAINTAINER  $(LC_ALL=C date -u -R -d "@$SOURCE_DATE_EPOCH")
EOF
}

control() {
  cat <<EOF
Package: orbit
Version: $DEBVERSION
Architecture: $1
Maintainer: $MAINTAINER
Installed-Size: $2
Depends: xdg-utils, libstdc++6
Recommends: xdg-desktop-portal, xdg-desktop-portal-gnome | xdg-desktop-portal-kde | xdg-desktop-portal-gtk, gstreamer1.0-tools, gstreamer1.0-pipewire, gstreamer1.0-plugins-base, gstreamer1.0-plugins-good, wl-clipboard, xclip, pipewire-pulse | pulseaudio, pulseaudio-utils, pipewire-bin, wireplumber, zenity, gnome-shell-extension-appindicator
Suggests: tailscale, ffmpeg, xdotool, power-profiles-daemon, geoclue-2.0, fprintd
Section: net
Priority: optional
Homepage: $ORBIT_URL
Description: personal remote for your own devices over Tailscale
 Orbithread connects your own phones and computers over your Tailscale network:
 power, lock and media controls, battery and network status of every device,
 notifications, calls, clipboard and files between them, from a tray icon
 and a browser dashboard.
 .
 The agent serves its API on TCP port 17800 on loopback and the machine's
 Tailscale addresses only. It runs per user: start it from the app menu, or
 enable autostart with "systemctl --user enable --now orbit". Updates come
 through the package manager; the agent doesn't update itself on Linux.
EOF
}

for arch in "${ARCHES[@]}"; do
  case "$arch" in amd64 | arm64) ;; *) echo "unsupported arch: $arch (amd64, arm64)" >&2; exit 2 ;; esac
  root="$work/root-$arch"
  rm -rf "$root"
  mkdir -p "$root/DEBIAN" "$root/usr/bin" "$root/usr/lib/systemd/user" "$root/usr/share/applications" \
    "$root/usr/share/orbit" "$root/usr/share/doc/orbit" "$root/usr/share/icons/hicolor" "$root/usr/share/polkit-1/actions"

  # Same flags as the Windows and Mac builds (agent/build.sh says why each is there).
  GOOS=linux GOARCH=$arch CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false \
    -ldflags "-w -X main.version=$VERSION" \
    -o "$root/usr/bin/orbit" ./cmd/orbit

  sub "$here/orbit.service" >"$root/usr/lib/systemd/user/orbit.service"
  cp "$here/orbit.desktop" "$here/orbit-dial.desktop" "$root/usr/share/applications/"
  for d in "$icons"/*; do
    mkdir -p "$root/usr/share/icons/hicolor/$(basename "$d")/apps"
    cp "$d/orbit.png" "$root/usr/share/icons/hicolor/$(basename "$d")/apps/orbit.png"
  done
  # The app lock's password unlock (auth_self; applock_linux.go).
  cp "$here/dev.orbit.policy" "$root/usr/share/polkit-1/actions/"
  # Optional, not active: users copy them to /etc/udev/rules.d (see the files).
  cp "$here/60-orbit-uinput.rules" "$here/61-orbit-dictation-keys.rules" "$root/usr/share/orbit/"
  # The speech runtime (Voice, Dictation, meetings): sherpa-onnx's C API and ONNX Runtime for this arch.
  sherpa_onnx_libs "$arch" "$root/usr/lib/orbit/sherpa-onnx"
  sub "$here/copyright" >"$root/usr/share/doc/orbit/copyright"
  # The licences of what the binary contains (MIT, BSD, Apache-2.0, ISC, OFL-1.1 ask for it to go with it). The GPL
  # itself is /usr/share/common-licenses/GPL-3 on Debian and Ubuntu, so no second copy here.
  cp ../THIRD_PARTY_NOTICES.md "$root/usr/share/doc/orbit/"
  changelog | gzip -9n >"$root/usr/share/doc/orbit/changelog.Debian.gz"

  # Modes: dirs and programs 0755, everything else 0644.
  find "$root" -type d -exec chmod 0755 {} +
  find "$root" -type f -exec chmod 0644 {} +
  chmod 0755 "$root/usr/bin/orbit"

  # Installed-Size (KiB): what dpkg-gencontrol counts, one per directory plus each file rounded up.
  size="$(find "$root" -path "$root/DEBIAN" -prune -o \( -type f -printf '%s\n' \) -o \( -type d -printf '1024\n' \) |
    awk '{ s += int(($1 + 1023) / 1024) } END { print s }')"
  control "$arch" "$size" >"$root/DEBIAN/control"
  (cd "$root" && find usr -type f | LC_ALL=C sort | xargs md5sum) >"$root/DEBIAN/md5sums"
  for s in postinst prerm postrm; do
    install -m 0755 "$here/debian/$s" "$root/DEBIAN/$s"
  done
  chmod 0644 "$root/DEBIAN/control" "$root/DEBIAN/md5sums"

  find "$root" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
  out="$DIST/orbit_${DEBVERSION}_$arch.deb"
  rm -f "$out"
  dpkg-deb --root-owner-group -Zxz --build "$root" "$out" >/dev/null
  echo "built $out"
done
