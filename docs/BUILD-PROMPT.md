# One-prompt build brief for Orbithread

Paste everything below the line into a fresh coding agent with an empty repo. It is written so the agent can build
Orbithread end to end without asking questions. Ship milestone by milestone, keeping each one green before the next.

---

You are building **Orbithread**: a private, self-hosted, KDE-Connect-style remote for one person's own devices (Windows
PCs, Macs, Android phones). Its job is to see, control, and link every device the user owns, plus every Bluetooth
accessory paired to them, over their own Tailscale tailnet. It has no cloud, no accounts, no telemetry and no
third-party servers. Work autonomously, make sensible defaults, and don't stop to ask. Write a contract doc first,
then code, then tests, then docs again.

## 0. Ground rules

- **Repo layout:** `agent/` (Go), `agent/web/ui` (Svelte 5 + TS + Vite, built into `agent/web/static` and embedded
  with `go:embed`), `android/` (Kotlin, Gradle, modules `app` + `shared`), `design/` (tokens.json + lucide SVGs +
  `gen-tokens.mjs` → CSS vars + Kotlin colors), `docs/`, and a top-level `build.sh`.
- **Docs are contracts. Keep them in lockstep with the code:**
  - `docs/PROTOCOL.md`: numbered sections, one per feature, each giving models, endpoints, messages and permissions.
  - `docs/TRANSPARENCY.md`: every OS-visible thing the app does (registry, files, firewall, APIs used, how to undo it).
  - `docs/FEATURES.md`: user-facing list, tagged [PC]/[Phone]/[All].
  - `docs/DESIGN.md`: tokens and UI rules.
  - `docs/SYNC.md`: what syncs between devices.
  - `docs/HANDOVER.md`: state, open work, how to build.
- **Code rules:**
  - Small functions.
  - Comments reference the PROTOCOL section (`// PROTOCOL 25.3`).
  - Make the core compile on Linux with stub platform files (`*_other.go`) so tests and a `--demo --headless`
    dashboard run in CI/WSL. (Historical: Linux has since become a supported platform, docs/LINUX.md.)
- **Banned:**
  - Packers, obfuscation, telemetry, hidden processes or shells.
  - In-memory DLL loading. Write your own tiny WebView2 loader.
  - Global keyboard hooks, except the visible capture while remote-controlling full screen.
  - Android overlay and READ_LOGS permissions.
- **Every milestone ends with:**
  - `go vet` for GOOS=windows/darwin/linux, plus `go test ./...`.
  - `npm test` (vitest) and `svelte-check` with 0 errors.
  - `./gradlew :shared:testDebugUnitTest :app:assembleGithubRelease :app:lintGithubDebug`.

## 1. Stack and footprint

- **Agent (one Go binary, `CGO_ENABLED=0`):** Windows amd64 + arm64 (`go-winres` for icon/manifest/version info),
  and macOS universal (arm64 + x86_64). Windows APIs via `golang.org/x/sys/windows` + syscall/COM vtables. macOS via
  a purego Objective-C bridge (`internal/cocoa`). Target size ~10 MB, ~20 MB RAM idle.
- **Windows UI:**
  - Tray icon + WebView2 window (420×720, min 360×520) that serves the Svelte dashboard.
  - Left-click on the tray opens a compact flyout above the tray. Double-click opens the full window.
  - Native layered "pill" windows (Win32 + GDI+ / D2D) for the call popup and the media/notification "island".
- **macOS UI:** menu bar item + WKWebView window, same dashboard.
- **Android:**
  - Kotlin, Jetpack Compose, Glance widgets, Quick Settings tiles, app shortcuts, kotlinx.serialization.
  - minSdk 26, target latest.
  - `shared` module: pure-Kotlin models, API client and protocol helpers, fully unit-tested.
  - R8 shrink.
- **Design:** shadcn "zinc" / Geist look. Near-black canvas `#09090b`, panel `#18181b`, hairline borders `#27272a`,
  no shadows, white primary button, ok `#22c55e`, warn `#eab308`, bad `#f97316`, danger `#ef4444`, radius 12/8/999,
  4 px grid, lucide icons stroke 2, 120–160 ms ease-out motion, reduced-motion respected, 44 px / 48 dp touch
  targets, dark + light themes following the system.

## 2. Network, identity, security (build this first; everything depends on it)

- **Listening:** HTTP API on port **17800**, bound only to loopback + this machine's Tailscale IPs.
  - Accept only peers whose `tailscale whois` login equals the local user's. Refuse tagged and shared-in nodes.
  - Install one firewall rule allowing 17800 only from 100.64.0.0/10 (one UAC prompt).
- **Pairing:**
  - "Pair a device" shows an 8-char one-time code + QR (5 min, single use, 5 tries, 5 attempts/min).
  - QR URI carries name, Tailscale address, LAN address + TLS key pin, and Bluetooth address.
  - Each pairing mints a per-device token pinned to that Tailscale node. Store incoming tokens hashed and outgoing
    tokens DPAPI-encrypted (Keychain on mac). Allow up to 32 paired devices.
  - PC↔PC pairing is one step and works both ways.
- **Permissions:** per paired device, each one allow | ask | deny. The categories are: power, media, ring, wake,
  notify, clipboard, files, telephony, location, scenes, relay, screen view, screen control.
  - "ask" shows a topmost consent dialog (30 s, default Deny, "Always allow").
  - Rate limit: 10 bad tokens/min/IP, with a toast.
- **Local dashboard auth:** one-time launch link + same-user session cookie. A per-user named pipe handles
  show/quit/single-instance. Launching a newer copy replaces the old one.
- **Fallback transports, in client order Tailscale → home LAN → Bluetooth:**
  - **Home LAN (off by default):** HTTPS with TLS 1.3, key pinned at pairing, UDP rediscovery, only on trusted networks.
  - **Bluetooth RFCOMM (on by default):** the same HTTP framed over RFCOMM. The phone keeps one warm link
    (keep-alive 75 s) once Tailscale and LAN have both failed.
- **Phone↔phone:** each phone runs its own tiny HTTPS server on 17802 (pinned TLS, QR pairing), so phones can link
  without a PC.
- **Files:** received files get Mark-of-the-Web; risky extensions get `.download`; names are sanitised; 512 MB max.
  Links never auto-open, and links to loopback or private hosts are refused.
- **Logs:** never log secrets, numbers or message text.

## 3. Core model and API

- **Device model:**
  - id, name, kind (pc/laptop/phone/tablet/server/accessory subtypes), online, lastSeen.
  - battery {level, charging, full, limit}, network {transport, ssid, signal, latencyMs, via}, accessories[]
    (nested under their host, de-duplicated by address).
  - caps, trust, primary, nowPlaying, timers, location.
- **Endpoints:** `GET /api/devices` (merged view of every agent and phone), actions `POST /api/devices/{id}/action`
  with an `actionId`. Retries run once (dedupe cache). A lifecycle of queued/running/done/failed goes over SSE.
- **SSE `GET /api/events` drives all live UI:** each named event sends a snapshot part. The dashboard store is a
  Svelte 5 runes module that applies snapshots + events.
- **Messages (`POST /api/msg`):** `{id, type, from, fromName, to, body, at}` with `to = deviceId | "*"`.
  - The agent relays them to other paired PCs and to each paired phone's inbox.
  - Phones long-poll the inbox (25 s) in the background and refresh every 10 s in the foreground.
  - Dedupe by id. Each message type maps to a permission (default notify).
- **Discovery:** `tailscale status` every 30 s, PC↔PC probe every 20 s. Non-Orbithread tailnet nodes go in an
  "Other on tailnet" group as ping-only tiles.
- **Config:** `%LOCALAPPDATA%\Orbit\config.json` (and the mac equivalent). Custom commands live only here, are never
  sent over the network, and run visibly.

## 4. Features (one PROTOCOL section each, build roughly in this order)

1. **Status:** battery, network and latency of every device + every Bluetooth accessory on phones and PCs.
   - Kind is inferred from name, Class of Device, BLE appearance and services.
   - Windows last-connected time.
   - Grouping: Charging → Online → Offline.
   - Header "4 of 6 online · 2 charging".
   - Skeletons, empty states, add-by-address (online if 17800/445/3389/22/80 answers).
2. **Power:** shut down/restart (optional delay, 10 s Undo instead of "are you sure"), sleep, hibernate, lock, sign
   out (hold-to-confirm 600 ms), screen off, cancel timer, keep awake, Power saver (plan + efficiency + energy saver,
   restores exact prior settings), "Lock all PCs", walk-away lock (phone BT gone 30 s–10 min), charge-limit reminder.
3. **Wake-on-LAN:** the magic packet goes to ports 9 and 7 on the broadcast, 255.255.255.255 and every LAN
   interface. It is sent by the phone when on home Wi-Fi and by every online PC. MACs are learned automatically.
4. **Media:**
   - Windows SMTC now-playing in-process (app, track, art, position).
   - Controls, volume/mute.
   - Audio devices grouped by physical device; set default output.
   - The phone's own media is shared via NotificationListener.
   - Per-device mini/full players with seek.
   - Pause every PC's media on an incoming call.
5. **Find:**
   - Ring a PC (looping alarm), ring a phone (full volume + vibration, volume restored after).
   - Ring earbuds: tone on that device's own WASAPI endpoint, three rising beeps getting louder over 12 s.
   - Last-seen place of every accessory.
   - Left-behind: phone moved > 200 m within 30 min of an accessory disconnecting.
   - "Find my phone" from the tray / R key.
6. **Notification sync:**
   - Phone notifications become Windows toasts + a dashboard drawer (grouped by app, unread, copy code, dismiss syncs back).
   - Skip ongoing, summaries, SystemUI, banking/security and excluded apps.
   - One-time codes are hidden unless allowed.
7. **Clipboard and files:**
   - Two-way clipboard sync (≤ 1 MB, echo-suppressed, sensitive clips skipped) plus a clipboard history per PC.
   - Android share sheet → any device or all; drag-drop onto a device card.
   - Files land in Downloads/Orbit.
8. **SMS and calls (PC dashboard + the phone only):**
   - Threads, reply, contacts, recents.
   - Native topmost call popup that never steals focus: Answer on phone / Decline; hang up from the PC. The call
     always stays on the phone.
   - `tel:` handler; `Orbit.exe dial`.
   - Remote dial asks on the phone unless started at a paired PC.
9. **Screen:**
   - Phone viewer: MJPEG with unchanged frames skipped; trackpad and touch modes, sticky modifiers, keyboard bar.
   - PC→PC: H.264 (DXGI Desktop Duplication → NV12 → Media Foundation encoder, hardware first) streamed as
     length-prefixed records, decoded with WebCodecs, with ack-based rate control.
   - One-window sharing; one streamed POST input pipe per session.
   - Consent dialog + topmost "Screen shared · Stop" banner; max 2 viewers.
   - Phone screen on a PC via adb `screenrecord` with a strict allow-list of adb commands.
10. **Scenes / Quick / palette:**
    - Named action lists with per-step delay, synced across PCs.
    - Up to 9 pinned Quick buttons (keys 1–9).
    - Ctrl+K command palette that understands synonyms/typos/delays ("shutdown pc in 30", "call mom").
    - Each card shows its 3 learned most-used actions.
11. **No self-update:**
    - Orbithread never updates itself. Each device installs a new version by hand: the release page, the Microsoft Store
      or Google Play. Settings → About says so.
    - Running a newer `Orbithread.exe` offers to replace the installed copy, keeping the old one as `Orbit.previous.exe`.
12. **Windows shell:**
    - AppUserModelID "Orbit" shared by window/Start/taskbar/toasts.
    - Jump List with devices.
    - Taskbar badge with unread count + thumbnail media buttons.
    - Win+Alt+O hotkey.
    - Self-install to `%LOCALAPPDATA%\Programs\Orbit` (Run key, Start shortcut, Apps entry, `tel:` registration).
    - `uninstall [--purge]` removes all of it.
13. **Island:** a native movable pill at the screen edge for now-playing, calls, timers, meetings, one-time codes and
    alerts (cards with buttons via `ShowCard/HideCard`). It has hover-open, auto-hide, swipe-to-close with spring
    physics, and is positioned per monitor.
14. **Calendar, timers and focus:**
    - Phone calendar → PC meeting cards.
    - Timers and focus timers synced everywhere.
    - **Focus:** `GET/POST /api/focus`, allowed from the local session or a paired device with `media` permission.
      Starting focus anywhere turns it on everywhere and turns on **Windows Do Not Disturb**. See the gotcha in §5.
    - The phone has a "Focus / End focus" chip.
15. **Smart rules:** triggers (phone arrives home, call starts, BT connects, …) → actions, with JSON config + editor.
16. **Developer flow:** run saved commands with streamed output, watch a long job and notify when it
    finishes, wake-to-coding scene.
17. **Phone↔PC media links:**
    - Phone mic → PC.
    - **PC audio → phone** (WASAPI loopback streamed to the phone's `USAGE_MEDIA` track, so it follows the phone's
      Bluetooth earbuds; the PC's speakers are muted while it streams).
    - Phone camera as a PC source; screenshots.
    - **One tap "Play on this phone"** headphones button in the player and the Now-playing widget toggles it (it
      starts a foreground service with `ACTION_TOGGLE`).
18. **Screenshots:** PC screenshots go to the phone automatically, the phone can grab any PC's screen, and any device
    can send to any device with "Copy first".
19. **Left-behind alerts on every device:**
    - **Message:** `left_behind` sent to `"*"` with body `{id, on, item, kind, owner, ownerName, place, lat, lon, at,
      by, snoozeUntil}`.
    - **Every PC:**
      - Opens the dashboard full screen with a red overlay: "It's with me / I know where", "Snooze all 1 h", Map.
      - Shows a sticky island card.
      - Loops a short in-memory WAV beep (two 140 ms 1760 Hz tones every 1.5 s; `PlaySoundW SND_MEMORY|ASYNC|LOOP`,
        afplay on mac) that stops after 3 min.
    - **Every phone:**
      - Full-screen-intent notification (CATEGORY_ALARM, bypass DND) launches an activity that shows over the lock
        screen and turns the screen on.
      - Soft beep on `USAGE_ALARM`; alarm volume is raised to 60 % if lower, then restored.
      - Repeating vibration `[0,400,250,400,1200]`; stops after 3 min.
    - **Dismiss on any device** broadcasts `on=false` and clears it everywhere. A dismissed id never re-alerts.
    - **Snooze all** suppresses new alerts everywhere for 1 h (clamped to 24 h max).

## 5. Platform gotchas already solved (don't rediscover them)

- **Windows DND / Focus Assist:**
  - `SHQueryUserNotificationState` is read-only, and Windows 11's shell ignores WNF writes.
  - **Use the QuietHoursSettings COM server instead:** CLSID `{F53321FA-34F8-4B7F-B9A3-361877CB94CF}`, IID
    `{6BFF4732-81EC-4FFB-AE67-B6C1BC29631F}`, `CLSCTX_LOCAL_SERVER`.
  - vtable slot 3 = `GetUserSelectedProfile(out LPWSTR)` (free the string with CoTaskMemFree), slot 4 =
    `SetUserSelectedProfile(LPCWSTR)`.
  - Profiles: `Microsoft.QuietHoursProfile.Unrestricted` (off) and `Microsoft.QuietHoursProfile.PriorityOnly` (on).
  - Read the profile back after setting it; retry a failed probe at most once a minute.
  - Document it in TRANSPARENCY as an undocumented-but-only-option API.
- **WebView2:** load `WebView2Loader` behaviour yourself (find the runtime via registry, call
  `CreateCoreWebView2EnvironmentWithOptions` from `EmbeddedBrowserWebView.dll`). Lock it down: no devtools, no
  context menu, no external navigation.
- **Android 14+:** full-screen intents need the `USE_FULL_SCREEN_INTENT` permission. Foreground service types are
  required (`mediaPlayback`, `microphone`, `connectedDevice`). Restricted settings must be allowed before
  notification access.
- **Notification permissions, phone setup:** Notifications, Nearby devices, Location "all the time", Battery
  Unrestricted, Notification access.

## 6. Dashboard (Svelte 5)

- Device cards with 3 actions, an expandable sheet per device, a now-playing strip, a Quick row, a notification
  drawer (N), a messages/calls/screen sheet (M/C/S), the palette (Ctrl+K), settings (connections, permissions per
  device, app lock PIN/Windows Hello, keyboard help, About) and a 3-step onboarding + tour.
- Inline button feedback (spinner → ✓ / error); no blocking dialogs.
- `POST /api/app/window {"mode":"full"|"normal"}` lets the UI ask the native window to cover the monitor.

## 7. Android app

- **Tabs:** Home · Messages · Calls · Settings.
- **Home:** device cards with swipe left (lock/sleep) and right (ring), a players section, a shortcuts row (Focus
  first), and a phone deck for paired phones.
- **Widgets:** Status, Control (one PC), Quick (first 4), Now playing (with prev/play/next + "Play on this phone").
- **QS tiles:** Send clipboard, Ring PC, Favourite scene, Media on PC.
- **App shortcuts:** Lock PC, Goodnight, Send clipboard, Ring PC.
- **Background service:** ongoing notification "Orbithread · 3 of 6 online"; starts on boot.
- **Repository pattern:** `OrbitRepository` calls agents in order (online first, home agent sticky) and returns
  `ActionOutcome(ok, text)` for toasts.
- **Debug build** has a demo mode with fake devices.

## 8. Build and release

- **Command:** `VERSION=x.y.z ./build.sh`.
- **Outputs, all in `dist/`:**
  - `Orbithread.exe` and `Orbithread-arm64.exe`.
  - `Orbithread-mac.zip` and `Orbithread.dmg` (genisoimage).
  - `Orbithread-phone.apk` (release-signed).
  - `SHA256SUMS`.
- **Reproducible builds:** `-trimpath`, fixed buildid, stripped.
- **Install on a Windows PC:** `Orbit.exe install --quiet` from the release folder. New versions are installed the
  same way on each device.

## 9. Definition of done

- All test suites green, `svelte-check` 0 errors, Android lint 0 errors.
- Each feature has its PROTOCOL section, TRANSPARENCY rows and FEATURES lines.
- A handover doc lists what was verified on real hardware vs. only in tests.
- The final report is short: version built, where installed, what is untested.
