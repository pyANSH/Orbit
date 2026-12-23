# Orbithread on Linux (Ubuntu)

Orbithread's desktop agent runs on Ubuntu 22.04 LTS and 24.04 LTS (amd64 and arm64), on GNOME or KDE Plasma, under
Wayland or X11. Other Debian-based distributions should work with the `.deb`; other distributions can try the
AppImage. What works and what doesn't on Linux: [FEATURES.md → Linux feature matrix](FEATURES.md#linux-feature-matrix).

Building the packages yourself: [packaging/linux/README.md](../packaging/linux/README.md).

## 1. Install Tailscale

Orbithread's devices talk over [Tailscale](https://tailscale.com/download/linux). Install it, then sign in with the same
account as your phone and your other PCs:

```sh
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up
```

Orbithread uses the `tailscale` command (`tailscale status`, `tailscale whois`) to find your devices and to check that a
request comes from a device on **your own** Tailscale account. Without Tailscale, phones can still reach the PC over
the home network if you turn that on in Orbithread (Settings → Connections).

## 2. Install the .deb

Download `orbit_<version>_amd64.deb` (or `_arm64.deb`) and `SHA256SUMS-linux` from the release, check it, and
install it with apt so the recommended packages come along:

```sh
sha256sum -c --ignore-missing SHA256SUMS-linux
sudo apt install ./orbit_<version>_amd64.deb
```

The package installs `/usr/bin/orbit`, an app menu entry, a `tel:` link handler and a systemd **user** service. It
does not start Orbithread for anyone and needs no root at run time.

The recommended packages (installed by default by apt) are what Orbithread uses for each feature: the desktop portals,
GStreamer with PipeWire (screen view), `wl-clipboard` and `xclip` (clipboard), `pipewire-pulse` or
`pulseaudio-utils`, `pipewire-bin` and `wireplumber` (volume, audio devices, ringing an accessory, Orbithread's virtual
microphone, a meeting's call audio), `zenity` (dialogs) and the AppIndicator extension (tray icon on GNOME). The
package also carries the speech runtime of Voice commands and Dictation (sherpa-onnx and ONNX Runtime, in
`/usr/lib/orbit/sherpa-onnx`); the speech models download when you first turn Voice on. Optional: `ffmpeg` and `xdotool` (screen view and control on X11), `power-profiles-daemon` (power
saver).

## 3. Start Orbithread at login

Each user who wants Orbithread turns it on for themselves:

```sh
systemctl --user enable --now orbit
```

That is the same as Orbithread's own *Start at login* switch and `orbit install`. Or just open **Orbithread** from the app
menu. The tray icon shows in the top bar (on plain GNOME without Ubuntu's AppIndicator extension there is no tray
icon; open the dashboard from the app menu instead). The dashboard opens in a Chromium-family browser's app window
when one is installed (Chrome, Chromium, Edge, Brave…), else in your default browser.

Then pair your phone and other PCs as on Windows: *Pair a device* in the dashboard shows a code and a QR code.

## 4. Firewall (ufw)

Orbithread listens on TCP port 17800, on loopback and your Tailscale addresses only. Ubuntu's firewall, ufw, is off by
default. If it is **on** when you install the package, the package adds one rule that lets only your tailnet in:

```sh
sudo ufw allow in on tailscale0 to any port 17800 proto tcp comment 'Orbithread (Tailscale only)'
```

If you turn ufw on later, run that line yourself (Orbithread's setup page offers to do it, with your admin password).
`sudo apt purge orbit` deletes the rule; `sudo apt remove orbit` keeps it. The package never turns ufw on or off.

The home-network connection (off by default) uses TCP and UDP port 17801. If you use it with ufw on, allow that port
from your LAN yourself; Orbithread adds no rule for it on Linux. It runs only on a network you trusted in Settings →
Connections, recognised by your router's MAC address and address range (from `/proc/net/route` and
`/proc/net/arp`), not by the adapter name: trusting `wlan0` no longer trusts every Wi-Fi. If you trusted a network
before 4.9, trust it once more there (PROTOCOL 20.1).

## 5. Screen view and remote control: the permission prompts

Screen view is in **Settings → Screen sharing**; another device viewing or controlling this PC also needs *Allow screen
control* on. Each session asks you on this PC first (Allow / Deny), and a notification shows while the screen is
shared.

On **Wayland** (Ubuntu's default) Orbithread can't read the screen or move the pointer by itself. It asks the desktop
through xdg-desktop-portal, and the desktop shows its own dialog: *"Orbithread wants to share your screen / control your
desktop"*. Pick the monitors and allow it.

- Orbithread keeps the portal's restore token (`~/.local/share/orbit/screen-portal.json`) so the dialog normally shows
  only once.
- On Ubuntu 22.04 the RemoteDesktop portal can't remember the choice (that needs xdg-desktop-portal 1.17+), so the
  dialog shows for every new session, unless the optional uinput rule below is on: then Orbithread asks only for screen
  sharing once and sends input through uinput.
- To reset the choice, delete `~/.local/share/orbit/screen-portal.json` and restart Orbithread.
- Stopping the share from the desktop's own indicator ends the session.

On **X11** there is no prompt from the desktop: frames come from `ffmpeg` (or GStreamer) and input from `xdotool`.
Install both for screen control on X11. Orbithread's own Allow / Deny prompt still comes first.

## 6. Optional: the uinput rule (input without the RemoteDesktop portal)

Orbithread types and clicks through the RemoteDesktop portal. Where that portal is missing (some desktops), or on Ubuntu
22.04 to avoid the dialog on every session, Orbithread can send input through the kernel's `/dev/uinput` instead. Normal
users can't open it, and the package does **not** change that. To allow it:

```sh
sudo cp /usr/share/orbit/60-orbit-uinput.rules /etc/udev/rules.d/
sudo udevadm control --reload-rules && sudo udevadm trigger --name-match=uinput
```

**The trade-off:** the rule gives the user logged in at the screen write access to `/dev/uinput`. Then *any*
program you run, not just Orbithread, can create a virtual keyboard or mouse and type and click as you, without the
desktop asking. Only turn it on if you need it. uinput types US-layout keys only.

To undo it:

```sh
sudo rm /etc/udev/rules.d/60-orbit-uinput.rules
sudo udevadm control --reload-rules && sudo udevadm trigger --name-match=uinput
```

## 6b. Shared mouse and keyboard from this PC

Settings → Features → *Shared mouse and keyboard* lets this PC's mouse and keyboard go onto your other PCs and
Android phones. Orbithread has to read the keyboard and mouse devices to do it, which normal users can't. The dashboard
shows this one command with a **Copy** button; run it once in a terminal (it asks for your password):

```sh
printf '%s\n' 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_KEYBOARD}=="1", TAG+="uaccess"' 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_MOUSE}=="1", TAG+="uaccess"' 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_TOUCHPAD}=="1", TAG+="uaccess"' | sudo tee /etc/udev/rules.d/70-orbit-input.rules >/dev/null && sudo udevadm control --reload && sudo udevadm trigger --subsystem-match=input --action=change
```

**The trade-off:** while you are signed in at this PC, *any* program you run, not just Orbithread, can read what you
type and how you move the mouse (including a security key that types, like a YubiKey). It does not let programs
type or click (that's the uinput rule above), and it ends when you sign out or switch to another user. No `input`
group is involved. To undo it:

```sh
sudo rm /etc/udev/rules.d/70-orbit-input.rules
sudo udevadm control --reload && sudo udevadm trigger --subsystem-match=input --action=change
```

**X11** (Ubuntu's "Ubuntu on Xorg", Xfce, MATE, Cinnamon…): push the pointer against the side of the screen where
you placed a device, as on Windows. Needs `xrandr` (`sudo apt install x11-xserver-utils`).

**Wayland** (GNOME, KDE Plasma 6, others): no program may see where the pointer is, so press **Ctrl+Alt and an
arrow key** to send the mouse to the device on that side; it comes back through that device's side facing this PC,
or with **Ctrl+Alt+Esc**. On GNOME, Ctrl+Alt+←/→ also switch workspaces; to keep them for Orbithread only:

```sh
gsettings set org.gnome.desktop.wm.keybindings switch-to-workspace-left "['<Super>Page_Up', '<Super><Alt>Left']"
gsettings set org.gnome.desktop.wm.keybindings switch-to-workspace-right "['<Super>Page_Down', '<Super><Alt>Right']"
gsettings set org.gnome.desktop.wm.keybindings switch-to-workspace-up "['<Super>Page_Up', '<Super><Alt>Up']"
gsettings set org.gnome.desktop.wm.keybindings switch-to-workspace-down "['<Super>Page_Down', '<Super><Alt>Down']"
```

While the mouse is on another device the pointer here stays where it was (Wayland lets no program hide or move
it). A touchpad finger that is down when the mouse leaves keeps working here until it lifts: the touchpad is taken
at the next touch.

## 6c. Desktop integration

What Orbithread reads from and does on the desktop, and what each needs (agent/internal/platform/*_linux.go):

- **Do Not Disturb sync.** GNOME and Ubuntu: the top bar's Do Not Disturb switch (gsettings
  `org.gnome.desktop.notifications show-banners`), read and set. Cinnamon: `org.cinnamon.desktop.notifications
  display-notifications`. Xfce: xfconf `xfce4-notifyd /do-not-disturb`. KDE Plasma: Orbithread turns Do Not Disturb on
  by inhibiting notifications (`org.freedesktop.Notifications.Inhibit`) and off by ending its own inhibition; one you
  set in Plasma itself is read but only Plasma can end it. Other desktops: not synced.
- **System accent colour** (Settings → Appearance → Theme "System"): from xdg-desktop-portal's
  `org.freedesktop.appearance accent-color` (GNOME 47+, Plasma 6). Older desktops have none; Orbithread's own accent is
  used.
- **Laptop location**: GeoClue2 (`geoclue-2.0`, installed on Ubuntu). It follows Settings → Privacy → Location
  Services: off means no location. GeoClue needs a Wi-Fi geolocation provider to place a PC without GPS; without one
  nearby phones still place it.
- **App lock unlock**: with the app lock's "Windows Hello" mode Orbithread asks for an enrolled fingerprint (`fprintd`;
  enrol one in Settings → Users) and shows a notification "Touch the fingerprint reader". With no enrolled finger,
  or when the reader fails, the desktop's password dialog asks for your own password (polkit action
  `dev.orbit.unlock`, installed by the `.deb`; the AppImage has no password fallback). The PIN always works.
- **Quick search hotkey**: on X11 Orbithread grabs the key itself (Alt+Space, else Ctrl+Alt+Space, Super+Shift+K,
  Ctrl+Shift+Space when the window manager or another app has it). On Wayland it asks the desktop through the
  GlobalShortcuts portal (KDE Plasma 6, GNOME 48+): the desktop shows a dialog the first time, where you can pick
  another key; change it later in the desktop's keyboard shortcut settings. Older Wayland desktops have no global
  shortcut for apps: bind a custom shortcut to `orbit` yourself (it brings up the running Orbithread's window). The hotkey opens the Orbithread window with its
  search; there is no separate launcher window on Linux.
- **Bluetooth link** (PROTOCOL 20.2): through BlueZ, RFCOMM channel 23, bonded and encrypted links only. Pair the
  phone in Settings → Bluetooth first; links from devices that aren't paired are refused.
- **Copying files during a screen session**: files copied in Files, Dolphin, Thunar or Nemo (`text/uri-list` on
  the clipboard) go to the other PC, and files copied there can be pasted here. Needs `xclip` or `wl-clipboard`.
- **Island and call popup**: not on Linux. Incoming calls show as a notification with Answer / Decline. A native
  island would need its own window toolkit (X11 override-redirect window; on Wayland the layer-shell protocol,
  which GNOME doesn't offer); it isn't planned for now.

## 6d. Optional: the keyboard rule (Dictation's shortcuts)

Dictation's *hold to dictate* and *toggle* shortcuts (Ctrl+Super, Ctrl+Shift+Super) are read from the keyboards
themselves (`/dev/input/event*`), so they work the same on Wayland and X11 whichever app is in front. Reading them
needs access that Ubuntu gives only to root and the `input` group. Orbithread only looks at whether its shortcut's keys
are down, and never logs or stores a key, but the access itself lets any program you run read every key you type.
Turn it on only if you use Dictation's shortcuts:

```sh
sudo cp /usr/share/orbit/61-orbit-dictation-keys.rules /etc/udev/rules.d/
sudo udevadm control --reload-rules && sudo udevadm trigger --subsystem-match=input
```

(or `sudo usermod -aG input $USER`, then log out and in). To turn it off, delete the copy and run the two `udevadm`
commands again.

Dictation types what you said into the window in front: with `xdotool` on X11 (any character, your keyboard layout),
with `wtype` on Sway, Hyprland and other wlroots desktops, else through the uinput rule above (step 6), which sends a
US layout's keys only. GNOME and KDE on Wayland have no typing tool for other apps, so there dictation needs the
uinput rule and types US-layout characters. With the uinput rule on, Orbithread also sends one unused key while Super is
held, so letting go of the shortcut doesn't open the desktop's overview.

## 7. AppImage

For distributions without dpkg, `Orbithread-<version>-x86_64.AppImage` (or `-aarch64`) is the same agent:

```sh
chmod +x Orbithread-<version>-x86_64.AppImage
./Orbit-<version>-x86_64.AppImage
```

The AppImage adds no systemd unit, no `tel:` handler, no ufw rule and no udev rule. *Start at login* (or
`./Orbit-….AppImage install`) copies Orbithread to `~/.local/bin/orbit` and adds a user unit in
`~/.config/systemd/user/orbit.service`. Install the tools listed in step 2 yourself.

## Agents on a server without a desktop

On a headless server, VM or Raspberry Pi whose AI agents should reach you through Orbithread on your PC, install only the
program: `sudo apt install --no-install-recommends ./orbit_<version>_arm64.deb` (or `_amd64`), and don't enable the
service. `orbit agent-pair`, `orbit mcp --remote` and `orbit hook --remote` run without a desktop, tray or GUI
libraries ([README → Agents on another machine](../README.md#agents-on-another-machine), PROTOCOL 46).

## Updates

Orbithread doesn't update itself (on any platform). A new `.deb` updates with `sudo apt install ./orbit_<new>_amd64.deb`; an
AppImage is replaced by downloading the new one.

## Uninstall

```sh
systemctl --user disable --now orbit   # each user who turned it on
sudo apt remove orbit                  # keeps the ufw rule
sudo apt purge orbit                   # also deletes the ufw rule
```

Your settings and pairings stay in your home folder (`~/.local/share/orbit`, `~/.config/orbit`) for a reinstall.
`orbit uninstall --purge` (run as your user, before removing the package) deletes them and stops the service; or
delete the two folders yourself. Files other devices sent you stay in `~/Downloads/Orbit`. If you turned on the
uinput rule, delete it as shown above.

## Troubleshooting

**Logs.** `journalctl --user -u orbit -f`, and `~/.local/share/orbit/orbit.log` (`crash.log` beside it after a
crash). Run it in a terminal with `orbit --headless` to see the log live (stop the service first:
`systemctl --user stop orbit`).

**The service doesn't start.** `systemctl --user status orbit`. It belongs to the graphical session: it starts after
you log in to the desktop, not over SSH alone.

**Other devices can't reach this PC.** Check `tailscale status` shows them; check ufw (`sudo ufw status`, step 4);
make sure Orbithread runs (`systemctl --user is-active orbit`). From another device, `curl http://<this PC's tailscale
IP>:17800/` should answer.

**No tray icon.** On GNOME install and enable `gnome-shell-extension-appindicator` ("AppIndicator and
KStatusNotifierItem Support"), then log out and in. Orbithread runs without it; open the dashboard from the app menu.

**Clipboard sync doesn't work.** Install `wl-clipboard` and `xclip`. On GNOME under Wayland Orbithread reads the
clipboard through XWayland (`xclip`), because GNOME doesn't let background apps watch the Wayland clipboard.
Copied images (PROTOCOL 41) go as `image/png` and need `xclip` or `wl-clipboard`; `xsel` handles text only.

**Screen view shows nothing, or the portal dialog never appears.** Install `xdg-desktop-portal` and your desktop's
backend (`xdg-desktop-portal-gnome` or `-kde`) and `gstreamer1.0-pipewire`, then log out and in. Delete
`~/.local/share/orbit/screen-portal.json` if you denied the dialog once. On X11 install `ffmpeg` and `xdotool`.

**Quick search hotkey does nothing.** In the dashboard's Settings the shortcut shows what Orbithread got. On Wayland the
desktop must offer the GlobalShortcuts portal (`xdg-desktop-portal` 1.18+ with `xdg-desktop-portal-kde`, or
`xdg-desktop-portal-gnome` 48+); if you dismissed its dialog, turn the hotkey off and on again in Orbithread.

**Do Not Disturb doesn't follow the phone.** Only GNOME, Cinnamon, Xfce and KDE Plasma are supported; the log shows
`sync:` lines for each change.

**Remote typing types the wrong characters.** Through uinput (step 6) Orbithread can only send US-layout keys. The
RemoteDesktop portal doesn't have that limit.

**Volume or output switching does nothing.** Orbithread uses `wpctl` (PipeWire) or `pactl` (PulseAudio); install
`wireplumber` or `pulseaudio-utils`.

**No "Orbithread Mic" for a remote mic or the phone's microphone, or no sound from a ring, a meeting or the phone.**
Orbithread makes its virtual microphone with `pactl` and carries audio with `pacat` / `parec`: install
`pulseaudio-utils` (it works with PipeWire's `pipewire-pulse` too). Orbithread Mic disappears when the sound server
restarts; Orbithread makes it again the next time it's needed.

**Dictation's shortcut does nothing.** Settings says when Orbithread can't read the keyboards: turn on the keyboard rule
(step 6d). If the words don't appear, install `xdotool` (X11) or turn on the uinput rule (step 6).

**Coding mode's system power saver is missing.** It needs `power-profiles-daemon`. Orbithread power saver works without it. Hibernate shows only when logind says the PC can
hibernate (Ubuntu disables it by default).

**Pairings for other PCs are lost after a reboot, or Orbithread warns about the keyring.** Orbithread keeps its secret key in
your login keyring (GNOME Keyring or KWallet). Without one it uses `~/.local/share/orbit/secret.key`, protected only
by file permissions.
