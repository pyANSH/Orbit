#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Builds the sandboxed Mac App Store / TestFlight variant of Orbit.app and, with `upload`, sends it to App Store
# Connect. Run on a Mac with Xcode, signed in to your team (Xcode → Settings → Accounts).
#
# It differs from the Developer ID build (agent/mac/build.sh, agent/mac/sign.sh):
#   - built with -tags store and run in the App Sandbox (Orbit.entitlements here), so it never copies itself to
#     /Applications, and everything it writes lives in its container;
#   - your own bundle id (the App Store never takes dev.orbit.mac from another team), a numeric build number;
#   - signed and packaged by Xcode for the App Store (xcodebuild -exportArchive), not with Developer ID.
#
# LICENSE-APPSTORE.md's App Store permission covers this build: you may give it to outside testers and publish it.
# A fork needs its own name and logo (TRADEMARK.md).
set -euo pipefail

usage() {
  cat <<'USAGE'
usage: packaging/mac/store/build.sh [app | pkg | upload] [-o DIR]

  app     (default) build DIR/Orbithread-mac-store/Orbit.app, sandboxed and signed ad hoc, to try on this Mac:
          open it with  open DIR/Orbithread-mac-store/Orbit.app
  pkg     build, sign for the App Store and write DIR/Orbithread-mac-store.pkg (nothing is uploaded)
  upload  build, sign for the App Store and upload to App Store Connect (TestFlight)

  -o DIR  output folder (default: dist/ at the repo root)

environment:
  ORBIT_MAC_STORE_BUNDLE_ID  bundle id registered to your team, e.g. com.example.orbit (required)
  ORBIT_MAC_TEAM_ID          Apple Developer team id (required for pkg and upload)
  VERSION                    app version (default: the repo's VERSION file)
  ORBIT_MAC_STORE_BUILD      build number (default: from the version, 5.0.1 -> 50001); App Store Connect takes
                             each build number once per version
USAGE
}

die() { echo "mac/store/build.sh: $*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*"; }

mode=app out=""
while [ $# -gt 0 ]; do
  case "$1" in
    app | pkg | upload) mode="$1"; shift ;;
    -o) [ $# -ge 2 ] || die "-o needs a folder"; out="$2"; shift 2 ;;
    -h | --help | help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done

[ "$(uname -s)" = Darwin ] || die "the App Store build is made on a Mac (codesign, xcodebuild)"
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../../.." && pwd)"
out="${out:-$root/dist}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
bundle="${ORBIT_MAC_STORE_BUNDLE_ID:-}"
[ -n "$bundle" ] || die "set ORBIT_MAC_STORE_BUNDLE_ID to a bundle id registered to your team"
team="${ORBIT_MAC_TEAM_ID:-}"
[ "$mode" = app ] || [ -n "$team" ] || die "set ORBIT_MAC_TEAM_ID (your Apple Developer team id)"
VERSION="${VERSION:-$(tr -d '[:space:]' <"$root/VERSION")}"
IFS=. read -r ma mi pa <<<"${VERSION%%-*}"
build="${ORBIT_MAC_STORE_BUILD:-$((10#$ma * 10000 + 10#${mi:-0} * 100 + 10#${pa:-0}))}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1767225600}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

step "Building Orbit.app $VERSION ($build) as $bundle"
cd "$root/agent"
for arch in arm64 amd64; do
  GOOS=darwin GOARCH=$arch CGO_ENABLED=0 "$GO" build -tags store -trimpath -buildvcs=false \
    -ldflags "-w -X main.version=$VERSION" -o "$work/orbit-$arch" ./cmd/orbit
done
ORBIT_URL="${ORBIT_URL:-}" env -u GOOS -u GOARCH "$GO" run ./cmd/orbit-release macapp \
  "$work/orbit-arm64" "$work/orbit-amd64" "$VERSION" "$work/app.zip"
unzip -q "$work/app.zip" -d "$work"
app="$work/Orbit.app"
plist="$app/Contents/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier $bundle" -c "Set :CFBundleVersion $build" \
  -c "Add :ITSAppUsesNonExemptEncryption bool false" "$plist"
plutil -lint "$plist" >/dev/null

if [ "$mode" = app ]; then
  # Ad hoc, sandbox entitlements only: com.apple.application-identifier needs a provisioning profile to launch.
  codesign --force --sign - --options runtime --entitlements "$here/Orbit.entitlements" "$app"
  codesign --verify --strict "$app"
  rm -rf "$out/Orbithread-mac-store"
  mkdir -p "$out/Orbithread-mac-store"
  ditto "$app" "$out/Orbithread-mac-store/Orbit.app"
  echo "Wrote $out/Orbithread-mac-store/Orbit.app (sandboxed, ad hoc): open it to try it on this Mac"
  exit 0
fi

# An .xcarchive around the app lets Xcode do what it does for an Xcode project: make the App Store certificates
# and provisioning profile for the team (-allowProvisioningUpdates), re-sign, build the installer package and
# upload it with the account Xcode is signed in to.
step "Signing for team $team"
identity="$(security find-identity -v -p codesigning | sed -n 's/.*"\(Apple Development: [^"]*\)".*/\1/p' | while read -r id; do
  ou="$(security find-certificate -c "$id" -p | openssl x509 -noout -subject 2>/dev/null | sed -n 's/.*OU *= *\([A-Z0-9]*\).*/\1/p')"
  [ "$ou" = "$team" ] && { echo "$id"; break; }
done)"
[ -n "$identity" ] || die "no Apple Development certificate for team $team in the keychain (Xcode → Settings → Accounts → Manage Certificates)"
ent="$work/store.entitlements"
cp "$here/Orbit.entitlements" "$ent"
/usr/libexec/PlistBuddy -c "Add :com.apple.application-identifier string $team.$bundle" \
  -c "Add :com.apple.developer.team-identifier string $team" "$ent"
codesign --force --sign "$identity" --options runtime --entitlements "$ent" "$app"

archive="$work/Orbit.xcarchive"
mkdir -p "$archive/Products/Applications"
ditto "$app" "$archive/Products/Applications/Orbit.app"
cat >"$archive/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>ApplicationProperties</key>
  <dict>
    <key>ApplicationPath</key><string>Applications/Orbit.app</string>
    <key>Architectures</key><array><string>arm64</string><string>x86_64</string></array>
    <key>CFBundleIdentifier</key><string>$bundle</string>
    <key>CFBundleShortVersionString</key><string>${VERSION%%-*}</string>
    <key>CFBundleVersion</key><string>$build</string>
    <key>SigningIdentity</key><string>$identity</string>
    <key>Team</key><string>$team</string>
  </dict>
  <key>ArchiveVersion</key><integer>2</integer>
  <key>CreationDate</key><date>$(date -u +%Y-%m-%dT%H:%M:%SZ)</date>
  <key>Name</key><string>Orbit</string>
  <key>SchemeName</key><string>Orbit</string>
</dict></plist>
PLIST

dest=export
[ "$mode" = upload ] && dest=upload
cat >"$work/ExportOptions.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>method</key><string>app-store-connect</string>
  <key>teamID</key><string>$team</string>
  <key>signingStyle</key><string>automatic</string>
  <key>destination</key><string>$dest</string>
</dict></plist>
PLIST
step "Exporting for the App Store ($dest)"
xcodebuild -exportArchive -archivePath "$archive" -exportPath "$work/export" \
  -exportOptionsPlist "$work/ExportOptions.plist" -allowProvisioningUpdates
if [ "$dest" = upload ]; then
  echo "Uploaded to App Store Connect: it shows up in TestFlight (macOS) after processing."
else
  cp "$work/export/"*.pkg "$out/Orbithread-mac-store.pkg"
  echo "Wrote $out/Orbithread-mac-store.pkg (signed for the App Store, team $team)"
fi
