# Orbit (Windows, Mac, Android source)

Source code only for Orbit on Windows, macOS and Android, ready to build. No prebuilt binaries, no built dashboard,
no docs, no iPhone app, no Linux packaging, no CI. The full project lives on the `main` branch of
https://github.com/pyANSH/Orbit.

## Layout

- `agent/`: the PC app in Go (Windows and Mac; the Linux code stays so the Go tests run on Linux and WSL)
  - `agent/web/ui/`: the dashboard (Svelte); built into `agent/web/static/`, which is not committed
  - `agent/mac/`: Mac app bundle and signing scripts
- `android/`: the phone app and Orbit Launcher (Gradle)
- `packaging/windows/msix/`: Microsoft Store package
- `packaging/mac/store/`: Mac App Store build

## What you need

- Go 1.26+ (`agent/go.mod`)
- Node.js 22+ with npm (the dashboard is built from source on every PC build)
- Android: JDK 17 and the Android SDK (`ANDROID_HOME`, or `android/local.properties`)
- Mac signing and notarization: a Mac with Xcode command line tools

## Build

```sh
./build.sh windows        # dist/Orbit.exe + Orbit-arm64.exe (and the Mac zip/dmg); Linux, WSL or macOS
./build.sh mac            # dist/Orbit-mac.zip + Orbit.dmg
./build.sh android        # dist/Orbit-phone.apk + Orbit-launcher.apk (unsigned without a key)
./build.sh windows-store  # Microsoft Store .msix packages (needs makeappx)
./build.sh android-play   # Google Play .aab
./build.sh release        # Windows + Mac + Android + SHA256SUMS
./build.sh help           # every target, signing options
```

`go build` or `go test` inside `agent/` need the dashboard built once first:

```sh
cd agent/web/ui && npm ci && npm run build
```

## License

GNU General Public License v3.0 or later ([LICENSE](LICENSE)). Credit and attribution terms: [NOTICE.md](NOTICE.md),
[AUTHORS.md](AUTHORS.md). Third-party components: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). App Store
exception: [LICENSE-APPSTORE.md](LICENSE-APPSTORE.md).
