# Orbithread features on macOS

✅ works on Mac · ⚠️ works with a limit · ❌ won't work on Mac (reason). Everything is untested on a real Mac until
the docs/MAC.md checklist has been run. Phone-only features (Android app, widgets, tiles, phone ↔ phone link, tags)
don't depend on the computer and work the same with a Mac.

## The board on Mac

The board replaces the dashboard’s earlier Home layouts. The menu bar window has the same widgets and
puts the area buttons at the bottom when narrow. Press ⌘K to find a device or action. The board shows
the same device pictures as the iPhone app. Open a phone or tablet and choose *More → Change its picture*
to put a wallpaper on its drawing. In *Settings → General*, choose how this Mac looks on your other devices.

## Devices & status
- ✅ One list of all devices (computers, phones, tablets, Bluetooth devices), online/offline, last seen, "4 of 6 online"
- ✅ Home groups Charging / Online / Offline, skeletons, empty state, compact popover layout, keyboard ↑/↓
- ✅ Mac battery ("Charging · 64%", "Full", charge-limit "Unplug — 80%"); "AC" on desktops
- ⚠️ Network line: type, IP, latency work. On macOS 14.4+ the Wi-Fi name comes from CoreWLAN once Location is
  allowed (Orbithread asks for it for the laptop's location); without Location it stays blank (Apple hides it). Built,
  not yet tried on a real Mac
- ⚠️ Bluetooth devices paired to the Mac: name, kind, connected, last used, and the battery of a connected one as
  macOS shows it (`ioreg` BatteryPercent for Magic Keyboard / Mouse / Trackpad, `system_profiler` for AirPods and
  Beats: the lower bud). No public API, so read from those tools at most once a minute; a device macOS shows no
  battery for has none. Built, not yet tried on a real Mac
- ✅ Computers find each other over Tailscale, "Other on tailnet", add by address, rename/hide, edit this Mac's name/type
- ✅ Pending timers on cards, learned/pinned actions, key-mismatch notes

## Power & machine control
- ⚠️ Shut down / Restart: macOS asks apps to quit (not forced: an app with unsaved work can stop it); asks once for Automation → System Events
- ✅ Sleep, Screen off, Keep awake, Cancel timer, sleep/shutdown timers
- ⚠️ Lock: exact after you allow Accessibility once; until then it turns the display off (locks only if your Mac asks for the password immediately)
- ⚠️ Sign out: macOS shows its own "quit apps" flow
- ❌ Hibernate: macOS decides when to hibernate itself (`pmset hibernatemode` belongs to the system and changes how
  sleep works, there is no "hibernate now"); Orbithread leaves it alone and Hibernate isn't offered
- ⚠️ Coding mode's system power saver = Low Power Mode (Orbithread power saver, Orbithread's own mode, works on every Mac) (`pmset lowpowermode`, or `powermode` on Macs with High Power Mode), built, not yet
  tried on a real Mac. Only on Macs that have it (read from `pmset -g custom`; listed only then). It needs root: the
  first time, macOS's own administrator prompt installs `/etc/sudoers.d/orbit-power`, a rule that lets your user run
  exactly `/usr/bin/pmset -a|-b|-c|-u lowpowermode|powermode 0|1|2` without a password (checked with `visudo`
  before it's put in place), and makes the change; afterwards no prompt. The prompt only shows while someone uses the
  Mac (input in the last 2 minutes): from a phone or Coding mode's schedule with nobody there it fails and says to
  turn it on once on the Mac. The value per power source (battery, charger, UPS) is saved in `powersave.json` and put
  back exactly, also after a crash or restart. Remove the rule with `sudo rm /etc/sudoers.d/orbit-power`
- ⚠️ *Keep the mouse smooth over Wi-Fi* (shared mouse; built, the command itself tried on a real Mac, the switch not yet):
  turns AirDrop's direct link (`awdl0`) off while a mouse is shared and on again 5 minutes after. AirDrop, Sidecar and
  AirPlay without a network don't find this Mac meanwhile. Turning it on installs `/etc/sudoers.d/orbit-wifi-<user id>`
  through macOS's administrator prompt, a rule for exactly `/sbin/ifconfig awdl0 down` and `up`. Remove it with
  `sudo rm /etc/sudoers.d/orbit-wifi-$(id -u)`
- ⚠️ Coding mode (built, not yet tried on a real Mac): Low Power Mode as its power saver; keep awake
  (`caffeinate -s`) and, only with *Turn the screen off* on, the screen off after the set minutes; **efficiency mode** = macOS's background policy
  (`setpriority(PRIO_DARWIN_PROCESS, PRIO_DARWIN_BG)`, what `taskpolicy -b -p` sets: background QoS, CPU and disk
  throttled, efficiency cores on Apple silicon) for your own browsers, chat and sync apps, taken away again when the
  mode ends; never terminals, shells, editors, runtimes or agents (Mac names are added to the default lists: an
  existing setup gets them with *Reset to defaults*); the **power hog watchdog** and auto-kill from `ps` every
  minute, CPU only; **sleep at night** (`pmset sleepnow`). Closing a hog sends SIGTERM, then SIGKILL after the grace
  time; *Restart it* reopens the app bundle only
- ❌ Coding mode's CPU boost and CPU cap: macOS has no per-user processor settings (Low Power Mode is what lowers the
  clocks). GPU per program: only `powermetrics`, which needs root every time, so the watchdog's GPU limit isn't used.
  App Nap itself can't be forced on another app (the background policy is the closest)
- ✅ Custom commands, Wake-on-LAN sending, wake routing, learned MACs
- ⚠️ Waking a Mac by Wake-on-LAN: only with "Wake for network access" on, reliable mainly on Ethernet/desktops
- ✅ Menu bar Lock / Sleep, "Lock all PCs"
- ⚠️ Walk-away lock: phones rarely stay Bluetooth-connected to a Mac unless Orbithread's Bluetooth link (below; built, not yet tried on a real Mac) holds one open, so it can misfire — leave off until tested
- ✅ Charge-limit reminder

## Media, volume & audio
- ✅ Volume up/down/set, mute, "Mute this PC" toggle
- ⚠️ Play/pause/next/previous/seek and Now playing of the Mac: Music, Spotify and Cider only (no public API for browsers, YouTube, other apps); album art for Music and Cider; asks once per app (Cider: Settings → Island → Connect)
- ⚠️ Pause media on an incoming call / media sync: Music, Spotify and Cider only
- ⚠️ Audio devices: choose the Mac's output device ✅; microphones (the default input, `GET /api/audio`, `PUT /api/audio/default`): built, not yet tried on a real Mac
- ✅ Island: lives in the notch (on a display without one, the look's resting shape at the top centre, or an invisible pill when it rests Hidden) on every display, opens when the pointer rests there or on a new song, auto-hide, swipe up to tuck away, settings inside it, opening style, snooze; play/pause flips on the click; Music and Spotify changes show at once; calls show in the card and fold beside the notch. No dragging on the Mac
- ⚠️ [Island site extensions](ISLAND-EXTENSIONS.md) on macOS 14+. Import a local file, launch a website from
  Shortcuts or Settings and choose reminder times. The WebKit fixture checks isolation and removal.
  Sign-in and keyboard behavior depend on the site.
- ⚠️ Island clock ("Show the time", Settings → Island): built, not yet tried on a real Mac. Tucked away, the time
  sits in a wing beside the notch (on a display without one, a small pill the menu bar's height), in the Mac's 12- or
  24-hour setting; off, nothing shows until the island opens
- ⚠️ Island look (Settings → Island, docs/SYNC.md 2f): built, compiled and vetted, not yet run on a real Mac. The
  resting shape (Notch, Pill, Line or Hidden) on a display without a notch; beside a notch the notch is the rest
  shape. The open card's player (Compact, Card, Wide, Cover), the accent and the corners follow the look; the
  island stays dark (the notch's black). Not on the Mac yet: the background, outlines, shortcut tiles, shortcuts beside the island, and the Card's times
- ✅ Controlling other devices' media from the Mac

## Find, ring & location
- ✅ Ring the Mac (looping sound + notification with Stop)
- ✅ Find my phone from the menu bar, ⌃⌥O, palette
- ⚠️ Ring headphones/speakers connected to the Mac: built, not yet tried on a real Mac (the find tone on that
  device's own output through Audio Queue; the default output, volume and mute stay as they are)
- ✅ Laptop location (asks once for Location)
- ⚠️ "Last seen" location of an accessory that disconnected from the Mac: works only if location is on

## Notifications
- ✅ Phone notifications as Mac notifications + dashboard notification centre (groups, unread, copy code, dismiss → dismissed on phone)
- ⚠️ Reply to phone notifications and press their buttons: in the dashboard's notification centre, or in the Mac
  notification (Reply, then Send: a UNTextInputNotificationAction, routed like a Windows toast's reply box). Built,
  not yet tried on a real Mac
- ⚠️ Do Not Disturb sync (no public API for Focus; built, not yet tried on a real Mac): Orbithread reads the Focus you
  turn on by hand from `~/Library/DoNotDisturb/DB/Assertions.json`, which needs Full Disk Access (setup's
  permission list has the row; a scheduled Focus isn't seen). To let your other devices switch it, make two
  shortcuts in the Shortcuts app, each with one *Set Focus* action: **Orbit Focus On** (Do Not Disturb, On, until
  turned off) and **Orbit Focus Off** (Do Not Disturb, Off); Orbithread runs them with `shortcuts run`. Without them it
  only silences its own notifications when your other devices go quiet

## Clipboard, links & files
- ✅ Two-way clipboard sync (skips password-manager clips), "Send clipboard to phones"
- ✅ Images in clipboard sync (PROTOCOL 41): `public.png`, or `public.tiff` converted to PNG; received images go on
  the pasteboard as `public.png` and into the clipboard history with a thumbnail (unverified on a Mac: built from the
  same pasteboard calls as the screenshot Copy)
- ✅ Send files (drag onto a card, file picker), received files in ~/Downloads/Orbit with quarantine, links never auto-open
- ⚠️ Files copied between PCs in a screen session (PROTOCOL 20.7): Finder's Copy (file URLs on the pasteboard) goes
  to the other PC, and files from it paste in Finder with ⌘V. Built, not yet tried on a real Mac

## SMS & calls
- ✅ Read and reply to SMS, contacts, dial from the palette, tel: links (the island asks before dialling)
- ✅ Incoming calls: in the island's card, on every display while ringing, with Answer on phone / Decline / Hang up (the call stays on the phone, as on Windows)

## Screen view & control
- ⚠️ See / control the Mac from a phone or PC: asks for Screen Recording and Accessibility. Capture is ScreenCaptureKit
  (frames only when the screen changes; the JPEG tiles of PROTOCOL 20.5 fall back to the retired Quartz capture only
  when ScreenCaptureKit can't start). Built and vetted, not yet run on a real Mac
- ⚠️ H.264 video stream to a PC viewer (PROTOCOL 20.6, up to 60 fps, adaptive bitrate): built, not yet run on a real
  Mac. VideoToolbox's hardware encoder with low-latency rate control, else Apple's software encoder (the encoder runs
  in CI on macOS); BT.709, the same records as Windows. The pointer is the viewer's own: its position follows the
  Mac's, its shape is always the arrow (macOS has no public API for another app's cursor)
- ⚠️ Share one window (PROTOCOL 20.6): built, not yet run on a real Mac. The apps' windows on screen with their icons;
  like Windows, the window's display is captured and cut to the window's frame (a window in front of it shows).
  Focus and "fit to the viewer" go through Accessibility. Minimised windows and windows on another Space aren't listed;
  no Windows-key grab (no such key to keep from macOS)
- ⚠️ Pop-out viewer window (another PC's screen in a window of its own): built, not yet run on a real Mac. Full screen
  through the page or the window's green button
- ✅ Use the Mac to view/control another computer (window grows to ~85 %), consent dialog, "Screen shared · Stop" banner, control switch
- ⚠️ Remote (phone as trackpad/keyboard for the Mac): needs Accessibility
- ⚠️ Privacy mode turns on by itself while a meeting app or browser shares this screen (PROTOCOL 48): their sharing
  bars are found by window title (CGWindowList), which macOS shows only with Screen & System Audio Recording.
  Built, not yet tried on a real Mac
- ⚠️ Remote mic (virtual cable) in either direction: built, not yet tried on a real Mac. Sending the Mac's mic asks
  for Microphone; receiving needs a virtual cable you install yourself (BlackHole, free, GPL-3.0; VB-CABLE for Mac
  or Loopback work too), made the default microphone while it plays. Orbithread never installs a driver

## Voice, Ask Claude and meetings
- ⚠️ Voice commands ("Orbit, pause", wake word "Orbit", the microphone chosen in Settings, never the default device):
  built, not yet tried on a real Mac. The speech runtime (sherpa-onnx 2.0.3 for the Mac's processor, 9–10 MB) is
  downloaded on first use with the speech models, checked by SHA-256, into `~/Library/Application Support/Orbit/data/voice`;
  macOS asks for the Microphone the first time. Commands an action macOS lacks are refused as on any Mac
- ⚠️ *Set up voice* (Settings → Voice commands, and setup's permissions page): one button downloads, asks for the
  Microphone (or shows the button to System Settings), picks the Mac's own microphone, tests the model on a sample of
  "Orbit, pause" made by `say` into a file (nothing is played) and turns voice on; each step retries on its own.
  *Remove voice* deletes the runtime and every model. Built, not yet tried on a real Mac
- ⚠️ Speech models (Light, Heavy, Whisper distil / turbo / large): built, not yet tried on a real Mac; the same files
  as on Windows. How fast each reads on Apple silicon or Intel hasn't been measured
- ⚠️ Ask Claude, read aloud or not: built, not yet tried on a real Mac. Finds Claude Code on the PATH, in
  `~/.local/bin`, `~/.claude/local`, Homebrew's folders or `~/.npm-global/bin`. Answers are read by macOS's own voices
  (`say`; Settings lists them as "Mac voice") or by the natural voice
- ⚠️ Meetings ("Orbit, start meeting", "Orbit, answer that", the hotkey): built, not yet tried on a real Mac. What the
  Mac plays is heard through ScreenCaptureKit (Screen & System Audio Recording); without that permission the meeting
  goes on with the microphone alone
- ⚠️ A call starts a meeting (Ask / Start by itself): built, not yet tried on a real Mac; macOS 14.2 or newer (Core
  Audio tells which apps record). On 14.0–14.1 calls aren't noticed: start the meeting by hand
- ⚠️ Recording meetings: audio, transcript and Claude's notes as on Windows, built, not yet tried on a real Mac
- ⚠️ Screenshots of the meeting window (or the whole screen, Settings): built, not yet run on a real Mac.
  ScreenCaptureKit's SCScreenshotManager draws the window on its own (never what's in front of it, never while it's
  minimised); needs Screen & System Audio Recording. Zoom (`zoom.us`), Teams, Chrome, Edge, Brave and the other call
  apps are known by their Mac program names
- ⚠️ Dictation (Settings → Voice → Dictation): built, compiled and vetted, not yet tried on a real Mac. The same
  pipeline as Windows (the microphone and speech model of voice commands, stacking, Claude's cleanup, Your words,
  Copy). The shortcuts are modifier keys alone, read by a listen-only event tap that never swallows or changes a key:
  Fn (🌐) (suggested for holding; set System Settings → Keyboard → "Press 🌐 key to" to "Do Nothing", or macOS acts
  on it too), Control+Option (suggested for hands-free) or Control+Option+Command. Text is typed into the app in
  front as Unicode keyboard events once Shift, Control, Option and Command are let go. Both need Accessibility (the
  permission Lock asks for; setup's permissions page lists it): without it Settings says so beside the shortcut, the
  text shows with **Copy**, and the shortcuts start working once macOS allows it (a restart of Orbithread may be needed).
  Not on the Mac: *Show at the pointer*

## Phone ↔ PC media links
- ⚠️ A phone's screen on the Mac (over adb): the same code as Windows, with adb from Homebrew or the Android SDK;
  not yet run on a Mac
- ⚠️ Phone as the Mac's microphone, the Mac's sound on the phone, the phone's sound on the Mac's speakers: built, not
  yet tried on a real Mac. The phone's mic needs BlackHole (as above); the Mac's sound is captured with
  ScreenCaptureKit (asks for Screen & System Audio Recording; macOS 15 may remind you monthly that Orbithread records the
  screen); the phone's sound plays on the default output through Audio Queue

## Day-to-day UX
- ⚠️ Gaming mode's automatic switch: on while the frontmost app is a game (Games category in its Info.plist, or in
  a Steam library) with a window covering a display. Built, not yet tried on a real Mac
- ✅ Quick row, scenes (incl. Goodnight), command palette (⌘K), Undo, hold-to-confirm, inline feedback, shortcuts, onboarding, light/dark, reduced motion
- ✅ Setup's first page lists every macOS permission Orbithread uses with its state and a button (macOS's prompt, or the
  right System Settings pane); Local Network can't be read by apps, so it says so
- ✅ Orbithread Notes, AI agents (MCP server, hooks, the agent inbox): the same code on every PC

## The app itself
- ✅ "Move to Applications" install, Open at Login, single instance, reopening shows the window
- ✅ Menu bar item (click = popover, right-click = menu), dashboard window, ⌘C/⌘V/⌘W/⌘Q, ⌃⌥O global shortcut
- ⚠️ Dock menu (Jump List) and unread badge: only while the window is open (Orbithread is menu-bar-only otherwise)
- ❌ Taskbar media buttons (no Mac equivalent)
- ✅ App lock: PIN or Touch ID / password
- ✅ Actionable notifications, consent prompts, settings, CLI (`Orbit.app/Contents/MacOS/Orbit status|devices|uninstall …`)
- ✅ One universal app (Apple silicon + Intel), macOS 14+
- ⚠️ Uninstall: `Orbit uninstall` is clean; dragging to the Trash leaves the Login Item entry (harmless)
- ✅ Updating: open the new DMG; Orbithread offers Update in one click (no platform updates itself since 4.7)

## Connections & security
- ✅ Tailscale: the App Store and Standalone apps (Orbithread runs the app's own executable as the CLI with
  `TAILSCALE_BE_CLI=1`; earlier builds opened the Tailscale app instead, so the Mac had no Tailscale address to
  listen on and phones couldn't reach it unless the Standalone app's CLI was installed) and Homebrew's `tailscale`
- ✅ Home network (macOS may ask to allow incoming connections). A trusted network is recognised by its router's MAC and address range (`netstat -rn`, `arp -an`), not by `en0`; trusted before 4.9 → trust it once more in Settings → Connections. ⚠️ Not yet run on a real Mac (parsers tested with recorded output)
- ⚠️ Bluetooth link to the phone (RFCOMM fallback): built, not yet tried on a real Mac. The same service, handshake
  and limits as Windows (IOBluetooth: an SDP record and RFCOMM channel; a device not paired with the Mac is turned
  away); asks for Bluetooth
- ✅ Tailscale-only access + whois, per-device pairing/codes/QR, Allow/Ask/Deny, consent dialog, rate limits
- ✅ Secrets encrypted with a Keychain key, same-user check for the dashboard, per-user control socket, locked-down web view, quarantine on received files
