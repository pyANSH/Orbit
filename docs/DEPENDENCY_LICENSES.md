# Third-party dependency licenses

Audit of every third-party component that Orbithread builds with or ships, checked for compatibility with Orbithread's
license, **GPL-3.0-or-later**. Audited on **2026-11-21** against branch `open-source-prep`; re-checked on
**2026-12-07** against `main` (Go linkage, run-time downloads and the AppImage runtime re-checked). The Android
dependency tree was re-resolved on **2026-12-08**, after Google's Play services and ML Kit libraries were replaced with
free ones (item 1).

This is an engineering inventory, not legal advice.

## Method

| Ecosystem | What was checked | Source of the license |
|---|---|---|
| Go agent (`agent/`) | `go list -m all`, plus `GOOS={windows,linux,darwin} go list -deps ./...` to see which modules each platform's binary links | `LICENSE` file of each module in the Go module cache |
| Dashboard (`agent/web/ui`) | every entry in `package-lock.json` | `license` field of each installed `node_modules/*/package.json` (lockfile for optional platform binaries not installed on Linux), and the presence of a LICENSE file |
| Demo tooling (`demo/rec`) | `package-lock.json` | lockfile `license` fields |
| Android (`android/`) | `./gradlew :app:dependencies --configuration githubReleaseRuntimeClasspath` (the `play` flavour's resolves to the same list; resolved versions, BOM constraints dropped) | `<licenses>` of each artifact's POM in `~/.gradle/caches/modules-2` |
| iOS (`ios/`) | `project.yml` (XcodeGen), search for `Package.swift` / `Package.resolved` / `Podfile` / `Cartfile`, Swift `import`s | n/a |
| Vendored code | `grep -rIl -i copyright` and a search for "adapted from / ported from / vendored / derived from" outside `node_modules` | file headers and bundled LICENSE files |
| Fonts, icons, assets | every tracked font, image and icon file | license files in `design/`, font metadata, attribution comments |

### Regenerating

```sh
# Go
cd agent && go list -m all
for os in windows linux darwin; do GOOS=$os go list -deps -f '{{if .Module}}{{.Module.Path}}{{end}}' ./... | sort -u; done
ls "$(go env GOMODCACHE)/<module>@<version>"/LICENSE*

# npm (dashboard); licenses from each package.json
cd agent/web/ui && npm ci --ignore-scripts
npx --yes license-checker-rseidelsohn --json            # or read node_modules/*/package.json "license"

# Android (needs android/local.properties with sdk.dir)
cd android && ./gradlew -q :app:dependencies --configuration githubReleaseRuntimeClasspath
# then read <licenses> from ~/.gradle/caches/modules-2/files-2.1/<group>/<artifact>/<version>/*/*.pom

# vendored code
grep -rIl -i copyright --exclude-dir=node_modules --exclude-dir=.git .
```

## Conflicts / needs attention

### 1. Proprietary Google Play Services and ML Kit libraries in the Android app (conflict; resolved in 5.0.0)

Resolved in 5.0.0 by replacing them with free libraries, in both flavours: the QR pairing scanner is Orbithread's own
(`ui/QrScanner.kt`: CameraX for the camera, ZXing for decoding, both Apache-2.0), and location and left-behind watching
use Android's own `LocationManager` (`find/Locator.kt`, `find/LastSeen.kt` `LeftBehindWatch`). No Play services, ML Kit,
Firebase or datatransport artifact is on the runtime classpath any more, and `android/app/build.gradle.kts` fails the
build if one comes back (`check<Variant>FreeDependencies`, run before every variant's build). On phones with Google
services Android's own location provider is still Google's, but that is part of the phone, not of Orbithread (item 3).
What it was:

The release APK links nine artifacts that are not free software. Both flavours link them (`github`, the APK attached
to GitHub releases, and `play`, the Google Play bundle): `android/app/build.gradle.kts` declares them with a plain
`implementation(...)`, not per flavour.

| Artifact | Version | License (from POM) | Why it is there |
|---|---|---|---|
| `com.google.android.gms:play-services-location` | 21.3.0 | Android Software Development Kit License | direct: `find/Locator.kt`, `find/LastSeen.kt` (fused location, geofences) |
| `com.google.android.gms:play-services-code-scanner` | 16.1.0 | ML Kit Terms of Service | direct: `ui/AddSheet.kt` (QR pairing scan) |
| `com.google.android.gms:play-services-base` | 18.5.0 | Android Software Development Kit License | transitive of both |
| `com.google.android.gms:play-services-basement` | 18.4.0 | Android Software Development Kit License | transitive of both |
| `com.google.android.gms:play-services-tasks` | 18.2.0 | Android Software Development Kit License | transitive of both |
| `com.google.android.odml:image` | 1.0.0-beta1 | Android Software Development Kit License | transitive of the code scanner |
| `com.google.mlkit:common` | 18.9.0 | ML Kit Terms of Service | transitive of the code scanner |
| `com.google.mlkit:vision-common` | 17.0.0 | ML Kit Terms of Service | transitive of the code scanner |
| `com.google.mlkit:barcode-scanning-common` | 17.0.0 | ML Kit Terms of Service | transitive of the code scanner |

These classes are compiled into the APK, so they are not "System Libraries" under GPL-3.0 section 1. A recipient
who redistributes the APK under the GPL cannot supply Corresponding Source for them. `kotlinx-coroutines-play-services`
(Apache-2.0) is only a bridge to them, and the Firebase / datatransport artifacts the scanner pulls in are Apache-2.0
(no license problem, but the scanner's ML Kit stack uses them to send Google usage logs).

Ways to resolve it (pick one):

- **Add a GPL-3.0 section 7 additional permission** to the license notice that allows linking and distributing with
  Google Play services / ML Kit client libraries. Only works if every contributor to the Android code agrees, so it is
  easiest before outside contributions arrive.
- **Replace them with free libraries**: `android.location.LocationManager` (+ `addProximityAlert` or Orbithread's own
  geofence logic) for location, and ZXing (Apache-2.0) or zxing-cpp with CameraX (Apache-2.0) for QR scanning.
- **Ship two flavors**: a `foss` flavor without Play libraries (what F-Droid would build) and a `play` flavor that
  keeps them under a section 7 exception.

### 2. Third-party notices are not shipped with the binaries (attribution obligation; resolved in 5.0.0)

Resolved in 5.0.0: `THIRD_PARTY_NOTICES.md` and `LICENSE` are embedded in the agent (`agent/internal/notices`, shown in
the dashboard under Settings → About → Open-source licences), in `Orbit.app/Contents/Resources/`, in the .deb
(`/usr/share/doc/orbit/`, the GPL itself being `/usr/share/common-licenses/GPL-3`) and the AppImage
(`usr/share/doc/orbit/`), and attached to each GitHub release (`build.sh` copies both into `dist/`). The Android app
carries `THIRD_PARTY_NOTICES.md` (which has the full Apache-2.0, BSD, MIT, ISC and OFL-1.1 texts), this file and
`LICENSE` as assets, shown under Settings → About → Open-source licences. What it was:

Not a license conflict, but MIT, BSD, ISC, Apache-2.0 and OFL-1.1 all require their copyright notice / license text
to accompany binary distributions:

- `android/app/build.gradle.kts` excludes `META-INF/**/LICENSE*` and `META-INF/**/NOTICE*` from the APK, and the app
  has no "open source licenses" screen. Apache-2.0 section 4(a)/(d) asks for the license and any NOTICE text to be
  given to recipients.
- The Go agent binary embeds code under BSD-2 (godbus), BSD-3 (Go standard library, `golang.org/x/sys`), MIT
  (go-qrcode, vendored go-webview2 and go-ole code), Apache-2.0 (systray, purego), plus the Svelte runtime (MIT),
  Lucide icons (ISC/MIT) and the Geist font (OFL-1.1) in the embedded dashboard; no notices file is shipped with it.

Fix: generate a `THIRD_PARTY_NOTICES` file (this table plus each license text) and ship it next to every release
binary, and/or show it from an About → Open source licenses screen in the dashboard, Android and iOS apps.

### 3. Proprietary platform components loaded at run time (note only)

Not distributed with Orbithread, so covered by the GPL-3.0 System Library exception; listed for completeness:

- **Microsoft Edge WebView2 Runtime** (Windows): `agent/internal/webview2/loader` finds the installed runtime and
  loads its `EmbeddedBrowserWebView.dll`. Orbithread does not bundle `WebView2Loader.dll` (upstream go-webview2 did; Orbithread
  removed it).
- **VB-CABLE** (VB-Audio, donationware): not bundled and not installed by Orbithread. The user installs the driver
  themselves; Orbithread only plays audio into the "CABLE Input" device if it exists.
- Windows APIs, macOS system frameworks (called through purego), Android framework, Google Play services APK on the
  phone, iOS frameworks and SF Symbols (used only through `Image(systemName:)`, not bundled).

### Unverified

- `org.jetbrains:annotations` 23.0.0 (Android, transitive): the POM is not in the local Gradle cache (only the jar).
  Listed as Apache-2.0 from the upstream project, not checked locally.
- `com.google.guava:listenablefuture` 1.0: POM has no `<licenses>`; it is Guava's empty placeholder artifact and Guava
  is Apache-2.0.
- `com.google.auto.value:auto-value-annotations` 1.6.3 (Android, transitive of CameraX): neither its POM nor its parents
  (`auto-value-parent` 1.6.3, `auto-parent` 7) have `<licenses>`; `auto-parent`'s POM carries the Apache-2.0 header and
  AutoValue is Apache-2.0. Annotations only.
- `agent/internal/webview2/edge`: the COM interface definitions were hand-translated (by go-webview2) from Microsoft's
  WebView2 SDK headers. The go-webview2 MIT license covers the Go code; the provenance of the interface layouts was
  not checked further (interface definitions are generally treated as non-copyrightable facts, but this is unverified).
- `agent/web/static/fonts/geist.woff2`: whether its metadata carries the OFL notice was not checked (the Android TTFs
  do carry it in their name table). Settled either way since 5.0.0: `THIRD_PARTY_NOTICES.md`, which has the OFL
  text, ships with every build (item 2).
- go-winres (build tool, item in Build-time tools): license read from v0.3.3 in the module cache; the version the
  release machine uses was not checked.

## Summary

| Ecosystem | Components | Licenses | Verdict |
|---|---|---|---|
| Go modules (linked into the agent) | 5 + Go standard library | Apache-2.0 2, BSD-3-Clause 1 (+ stdlib), BSD-2-Clause 1, MIT 1 | OK |
| npm, dashboard (`agent/web/ui`) | 89 lockfile entries (64 installed + 25 other-platform optional binaries not installed on Linux); **3 shipped** in the built bundle | MIT 70, MPL-2.0 12, Apache-2.0 5, ISC 1, BSD-3-Clause 1 | OK (shipped part is MIT only) |
| npm, demo tooling (`demo/rec`) | 3 | Apache-2.0 2, MIT 1 | OK, not shipped |
| Android release runtime classpath | 151 artifacts (24 declared directly) | Apache-2.0 149 (`camera-core` also carries libyuv, BSD-3-Clause), BSD-3-Clause 2 | OK (the proprietary Google libraries of item 1 were removed in 5.0.0) |
| Orbithread Launcher release runtime classpath | 121 artifacts, 8 of them not in the phone app (2 declared directly) | Apache-2.0 119, BSD-3-Clause 2 | OK |
| iOS | 0 third-party packages | none | OK |
| Vendored code | 1 (go-webview2, incl. go-ole-derived `guid.go`) | MIT | OK |
| Fonts / icons | Geist font, Lucide icons | OFL-1.1, ISC (Feather-derived icons MIT) | OK |
| Build-time tools | Go toolchain, Node/Vite/Svelte compiler, Gradle/AGP/Kotlin, XcodeGen, go-winres | BSD-3, MIT, MPL-2.0, Apache-2.0, 0BSD | OK, none of their code ends up in the binaries beyond the runtimes listed above |

**Overall verdict:** everything is GPL-3.0-compatible. The Google Play services / ML Kit libraries the Android app
used to link (item 1) were replaced with free libraries in 5.0.0, and the Android build now refuses them. No GPL-2.0-only, AGPL, SSPL, BUSL, Commons Clause, CC-NC/ND, JSON-license, EPL or CDDL
component was found, and no package without a license. Separately, notices need to ship with the binaries (item 2,
resolved in 5.0.0).

## Go modules

From `agent/go.mod` (`go 1.26.0`). Linked per platform (`go list -deps ./cmd/orbit`): Windows: systray, godbus,
go-qrcode, x/sys; Linux: systray, godbus, go-qrcode, x/sys; macOS: purego, go-qrcode, x/sys.

| Module | Version | License | Direct / indirect | Notes |
|---|---|---|---|---|
| `fyne.io/systray` | v1.12.2 | Apache-2.0 | direct | tray icon (Windows, Linux) |
| `github.com/skip2/go-qrcode` | v0.0.0-20200617195104-da1b6568686e | MIT | direct | pairing QR codes, all platforms |
| `golang.org/x/sys` | v0.49.0 | BSD-3-Clause (+ Google PATENTS grant) | direct | Windows / Linux / macOS |
| `github.com/ebitengine/purego` | v0.11.3 | Apache-2.0 | indirect | macOS: calls system frameworks without cgo |
| `github.com/godbus/dbus/v5` | v5.1.0 | BSD-2-Clause | indirect | pulled in by systray; appears in the Windows and Linux dependency graphs |
| Go standard library / runtime | toolchain | BSD-3-Clause | n/a | compiled into every Go binary |

## Downloaded at run time (not bundled)

Optional voice features on Windows and macOS download these from `https://github.com/k2-fsa/sherpa-onnx/releases/download/`
when the user turns them on, each archive pinned by SHA-256 (`agent/internal/voice/install.go`). None is in any
Orbithread binary; `THIRD_PARTY_NOTICES.md` credits each of them.

| Name | Version / file | License | Notes |
|---|---|---|---|
| sherpa-onnx C API | 2.0.3, `sherpa-onnx-v2.0.3-win-x64-shared-MT-Release-lib.tar.bz2` → `sherpa-onnx-c-api.dll` | Apache-2.0 | loaded at run time; statically contains kaldi-native-fbank, kaldi-decoder, kaldifst / OpenFst, kaldi-hmm-gmm, kaldi-native-io, simple-sentencepiece (Apache-2.0) and nlohmann/json (MIT), no espeak-ng (strings of the DLL, 2026-12-08) |
| ONNX Runtime | 1.28.2 (file version of `onnxruntime.dll` from the same archive) | MIT | loaded at run time |
| sherpa-onnx C API and ONNX Runtime for macOS | 2.0.3, `sherpa-onnx-v2.0.3-osx-arm64-shared-lib.tar.bz2` / `…-osx-x64-shared-lib.tar.bz2` → `libsherpa-onnx-c-api.dylib`, `libonnxruntime.dylib` (ONNX Runtime 1.28.2) | Apache-2.0, MIT | loaded at run time on a Mac; the same contents as the Windows build, no espeak-ng (strings of the dylibs, 2026-12-08); ad-hoc signed |
| Parakeet TDT-CTC 110M (light speech model) | `sherpa-onnx-nemo-parakeet_tdt_ctc_110m-en-36000-int8` | CC-BY-4.0 (NVIDIA NeMo and Suno.ai) | voice commands |
| Silero VAD | v5, `silero_vad_v5.onnx` | MIT (Silero Team) | voice commands |
| Parakeet TDT 0.6B v2 (heavy speech model) | `sherpa-onnx-nemo-parakeet-tdt-0.6b-v2-int8` | CC-BY-4.0 (NVIDIA) | meetings, on request |
| Whisper large-v3, large-v3-turbo (speech models) | `sherpa-onnx-whisper-large-v3`, `sherpa-onnx-whisper-turbo` | MIT (OpenAI); ONNX export by sherpa-onnx (Apache-2.0) | on request only; never bundle |
| Whisper distil-large-v3.5 (speech model) | `sherpa-onnx-whisper-distil-large-v3.5` | MIT (Hugging Face, Distil-Whisper); ONNX export by sherpa-onnx (Apache-2.0) | on request only; never bundle |
| Supertonic 3 (natural voice) | `sherpa-onnx-supertonic-3-tts-int8-2026-05-11` | model OpenRAIL-M (use restrictions, not free software); code MIT (Supertone Inc.) | on request only; the dashboard names the licence before the download; never bundle it. The `LICENSE` file Orbithread keeps from the export is the MIT code licence, not the model's |

The Linux AppImage also starts with the [AppImage type2-runtime](https://github.com/AppImage/type2-runtime), which
appimagetool prepends at build time (fetched from its releases unless `APPIMAGE_RUNTIME_DIR` is set): MIT, statically
linking musl (MIT), libfuse (LGPL-2.1), squashfuse (BSD-2-Clause), zstd (BSD-3-Clause) and zlib (zlib). A separate
executable, not combined with Orbithread's code; credited in `THIRD_PARTY_NOTICES.md`. The runtime release used is not
pinned.

## npm: dashboard (`agent/web/ui`)

Every package is a `devDependency`: the dashboard is compiled by Vite into `agent/web/static` (build output, not committed), which is
embedded in the agent binary. **Only what the compiled bundle contains is shipped**: the Svelte runtime and the two
helpers it imports (`clsx`, `esm-env`), all MIT. Everything else is a compiler, bundler, type checker or test runner
that runs on the developer's machine and is not distributed, so its license only matters for building (MPL-2.0
lightningcss, Apache-2.0 TypeScript etc. are fine for that too).

### Runtime (shipped in the bundle)

| Package | Version | License | Notes |
|---|---|---|---|
| `svelte` | 5.57.3 | MIT | client runtime compiled into the bundle |
| `clsx` | 2.1.1 | MIT | imported by the Svelte runtime (`internal/shared/attributes.js`) |
| `esm-env` | 1.2.2 | MIT | imported by the Svelte runtime (build-time flags) |

### Dev / build dependencies (not shipped)

| Package | Version | License | Direct / transitive | Shipped | Notes |
|---|---|---|---|---|---|
| `@jridgewell/gen-mapping` | 0.3.13 | MIT | transitive | no |  |
| `@jridgewell/remapping` | 2.3.5 | MIT | transitive | no |  |
| `@jridgewell/resolve-uri` | 3.1.2 | MIT | transitive | no |  |
| `@jridgewell/sourcemap-codec` | 1.6.0 | MIT | transitive | no |  |
| `@jridgewell/trace-mapping` | 0.3.31 | MIT | transitive | no |  |
| `@oxc-project/types` | 0.156.0 | MIT | transitive | no |  |
| `@rolldown/binding-linux-x64-gnu` | 1.2.16 | MIT | transitive | no | no LICENSE file in package, license from package.json |
| `@rolldown/pluginutils` | 1.0.1 | MIT | transitive | no |  |
| `@sveltejs/acorn-typescript` | 1.0.13 | MIT | transitive | no |  |
| `@sveltejs/load-config` | 0.2.3 | MIT | transitive | no |  |
| `@sveltejs/vite-plugin-svelte` | 7.3.1 | MIT | direct | no |  |
| `@tsconfig/svelte` | 5.0.8 | MIT | direct | no |  |
| `@types/chai` | 5.2.3 | MIT | transitive | no |  |
| `@types/deep-eql` | 4.0.2 | MIT | transitive | no |  |
| `@types/estree` | 1.0.10 | MIT | transitive | no |  |
| `@types/node` | 26.6.6 | MIT | direct | no |  |
| `@vitest/mocker` | 5.1.0 | MIT | transitive | no |  |
| `@vitest/spy` | 5.1.0 | MIT | transitive | no |  |
| `acorn` | 8.19.0 | MIT | transitive | no |  |
| `aria-query` | 5.3.1 | Apache-2.0 | transitive | no |  |
| `assertion-error` | 2.0.1 | MIT | transitive | no |  |
| `axobject-query` | 4.1.0 | Apache-2.0 | transitive | no |  |
| `chai` | 6.3.0 | MIT | transitive | no |  |
| `chokidar` | 4.0.3 | MIT | transitive | no |  |
| `deepmerge` | 4.3.1 | MIT | transitive | no |  |
| `detect-libc` | 2.1.2 | Apache-2.0 | transitive | no |  |
| `devalue` | 5.9.4 | MIT | transitive | no |  |
| `es-module-lexer` | 2.3.2 | MIT | transitive | no |  |
| `esrap` | 2.4.0 | MIT | transitive | no |  |
| `estree-walker` | 3.0.3 | MIT | transitive | no |  |
| `expect-type` | 1.4.0 | Apache-2.0 | transitive | no |  |
| `fdir` | 6.5.0 | MIT | transitive | no |  |
| `is-reference` | 3.0.3 | MIT | transitive | no | no LICENSE file in package, license from package.json |
| `lightningcss` | 1.33.0 | MPL-2.0 | transitive | no |  |
| `lightningcss-linux-x64-gnu` | 1.33.0 | MPL-2.0 | transitive | no |  |
| `locate-character` | 3.0.0 | MIT | transitive | no | no LICENSE file in package, license from package.json |
| `magic-string` | 1.4.5 | MIT | transitive | no |  |
| `mri` | 1.2.0 | MIT | transitive | no |  |
| `nanoid` | 3.3.20 | MIT | transitive | no |  |
| `obug` | 2.2.1 | MIT | transitive | no |  |
| `picocolors` | 1.1.1 | ISC | transitive | no |  |
| `picomatch` | 4.0.7 | MIT | transitive | no |  |
| `postcss` | 8.5.32 | MIT | transitive | no |  |
| `readdirp` | 4.1.2 | MIT | transitive | no |  |
| `rolldown` | 1.2.16 | MIT | transitive | no |  |
| `sade` | 1.8.1 | MIT | transitive | no |  |
| `source-map-js` | 1.2.2 | BSD-3-Clause | transitive | no |  |
| `std-env` | 4.3.0 | MIT | transitive | no |  |
| `svelte-check` | 4.7.8 | MIT | direct | no |  |
| `magic-string` | 0.30.21 | MIT | transitive | no |  |
| `tinybench` | 6.2.3 | MIT | transitive | no |  |
| `tinyexec` | 1.3.1 | MIT | transitive | no |  |
| `tinyglobby` | 0.2.17 | MIT | transitive | no |  |
| `typescript` | 5.9.3 | Apache-2.0 | direct | no |  |
| `undici-types` | 8.9.0 | MIT | transitive | no |  |
| `vite` | 8.3.5 | MIT | direct | no |  |
| `vitefu` | 1.1.3 | MIT | transitive | no |  |
| `vitest` | 5.1.0 | MIT | direct | no |  |
| `obug` | 3.0.0 | MIT | transitive | no |  |
| `why-is-node-running` | 3.2.1 | MIT | transitive | no |  |
| `zimmerframe` | 1.1.5 | MIT | transitive | no |  |
| `@rolldown/binding-*` (14 other-platform optional binaries) | 1.2.16 | MIT | transitive | no | lockfile only, not installed on Linux; license from package-lock.json |
| `fsevents` (macOS-only optional binary) | 2.3.3 | MIT | transitive | no | lockfile only, not installed on Linux; license from package-lock.json |
| `lightningcss-*` (10 other-platform optional binaries) | 1.33.0 | MPL-2.0 | transitive | no | lockfile only, not installed on Linux; license from package-lock.json |

### Demo tooling (`demo/rec`, not shipped)

Used to record the trailer and screenshots; nothing from it is part of any Orbithread build.

| Package | Version | License |
|---|---|---|
| `playwright` | 1.57.0 | Apache-2.0 |
| `playwright-core` | 1.57.0 | Apache-2.0 |
| `fsevents` (optional, macOS) | 2.3.2 | MIT |

## Android runtime dependencies

Resolved `githubReleaseRuntimeClasspath` of `:app` (includes `:shared`; `play` resolves to the same list). `debugImplementation(ui-tooling)` and test
dependencies are not in release builds and are not listed. Licenses are the POM `<licenses>` names, normalized
("The Apache Software License, Version 2.0" etc. → Apache-2.0).

| Artifact | Resolved version | License | Direct / transitive | Notes |
|---|---|---|---|---|
| `androidx.activity:activity` | 1.10.1 | Apache-2.0 | transitive |  |
| `androidx.activity:activity-compose` | 1.10.1 | Apache-2.0 | direct |  |
| `androidx.activity:activity-ktx` | 1.10.1 | Apache-2.0 | transitive |  |
| `androidx.annotation:annotation` | 1.9.1 | Apache-2.0 | transitive |  |
| `androidx.annotation:annotation-experimental` | 1.4.1 | Apache-2.0 | transitive |  |
| `androidx.annotation:annotation-jvm` | 1.9.1 | Apache-2.0 | transitive |  |
| `androidx.appcompat:appcompat` | 1.2.0 | Apache-2.0 | transitive |  |
| `androidx.appcompat:appcompat-resources` | 1.2.0 | Apache-2.0 | transitive |  |
| `androidx.arch.core:core-common` | 2.2.0 | Apache-2.0 | transitive |  |
| `androidx.arch.core:core-runtime` | 2.2.0 | Apache-2.0 | transitive |  |
| `androidx.autofill:autofill` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.biometric:biometric` | 1.1.0 | Apache-2.0 | direct |  |
| `androidx.camera.featurecombinationquery:featurecombinationquery` | 1.5.3 | Apache-2.0 | transitive | pulled in by CameraX |
| `androidx.camera:camera-camera2` | 1.5.3 | Apache-2.0 | direct | QR pairing scanner |
| `androidx.camera:camera-core` | 1.5.3 | Apache-2.0, BSD-3-Clause | transitive | POM also lists libyuv's BSD licence (bundled YUV conversion) |
| `androidx.camera:camera-lifecycle` | 1.5.3 | Apache-2.0 | direct | QR pairing scanner |
| `androidx.camera:camera-video` | 1.5.3 | Apache-2.0 | transitive | pulled in by camera-view |
| `androidx.camera:camera-view` | 1.5.3 | Apache-2.0 | direct | QR pairing scanner (PreviewView) |
| `androidx.collection:collection` | 1.5.0 | Apache-2.0 | transitive |  |
| `androidx.collection:collection-jvm` | 1.5.0 | Apache-2.0 | transitive |  |
| `androidx.collection:collection-ktx` | 1.5.0 | Apache-2.0 | transitive |  |
| `androidx.compose.animation:animation` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.animation:animation-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.animation:animation-core` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.animation:animation-core-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.foundation:foundation` | 1.9.2 | Apache-2.0 | direct |  |
| `androidx.compose.foundation:foundation-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.foundation:foundation-layout` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.foundation:foundation-layout-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.material3:material3` | 1.4.0 | Apache-2.0 | direct |  |
| `androidx.compose.material3:material3-android` | 1.4.0 | Apache-2.0 | transitive |  |
| `androidx.compose.material:material-ripple` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.material:material-ripple-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.runtime:runtime` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.runtime:runtime-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.runtime:runtime-annotation` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.runtime:runtime-annotation-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.runtime:runtime-saveable` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.runtime:runtime-saveable-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui` | 1.9.2 | Apache-2.0 | direct |  |
| `androidx.compose.ui:ui-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-geometry` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-geometry-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-graphics` | 1.9.2 | Apache-2.0 | direct |  |
| `androidx.compose.ui:ui-graphics-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-text` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-text-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-tooling-preview` | 1.9.2 | Apache-2.0 | direct |  |
| `androidx.compose.ui:ui-tooling-preview-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-unit` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-unit-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-util` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose.ui:ui-util-android` | 1.9.2 | Apache-2.0 | transitive |  |
| `androidx.compose:compose-bom` | 2025.09.01 | Apache-2.0 | direct |  |
| `androidx.concurrent:concurrent-futures` | 1.1.0 | Apache-2.0 | transitive |  |
| `androidx.concurrent:concurrent-futures-ktx` | 1.1.0 | Apache-2.0 | transitive |  |
| `androidx.core:core` | 1.16.0 | Apache-2.0 | transitive |  |
| `androidx.core:core-ktx` | 1.16.0 | Apache-2.0 | direct |  |
| `androidx.core:core-remoteviews` | 1.1.0 | Apache-2.0 | transitive |  |
| `androidx.core:core-viewtree` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.cursoradapter:cursoradapter` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.customview:customview` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.customview:customview-poolingcontainer` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-android` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-core` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-core-android` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-core-okio` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-core-okio-jvm` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-preferences` | 1.1.7 | Apache-2.0 | direct |  |
| `androidx.datastore:datastore-preferences-android` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-preferences-core` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-preferences-core-android` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.datastore:datastore-preferences-external-protobuf` | 1.1.7 | BSD-3-Clause | transitive | repackaged protobuf-javalite |
| `androidx.datastore:datastore-preferences-proto` | 1.1.7 | Apache-2.0 | transitive |  |
| `androidx.drawerlayout:drawerlayout` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.emoji2:emoji2` | 1.4.0 | Apache-2.0 | transitive |  |
| `androidx.exifinterface:exifinterface` | 1.4.2 | Apache-2.0 | transitive |  |
| `androidx.fragment:fragment` | 1.8.9 | Apache-2.0 | transitive |  |
| `androidx.fragment:fragment-ktx` | 1.8.9 | Apache-2.0 | direct |  |
| `androidx.glance:glance` | 1.1.1 | Apache-2.0 | transitive |  |
| `androidx.glance:glance-appwidget` | 1.1.1 | Apache-2.0 | direct |  |
| `androidx.glance:glance-appwidget-external-protobuf` | 1.1.1 | BSD-3-Clause | transitive | repackaged protobuf-javalite |
| `androidx.glance:glance-appwidget-proto` | 1.1.1 | Apache-2.0 | transitive |  |
| `androidx.glance:glance-material3` | 1.1.1 | Apache-2.0 | direct |  |
| `androidx.graphics:graphics-path` | 1.0.1 | Apache-2.0 | transitive |  |
| `androidx.interpolator:interpolator` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-common` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-common-java8` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-common-jvm` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-livedata` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-livedata-core` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-livedata-core-ktx` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-process` | 2.9.4 | Apache-2.0 | direct |  |
| `androidx.lifecycle:lifecycle-runtime` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-runtime-android` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-runtime-compose` | 2.9.4 | Apache-2.0 | direct |  |
| `androidx.lifecycle:lifecycle-runtime-compose-android` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-runtime-ktx` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-runtime-ktx-android` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-service` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-viewmodel` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-viewmodel-android` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-viewmodel-compose` | 2.9.4 | Apache-2.0 | direct |  |
| `androidx.lifecycle:lifecycle-viewmodel-compose-android` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-viewmodel-ktx` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-viewmodel-savedstate` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.lifecycle:lifecycle-viewmodel-savedstate-android` | 2.9.4 | Apache-2.0 | transitive |  |
| `androidx.loader:loader` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.profileinstaller:profileinstaller` | 1.4.0 | Apache-2.0 | transitive |  |
| `androidx.room:room-common` | 2.6.1 | Apache-2.0 | transitive |  |
| `androidx.room:room-ktx` | 2.6.1 | Apache-2.0 | transitive |  |
| `androidx.room:room-runtime` | 2.6.1 | Apache-2.0 | transitive |  |
| `androidx.savedstate:savedstate` | 1.3.3 | Apache-2.0 | transitive |  |
| `androidx.savedstate:savedstate-android` | 1.3.3 | Apache-2.0 | transitive |  |
| `androidx.savedstate:savedstate-compose` | 1.3.3 | Apache-2.0 | transitive |  |
| `androidx.savedstate:savedstate-compose-android` | 1.3.3 | Apache-2.0 | transitive |  |
| `androidx.savedstate:savedstate-ktx` | 1.3.3 | Apache-2.0 | transitive |  |
| `androidx.sqlite:sqlite` | 2.4.0 | Apache-2.0 | transitive |  |
| `androidx.sqlite:sqlite-framework` | 2.4.0 | Apache-2.0 | transitive |  |
| `androidx.startup:startup-runtime` | 1.1.1 | Apache-2.0 | transitive |  |
| `androidx.tracing:tracing` | 1.2.0 | Apache-2.0 | transitive |  |
| `androidx.tracing:tracing-ktx` | 1.2.0 | Apache-2.0 | transitive |  |
| `androidx.vectordrawable:vectordrawable` | 1.1.0 | Apache-2.0 | transitive |  |
| `androidx.vectordrawable:vectordrawable-animated` | 1.1.0 | Apache-2.0 | transitive |  |
| `androidx.versionedparcelable:versionedparcelable` | 1.1.1 | Apache-2.0 | transitive |  |
| `androidx.viewpager:viewpager` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.work:work-runtime` | 2.10.5 | Apache-2.0 | transitive |  |
| `androidx.work:work-runtime-ktx` | 2.10.5 | Apache-2.0 | direct |  |
| `com.google.auto.value:auto-value-annotations` | 1.6.3 | Apache-2.0 | transitive | pulled in by CameraX; no <licenses> in its POM chain, see Unverified |
| `com.google.guava:listenablefuture` | 1.0 | Apache-2.0 | transitive | POM has no <licenses>; empty Guava placeholder artifact, Guava is Apache-2.0 |
| `com.google.zxing:core` | 3.5.4 | Apache-2.0 | direct | QR decoding; licence from the parent POM `zxing-parent` |
| `com.squareup.okio:okio` | 3.4.0 | Apache-2.0 | transitive |  |
| `com.squareup.okio:okio-jvm` | 3.4.0 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlin:kotlin-android-extensions-runtime` | 1.9.22 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlin:kotlin-parcelize-runtime` | 1.9.22 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlin:kotlin-stdlib` | 2.2.21 | Apache-2.0 | direct |  |
| `org.jetbrains.kotlin:kotlin-stdlib-common` | 2.2.21 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlin:kotlin-stdlib-jdk7` | 1.8.22 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlin:kotlin-stdlib-jdk8` | 1.8.22 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlinx:kotlinx-coroutines-android` | 1.10.2 | Apache-2.0 | direct |  |
| `org.jetbrains.kotlinx:kotlinx-coroutines-bom` | 1.10.2 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlinx:kotlinx-coroutines-core` | 1.10.2 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlinx:kotlinx-coroutines-core-jvm` | 1.10.2 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlinx:kotlinx-serialization-bom` | 1.9.0 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlinx:kotlinx-serialization-core` | 1.9.0 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlinx:kotlinx-serialization-core-jvm` | 1.9.0 | Apache-2.0 | transitive |  |
| `org.jetbrains.kotlinx:kotlinx-serialization-json` | 1.9.0 | Apache-2.0 | direct |  |
| `org.jetbrains.kotlinx:kotlinx-serialization-json-jvm` | 1.9.0 | Apache-2.0 | transitive |  |
| `org.jetbrains:annotations` | 23.0.0 | Apache-2.0 | transitive | POM not in local cache; JetBrains java-annotations is Apache-2.0 (from knowledge, unverified locally) |
| `org.jspecify:jspecify` | 1.0.0 | Apache-2.0 | transitive |  |

Build-only (not in the APK): Android Gradle Plugin 8.13.2, Kotlin 2.2.21 compiler and the Compose / serialization
compiler plugins, Gradle 8.13 and the committed `gradle-wrapper.jar` / `gradlew` scripts: all Apache-2.0.

### Orbithread Launcher (`:launcher`)

Resolved `releaseRuntimeClasspath` of `:launcher` (includes `:shared` and `:ui`): 121 artifacts, all Apache-2.0
except the two BSD-3-Clause ones the app also has. 113 of them are in the table above at the same versions. The
launcher adds these eight; it uses none of the app's camera, QR, WebView or location libraries, and its
`checkFreeDependencies` task fails the build on a closed library, as the app's does.

| Artifact | Resolved version | License | Direct / transitive | Notes |
|---|---|---|---|---|
| `androidx.graphics:graphics-shapes` | 1.0.1 | Apache-2.0 | direct | the play / pause button changes shape (`deck/NowPlaying.kt`) |
| `androidx.graphics:graphics-shapes-android` | 1.0.1 | Apache-2.0 | transitive |  |
| `androidx.palette:palette-ktx` | 1.0.0 | Apache-2.0 | direct | the Now playing card takes its tint from the cover |
| `androidx.palette:palette` | 1.0.0 | Apache-2.0 | transitive |  |
| `androidx.legacy:legacy-support-core-utils` | 1.0.0 | Apache-2.0 | transitive | pulled in by palette 1.0.0; unused code is removed by R8 |
| `androidx.documentfile:documentfile` | 1.0.0 | Apache-2.0 | transitive | as above |
| `androidx.localbroadcastmanager:localbroadcastmanager` | 1.0.0 | Apache-2.0 | transitive | as above |
| `androidx.print:print` | 1.0.0 | Apache-2.0 | transitive | as above |

## iOS

`ios/project.yml` (XcodeGen) declares no package dependencies; `ios/Package.swift` only builds Orbithread's own core
(`Orbit/Core`) and its tests, with no dependencies, and the repo has no `Package.resolved`, `Podfile` or `Cartfile`.
The Swift sources import only Apple frameworks (`Foundation`, `SwiftUI`, `UIKit`, `Security`, `AudioToolbox`;
`FoundationNetworking` only when built on Linux; `XCTest` in tests). Icons use SF Symbols through `Image(systemName:)`
(system-provided, not bundled; usable only in apps for Apple platforms, and the Apple-product symbols such as
`iphone`, `ipad` and `applewatch` only for those products, so device rows use generic ones). No custom fonts are
bundled. XcodeGen (MIT) is a build tool only. Nothing to flag.

Apple's App Store and TestFlight terms restrict copying and devices, which GPL-3.0 section 10 would not allow a
distributor to add. [LICENSE-APPSTORE.md](../LICENSE-APPSTORE.md) gives a section 7 additional permission for the
iPhone app (`ios/`) and the Mac app (`agent/` and `packaging/mac/`, as built for macOS) so that they, and forks of
them, may be published there; contributions to those folders are accepted under it (`CONTRIBUTING.md`). It covers no other part of Orbithread.

## Vendored and copied code

| Path | Origin | License | Notes |
|---|---|---|---|
| `agent/internal/webview2/` (`edge/`, `internal/w32/`) | [jchv/go-webview2](https://github.com/jchv/go-webview2) at `v0.0.0-20260205173254-56598839c808` | MIT (Copyright 2020 John Chadwick, portions 2017 Serge Zaitsev); `LICENSE` kept in the folder | Orbithread changes listed in `agent/internal/webview2/README.md`; `loader/` is Orbithread's own code |
| `agent/internal/webview2/edge/guid.go` | adapted from [go-ole/go-ole](https://github.com/go-ole/go-ole) | MIT (Copyright 2013-2017 Yasuhiro Matsumoto), full text kept in the file header | |
| `android/gradlew`, `android/gradlew.bat`, `android/gradle/wrapper/gradle-wrapper.jar` | Gradle | Apache-2.0 (SPDX header) | build tooling |
| `android/app/src/main/java/dev/orbit/app/mirror/ShellContext.kt` (part) | adapted from [scrcpy](https://github.com/Genymobile/scrcpy) `Workarounds.java` / `FakeContext.java` | Apache-2.0 (Copyright 2018 Genymobile, 2018-2026 Romain Vimont); header in the file, notice in `THIRD_PARTY_NOTICES.md` | the rest of `mirror/` uses the same platform APIs as scrcpy but is Orbithread's own code (checked 2026-12-07) |

No other third-party copyright headers or copied code were found (search covered `copyright`, `SPDX`, "adapted from",
"ported from", "derived from", "vendored", "copied from").

## Fonts, icons and other assets

| Asset | Where it ships | License | Notes |
|---|---|---|---|
| Geist (Vercel / basement.studio) | `agent/web/static/fonts/geist.woff2` and `agent/web/ui/public/fonts/geist.woff2` (embedded in the agent), `android/shared/src/main/res/font/geist_{regular,medium,semibold}.ttf` | SIL OFL-1.1, text in `design/GEIST-LICENSE.txt` | No Reserved Font Name is declared, so the subset woff2 may keep the name. The TTFs carry the OFL notice in their metadata. Ship the license text with releases (item 2). |
| Lucide icons | `design/icons/*.svg` (59), `agent/web/ui/src/lib/icons.ts` (dashboard), 103 Android vector drawables (84 in `android/shared/.../drawable`, 19 in `android/app/.../drawable`) (each marked `<!-- lucide "<name>" (ISC) -->`) | ISC (Lucide); the Feather-derived icons are MIT (Cole Bemis); both texts in `design/icons/LICENSE` | |
| Orbithread logo and app icons | `design/logo*`, `agent/assets/*`, the `orbit` glyph and favicon in the dashboard, Android `ic_launcher_*` and `ic_orbit`, `ios/Orbit/Assets.xcassets/AppIcon.appiconset`, `packaging/windows/msix/Assets/` (all made by `design/gen-logo.py`) | Orbithread's own (GPL-3.0-or-later as part of Orbithread) | Drawn for Orbithread; the name and logo as marks are covered by `TRADEMARK.md` |

## Build-time tools that touch the binaries

| Tool | License | What it contributes to the output |
|---|---|---|
| Go toolchain | BSD-3-Clause | the Go runtime / standard library (listed above) |
| [go-winres](https://github.com/tc-hib/go-winres) (`agent/build.sh`) | 0BSD (v0.3.3 checked) | writes `rsrc_*.syso` containing only Orbithread's own icon, manifest and version info |
| Vite 8 / rolldown / lightningcss / Svelte compiler | MIT / MIT / MPL-2.0 / MIT | compiled dashboard; only the Svelte runtime (MIT) is copied in |
| Android Gradle Plugin, R8, Kotlin compiler | Apache-2.0 | minified APK; no tool code beyond the Kotlin stdlib (listed) |
| XcodeGen | MIT | generates the Xcode project only |
| GitHub Actions (`actions/*`, `gradle/actions`) | MIT | CI only |

None of these add third-party code to the binaries beyond the runtimes already listed.
