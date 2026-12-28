# Pair compatibility (`agent/internal/compat`)

Orbithread runs on a PC (Windows, Mac or Linux) and talks to paired devices: Android phones, iPhones and other PCs.
Some behaviour depends on which two systems meet. That knowledge lives in one place, `agent/internal/compat`, one
file per pair, so a change for Mac ↔ Windows can't move Linux ↔ Mac or Windows ↔ Android.

## Model

- `compat.OS`: `Windows`, `Mac`, `Linux`, `Android`, `IOS`, `Unknown`.
- Host: this PC, from `runtime.GOOS` (`compat.HostOS`, `compat.FromGOOS`). Any other Unix counts as Linux.
- Peer: `compat.PeerOS(kind, os)` reads a device's reported `os` without regard to case: `windows`; `darwin`,
  `mac`, `macos`; `linux`; `android`; `ios`. A PC kind (`pc`, `laptop`, `server`) only counts with a PC's system
  and any other kind only with a phone's; an empty kind takes the OS as it is. Anything else, or no OS, is
  `Unknown`: nothing is guessed from the kind.
- `compat.Lookup(host, peer)` is the pair's `Profile`; `compat.For(peer)` and `compat.ForDevice(kind, os)` use this
  PC as host. In the server use `peerProfile(kind, os)`, which follows the server's `goos` (tests change it).
- An `Unknown` peer gets the fallback profile (`profile.go`).

Role checks stay where they are: whether a device is a PC (`auth.IsPC`, `config.Device.Agent`), paired, an
accessory. So does code about this PC alone (`internal/platform/*_windows.go`, the server's `goos` switches for
this PC's own words, keys and paths).

## Profile fields

| Field | Read by | Meaning |
|---|---|---|
| `ShareMouse.PhoneTarget` | `server/sharemouse.go` `shareDevices` | The mouse can go onto the peer as a phone tile. (Another PC is a target by role, whatever its system.) |
| `ShareMouse.CtrlForCommand` | `server/peer_pc.go` `shareKeys` → `platform.ShareTargetKeys` | A Mac host's capture sends Command shortcuts as Ctrl ones (the peer isn't a Mac). Mac host only. |
| `ShareMouse.WindowsShortcuts` | `server/peer_pc.go` `shareKeys` → `platform.ShareTargetKeys` | A Mac host's capture sends its screenshot and desktop keys as Windows'. Mac host, Windows peer only. |
| `ShareMouse.Around` | `server/sharemouse_around.go` `shareAround` | The peer PC's screens can be laid out in this PC's arrangement, and phones can sit at them. Windows host, Windows peer only. |
| `PhoneControl` | `server/phonecontrol.go` `controlPhones` | This PC controls the phone (Orbithread app or Wireless debugging): Phone screen, the shared mouse's phone. |
| `Files.WindowsNames` | `server/crossfs.go` `crossNameTo`, `server/sharefiles.go` | Characters Windows forbids become full-width twins; a last dot a full-width one. |
| `Files.LinkExt` | `server/crossfs.go` `crossLink` | The peer's web link file (`.url` / `.webloc`); the other kind is converted. |
| `Push.Relay` | `server/iospush.go` `pushTargets` | A non-PC peer that registered a push target gets questions, calls, shares and rings through its relay. Extra alerts require the iPhone's opt-in list (PROTOCOL 44.6). |
| `Clipboard.Text` | `server/clippair.go` `clipTaker`, `server/msg.go` `deliverFor` | Copied text goes to the peer, by itself or sent on purpose (to "*" too). |
| `Clipboard.Images`, `Clipboard.ImageMax` | `server/clippair.go` `clipImageTakers`, `server/clipimages.go` | Copied images go to the peer, up to that many bytes of PNG (8 MiB for every peer that takes them). New PC screenshots go the same way. |
| `Clipboard.Mouse` | `server/clippair.go` `shareClipOn` | Copied text goes along with the shared mouse, there and back. |
| `Clipboard.MouseFiles` | `server/clippair.go` `shareClipOn` | Copied files and folders go along with it. PCs only. |

## Matrix

Rows are per host where a column depends on it (Cmd→Ctrl and Win keys: a Mac host only).

| Host ↔ Peer | File | PhoneTarget | PhoneControl | Cmd→Ctrl | Win keys | Around | WindowsNames | LinkExt | Push.Relay |
|---|---|---|---|---|---|---|---|---|---|
| Windows ↔ Android | `pair_windows_android_profile.go` | yes | yes | | | | | | |
| Mac ↔ Android | `pair_mac_android_profile.go` | yes | yes | yes | | | | | |
| Linux ↔ Android | `pair_linux_android_profile.go` | yes | yes | | | | | | |
| Windows ↔ iPhone | `pair_windows_ios_profile.go` | | | | | | | | yes |
| Mac ↔ iPhone | `pair_mac_ios_profile.go` | | | | | | | | yes |
| Linux ↔ iPhone | `pair_linux_ios_profile.go` | | | | | | | | yes |
| Windows → Windows | `pair_windows_windows_profile.go` | | | | | yes | yes | `.url` | |
| Mac → Mac | `pair_mac_mac_profile.go` | | | | | | | `.webloc` | |
| Linux → Linux | `pair_linux_linux_profile.go` | | | | | | | | |
| Windows → Mac | `pair_windows_mac_profile.go` | | | | | | | `.webloc` | |
| Mac → Windows | `pair_windows_mac_profile.go` | | | yes | yes | | yes | `.url` | |
| Windows → Linux | `pair_windows_linux_profile.go` | | | | | | | | |
| Linux → Windows | `pair_windows_linux_profile.go` | | | | | | yes | `.url` | |
| Mac → Linux | `pair_mac_linux_profile.go` | | | yes | | | | | |
| Linux → Mac | `pair_mac_linux_profile.go` | | | | | | | `.webloc` | |
| Windows/Linux ↔ unknown | `profile.go` `fallback` | | | | | | | | yes |
| Mac ↔ unknown | `profile.go` `fallback` | | | yes | | | | | yes |

The clipboard, the same from every host (text = `Clipboard.Text`, and so on):

| Peer | Text | Images | With the shared mouse | Files with it |
|---|---|---|---|---|
| Windows, Mac, Linux PC | yes | yes, 8 MiB | yes | yes |
| Android | yes | yes, 8 MiB | yes | |
| iPhone | yes, while its app is open | yes, 8 MiB with `clipImages` | | |
| unknown | yes | yes, 8 MiB | yes | yes |

PC ↔ PC rows are per direction ("Mac → Windows": what this Mac does for a Windows peer); one file holds both.
File names end in `_profile.go` so Go doesn't read `_linux.go`, `_windows.go`, `_android.go` or `_ios.go` as a build
constraint.

## Features and the pair

What each feature does with the peer's system today. Where it says "role", the code asks who the device is (an Orbithread
PC: `dev.Agent` / `auth.IsPC`; a phone: `isPhoneKind`), never which system it runs, so every pair behaves the same.

| Feature | Per pair | Where |
|---|---|---|
| Screen sharing (view, control, screenshots, screen clipboard) | Role: any Orbithread PC views and controls any other; phones view, never shared. Codec and capture are this PC's (`video.go` `VideoOK`, `platform` h264/dxgi/capture); input arrives in one form from every viewer (Windows virtual keys) and this PC's `platform` code maps it; paste is this PC's Ctrl+V / Command-V. Files over the screen clipboard keep their names; a Mac turns full-width twins back (`crossNameHere`). | `server/screen*.go`, `video.go` |
| Phone screen (mirror) | Android only, through `PhoneControl` (`controlPhones`) and adb (`peer_android_phone.go` `adbPhone`, `phoneHost`). | `server/mirror*.go` |
| Clipboard (text, images, OTP, history) | `Clipboard`, for the paired PCs and phones with clipboard permission (`clipRecipients`). An iPhone takes text and, with `clipImages` in its report, PNGs while open; its clips wait in its inbox like any phone's. | `server/clippair.go`, `clipsync.go`, `clipimages.go`, `cliphistory.go`, `otp*.go` |
| Shared mouse between PCs | Keys per pair (`ShareMouse.CtrlForCommand`, `WindowsShortcuts`, a Mac host only); its clipboard by `Clipboard.Mouse` and `MouseFiles`. Brightness, sound, wake and dragged files go by the peer's Orbithread version (`peerV`), not its system. | `server/sharemouse*.go`, `peer_pc.go`, `sharebright.go` |
| Shared mouse phone tile | `ShareMouse.PhoneTarget`, `PhoneControl`. | `server/sharemouse_phone.go`, `sharemouse_app.go` |
| Push while closed | `Push.Relay`. | `server/iospush.go`, `peer_ios_phone.go` |
| Files and folders | `Files`. | `server/crossfs.go`, `sharefiles.go` |
| PC screenshots | `Clipboard.Images`: a new one goes as a copied image. iPhones opt in with `clipImages` and `pcShots` and get the saved file instead (PROTOCOL 31). | `server/pcshots*.go`, `clipsync.go` |
| Media island, phone link (calls, mic, camera), cable hint, voice | Role or this PC alone (`goos`): none asks the peer's system. | `media_island.go`, `phonelink.go`, `cablehint.go`, `voice*.go` |

The server code that is about one kind of peer sits in its own file (package `server`):

- `peer_android_phone.go`: which phones this PC controls and how (`controlPhones`, `phoneVia`, `appStatus`,
  `adbStatusOf`), Phone screen's `adbPhone` and `phoneHost`.
- `peer_ios_phone.go`: `pushTargets`, the iPhones reached through the push relay.
- `peer_pc.go`: `osSink` and `shareKeys`, the keys this PC's capture sends to the PC or phone the mouse is on.

(Not `peer_android.go` / `peer_ios.go`: Go would read those as build constraints.)

## Changing one pair (for agents and developers)

1. Need a new knob? Add a field to `Profile` (or a sub-struct) in `profile.go`, with a comment naming the code that
   reads it. Its zero value must mean "off / as before", so pairs that don't set it keep today's behaviour.
2. Set it only in the pair files it applies to (and in `fallback` if unknown peers should have it).
3. Gate the code: `peerProfile(d.Kind, d.OS).YourField` in the server, `compat.ForDevice(kind, os)` elsewhere.
   Never test `d.OS` or `runtime.GOOS` for a pair at the call site.
4. Update `TestProfiles` in `compat_test.go` (it pins every pair's values, so a change that leaks into another pair
   fails) and this table.

## Still outside compat

- `crossNameHere` (`server/crossfs.go`): a Mac turns full-width twins back into characters for any received name;
  the sender isn't known there.
- `server/peer_android_phone.go` `adbPhone` accepts any phone kind (its error says Android only); gating it on
  `PhoneControl` would change an iPhone's error, so it is kept as is.
- `server/sharemouse.go` `/api/sharemouse` reports each device's OS lowercased as it came (API JSON, unchanged).
- Device-role checks (`auth.IsPC`, `isPhoneKind`, `d.Kind == "phone"`) and this-PC-only `goos` switches.
