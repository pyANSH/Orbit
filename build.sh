#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# One entry point for every Orbit build. `./build.sh help` lists the targets.
#
# `./build.sh release` (also the default with no target) builds everything into dist/: Orbithread.exe (+ arm64),
# Orbithread-mac.zip + Orbithread.dmg, Orbithread-phone.apk, Orbithread-launcher.apk, SHA256SUMS, LICENSE and THIRD_PARTY_NOTICES.md. Optional Authenticode signing of the
# exes: see agent/build.sh (ORBIT_SIGN_CERT/ORBIT_SIGN_PASS). Orbit doesn't update itself: users install each new
# version from the release page (or the Microsoft Store / Google Play). The iPhone app (ios/) builds on a Mac or in
# GitHub Actions (.github/workflows/apple.yml), never in `release`.
set -euo pipefail
cd "$(dirname "$0")"
export VERSION="${VERSION:-$(tr -d '[:space:]' <VERSION)}" # the VERSION file is the one place the current version is written
export ORBIT_URL="${ORBIT_URL:-https://github.com/pyANSH/Orbit}"
GO="${GO:-$(command -v go || echo "$HOME/.local/go/bin/go")}"

usage() {
  cat <<'USAGE'
usage: ./build.sh [target] [--sign] [--skip-tests]

targets (output in dist/):
  mac        Orbit.app for macOS: dist/Orbithread-mac.zip + dist/Orbithread.dmg (universal arm64 + Intel).
             Builds on macOS, Linux or WSL. Unsigned unless --sign.
  ios        Orbithread for iPhone: dist/Orbithread-iOS.ipa. Needs a Mac with Xcode. Unsigned unless --sign.
  ios-sim    Orbithread for the iOS Simulator: dist/Orbithread-iOS-simulator.zip. Needs a Mac with Xcode.
  windows    Orbithread.exe + Orbithread-arm64.exe (and the Mac zip/dmg, which build alongside). Linux/WSL/macOS.
  windows-store
             Microsoft Store packages: dist/Orbithread-<version>-x64.msix, -arm64.msix and Orbithread-<version>.msixbundle,
             unsigned (the Store signs them). Built with -tags store: no self-installer.
             Needs makeappx (Windows SDK; from WSL the Windows one is used). Partner Center identity from
             ORBIT_MSIX_IDENTITY, ORBIT_MSIX_PUBLISHER, ORBIT_MSIX_PUBLISHER_NAME (docs/WINDOWS-STORE.md).
  android    Orbithread-phone.apk, the GitHub build, and Orbithread-launcher.apk (Orbithread Launcher, the optional
             home screen), signed with the same key. Needs the Android SDK / Android Studio.
  android-play
             Orbithread-phone-play.aab, the Google Play bundle. Never part of `release`.
  linux      orbit_<version>_amd64.deb + orbit_<version>_arm64.deb for Ubuntu 22.04/24.04, and
             dist/SHA256SUMS-linux (packaging/linux/README.md). Linux/WSL; needs dpkg-deb. Not in release yet.
  release    (default) everything above except windows-store, android-play, iOS and linux, plus
             SHA256SUMS, LICENSE and THIRD_PARTY_NOTICES.md (attach them to the release too).
  help       this text

options:
  --sign        sign the build. mac: Developer ID + notarization on a Mac (ORBIT_MAC_IDENTITY,
                ORBIT_NOTARY_PROFILE; see agent/mac/sign.sh). ios: ORBIT_IOS_TEAM_ID (see ios/build.sh).
                Without --sign nothing asks for a certificate or key.
  --skip-tests  skip the unit tests (ios runs them by default; other targets don't run tests).

  VERSION=5.0.1 ./build.sh mac      sets the version (default: the one in the VERSION file).

  Android release signing comes from the environment (ORBIT_KEYSTORE, ORBIT_KEYSTORE_PASSWORD, ORBIT_KEY_ALIAS,
  ORBIT_KEY_PASSWORD; ORBIT_PLAY_* for a separate Play upload key), Gradle properties or
  ~/.orbit-signing/keystore.properties (android/build.gradle.kts). Without a key, `android` and `android-play`
  build unsigned (dist/Orbithread-phone-unsigned.apk and dist/Orbithread-launcher-unsigned.apk; the .aab unsigned) and
  `release` stops.
USAGE
}

target="" sign=0 skip_tests=0
for a in "$@"; do
  case "$a" in
    --sign) sign=1 ;;
    --skip-tests | --no-tests) skip_tests=1 ;;
    -h | --help | help) usage; exit 0 ;;
    mac | ios | ios-sim | windows | windows-store | android | android-play | linux | release) target="$a" ;;
    *) echo "unknown argument: $a" >&2; usage >&2; exit 2 ;;
  esac
done
target="${target:-release}"
mkdir -p dist

build_mac() {
  build_dashboard
  GO="$GO" ./agent/mac/build.sh dist
  if [ $sign = 1 ]; then
    [ "$(uname -s)" = Darwin ] || { echo "--sign for mac runs on a Mac (codesign + notarytool)" >&2; exit 1; }
    ./agent/mac/sign.sh dist/Orbithread-mac.zip
  fi
  ls -lh dist/Orbithread-mac.zip dist/Orbithread.dmg
}

build_ios() {
  local args=("$1")
  [ $skip_tests = 1 ] && args+=(--skip-tests)
  if [ $sign = 1 ] && [ -z "${ORBIT_IOS_TEAM_ID:-}" ]; then
    echo "--sign for ios needs ORBIT_IOS_TEAM_ID (your Apple Developer team id); see ios/build.sh --help" >&2
    exit 1
  fi
  [ $sign = 1 ] || unset ORBIT_IOS_TEAM_ID
  ./ios/build.sh "${args[@]}" -o dist
}

# Dashboard (Svelte, agent/web/ui) into agent/web/static (build output, not committed): Node is required.
# agent/build.sh does the same for `windows` (and the Mac files it builds alongside).
build_dashboard() {
  command -v npm >/dev/null || { echo "npm not found: Node.js is needed to build the dashboard (agent/web/ui)" >&2; exit 1; }
  (cd agent/web/ui && npm ci --silent --no-audit --no-fund && npm run build --silent)
}

# Orbit's licence and the third-party notices go with the binaries (the release page carries them; the apps and
# packages also have their own copy).
copy_notices() { cp LICENSE THIRD_PARTY_NOTICES.md dist/; }

# Debian packages (packaging/linux/build-deb.sh), plus AppImages when appimagetool is at hand (APPIMAGETOOL or on
# PATH; packaging/linux/appimage/build-appimage.sh).
build_linux() {
  build_dashboard
  local v="${VERSION//-/\~}" # the Debian version (build-deb.sh)
  local files=("orbit_${v}_amd64.deb" "orbit_${v}_arm64.deb")
  export GO="$GO"
  ./packaging/linux/build-deb.sh dist amd64 arm64
  rm -f "dist/Orbithread-$VERSION-x86_64.AppImage" "dist/Orbithread-$VERSION-aarch64.AppImage"
  if [ -n "${APPIMAGETOOL:-}" ] || command -v appimagetool >/dev/null; then
    ./packaging/linux/appimage/build-appimage.sh dist amd64 arm64
    files+=("Orbithread-$VERSION-x86_64.AppImage" "Orbithread-$VERSION-aarch64.AppImage")
  else
    echo "AppImage: skipped (set APPIMAGETOOL; see packaging/linux/README.md)"
  fi
  copy_notices
  (cd dist && sha256sum "${files[@]}" >SHA256SUMS-linux)
  (cd dist && ls -lh "${files[@]}")
  cat dist/SHA256SUMS-linux
}

# The phone app and Orbit Launcher, one Gradle run and one key: the launcher reads its deck from the app only when
# both carry the same signature (docs/PROTOCOL.md 56), so they are never signed apart.
build_android() {
  (cd android && ./gradlew -q -PorbitVersion="$VERSION" :app:assembleGithubRelease :launcher:assembleRelease)
  local app=android/app/build/outputs/apk/github/release/app-github-release
  local launcher=android/launcher/build/outputs/apk/release/launcher-release
  rm -f dist/Orbithread-phone-unsigned.apk dist/Orbithread-launcher-unsigned.apk
  if [ -f "$app.apk" ] && [ -f "$launcher.apk" ]; then
    cp "$app.apk" dist/Orbithread-phone.apk
    cp "$launcher.apk" dist/Orbithread-launcher.apk
    ls -lh dist/Orbithread-phone.apk dist/Orbithread-launcher.apk
  elif [ "$target" = release ]; then
    echo "no Android release key: set ORBIT_KEYSTORE… or ~/.orbit-signing/keystore.properties (./build.sh help)" >&2
    exit 1
  else
    cp "$app-unsigned.apk" dist/Orbithread-phone-unsigned.apk
    cp "$launcher-unsigned.apk" dist/Orbithread-launcher-unsigned.apk
    echo "unsigned (no release key): sign both with one key before installing or publishing" >&2
    ls -lh dist/Orbithread-phone-unsigned.apk dist/Orbithread-launcher-unsigned.apk
  fi
}

# Google Play bundle: the play flavor. Play re-signs it with the app
# signing key; the upload key comes from ORBIT_PLAY_* (or the GitHub key). Unsigned without a key.
build_android_play() {
  (cd android && ./gradlew -q -PorbitVersion="$VERSION" :app:bundlePlayRelease)
  cp android/app/build/outputs/bundle/playRelease/app-play-release.aab dist/Orbithread-phone-play.aab
  ls -lh dist/Orbithread-phone-play.aab
}

case "$target" in
  mac) build_mac; exit 0 ;;
  ios) build_ios ipa; exit 0 ;;
  ios-sim) build_ios sim; exit 0 ;;
  windows) ./agent/build.sh; exit 0 ;;
  windows-store) GO="$GO" ./packaging/windows/msix/build.sh dist; exit 0 ;;
  android) build_android; exit 0 ;;
  linux) build_linux; exit 0 ;;
  android-play) build_android_play; exit 0 ;;
esac

# release (Windows, Mac, Android; the Linux packages build with `./build.sh linux` and can join here later, with their
# files added to SHA256SUMS)
./agent/build.sh
build_android
copy_notices
# Published hashes of everything in the release (docs/TRANSPARENCY.md: how to verify a download).
(cd dist && sha256sum Orbithread.exe Orbithread-arm64.exe Orbithread-mac.zip Orbithread.dmg Orbithread-phone.apk Orbithread-launcher.apk >SHA256SUMS)
ls -lh dist
cat dist/SHA256SUMS
