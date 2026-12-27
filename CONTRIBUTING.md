# Contributing to Orbithread

Thanks for helping. Bug reports, fixes, docs and translations are all welcome. Security problems go through a
private advisory, never a public issue: see [SECURITY.md](SECURITY.md).

Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md). Who decides what, and how:
[GOVERNANCE.md](GOVERNANCE.md). A question rather than a change: [SUPPORT.md](SUPPORT.md).

By contributing you agree that your contribution is licensed under the project's license, the GNU General Public
License v3.0 or later ([LICENSE](LICENSE)), with the additional terms in [NOTICE.md](NOTICE.md) (credit to Orbithread's
authors stays in every copy and fork). Add your GitHub username to [AUTHORS.md](AUTHORS.md) in your first pull
request. No CLA and no `Signed-off-by` line are required.
Contributions to `ios/`, `agent/` and `packaging/mac/` are also accepted under the additional permission in
[LICENSE-APPSTORE.md](LICENSE-APPSTORE.md), so the iPhone and Mac apps can be in Apple's App Store and TestFlight.

## The repository

| Folder | What |
|---|---|
| `agent/` | The desktop agent (Go): Windows, macOS and Linux. `cmd/orbit` is the app, `internal/` the packages, `internal/platform` the per-OS code (`*_windows.go`, `*_darwin.go`, `*_linux.go`) |
| `agent/web/ui/` | The dashboard (Svelte + TypeScript, built with Vite into `agent/web/static/`, which is build output (not committed) embedded in the binary) |
| `android/` | The Android app (Kotlin, Jetpack Compose): `app/` and the `shared/` library |
| `ios/` | The experimental iPhone app (SwiftUI, XcodeGen) |
| `packaging/` | Linux `.deb` / AppImage, the Microsoft Store MSIX and the sandboxed Mac App Store / TestFlight build |
| `docs/` | Protocol, design and user docs. [PROTOCOL.md](docs/PROTOCOL.md) is the wire protocol every client follows |

## Building

Everything builds with `./build.sh <target>` from the repository root into `dist/`; `./build.sh help` lists the
targets. Prerequisites and details per platform: [docs/BUILDING.md](docs/BUILDING.md).

| Platform | Command | Needs |
|---|---|---|
| Windows (`Orbithread.exe`, `Orbithread-arm64.exe`) | `./build.sh windows` | Go (version in `agent/go.mod`), `go-winres`; builds on Linux, WSL or macOS |
| Microsoft Store (MSIX) | `./build.sh windows-store` | + Windows SDK; see [docs/WINDOWS-STORE.md](docs/WINDOWS-STORE.md) |
| macOS (`Orbithread.dmg`, `Orbithread-mac.zip`) | `./build.sh mac` | Go; on Linux also `genisoimage`, `unzip` |
| Linux (`.deb`, AppImage) | `./build.sh linux` | Go, `dpkg-deb`; see [packaging/linux/README.md](packaging/linux/README.md) |
| Android (`Orbithread-phone.apk`, GitHub flavor, and `Orbithread-launcher.apk`) | `./build.sh android` | JDK 17, Android SDK |
| Android (Play bundle) | `./build.sh android-play` | JDK 17, Android SDK |
| iPhone | `./build.sh ios` or `ios-sim` | a Mac with Xcode 26.1+ |

The dashboard: `cd agent/web/ui && npm ci && npm run build` writes `agent/web/static/` (git-ignored; `build.sh`
builds it for you). Without it the agent still compiles and shows a "dashboard missing" page. `npm run dev` serves it with mock data.

To try the agent with demo data and without touching your machine (WSL, CI, any OS):
`cd agent && go run ./cmd/orbit --headless --demo --dry-run --config /tmp/orbit-demo/config.json` (the `Procfile`
entry). `--dry-run` logs actions instead of running them.

## Tests

Run the tests for what you touched before opening a pull request. CI runs the first three on every pull request
(`.github/workflows/tests.yml`).

```sh
cd agent && go test ./...                      # Go agent
cd agent/web/ui && npm ci && npx vitest run    # dashboard
cd android && ./gradlew :shared:testDebugUnitTest :app:testGithubDebugUnitTest   # Android
ios/build.sh test                              # iPhone app (on a Mac)
```

Also useful: `cd agent && go vet ./...` and `GOOS=windows go vet ./...` / `GOOS=darwin go vet ./...` when you change
platform code, and `cd agent/web/ui && npm run check` (svelte-check).

## Pull requests

- One change per pull request, with a short description of what and why. Link the issue if there is one.
- Keep the style of the code around you. Go: `gofmt`. Comments say why, not what.
- New files start with `// SPDX-License-Identifier: GPL-3.0-or-later` (or the comment syntax of that language).
- A change to the protocol updates [docs/PROTOCOL.md](docs/PROTOCOL.md) in the same pull request.
- Behaviour that differs between this PC's system and a paired device's (Mac ↔ Windows, Windows ↔ Android, …) goes
  through `agent/internal/compat`, one file per pair; see [docs/COMPAT.md](docs/COMPAT.md).
- Anything Orbithread changes on a user's computer (files, registry, firewall, autostart, permissions) must be listed in
  [docs/TRANSPARENCY.md](docs/TRANSPARENCY.md).
- A change to what Orbithread keeps or sends updates [PRIVACY.md](PRIVACY.md) and, where it applies,
  [docs/DATA-DELETION.md](docs/DATA-DELETION.md), the Play Data safety notes in
  [docs/PLAY_DECLARATION.md](docs/PLAY_DECLARATION.md) and Apple's answers in [docs/APP_PRIVACY.md](docs/APP_PRIVACY.md).
- A new dependency must be GPL-3.0-compatible; add it to [docs/DEPENDENCY_LICENSES.md](docs/DEPENDENCY_LICENSES.md)
  (and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for the desktop agent). The agent embeds a copy of
  `THIRD_PARTY_NOTICES.md` and `LICENSE` (Settings → About → Open-source licences): after changing either, run
  `cp THIRD_PARTY_NOTICES.md LICENSE agent/internal/notices/` (a Go test fails until you do). The Android app picks
  them up at build time.
- Never commit keys, keystores, certificates, passwords or `.env` files.

## Signing your own builds

Building a fork, or your own release of Orbithread to install on your devices? Use your own keys: the official signing
keys are never in this repository. Without any key the build still works, unsigned. If you distribute a modified
version, also rename it ([TRADEMARK.md](TRADEMARK.md)).

### 1. Windows Authenticode (optional)

`ORBIT_SIGN_CERT` (path to a `.pfx`/`.p12`) or `ORBIT_SIGN_CERT_BASE64` (the `.pfx` as base64, for CI), plus
`ORBIT_SIGN_PASS`, and `osslsigncode` on PATH. Without them the exes are unsigned (SmartScreen warns). The Microsoft
Store package is signed by the Store; set `ORBIT_MSIX_IDENTITY`, `ORBIT_MSIX_PUBLISHER` and
`ORBIT_MSIX_PUBLISHER_NAME` from your own Partner Center account ([docs/WINDOWS-STORE.md](docs/WINDOWS-STORE.md)).

### 2. Android keystore

Create a keystore (`keytool -genkeypair -v -keystore orbit-release.jks -keyalg RSA -keysize 4096 -validity 10000
-alias orbit`) and keep it outside the repository. The release build reads (first match wins):

1. environment: `ORBIT_KEYSTORE` (path), `ORBIT_KEYSTORE_PASSWORD`, `ORBIT_KEY_ALIAS`, `ORBIT_KEY_PASSWORD`;
2. Gradle properties (`-P…` or `~/.gradle/gradle.properties`): `orbitKeystore`, `orbitKeystorePassword`,
   `orbitKeyAlias`, `orbitKeyPassword`;
3. `~/.orbit-signing/keystore.properties` with `storeFile`, `storePassword`, `keyAlias`, `keyPassword`.

The Play bundle can use a separate upload key: the same names with `PLAY` (`ORBIT_PLAY_KEYSTORE`, …,
`orbitPlayKeystore`, …); otherwise it uses the GitHub key. Without a complete key the release builds unsigned, and
`./build.sh` (release) refuses to publish an unsigned GitHub APK. Android only installs a new APK over the app when
it is signed with the same key, so keep the keystore: losing it means users must uninstall before they can update.

### 3. Apple

Mac: `ORBIT_MAC_IDENTITY`, `ORBIT_NOTARY_PROFILE`; iPhone: `ORBIT_IOS_TEAM_ID`, `ORBIT_IOS_BUNDLE_ID`. GitHub
Actions secrets for both: [docs/BUILDING.md](docs/BUILDING.md#signing-in-github-actions).

### 4. Renaming a fork

If you distribute a modified Orbithread, [TRADEMARK.md](TRADEMARK.md) asks you to use a different name and logo and to
change the identifiers that would collide with the official app:

| What | Where |
|---|---|
| Android `applicationId` `dev.orbit` | `android/app/build.gradle.kts` |
| Orbithread Launcher `applicationId` `dev.orbit.launcher` | `android/launcher/build.gradle.kts` |
| The deck link between the two: package `dev.orbit`, authority `dev.orbit.deck`, permission `dev.orbit.permission.DECK` | `android/shared/.../Deck.kt` and both `AndroidManifest.xml` (a test compares them) |
| Windows AppUserModelID `Orbit` | `agent/internal/platform/shell.go` (`AppID`), `toast_windows.go` |
| Store package identity | `ORBIT_MSIX_*` (above) |
| macOS bundle id `dev.orbit.mac` | `agent/cmd/orbit-release/macapp.go` |
| iPhone bundle id `dev.orbit.ios` | `ORBIT_IOS_BUNDLE_ID` / `ios/project.yml` |
| Project URL (release page link, package homepage) | `ORBIT_URL` |
| Linux package maintainer | `MAINTAINER` (`packaging/linux/build-deb.sh`) |
| Name and icons | `agent/assets/`, `design/`, app strings |
