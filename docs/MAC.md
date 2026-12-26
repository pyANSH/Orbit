# Orbithread on macOS

The Mac app is the same Go agent as `Orbithread.exe`: the same API, dashboard, pairing and protocol. It is
cross-built on Linux/WSL with `CGO_ENABLED=0`; the native parts call AppKit, WebKit and the other system frameworks
through `agent/internal/cocoa`, a small pure-Go Objective-C bridge built on purego. macOS 14 Sonoma or newer,
Apple silicon and Intel (one universal binary).

## Downloads

Use `Orbithread.dmg` or `Orbithread-mac.zip` when available. The Mac release job signs the app with Developer ID,
notarizes the app and disk image, and checks both with Gatekeeper before publishing under these names.

Without signing or notarization credentials, the downloads are `Orbithread-unnotarized.dmg` and
`Orbithread-mac-unnotarized.zip`. Gatekeeper can block these before the app starts. You can build locally
instead or review [Apple's guidance on opening downloaded apps](https://support.apple.com/en-us/102445).

Download `SHA256SUMS-mac` from the same release and compare the entry for your file with the output of
`shasum -a 256 <filename>`. The checksum verifies the download. It does not establish Apple notarization.

## Build

```sh
./build.sh mac   # dist/Orbithread-mac.zip (Orbit.app) and dist/Orbithread.dmg
```

On macOS the local build signs the app bundle ad hoc and keeps the plain filenames in `dist/`.
To sign and notarize it with your Developer ID, run the following on a Mac.

```sh
xcrun notarytool store-credentials orbit-notary   # once: Apple ID + app-specific password + team
ORBIT_NOTARY_PROFILE=orbit-notary agent/mac/sign.sh dist/Orbithread-mac.zip
```

`sign.sh` uses the hardened runtime and [the app's entitlements](../agent/mac/Orbit.entitlements). It staples
Apple's notarization ticket to Orbit.app before packaging it, then signs, notarizes and staples the disk image.

## First run

Opening Orbithread from the DMG or Downloads asks once: **Move to Applications** copies it to `/Applications` (or
`~/Applications`) and turns on *Open at Login*. Orbithread then lives in the menu bar:

- click the menu bar icon: the dashboard as a popover; right-click or Control-click: the menu;
- *Open Orbithread* (or opening the app again from Finder/Spotlight): the window. While the window is open Orbithread has a
  Dock icon (right-click it for devices and tasks) and the normal app menus (⌘C/⌘V, ⌘W, ⌘Q);
- ⌃⌥O toggles the popover from anywhere.

Orbithread doesn't update itself. To update, open the new DMG the same way: Orbithread offers to replace the installed app
in one click.

Setup's first page lists them all at once, each with its state and **Allow** (macOS's own prompt, or the right
pane of System Settings); nothing waits for them. Otherwise macOS asks the first time a feature needs one:

| Prompt | When | What breaks without it |
|---|---|---|
| Notifications | first start | No notifications (phone notifications, rings, calls) |
| Bluetooth | listing accessories, the Bluetooth link to the phone | Accessories don't show; no Bluetooth link |
| Automation → System Events | first shutdown / restart / log out from another device | Those three actions |
| Automation → Music, Spotify | first media read or control while that app runs | Media info and controls for it |
| Accessibility | first Lock (and screen control) | Lock falls back to display sleep; remote control |
| Screen Recording | first screen view, first *Play on <phone>* (the Mac's sound), first meeting | Screen view; the Mac's sound on the phone; the others' side of a meeting |
| Microphone | first remote mic from this Mac, *Set up voice* (or voice commands turned on) | Remote mic from this Mac; voice commands and meetings hear nothing |
| Location | first location request (laptops, config `location`) | Location in Find |
| Full Disk Access | never asked: add Orbithread in System Settings with + (setup's row opens the pane) | Reading Focus for Do Not Disturb sync |
| Local Network (macOS 15+) | first home-network connection, Wake-on-LAN or phone screen over Wi-Fi | Those; Tailscale still works |
| Keychain | first pairing secret | (asks only for ad-hoc builds after an update) |
| Touch ID | app lock set to "Touch ID" | PIN is used instead |

Permissions granted to an ad-hoc signed build are tied to that exact binary: after an update macOS may ask again.
A Developer ID signed build keeps them.

## What the Mac can't do (and why)

- **Focus / Do Not Disturb without help.** No public API. Orbithread reads the Focus you turn on by hand from
  `~/Library/DoNotDisturb/DB/Assertions.json` (needs Full Disk Access; a scheduled Focus isn't recorded there) and
  switches it only through two shortcuts you make once in the Shortcuts app: **Orbit Focus On** (*Set Focus* → Do
  Not Disturb, On, until turned off) and **Orbit Focus Off** (*Set Focus* → Do Not Disturb, Off). Without them
  Orbithread only silences its own notifications here when your other devices go quiet.
- **Bluetooth accessory battery from an API.** None is public: Orbithread reads what macOS shows (`ioreg`,
  `system_profiler`), so a device macOS shows no battery for has none.
- **A microphone without a driver.** macOS has no virtual microphone built in, and Orbithread ships no driver: the
  phone's mic and a remote mic play into BlackHole (or another virtual cable) you install yourself.
- **Hibernate.** macOS decides when to hibernate (`hibernatemode` is the system's, and there's no "hibernate now").
  Power saver is Low Power Mode, after one administrator prompt (MAC-FEATURES.md).
- **Noticing a call before macOS 14.2.** Only 14.2 and newer tell which apps record from a microphone; before that a
  meeting is started by hand ("Orbit, start meeting").

## Testing checklist (nobody has run it on a real Mac yet)

1. Open the DMG, drag or *Move to Applications*, launch: menu bar icon appears, window opens, title bar matches
   the dashboard in light and dark mode, window size/position survive a restart.
   Setup's first page: every permission row shows a state; each **Allow** shows macOS's prompt or opens the pane.
   Setup → Tailscale: all green with the App Store or Standalone Tailscale app (no `tailscale` CLI installed), and
   `orbit.log` has `listener: serving on 100.x.y.z:17800`; an iPhone on the same tailnet pairs from the QR.
2. Popover: click the icon (opens), click again or press Escape (closes), click outside (closes), ⌃⌥O.
3. Menu: every item; *Open at Login* tick follows System Settings → Login Items.
4. Pair a phone; from the phone: lock (Accessibility prompt), sleep, volume, mute, media with Music/Spotify open,
   ring (notification with Stop), shutdown with a delay then Cancel.
5. Notifications: a phone notification, a ringing call (Answer on phone / Decline buttons), click → opens Orbithread.
6. Send a file from the phone (lands in ~/Downloads/Orbit, quarantined); send files from the dashboard (file picker).
7. Clipboard sync both ways; app lock with Touch ID; a tel: link in Safari (asks before dialling).
8. Media island and calls: the notch and the invisible pill on each display, opening, controls, a ringing call on
   every display; screen view/control from a phone.
9. Log out of macOS while Orbithread runs: logout must not be blocked.
10. Built but never run (5.0): Settings → Island → *Show the time* (the time beside the notch and on an external
    display, 12/24-hour from System Settings, it ticks on the minute); with Tailscale and Wi-Fi off, the paired phone
    reaches the Mac over Bluetooth (`bluetooth: serving RFCOMM` and `link from … opened` in `orbit.log`); on the
    phone's card *Play <Mac>'s audio on <phone>* (Screen & System Audio Recording prompt), *Play <phone>'s audio
    here*, and with BlackHole 2ch installed *Use <phone> as <Mac>'s mic* (BlackHole becomes the default input, and
    the old one comes back 5 s after Stop); ringing connected AirPods / headphones from their card; a remote mic
    from this Mac into another PC (Microphone prompt).
11. Built but never run (5.0): voice commands. Settings → Voice commands → *Set up voice*: each step's line goes
    green in turn (download; the Microphone prompt, answer Allow; "Listening only to MacBook … Microphone" even with
    AirPods connected; "Heard “orbit pause”"; on), then "Voice is ready: say “Orbit, pause”" (`orbit.log`: no "load"
    or "has no" errors, "voice: set up"; the runtime lands in `…/Orbit/data/voice/sherpa-onnx-2.0.3-macos-*`, the
    `voice` folder is `drwx------`). Again after *Remove voice* with the Microphone turned off in System Settings: the
    mic step fails with *Open System Settings*; turn it on, *Retry* finishes. The same card on setup's permissions page
    (a fresh data folder). Then "Orbit, pause" with Music playing, training, a custom command; *Remove voice* empties
    `…/data/voice` and turns voice off. Each other speech model
    (Heavy, the Whispers): download, choose, a command, delete. Ask Claude with Claude Code installed (Terminal-free
    launch from the Dock, so the PATH is the system's): a question by voice, the answer on the island; *Read answers
    aloud* with a Mac voice (Test, speed, "Orbit, stop" while it reads) and with the natural voice. Meetings:
    "Orbit, start meeting" during a call in Zoom, Teams in the browser and FaceTime (Screen & System Audio
    Recording prompt; both sides in the transcript), "Orbit, answer that", the hotkey; *When a call starts: Ask*
    on macOS 14.2+ ("Meeting detected" with the app's name; ends 30 s after the call); *Record meetings* (WAV,
    transcript and notes in Orbithread Notes, no screenshots). Playing the Mac's sound on the phone during a meeting
    keeps both going.

Logs: `~/Library/Application Support/Orbit/data/` (`orbit.log`, and `crash.log` if the Go runtime crashed).
Run from Terminal for live output: `/Applications/Orbit.app/Contents/MacOS/Orbit --portable` (logs go to the file;
`--headless` runs the server only, logging to the terminal).
