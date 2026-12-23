# Linux packaging

Packages for Ubuntu 22.04 / 24.04 LTS (and Debian), amd64 and arm64. End-user docs: [docs/LINUX.md](../../docs/LINUX.md).

## Build

```sh
VERSION=4.7.0 ./build.sh linux        # dashboard (when npm exists) + dist/orbit_4.7.0_{amd64,arm64}.deb + dist/SHA256SUMS-linux
packaging/linux/build-deb.sh dist amd64   # just one package, using the dashboard already built in agent/web/static
```

Needs Go, `dpkg-deb` and `curl` (any Linux or WSL; no root, no fakeroot). ImageMagick (`convert`) adds the smaller icon
sizes; without it the package ships the 256x256 icon only. Environment: `VERSION` (a `-` becomes `~` in the
Debian version, so `4.7.0-beta` sorts before `4.7.0`), `SOURCE_DATE_EPOCH`, `ORBIT_URL` (Homepage), `MAINTAINER`
(the default `Orbithread contributors <orbit@localhost>` is a placeholder: forks and distributors set their own). The
build is reproducible: same source, Go, `VERSION` and `SOURCE_DATE_EPOCH` give the same .deb.

AppImage: `./build.sh linux` also builds `dist/Orbithread-<version>-{x86_64,aarch64}.AppImage` when `APPIMAGETOOL`
points at [appimagetool](https://github.com/AppImage/appimagetool/releases) (an AppImage itself: download, `chmod
+x`, no install) or `appimagetool` is on PATH. Recipe and limits: `appimage/build-appimage.sh`.

Orbithread doesn't update itself: apt updates the package from a new `.deb`, an AppImage is replaced by a new download.

## What's in the .deb

| Path | What |
|---|---|
| `/usr/bin/orbit` | the agent (static Go binary) |
| `/usr/lib/systemd/user/orbit.service` | user service, `orbit --background`, part of `graphical-session.target`. Not enabled for anyone: each user runs `systemctl --user enable --now orbit` (what `orbit install` and the "Start at login" switch do) |
| `/usr/share/applications/orbit.desktop` | app menu entry |
| `/usr/share/applications/orbit-dial.desktop` | hidden `tel:` handler: `orbit dial %u` places the call on the phone |
| `/usr/share/icons/hicolor/*/apps/orbit.png` | icon |
| `/usr/share/orbit/60-orbit-uinput.rules` | optional udev rule, not active (below) |
| `/usr/share/orbit/61-orbit-dictation-keys.rules` | optional udev rule for Dictation's shortcuts (read access to the keyboards), not active ([docs/LINUX.md](../../docs/LINUX.md) step 6c) |
| `/usr/lib/orbit/sherpa-onnx/` | the speech runtime of Voice and Dictation: `libsherpa-onnx-c-api.so` and `libonnxruntime.so` from sherpa-onnx 2.0.3's release (`linux-x64-shared-lib`, `linux-aarch64-shared-cpu-lib`), fetched by `sherpa-onnx.sh` at build time (cached in `~/.cache/orbit-build`) and checked by SHA-256 |
| `/usr/share/doc/orbit/` | `copyright` (DEP-5, GPL-3+), `THIRD_PARTY_NOTICES.md`, `changelog.Debian.gz` |

Depends only on `xdg-utils` and `libstdc++6` (ONNX Runtime). Recommends the portals, GStreamer + PipeWire, clipboard
tools (`wl-clipboard`, `xclip`), `pipewire-pulse | pulseaudio`, `pulseaudio-utils` (`pactl`, `pacat`), `pipewire-bin`
(`pw-dump`, `pw-cat`), `wireplumber`, `zenity` and the AppIndicator extension (tray icon
on GNOME); suggests `tailscale`, `ffmpeg`, `xdotool`, `power-profiles-daemon`.

## Firewall (ufw)

Orbithread listens on TCP 17800 on loopback and the Tailscale addresses only. When ufw is installed and active at
install time, `postinst` adds

```sh
ufw allow in on tailscale0 to any port 17800 proto tcp comment 'Orbithread (Tailscale only)'
```

It never turns ufw on, and a failure there never fails the install. If you enable ufw later, run that line
yourself (with sudo). `apt purge orbit` deletes the rule again; `apt remove` keeps it.

## Input without the RemoteDesktop portal (optional uinput rule)

Orbithread types and moves the pointer through the RemoteDesktop portal. On desktops without it, it can fall back to
`/dev/uinput`, which the logged-in user can't open by default. The package ships a rule for that but doesn't
install it, because it lets every program of the user at the seat inject input:

```sh
sudo cp /usr/share/orbit/60-orbit-uinput.rules /etc/udev/rules.d/
sudo udevadm control --reload-rules && sudo udevadm trigger --name-match=uinput
```

Delete `/etc/udev/rules.d/60-orbit-uinput.rules` (and reload) to undo it.
