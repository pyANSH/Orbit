#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Builds Orbit's Microsoft Store packages (docs/WINDOWS-STORE.md) into <out> (default dist/):
#   Orbit-<version>-x64.msix, Orbit-<version>-arm64.msix and Orbit-<version>.msixbundle (both, for Partner Center)
# Unsigned: the Store signs what it publishes. To sideload a test build, sign it with a certificate whose subject
# equals ORBIT_MSIX_PUBLISHER (signtool sign /fd SHA256 /a /f test.pfx …) and trust that certificate first.
#
# Orbit.exe is built with -tags store (orbit/internal/channel): no self-installer, no self-update, no update
# serving, autostart through the package's StartupTask, firewall rules from the manifest. No update key is linked.
#
# Partner Center → your app → Product identity gives the three identity values; until they are set the package
# carries obvious placeholders, which the Store rejects:
#   ORBIT_MSIX_IDENTITY        Package/Identity/Name            e.g. 12345Publisher.Orbit
#   ORBIT_MSIX_PUBLISHER       Package/Identity/Publisher       e.g. CN=01234567-89AB-CDEF-0123-456789ABCDEF
#   ORBIT_MSIX_PUBLISHER_NAME  Package/Properties/PublisherDisplayName
# VERSION (default: the repo's VERSION file) becomes a.b.c.0 (the Store reserves the fourth field).
#
# Needs Go, go-winres and the Windows SDK's makeappx.exe + makepri.exe: on Windows (Git Bash) or from WSL, where
# the newest "C:\Program Files (x86)\Windows Kits\10\bin\<ver>\x64" is found (or set MAKEAPPX / MAKEPRI).
# makeappx validates the manifest against the schema while packing.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../../.." && pwd)"
out="${1:-$root/dist}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
VERSION="${VERSION:-$(tr -d '[:space:]' <"$root/VERSION")}"
ORBIT_URL="${ORBIT_URL:-https://github.com/pyANSH/Orbit}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"
WINRES="${WINRES:-$(command -v go-winres || echo "$HOME/.local/go-tools/go-winres")}"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1767225600}"

IDENTITY="${ORBIT_MSIX_IDENTITY:-OrbitDev.Orbit}"
PUBLISHER="${ORBIT_MSIX_PUBLISHER:-CN=Orbit Development Placeholder}"
PUBLISHER_NAME="${ORBIT_MSIX_PUBLISHER_NAME:-Orbithread (unregistered publisher)}"
if [ -z "${ORBIT_MSIX_IDENTITY:-}" ] || [ -z "${ORBIT_MSIX_PUBLISHER:-}" ] || [ -z "${ORBIT_MSIX_PUBLISHER_NAME:-}" ]; then
  echo "msix: placeholder identity (set ORBIT_MSIX_IDENTITY, ORBIT_MSIX_PUBLISHER, ORBIT_MSIX_PUBLISHER_NAME from Partner Center for a Store upload)" >&2
fi

# a.b.c → a.b.c.0; the Store needs four numeric fields with the last one 0.
num="${VERSION%%[-+]*}"
IFS=. read -r -a f <<<"$num"
while [ "${#f[@]}" -lt 4 ]; do f+=(0); done
for x in "${f[@]}"; do [[ "$x" =~ ^[0-9]+$ ]] || { echo "msix: VERSION $VERSION isn't numeric" >&2; exit 2; }; done
if [ "${#f[@]}" -ne 4 ] || [ "${f[3]}" != 0 ]; then
  echo "msix: VERSION $VERSION: the package version is a.b.c.0 (the Store reserves the fourth field)" >&2
  exit 2
fi
PKGVER="${f[0]}.${f[1]}.${f[2]}.0"

# Windows SDK tools.
sdk_tool() { # sdk_tool <name.exe>: newest x64 copy in the Windows Kits, from Windows or WSL
  local base
  for base in "/mnt/c/Program Files (x86)/Windows Kits/10/bin" "/c/Program Files (x86)/Windows Kits/10/bin"; do
    [ -d "$base" ] || continue
    ls -d "$base"/10.*/x64/"$1" 2>/dev/null | sort -V | tail -1 && return 0
  done
  command -v "$1" || command -v "${1%.exe}" || true
}
MAKEAPPX="${MAKEAPPX:-$(sdk_tool makeappx.exe)}"
MAKEPRI="${MAKEPRI:-$(sdk_tool makepri.exe)}"
if [ -z "$MAKEAPPX" ] || [ -z "$MAKEPRI" ]; then
  echo "msix: makeappx.exe / makepri.exe not found: install the Windows SDK (or set MAKEAPPX and MAKEPRI)" >&2
  exit 1
fi
# The Windows tools take Windows paths, and from WSL work best on a Windows drive.
winpath() { if command -v wslpath >/dev/null; then wslpath -w "$1"; elif command -v cygpath >/dev/null; then cygpath -w "$1"; else echo "$1"; fi; }
if command -v wslpath >/dev/null && [ -d /mnt/c/Users/Public ]; then
  stage="$(mktemp -d /mnt/c/Users/Public/orbit-msix.XXXXXX)"
else
  stage="$(mktemp -d)"
fi
res="$(mktemp -d)"
trap 'rm -rf "$stage" "$res"' EXIT

# The exe's icon, version resource and application manifest (as for Orbit.exe).
VERSION="$VERSION" ORBIT_URL="$ORBIT_URL" WINRES="$WINRES" "$root/agent/winres.sh" "$res"

xml() { local s="$1"; s="${s//&/&amp;}"; s="${s//</&lt;}"; s="${s//>/&gt;}"; s="${s//\"/&quot;}"; printf '%s' "$s"; }
sedrepl() { printf '%s' "$1" | sed -e 's/[\/&|\\]/\\&/g'; }

"$MAKEPRI" createconfig /cf "$(winpath "$stage/priconfig.xml")" /dq en-US /pv 10.0.0 /o >/dev/null

msixes=()
for arch in amd64 arm64; do
  march=x64
  [ "$arch" = arm64 ] && march=arm64
  layout="$stage/layout-$march"
  mkdir -p "$layout"
  (cd "$root/agent" && GOOS=windows GOARCH=$arch CGO_ENABLED=0 "$GO" build -tags store -trimpath -buildvcs=false \
    -ldflags "-w -H windowsgui -X main.version=$VERSION" -o "$layout/Orbit.exe" ./cmd/orbit)
  # Guard: a Store package must only ever hold the store build.
  "$GO" version -m "$layout/Orbit.exe" | grep -q -- '-tags=store' || { echo "msix: Orbit.exe isn't a -tags store build" >&2; exit 1; }
  # Puts the taskbar back when the package is removed while the glass shell is on (docs/SHELL.md; the shell is x64 only).
  if [ "$arch" = amd64 ]; then
    (cd "$root/agent" && GOOS=windows GOARCH=$arch CGO_ENABLED=0 "$GO" build -tags store -trimpath -buildvcs=false \
      -ldflags "-w -H windowsgui" -o "$layout/OrbitGuard.exe" ./cmd/orbit-guard)
  fi
  cp -r "$here/Assets" "$layout/Assets"
  sed -e "s|@IDENTITY@|$(sedrepl "$(xml "$IDENTITY")")|g" \
    -e "s|@PUBLISHER@|$(sedrepl "$(xml "$PUBLISHER")")|g" \
    -e "s|@PUBLISHER_NAME@|$(sedrepl "$(xml "$PUBLISHER_NAME")")|g" \
    -e "s|@VERSION@|$PKGVER|g" -e "s|@ARCH@|$march|g" \
    "$here/AppxManifest.xml.in" >"$layout/AppxManifest.xml"
  if grep -q '@[A-Z_]*@' "$layout/AppxManifest.xml"; then echo "msix: unfilled placeholder in the manifest" >&2; exit 1; fi
  # resources.pri: lets Windows pick the scale-/targetsize- variants of the logos.
  "$MAKEPRI" new /pr "$(winpath "$layout")" /cf "$(winpath "$stage/priconfig.xml")" \
    /mn "$(winpath "$layout/AppxManifest.xml")" /of "$(winpath "$layout/resources.pri")" /o >/dev/null
  name="Orbithread-$VERSION-$march.msix"
  mkdir -p "$stage/msix"
  "$MAKEAPPX" pack /d "$(winpath "$layout")" /p "$(winpath "$stage/msix/$name")" /o
  msixes+=("$name")
done

bundle="Orbithread-$VERSION.msixbundle"
"$MAKEAPPX" bundle /d "$(winpath "$stage/msix")" /p "$(winpath "$stage/$bundle")" /bv "$PKGVER" /o
for m in "${msixes[@]}"; do cp "$stage/msix/$m" "$out/$m"; done
cp "$stage/$bundle" "$out/$bundle"
(cd "$out" && ls -lh "${msixes[@]}" "$bundle" && sha256sum "${msixes[@]}" "$bundle")
