# Changelog

What changed in each Orbit release. The same highlights show in the apps under **What's new**
(`agent/web/ui/src/lib/shared/releases.json`); [docs/FEATURES.md](docs/FEATURES.md) lists everything Orbit does.

## 4.9.1

Mac fixes: macOS permissions and notifications now take, and phones stay connected over Tailscale IPv6.

### Mac

- **Accessibility, Screen Recording and notifications work.** The Mac app was signed only as `a.out`, so macOS
  never matched a grant to Orbit: Accessibility showed on in System Settings and off in Orbit, and notifications
  were refused without asking. The app is now signed as `dev.orbit.mac`.
- **Open Settings puts this Orbit in the list.** Pressing it for Accessibility or Screen Recording now asks macOS
  first, so the current Orbit shows up in System Settings instead of a row left by an older version.
- **Turned it on and Orbit still says no?** macOS gives the running Orbit the new answer only after a restart. The
  permission row now says to quit and reopen Orbit.
- **No more dropped connections over IPv6.** Orbit took the Mac's own Tailscale IPv6 address for broken (macOS
  never connects a Mac to itself over it) and reopened it every 30 seconds.

**Updating from an older Mac version:** macOS remembers the refused notifications. Turn Orbit on once in System
Settings → Notifications, and grant Accessibility again from Orbit (Open Settings, then quit and reopen Orbit).

### Everywhere

- A refused pairing (wrong or expired code, too many tries, a device id in use) is now logged on the PC with the
  reason.

## 4.9.0

Approve your agents from anywhere: Claude Code and Codex permission prompts on the island or your phone, status
from Gemini CLI, Cursor, Copilot CLI and opencode, and agents on your other machines through your PC. On the device
side: reply to phone notifications from a PC, images in clipboard sync, resumable transfers with folders, your
phone's photos on the PC, and the battery ring in the Windows taskbar.

### AI agents

- **Approve Claude Code from the island or your phone.** `orbit hook` plugs into Claude Code's own hooks, no MCP
  setup. When Claude wants to run a command or edit a file: Allow / Deny / Terminal on the island at your PC, or the
  question on your phone when you're away. When the island can't show all of it (several lines, a long command, a
  file edit) it says Review, and you allow from the page that shows everything. No answer in time and Claude asks in
  its terminal as usual; Orbit never allows anything by itself. Quiet hours, gaming mode and muted agents apply.
- **"Claude finished" and "Claude needs you"** on the island at the PC, on your phone when away.
- **Running now** in the Agent inbox: every agent session Orbit hears from (hooks and MCP), working, needs you or done.
- `orbit hook install claude --write` adds the hooks to `~/.claude/settings.json` (backup first, your other hooks
  stay); `orbit hook uninstall claude --write` takes them out. `orbit hook install codex` prints Codex's `notify` line.
- **More agents through their own hooks.** `orbit hook install codex|gemini|cursor|copilot|opencode --write` sets up
  Codex, Gemini CLI, Cursor, GitHub Copilot CLI and opencode (1.x, as a small plugin) the same way: backup first,
  your other hooks stay, `uninstall` takes them out. Codex's permission prompts get Allow / Deny on the island or your
  phone like Claude Code's (trust Orbit's hooks once in Codex's `/hooks`). The others show started, needs you and
  finished, and you approve in the agent: their hooks can't answer a prompt, or fire for every tool call.
- **Session steps.** Running now shows what each session did lately: your prompts and the tools that ran, one line
  each (the command, the file), the last 20. Kept in memory on the PC only (not sent to phones), never notified;
  no file contents or tool output, and tokens, passwords and URL queries are blanked out.
- **Agents on other machines.** Claude Code on a server, cloud VM, second laptop or Raspberry Pi of your tailnet
  reaches you through the Orbit on your PC: Settings → Notes → For AI agents → *Agents on other machines* → Add shows
  a one-time code; run `orbit agent-pair <pc> <code>` there, then `orbit mcp --remote <pc>` (and `orbit hook --remote
  <pc>`). Only the `orbit` program is needed there. Its token only carries messages (plus calls and notes if you
  switch them on), works only from that machine, and stops at once when you remove it.
### Your devices

- **Reply to phone notifications from your PC.** WhatsApp, Telegram, Signal, Messages and other apps with a reply
  button get a reply box in the notification centre (Enter sends, Esc cancels) and in the Windows toast.
- **Phone notification buttons on the PC.** Mark as read, Archive, Like… show in the notification centre too. The
  phone decides: buttons of banking and security apps and of notifications with a hidden code never reach a PC, and a
  request that didn't come from a paired PC's own screen asks on the phone first. Switch it off on the phone in
  Settings → Modules → Notifications → *Replies from PCs*.
- **Images in clipboard sync.** Copy a screenshot or picture on a PC and paste it on your other PCs and phones; on the
  phone, the Send clipboard tile and button send a copied image, and the share sheet has *Copy to clipboards*.
- **Clipboard history keeps images** too, with a thumbnail (the last 10, at most 40 MB); Settings → Clipboard →
  *Images* turns both off (PC).
- **File transfers resume.** A file that stops half way (the connection dropped, the phone moved between Tailscale
  and your home network, Orbit restarted) goes on from where it stopped, for up to 24 hours. Each file is checked
  with its SHA-256 when it arrives.
- **Folders.** Drop a folder on a device (or pick one with **Folder**, or *Send to* in Explorer) and it arrives as the
  same folder in `Downloads/Orbit`. Older Orbit versions get the files side by side.
- **Files up to 8 GB** (was 512 MB). Files over 25 MB still wait for **Save** on the phone.
- **Sending to an offline device waits.** It shows as "Waiting for <device>" and goes when the device is back while
  this PC runs, even after a restart. Files on this PC are sent from where they are, not copied first.
- **Transfers card** on Home with progress and Cancel for what is being sent, received or waiting. The phone's
  progress notification has Cancel, and a transfer that gave up has Retry.
- **Your phone's photos on the PC.** A paired Android phone's device view has **Photos**: its photos and videos by
  day (All, Camera, Screenshots, Videos), full size with ← / →, **Save to PC** (the original, into
  `Downloads/Orbit`), drag one out to the desktop, and **Delete**, which Android confirms on the phone (the photo goes
  to the phone's trash). Off until you pick the PC under *Share photos with* on the phone (Settings → PC media);
  only someone at that PC can browse.

### Island

- **Battery ring in the taskbar, by default.** Orbit's tray icon is now the battery ring (same arcs and colours,
  sharp at every display scale), and so is the dashboard window's taskbar button while it is open; the tooltip lists
  each device's level. The island no longer keeps anything on screen: the tucked-away bar and the pop-up on new songs
  are off by default (also after updating), and it comes out only for questions, calls, timers, meetings and
  deliveries. Turn them back on, or put the ring back on the island, in Settings → Island (`island.batteryRingAt`,
  `island.bar`, `island.popUp`; Windows).
### Fixed

- **Home network on a Mac or Linux PC trusted every Wi-Fi.** "Trust this network" stored the adapter's name
  (`en0`, `wlan0`), which is the same at a café. Networks are now told apart by their router, so you need to trust
  your home network once more: Settings → Connections asks when you're on it.
- **Home network ping said too much.** Any device on your home network could read this PC's name, OS and Orbit
  version without being paired. Now it only learns that Orbit runs here; paired devices still get the details.
- **Phone Markdown code blocks.** A note or agent question whose code block shows a line of three backticks no longer ends
  the block early on the phone: fences follow CommonMark (a longer fence, same character, nothing after it).

### Docs

- **How Orbit compares** with NectarLink, TwinDesk, KDE Connect, Phone Link, Coucou, CodeIsland and Claude Code
  Remote Control, including where Orbit is behind ([docs/COMPARISON.md](docs/COMPARISON.md)).
- Templates for a **Homebrew cask** and **winget** manifests of the GitHub downloads, ready to fill in for a release
  ([docs/BUILDING.md](docs/BUILDING.md#publishing-to-homebrew-and-winget)).

### Preview

- **iPhone push, off by default** (Settings → Labs → iPhone push). A first step so AI agents' questions and calls
  reach an iPhone while the Orbit app is closed: the PC seals them so only your iPhone can read them and sends them
  through a small push relay (`orbit-relay`) to Apple's push service. The relay sees only ciphertext and an address,
  never what the message says or which PC sent it. Android phones work as before. The iPhone side is not built yet,
  so nothing reaches a phone today ([docs/spikes/IOS-PUSH.md](docs/spikes/IOS-PUSH.md)).

## 4.8.0

Orbit and Forge are separate: no more extensions, agent questions go through Forge when it is installed, and agent
calls ring as priority calls.

### New

- **Orbit and Forge are separate.** Forge no longer plugs into Orbit. When Forge is installed on the same computer,
  AI agents ask you their questions through Forge's own `ask`: Orbit's MCP server no longer offers `ask`, and `ask` or
  `reach_me` with a question tells the agent to use Forge (and Orbit's `call_me` only when Forge says to escalate, or
  for an emergency). Notifications, island cards, alerts, reports, notes, presence and calls still come through
  Orbit. **Questions from AI agents** (Settings → Notes → For AI agents): *Through Forge when installed* (the default)
  or *Always Orbit*.
- **Agent calls are priority calls.** `call_me`, and `reach_me` while you're away, ring your phones through Silent and
  Do Not Disturb right away; no more "a normal call first, a priority call 15 minutes later". At most 2 calls in 10
  minutes and 4 an hour, one per question (alarm mode still re-rings every 2 minutes). **Calls break through** off
  makes them normal calls again; **Priority calls get through quiet time** and gaming mode work as before.
- **Orbit MCP in Settings.** Settings → Notes → For AI agents shows *Orbit MCP* connected, with **Revoke**, and a
  waiting request with Allow / Deny. The island card allows or denies it right there.

- **A slimmer, wider island on Windows.** The new *Minimal* layout (the default) is a slim, wide bar that shows what
  plays, a waiting card or the date; the open island is wider and lower, cards fit on one line with their buttons
  inline, and there are fewer borders. *Compact* shrinks the tucked-away island to a small battery ring; *Classic*
  keeps the old look. Settings → Island → Layout, or the island's own settings (`island.layout`).
- **Battery ring.** One ring on the island's right with an arc per device — phones, this PC, earbuds — amber when
  low, red when very low, green while charging. Point at it for each device's level (`island.batteryRing`).
- **Floating shortcuts.** Your Home shortcuts float in their own small pill beside the open island instead of a row
  inside it (`island.floatShortcuts`).

### Removed

- **Extensions**: Settings → Extensions, Home panels, extension commands in the palette, process extensions, the
  `orbit-ext-demo` sample and docs/EXTENSIONS.md. `/api/x/v1` now serves only Orbit's own MCP server. An older
  config keeps working: the extension list is dropped and an allowed *AI agents (MCP)* stays allowed as *Orbit MCP*.
- "Keep escalating" (repeated priority calls in alarm mode): every call is a priority call now.

## 4.7.2

The first open-source release: GPL-3.0-or-later, Ubuntu support, and a quieter, more polite way for AI agents to
reach you.

### New

- **Open source.** Orbit is GPL-3.0-or-later. Read the code, build it yourself, send fixes
  ([CONTRIBUTING.md](CONTRIBUTING.md)). The Orbit name and the signed releases stay with the maintainer
  ([TRADEMARK.md](TRADEMARK.md)).
- **Ubuntu 22.04 and 24.04.** The desktop agent as a `.deb` (systemd user service, firewall rule for Tailscale) or an
  AppImage ([docs/LINUX.md](docs/LINUX.md)).
- **Gaming mode** (Settings → Notes → For AI agents). On by hand for a few hours, or by itself while a full-screen game
  runs on Windows. AI agents stay quiet (their messages wait in the Agent inbox) and only a priority call, meant for
  emergencies, rings your phone.
- **Quiet hours for your sleep.** Daily hours (default 22:00 to 07:00) and a one-off pause for AI agents and for phone
  notification pop-ups, plus muting single agents. When the quiet time ends, one card says how many messages came
  in. New switch: **Priority calls get through quiet time**. Turn it off and nothing rings at night, not even an
  emergency.
- **Notifications from other devices: In Orbit only** (PC: Settings → Modules → Notification pop-ups; phone:
  Settings → Modules → From other devices). Another device's notifications stay in Orbit's own list instead of
  popping up; texts, calls, one-time codes, Orbit's own alerts and the apps you allow still pop up. Allow an app
  from the list ("Allow pop-ups") or from Settings.
- **Timer pill.** While a timer, Pomodoro or focus runs, a small pill on the island shows the time left.
- **Microsoft Store build** (MSIX) and a **Google Play build** of the Android app, next to the GitHub downloads.
- **iPhone app (Experimental):** devices, battery and basic controls while the app is open.
- **Home styles on the phone** (Settings → Appearance → Home style). **Minimal** (the default): how many devices,
  which are online, and a calm chip per device with its battery and a bolt while it charges. **Ring**: your devices
  around Orbit, each with its battery ring and a badge when something on it needs you. **Detailed**: the glance page
  as before. Minimal and Ring keep the full page one scroll down and pin a slim player while music plays; the classic
  grid stays one swipe right.

### Better

- **Agent questions stay on the island.** A question from an AI agent shows as an urgent island card with its
  first answers and a notification. It never opens a window over your work. Alerts and calls do the same unless you
  turn on **Open alerts and calls over everything**. Open on the card brings up the page.
- **Agent calls read well.** Titles are kept to one short line: a long question becomes its first sentence and the
  rest goes into the details, so the phone's call screen and the island never overflow. The MCP tools now tell agents
  to send a short question and put the context in `details`.
- **Steadier over Tailscale.** The PC rebinds its Tailscale listener by itself when it dies or the tailnet address
  changes. On the phone, Tailscale gets its full timeout when nothing else can answer, and Retry always starts a fresh
  attempt.
- **No more stuck island cards.** Sticky cards tuck away after 20 seconds, cards that arrive during a full-screen app
  wait for it to close, and the island keeps watching while the mouse rests on a card.
- **Android asks clearly** before each sensitive permission (location, notification access, SMS and calls).
- **A clearer home on the phone.** Orbit opens on a glance page: a greeting with one status line ("R is offline"),
  a Needs you section only when something does (agent questions, a pending shutdown, earbuds left behind, a low
  battery), the main PC with its most used actions as big buttons, the player, Shortcuts and every other device as one
  row with its one action. Swipe right for the classic grid, unchanged.

### Fixed

- **PC screen on the phone no longer runs forever.** It ends 20 seconds after you leave it (another app, the phone
  locked, the small window closed). The small window has an **End** button.
- **"Open Orbit" while viewing a PC screen** no longer leaves a window stuck on top that nothing closes.
- Phones could not connect over Tailscale until "Restart listening" after the PC's network changed.

### Security

- A full security pass: consent per detail (at most 3 waiting per device), location permission enforced, remote
  scenes never run by themselves and each step needs its own permission, broadcasts between phones filtered by
  permission, file relay consent, notes extension scopes, MCP path and endpoint checks, plain MQTT only on private
  networks.
- Remote control of a PC never runs over Bluetooth.
- See [SECURITY.md](SECURITY.md) to report a vulnerability.

### Removed

- **PC call audio** (answering a phone call on the PC over Hands-Free). Calls still show on the PC; you talk on the
  phone.
- Phone-to-phone control. Only a PC rings a phone or sets its Do Not Disturb.
- **Self-update.** Orbit no longer updates itself from your other devices, and the signed update manifest and update
  signing key are gone. Install each new version yourself from the release page, the Microsoft Store or Google Play.
