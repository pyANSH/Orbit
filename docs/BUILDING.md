# Building Orbithread

Every app builds with one command from the repository root, into `dist/`:

| Command | Output | Builds on | Needs |
|---|---|---|---|
| `./build.sh mac` | `Orbithread.dmg`, `Orbithread-mac.zip` (universal Apple silicon + Intel) | macOS, Linux, WSL | Go; on Linux also `genisoimage` and `unzip` |
| `./build.sh ios` | `Orbithread-iOS.ipa` | macOS | Xcode 26.1+ (XcodeGen is installed with Homebrew if missing) |
| `./build.sh ios-sim` | `Orbithread-iOS-simulator.zip` | macOS | Xcode 26.1+ |
| `./build.sh windows` | `Orbithread.exe`, `Orbithread-arm64.exe` (+ the Mac files) | Linux, WSL, macOS | Go, `go-winres`; on Linux `genisoimage`, `unzip` |
| `./build.sh windows-store` | `Orbithread-<ver>-x64.msix`, `-arm64.msix`, `Orbithread-<ver>.msixbundle` (Microsoft Store, unsigned; no self-install) | WSL, Windows (Git Bash) | Go, `go-winres`, Windows SDK (`makeappx`, `makepri`); see [WINDOWS-STORE.md](WINDOWS-STORE.md) |
| `./build.sh android` | `Orbithread-phone.apk` (GitHub build) and `Orbithread-launcher.apk` (Orbithread Launcher), signed with one key; `Orbithread-phone-unsigned.apk` and `Orbithread-launcher-unsigned.apk` without a key | any | JDK 17, Android SDK |
| `./build.sh android-play` | `Orbithread-phone-play.aab` (Google Play bundle) | any | JDK 17, Android SDK |
| `./build.sh linux` | `orbit_<ver>_amd64.deb`, `_arm64.deb` (+ AppImages with `APPIMAGETOOL`) for Ubuntu 22.04/24.04 | Linux, WSL | Go, `dpkg-deb`; see [packaging/linux/README.md](../packaging/linux/README.md) |
| `./build.sh` (= `release`) | everything except iOS, `windows-store`, `android-play` and `linux`, plus `SHA256SUMS`, `LICENSE` and `THIRD_PARTY_NOTICES.md` | Linux, WSL | all of the above |

The version comes from the `VERSION` file at the repo root, for every platform (the Windows, Mac and Linux builds, the Android app, the iPhone app); `VERSION=5.0.1 ./build.sh mac` overrides it for one build. `./build.sh help` lists everything.

The Android app has two flavors (`android/app/build.gradle.kts`): `github` (`:app:assembleGithubRelease`, the APK on
GitHub releases, installed by hand) and `play` (`:app:bundlePlayRelease`, the Google Play bundle). Neither updates
itself: a new version comes from the release page or from Google Play. Release signing comes from `ORBIT_KEYSTORE`,
`ORBIT_KEYSTORE_PASSWORD`, `ORBIT_KEY_ALIAS`, `ORBIT_KEY_PASSWORD` (or `ORBIT_PLAY_*` for a separate Play upload
key), the matching Gradle properties, or `~/.orbit-signing/keystore.properties`; without one the release is unsigned.

Orbithread Launcher (`android/launcher`, `:launcher:assembleRelease`) is a second app built by the same `./build.sh android`
with the same version and the same key (`orbitSigning` in `android/build.gradle.kts`). It must be signed like the
Orbithread app it is installed next to: the deck link between them (PROTOCOL.md 56) is open only to that signature.

## Quick start

```sh
git clone https://github.com/pyANSH/Orbit.git
cd orbit

# Mac app for local use. Open dist/Orbithread.dmg and drag Orbit.app to Applications.
brew install go            # macOS (Linux: your package manager, plus genisoimage)
./build.sh mac

# iPhone app — on a Mac with Xcode
./build.sh ios-sim         # try it in the Simulator: unzip, then drag Orbit.app onto a booted Simulator
./build.sh ios             # dist/Orbithread-iOS.ipa for a real iPhone (unsigned)
```

To run the iPhone app on your own iPhone with a free Apple ID, open it in Xcode instead:

```sh
ios/build.sh project       # generates ios/Orbit.xcodeproj
open ios/Orbit.xcodeproj   # Signing & Capabilities → Team: your Apple ID; change the bundle id if Xcode asks → Run
```

## Unsigned builds (the default)

Nothing asks for a certificate, password or key. That is deliberate: anyone can build and check Orbithread without an
Apple account.

- **Mac**: a local build on macOS signs `Orbit.app` ad hoc. Gatekeeper can block a downloaded copy.
  See [Mac downloads](MAC.md#downloads) for release filenames and checksums.
- **iPhone**: an unsigned `.ipa` can't be installed directly. Sideloading tools (AltStore, Sideloadly) sign it with
  your Apple ID when they install it; or run it from Xcode as above.

`--skip-tests` skips the unit tests that `./build.sh ios` runs first (they take about a minute on a Simulator).

## Signed builds (`--sign`)

### Mac: Developer ID + notarization (on a Mac)

1. In Keychain Access you need a **Developer ID Application** certificate (Apple Developer Program, *Certificates →
   +* → *Developer ID Application*).
2. Once, store notarization credentials:
   `xcrun notarytool store-credentials orbit-notary --apple-id you@example.com --team-id TEAMID1234`
3. Build:
   ```sh
   ORBIT_NOTARY_PROFILE=orbit-notary ./build.sh mac --sign
   ```
   Without `ORBIT_NOTARY_PROFILE` the app is signed but not notarized. `ORBIT_MAC_IDENTITY` picks a certificate when
   you have more than one. Details: `agent/mac/sign.sh --help`.

### Mac: App Store / TestFlight, the sandboxed build (on a Mac)

The Mac App Store and TestFlight only take sandboxed apps, so this is a separate variant of `Orbit.app`
(`packaging/mac/store/`): built with `-tags store`, run in the App Sandbox, with your own bundle id. Xcode signs,
packages and uploads it with the account it is signed in to (*Xcode → Settings → Accounts*); it makes the App Store
certificates and the provisioning profile itself.

```sh
export ORBIT_MAC_STORE_BUNDLE_ID=com.yourname.orbit                # a bundle id registered to your team
packaging/mac/store/build.sh app                                   # dist/Orbithread-mac-store/Orbit.app, ad hoc: try it on this Mac
ORBIT_MAC_TEAM_ID=TEAMID1234 packaging/mac/store/build.sh pkg      # dist/Orbithread-mac-store.pkg, nothing is uploaded
ORBIT_MAC_TEAM_ID=TEAMID1234 packaging/mac/store/build.sh upload   # App Store Connect → TestFlight (macOS)
```

The build number comes from the version (5.0.1 → 50001; `ORBIT_MAC_STORE_BUILD` overrides it): App Store Connect
takes each one once. All options: `packaging/mac/store/build.sh --help`.

It does less than the Developer ID build, and little of it is tried yet. Known: the sandbox keeps it from starting
the `tailscale` program, so it finds devices on the home network only, and the control socket's path is too long
inside the container, so a second launch can't reach the running copy. Not tried: voice commands (the downloaded
speech runtime needs library validation off, which this build leaves on), *Open at Login* (a LaunchAgent, which the
sandbox doesn't allow), screen control and media control. Don't run it next to the Developer ID build: both serve
port 17800.

The App Store permission in [LICENSE-APPSTORE.md](../LICENSE-APPSTORE.md) covers the Mac app too, so you
may give this build to outside testers or publish it. A fork needs its own name and logo
([TRADEMARK.md](../TRADEMARK.md)).

### iPhone: your team (on a Mac)

```sh
ORBIT_IOS_TEAM_ID=TEAMID1234 ./build.sh ios --sign                                  # development .ipa
ORBIT_IOS_TEAM_ID=TEAMID1234 ORBIT_IOS_EXPORT=release-testing ./build.sh ios --sign  # ad hoc .ipa
ORBIT_IOS_TEAM_ID=TEAMID1234 ORBIT_IOS_EXPORT=app-store-connect ORBIT_IOS_UPLOAD=1 ./build.sh ios --sign  # TestFlight
```

Signing is automatic: Xcode needs to be signed in to the team (*Xcode → Settings → Accounts*), or set an App Store
Connect API key (`ASC_KEY_ID`, `ASC_ISSUER_ID`, `ASC_KEY_PATH` to the `.p8`). The bundle id `dev.orbit.ios` belongs
to one team; set `ORBIT_IOS_BUNDLE_ID=com.yourname.orbit` for yours. All options: `ios/build.sh --help`.

`ORBIT_IOS_PUSH=1` builds with iPhone push and agent calls (`ios/project-push.yml`). It needs a paid membership, and a
relay to be of use ([spikes/IOS-PUSH.md](spikes/IOS-PUSH.md#building-with-push)). App Store Connect takes each build
number once, so a build that uploads gets one from the time, and one in GitHub Actions from the run; set
`ORBIT_IOS_BUILD` to choose it (higher than the last).

## Without a Mac: GitHub Actions

`.github/workflows/apple.yml` builds the iPhone app (tests first) and the Mac app on GitHub's macOS runners on every
push to `main` that touches `ios/`, `agent/` or `build.sh`, on pull requests, on demand (*Actions → Apple builds → Run
workflow*), and for every published release, where it attaches the Mac and iPhone downloads.
Download a build from the run's **Artifacts**.

### Signing in GitHub Actions

The `release.yml` workflow publishes Windows, Android and Linux builds. The `apple.yml` workflow publishes Mac
and iPhone builds. Both run on a published release (`vX.Y.Z`) and by hand (*Actions → Run workflow*).
Add each platform's signing credentials in *Settings → Secrets and variables → Actions*. Forks can build without them.
Pull requests never get them (no `pull_request` trigger in `release.yml`; `apple.yml` on a pull request gets none).

| Secret | What | Create |
|---|---|---|
| `ORBIT_SIGN_CERT_BASE64` | Windows Authenticode code-signing certificate + key (`.pfx`) | `base64 -w0 orbit.pfx` |
| `ORBIT_SIGN_PASS` | the `.pfx` password | |
| `ORBIT_KEYSTORE_BASE64` | Android release keystore: signs `Orbithread-phone.apk` and `Orbithread-launcher.apk` (one key for both) | `base64 -w0 orbit-release.jks` |
| `ORBIT_KEYSTORE_PASSWORD`, `ORBIT_KEY_ALIAS`, `ORBIT_KEY_PASSWORD` | that keystore's password, key alias, key password | |
| `ORBIT_PLAY_KEYSTORE_BASE64` | optional Play upload keystore for `Orbithread-phone-play.aab` (else the release key signs it) | `base64 -w0 orbit-play-upload.jks` |
| `ORBIT_PLAY_KEYSTORE_PASSWORD`, `ORBIT_PLAY_KEY_ALIAS`, `ORBIT_PLAY_KEY_PASSWORD` | the upload keystore's password, alias, key password | |
| `SNAPCRAFT_STORE_CREDENTIALS` | Snap Store login: turns on snap publishing | `snapcraft export-login --snaps=orbit --acls=package_access,package_push,package_update,package_release creds.txt` |
| `MAC_CERT_P12` | Developer ID Application certificate + key, exported from Keychain Access as `.p12` | `base64 -i cert.p12 \| pbcopy` |
| `MAC_CERT_PASSWORD` | the `.p12` export password | |
| `ASC_KEY_P8` | App Store Connect API key (*Users and Access → Integrations → Keys*), the `.p8` file's text; notarizes the Mac app and signs the iPhone app | paste the file |
| `ASC_KEY_ID`, `ASC_ISSUER_ID` | that key's id and issuer id | |
| `ORBIT_IOS_TEAM_ID` | your team id: turns on iPhone signing | |

| Variable | What |
|---|---|
| `ORBIT_IOS_BUNDLE_ID` | bundle id for your team (default `dev.orbit.ios`) |
| `ORBIT_IOS_EXPORT` | `development` (default), `release-testing` or `app-store-connect` |
| `ORBIT_IOS_UPLOAD` | `1`: with `app-store-connect`, upload to TestFlight |
| `ORBIT_IOS_PUSH` | `1`: a signed build with iPhone push and agent calls |

`gh secret set NAME < file` sets one from a file without it passing through the clipboard (`base64 -w0 orbit.pfx |
gh secret set ORBIT_SIGN_CERT_BASE64`). Delete the local base64 copies afterwards.

One-time setup:

- **Windows certificate.** An OV or EV code-signing certificate from a CA, exported with its key as `.pfx`
  (`openssl pkcs12 -export -in cert.pem -inkey key.pem -out orbit.pfx`). EV keys on a hardware token or a cloud HSM
  can't be exported: those need signtool with the vendor's tooling instead of `osslsigncode`. The timestamp server is
  `ORBIT_SIGN_TIMESTAMP` (default DigiCert's).
- **Android key.** `keytool -genkeypair -v -keystore orbit-release.jks -keyalg RSA -keysize 4096 -validity 10000
  -alias orbit` (CONTRIBUTING.md). Keep an offline backup: a new key can't update installed apps. For Google Play,
  enrol in Play App Signing and register a separate upload key (`orbit-play-upload.jks`, same command) under *Play
  Console → Test and release → App integrity*; upload the `orbit-android-play` artifact's `.aab` by hand.
- **Snap.** `snapcraft register orbit` (or your fork's name, also in `snap/snapcraft.yaml`), then ask for classic
  confinement on the [Snapcraft forum](https://forum.snapcraft.io/c/store-requests/19) ("classic confinement request
  for orbit": input injection, host tools, systemd user unit). Uploads wait for manual review until it's granted.
  Channels: manual run → `edge`, pre-release → `beta`, release → `candidate`; promote to `stable` after trying it:
  `snapcraft release orbit <revision> stable`.
- **Apple notarization.** A Developer ID Application certificate (*Certificates, IDs & Profiles*, needs the paid
  Apple Developer Program) and an App Store Connect API key with the Developer role; the workflow stores the
  notarytool profile itself (`agent/mac/sign.sh`).

## Releasing (maintainer)

```sh
echo 5.0.0 > VERSION                           # and the same number in ios/project.yml (for builds straight from Xcode); commit
git tag -a v5.0.0 -m "Orbithread 5.0.0" && git push origin v5.0.0
gh release create v5.0.0 --title "Orbithread 5.0.0" --notes-file NOTES.md   # NOTES.md: that version's section of CHANGELOG.md
```

*Release builds* attaches the Windows executables, Android APKs, Linux packages, `SHA256SUMS`, `LICENSE` and
`THIRD_PARTY_NOTICES.md`. It also publishes the snap. Unsigned APKs have `-unsigned` in their names.

*Apple builds* attaches the iPhone downloads with `SHA256SUMS-ios` and the [Mac downloads](MAC.md#downloads)
with `SHA256SUMS-mac`. The Mac job verifies both packaged app bundles. It reserves the standard filenames for
builds that pass Developer ID signing, notarization and Gatekeeper checks. Without the certificate or notary
profile it adds `-unnotarized` to both filenames. A failed signing or verification step stops Mac publication.

## Publishing to Homebrew and winget

Templates for both live in `packaging/`. They point at the GitHub release files, so publish the release first. Each
one needs `OWNER` replaced with the repository's GitHub owner (as in `ORBIT_URL` in `build.sh`), the version (no
`v`; the tag is `v<version>`), and the SHA-256 of the file from that release's checksum list.

```sh
grep ' Orbithread\.dmg$' SHA256SUMS-mac
grep -E ' (Orbithread\.exe|Orbithread-arm64\.exe)$' SHA256SUMS
```

**Homebrew** (`packaging/homebrew/orbithread.rb`, a cask for `Orbithread.dmg`; it also links `orbit` for `orbit mcp`): set
`version` and `sha256`, then copy it to `Casks/orbithread.rb` in a tap repository named `OWNER/homebrew-orbithread`. Users
run `brew install --cask OWNER/orbithread/orbithread`. Skip the cask update if the release only has an
unnotarized disk image.

**winget** (`packaging/winget/`, manifest schema 1.6: `OWNER.Orbithread.yaml` (version), `.installer.yaml`,
`.locale.en-US.yaml`): rename the files and `PackageIdentifier` to your identifier, set `PackageVersion` and both
`InstallerUrl`s, and put each exe's hash in upper case in `InstallerSha256` (`winget hash Orbithread.exe` gives it too).
winget runs `Orbit.exe install --quiet`: a per-user install with one UAC prompt for the firewall rule. Check and
submit from Windows:

```powershell
winget validate --manifest packaging\winget
winget install --manifest packaging\winget          # needs: winget settings --enable LocalManifestFiles
wingetcreate submit --token <github-token> packaging\winget   # opens a pull request on microsoft/winget-pkgs
```

In `microsoft/winget-pkgs` the files go under `manifests/<first letter>/<Publisher>/Orbit/<version>/`. The
Microsoft Store build is already installable with `winget install --source msstore`; these manifests are for the
GitHub download. Update both templates (or let `wingetcreate update` do winget) for every release.

## Tests

```sh
(cd agent && go test ./...)                     # Go agent (Linux runs the stub platform code)
(cd agent/web/ui && npm ci && npm test)         # dashboard
(cd android && ./gradlew :shared:testDebugUnitTest)
ios/build.sh test                               # iPhone app (Mac)
(cd ios && swift test)                          # iPhone app's logic (ios/Orbit/Core), also on Linux
```

The Windows glass shell has checks of its own that run on a Windows desktop (taskbar, CPU, memory, frame times):
`agent/cmd/orbit-shell`, see [SHELL.md](SHELL.md#budgets).
