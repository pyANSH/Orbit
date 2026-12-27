#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Builds the Orbit iPhone app. Run on a Mac with Xcode 26 or newer (XcodeGen is installed with Homebrew if missing).
set -euo pipefail

usage() {
  cat <<'USAGE'
usage: ios/build.sh [ipa | sim | test | project] [--skip-tests] [-o DIR]

  ipa       (default) build for iPhone into DIR/Orbithread-iOS.ipa. Unsigned unless ORBIT_IOS_TEAM_ID is set
            (unsigned: install it with a sideloading tool such as AltStore or Sideloadly, which re-signs it).
  sim       build for the iOS Simulator into DIR/Orbithread-iOS-simulator.zip (drag Orbit.app onto a Simulator).
  test      run the unit tests on an iPhone Simulator.
  project   only generate ios/Orbit.xcodeproj (then open it in Xcode).

  --skip-tests  don't run the unit tests before ipa/sim (they run by default)
  -o DIR        output folder (default: dist/ at the repo root)

environment (all optional; nothing is needed for an unsigned build):
  VERSION                 app version, e.g. 5.0.1 (default: the one in the repo's VERSION file)
  ORBIT_IOS_TEAM_ID       Apple Developer team id: sign with automatic signing for this team
  ORBIT_IOS_BUNDLE_ID     bundle id to sign as (default dev.orbit.ios; must be unique to your team). The widgets
                          and the share extension get <id>.widgets and <id>.share, the app group group.<id>
  ORBIT_IOS_EXPORT        export method: development (default) | release-testing (ad hoc) | app-store-connect
  ORBIT_IOS_UPLOAD=1      with app-store-connect: upload to App Store Connect / TestFlight
  ORBIT_IOS_PUSH=1        build with iPhone push and agent calls (project-push.yml). The team needs a paid Apple
                          Developer membership; push stays off in the app until its user turns it on
  ORBIT_IOS_BUILD         a number that grows with every upload of the same version (default: the GitHub Actions run,
                          or the time of a build that uploads)
  ASC_KEY_ID, ASC_ISSUER_ID, ASC_KEY_PATH
                          App Store Connect API key (.p8): lets xcodebuild create certificates and profiles
                          without a logged-in Xcode account (CI)
USAGE
}

die() { echo "ios/build.sh: $*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*"; }

mode=ipa tests=1 out=""
while [ $# -gt 0 ]; do
  case "$1" in
    ipa | sim | test | project) mode="$1"; shift ;;
    --skip-tests | --no-tests) tests=0; shift ;;
    -o) [ $# -ge 2 ] || die "-o needs a folder"; out="$2"; shift 2 ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done

[ "$(uname -s)" = Darwin ] || die "the iPhone app builds on a Mac (Xcode). On Windows/Linux use the GitHub Actions build: see README."
command -v xcodebuild >/dev/null || die "Xcode not found: install it from the App Store, then run: sudo xcode-select -s /Applications/Xcode.app"

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/.." && pwd)"
out="${out:-$root/dist}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
cd "$here"

if ! command -v xcodegen >/dev/null; then
  command -v brew >/dev/null || die "xcodegen not found and Homebrew isn't installed: https://brew.sh, then: brew install xcodegen"
  step "Installing XcodeGen (brew install xcodegen)"
  brew install xcodegen
fi
step "Generating Orbit.xcodeproj"
spec=project.yml
if [ "${ORBIT_IOS_PUSH:-0}" = 1 ]; then
  [ "$mode" != ipa ] || [ -n "${ORBIT_IOS_TEAM_ID:-}" ] || die "ORBIT_IOS_PUSH=1 needs ORBIT_IOS_TEAM_ID: Apple allows push only in an app signed by a paid team"
  spec=project-push.yml
fi
xcodegen generate --quiet --spec "$spec"
bundle="${ORBIT_IOS_BUNDLE_ID:-dev.orbit.ios}"
if [ -n "${ORBIT_IOS_TEAM_ID:-}" ]; then
  # Xcode's automatic signing registers the App Group only when it can read it, the ids and the team from the project
  # itself: with $(ORBIT_BUNDLE_ID) in them, a team new to the app gets profiles without the group and the build fails.
  # These files are generated (ios/.gitignore), so the values go straight into them.
  [[ "$bundle" =~ ^[A-Za-z0-9.-]+$ ]] || die "ORBIT_IOS_BUNDLE_ID may have only letters, digits, dots and hyphens"
  [[ "$ORBIT_IOS_TEAM_ID" =~ ^[A-Z0-9]+$ ]] || die "ORBIT_IOS_TEAM_ID is the 10-character team id"
  sed -i '' -e "s/\$(ORBIT_BUNDLE_ID)/$bundle/g" -e "s/ORBIT_BUNDLE_ID = [^;]*;/ORBIT_BUNDLE_ID = \"$bundle\";/" \
    -e "s/DEVELOPMENT_TEAM = [^;]*;/DEVELOPMENT_TEAM = $ORBIT_IOS_TEAM_ID;/" \
    Orbit.xcodeproj/project.pbxproj Orbit*/Info.plist Orbit*/*.entitlements
fi
[ "$mode" = project ] && { echo "Open ios/Orbit.xcodeproj in Xcode."; exit 0; }

build="$here/build"
rm -rf "$build"
VERSION="${VERSION:-$(tr -d '[:space:]' <"$here/../VERSION")}"
IFS=. read -r ma mi pa <<<"$VERSION"
number="$((10#$ma * 10000 + 10#${mi:-0} * 100 + 10#${pa:-0}))"
# App Store Connect takes each build number once: 50107.<run> or 50107.<time>.
again="${ORBIT_IOS_BUILD:-${GITHUB_RUN_NUMBER:+$GITHUB_RUN_NUMBER${GITHUB_RUN_ATTEMPT:+.$GITHUB_RUN_ATTEMPT}}}"
[ -n "$again" ] || [ "${ORBIT_IOS_UPLOAD:-0}" != 1 ] || again="$(date -u +%y%m%d%H%M)"
[[ "$again" =~ ^([0-9]+(\.[0-9]+)?)?$ ]] || die "ORBIT_IOS_BUILD must be a number"
vers=(MARKETING_VERSION="$VERSION" CURRENT_PROJECT_VERSION="$number${again:+.$again}")
xb() { xcodebuild -project Orbit.xcodeproj -scheme Orbit "$@" | { command -v xcbeautify >/dev/null && xcbeautify || cat; }; }
set -o pipefail

run_tests() {
  local sim
  sim="$(xcrun simctl list devices available | grep -m1 -E '^\s+iPhone' | grep -oE '[0-9A-F]{8}-([0-9A-F]{4}-){3}[0-9A-F]{12}' || true)"
  [ -n "$sim" ] || die "no iPhone Simulator installed (Xcode → Settings → Components)"
  step "Unit tests (Simulator $sim)"
  xb -destination "id=$sim" -derivedDataPath "$build/dd" CODE_SIGNING_ALLOWED=NO test
}

case "$mode" in
  test) run_tests; exit 0 ;;
  sim)
    [ $tests = 1 ] && run_tests
    step "Building for the iOS Simulator"
    xb -configuration Release -destination 'generic/platform=iOS Simulator' -derivedDataPath "$build/dd" \
      CODE_SIGNING_ALLOWED=NO ${vers[@]+"${vers[@]}"} build
    (cd "$build/dd/Build/Products/Release-iphonesimulator" && ditto -c -k --keepParent Orbit.app "$out/Orbithread-iOS-simulator.zip")
    echo "Wrote $out/Orbithread-iOS-simulator.zip"
    exit 0 ;;
esac

[ $tests = 1 ] && run_tests
if [ -z "${ORBIT_IOS_TEAM_ID:-}" ]; then
  step "Building for iPhone (unsigned)"
  xb -configuration Release -destination 'generic/platform=iOS' -derivedDataPath "$build/dd" \
    CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY="" ${vers[@]+"${vers[@]}"} build
  mkdir -p "$build/ipa/Payload"
  cp -R "$build/dd/Build/Products/Release-iphoneos/Orbit.app" "$build/ipa/Payload/"
  (cd "$build/ipa" && rm -f "$out/Orbithread-iOS.ipa" && zip -qry "$out/Orbithread-iOS.ipa" Payload)
  echo "Wrote $out/Orbithread-iOS.ipa (unsigned: a sideloading tool signs it with your Apple ID when it installs it)"
  exit 0
fi

step "Archiving for team $ORBIT_IOS_TEAM_ID"
auth=()
if [ -n "${ASC_KEY_ID:-}" ]; then
  auth=(-authenticationKeyID "$ASC_KEY_ID" -authenticationKeyIssuerID "$ASC_ISSUER_ID" -authenticationKeyPath "$ASC_KEY_PATH")
fi
xb -configuration Release -destination 'generic/platform=iOS' -archivePath "$build/Orbit.xcarchive" \
  -allowProvisioningUpdates ${auth[@]+"${auth[@]}"} \
  ${vers[@]+"${vers[@]}"} archive

method="${ORBIT_IOS_EXPORT:-development}"
dest=export
[ "$method" = app-store-connect ] && [ "${ORBIT_IOS_UPLOAD:-0}" = 1 ] && dest=upload
cat >"$build/ExportOptions.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>method</key><string>$method</string>
  <key>teamID</key><string>$ORBIT_IOS_TEAM_ID</string>
  <key>signingStyle</key><string>automatic</string>
  <key>destination</key><string>$dest</string>
</dict></plist>
PLIST
step "Exporting ($method, $dest)"
xcodebuild -exportArchive -archivePath "$build/Orbit.xcarchive" -exportPath "$build/export" \
  -exportOptionsPlist "$build/ExportOptions.plist" -allowProvisioningUpdates ${auth[@]+"${auth[@]}"}
if [ "$dest" = upload ]; then
  echo "Uploaded to App Store Connect: it shows up in TestFlight after processing."
else
  cp "$build/export/"*.ipa "$out/Orbithread-iOS.ipa"
  echo "Wrote $out/Orbithread-iOS.ipa (signed for team $ORBIT_IOS_TEAM_ID, $method)"
fi
