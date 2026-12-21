#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Signs (Developer ID, hardened runtime), optionally notarizes, and repackages Orbit.app as a zip and a dmg. Run it
# on a Mac.
set -euo pipefail

usage() {
  cat <<'USAGE'
usage: agent/mac/sign.sh [options] [Orbithread-mac.zip | Orbithread.dmg | Orbit.app]

Signs Orbit.app with your Developer ID (hardened runtime, agent/mac/Orbit.entitlements) and checks the signature,
then writes Orbithread-mac.zip (ditto) and Orbithread.dmg (hdiutil, UDZO, with an Applications link; the dmg is signed too).
With a notary profile both the app and the dmg are notarized and stapled. Run it on a Mac with Xcode or the
Command Line Tools. The input defaults to dist/Orbithread-mac.zip (built on Linux by agent/build.sh).

options:
  -o FILE         write the zip here (default: Orbithread-mac.zip in the input's folder, replacing a zip input)
  -d FILE         write the dmg here (default: Orbithread.dmg next to the zip, replacing the Linux-built one)
  --no-dmg        make only the zip
  --dmg-only      make only the dmg
  --no-notarize   sign only, even if ORBIT_NOTARY_PROFILE is set
  -h, --help      this help

environment:
  ORBIT_MAC_IDENTITY    signing identity, e.g. "Developer ID Application: Jane Doe (TEAMID1234)"; default: the
                        first "Developer ID Application" identity in your keychain
  ORBIT_NOTARY_PROFILE  notarytool keychain profile; without it the app is signed but not notarized. Create one
                        once with: xcrun notarytool store-credentials orbit-notary --apple-id YOU --team-id TEAMID
USAGE
}

die() { echo "sign.sh: $*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*"; }

here="$(cd "$(dirname "$0")" && pwd)"
entitlements="$here/Orbit.entitlements"
input="" zip="" dmg="" notarize=1 make_zip=1 make_dmg=1
while [ $# -gt 0 ]; do
  case "$1" in
    -h | --help) usage; exit 0 ;;
    -o) [ $# -ge 2 ] || die "-o needs a file name"; zip="$2"; shift 2 ;;
    -d) [ $# -ge 2 ] || die "-d needs a file name"; dmg="$2"; shift 2 ;;
    --no-dmg) make_dmg=0; shift ;;
    --dmg-only) make_zip=0; shift ;;
    --no-notarize) notarize=0; shift ;;
    -*) usage >&2; die "unknown option $1" ;;
    *) [ -z "$input" ] || die "one input only"; input="${1%/}"; shift ;;
  esac
done
[ "$make_zip" = 1 ] || [ "$make_dmg" = 1 ] || die "--no-dmg and --dmg-only together leave nothing to make"
input="${input:-$here/../../dist/Orbithread-mac.zip}"
zip="${zip:-$(dirname "$input")/Orbithread-mac.zip}"
dmg="${dmg:-$(dirname "$zip")/Orbithread.dmg}"
[ -n "${ORBIT_NOTARY_PROFILE:-}" ] || notarize=0

[ "$(uname -s)" = Darwin ] || die "run this on a Mac (codesign, notarytool, ditto and hdiutil are macOS tools)"
for tool in codesign security spctl ditto hdiutil xcrun; do
  command -v "$tool" >/dev/null || die "$tool not found (install the Xcode Command Line Tools: xcode-select --install)"
done
[ -f "$entitlements" ] || die "missing $entitlements"
[ -e "$input" ] || die "$input not found (build it first: ./build.sh, or pass the zip, dmg or .app)"

identity="${ORBIT_MAC_IDENTITY:-}"
if [ -z "$identity" ]; then
  identity="$(security find-identity -v -p codesigning |
    sed -n 's/^.*"\(Developer ID Application: .*\)"$/\1/p' | head -n 1)"
  [ -n "$identity" ] || die "no \"Developer ID Application\" identity in your keychain. Create one at
  developer.apple.com > Certificates (type Developer ID Application), install it, or set ORBIT_MAC_IDENTITY."
fi

work="$(mktemp -d)"
mnt=""
cleanup() {
  [ -z "$mnt" ] || hdiutil detach -quiet "$mnt" || true
  rm -rf "$work"
}
trap cleanup EXIT

# notarize_file FILE: submits FILE (a zip or dmg) to Apple's notary service and waits for the verdict.
notarize_file() {
  local result id
  result="$(xcrun notarytool submit "$1" --keychain-profile "$ORBIT_NOTARY_PROFILE" --wait 2>&1)" || true
  echo "$result"
  if ! echo "$result" | grep -q 'status: Accepted'; then
    id="$(echo "$result" | sed -n 's/^ *id: *//p' | head -n 1)"
    die "notarization of $(basename "$1") failed${id:+; details: xcrun notarytool log $id --keychain-profile \"$ORBIT_NOTARY_PROFILE\"}"
  fi
}

step "Unpacking $input"
case "$input" in
  *.zip) ditto -x -k "$input" "$work" ;;
  *.dmg)
    mnt="$work/mnt"
    mkdir "$mnt"
    hdiutil attach -quiet -nobrowse -readonly -mountpoint "$mnt" "$input"
    ditto "$mnt/Orbit.app" "$work/Orbit.app"
    hdiutil detach -quiet "$mnt"
    mnt=""
    ;;
  *.app) ditto "$input" "$work/Orbit.app" ;;
  *) die "$input: want a .zip, .dmg or .app" ;;
esac
app="$work/Orbit.app"
[ -x "$app/Contents/MacOS/Orbit" ] || die "$input has no Orbit.app/Contents/MacOS/Orbit"
xattr -cr "$app" # drop quarantine and Finder info: codesign refuses "resource fork, Finder information" detritus

step "Signing as: $identity"
codesign --force --deep --options runtime --timestamp --entitlements "$entitlements" --sign "$identity" "$app"

step "Verifying the signature"
codesign --verify --deep --strict --verbose=2 "$app"
codesign --display --verbose=2 "$app" 2>&1 | grep -E '^(Identifier|Authority|TeamIdentifier|Runtime Version|Timestamp)=' || true

if [ "$notarize" = 1 ]; then
  step "Notarizing Orbit.app (profile $ORBIT_NOTARY_PROFILE; this usually takes a few minutes)"
  ditto -c -k --keepParent "$app" "$work/notarize.zip"
  notarize_file "$work/notarize.zip"
  step "Stapling the ticket to Orbit.app"
  xcrun stapler staple "$app"
  xcrun stapler validate "$app"
  step "Gatekeeper check"
  spctl -a -vv -t exec "$app"
else
  step "Gatekeeper check (not notarized: set ORBIT_NOTARY_PROFILE to notarize)"
  spctl -a -vv -t exec "$app" ||
    echo "note: Gatekeeper rejects a Developer ID app until it is notarized; downloads of it won't open without it."
fi

if [ "$make_zip" = 1 ]; then
  step "Zipping $zip"
  rm -f "$zip.tmp"
  ditto -c -k --keepParent "$app" "$zip.tmp"
  mv -f "$zip.tmp" "$zip"
fi

if [ "$make_dmg" = 1 ]; then
  step "Making $dmg"
  stage="$work/dmg"
  mkdir "$stage"
  ditto "$app" "$stage/Orbit.app"
  ln -s /Applications "$stage/Applications"
  rm -f "$work/Orbithread.dmg"
  hdiutil create -quiet -volname Orbithread -srcfolder "$stage" -ov -format UDZO -fs HFS+ "$work/Orbithread.dmg"
  codesign --force --sign "$identity" --timestamp "$work/Orbithread.dmg"
  codesign --verify --verbose=2 "$work/Orbithread.dmg"
  if [ "$notarize" = 1 ]; then
    step "Notarizing Orbithread.dmg"
    notarize_file "$work/Orbithread.dmg"
    xcrun stapler staple "$work/Orbithread.dmg"
    xcrun stapler validate "$work/Orbithread.dmg"
    spctl -a -t open --context context:primary-signature -vv "$work/Orbithread.dmg"
  else
    spctl -a -t open --context context:primary-signature -vv "$work/Orbithread.dmg" ||
      echo "note: Gatekeeper rejects the dmg until it is notarized."
  fi
  mv -f "$work/Orbithread.dmg" "$dmg"
fi

step "Done"
if [ "$make_zip" = 1 ]; then shasum -a 256 "$zip"; fi
if [ "$make_dmg" = 1 ]; then shasum -a 256 "$dmg"; fi
echo "These files changed: update their lines in SHA256SUMS before publishing (cd dist && shasum -a 256 -c SHA256SUMS)."
