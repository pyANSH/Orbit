<p align="center">
  <img src="design/logo.svg" width="84" alt="Orbithread logo">
</p>

<h1 align="center">Orbithread</h1>

<p align="center">
  <b>Your PCs and phones, working as one.</b><br>
  Your devices talk to each other directly. No Orbithread server, no account, no tracking.<br>
  <sub>Called Orbit up to 5.1.7. The <code>orbit</code> command and your pairings stay the same.</sub>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-GPL--3.0--or--later-blue" alt="License: GPL-3.0-or-later">
  <img src="https://img.shields.io/badge/runs%20on-Windows%20%C2%B7%20Android%20%C2%B7%20Ubuntu%20%C2%B7%20macOS-informational" alt="Runs on Windows, Android, Ubuntu and macOS">
  <img src="https://img.shields.io/badge/cloud-none-success" alt="No cloud">
</p>

<p align="center">
  By <a href="https://github.com/pyANSH">@pyANSH</a> and the <a href="AUTHORS.md">Orbithread contributors</a>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="docs/FEATURES.md">All features</a> ·
  <a href="#ai-agents-mcp">AI agents</a> ·
  <a href="#security">Security</a> ·
  <a href="docs/COMPARISON.md">Comparison</a> ·
  <a href="CHANGELOG.md">What's new</a>
</p>

Phone ringing in the other room? Earbuds left at the café? An AI agent stuck on a question while you make coffee?
Orbithread connects your own PCs and phones so the answer is on whichever device is in front of you.

## Why Orbithread

| | |
|---|---|
| **Private by design** | Your devices reach each other over your home Wi-Fi or your own Tailscale network. There is no Orbithread server to sign in to, to trust or to be breached, and nothing is tracked ([PRIVACY.md](PRIVACY.md)). |
| **It knows where you are** | At your desk, an AI agent's question appears on the computer you're using, PC or laptop. Walk away and your phone rings with the same question. Orbithread measures presence; it doesn't guess from screen lock. |
| **One app instead of six** | Notifications, calls, texts, clipboard, files, screen sharing, a shared mouse and keyboard, notes and AI agent approvals, in one app with one set of permissions per device. |
| **Nothing hidden** | Free software under the GPL. Every change Orbithread makes to your PC is listed with how to undo it ([docs/TRANSPARENCY.md](docs/TRANSPARENCY.md)). Orbithread never updates itself. |

## What you can do

### Let AI agents reach you, wherever you are

A coding agent can run for an hour and then stop on one question. Orbithread asks on the island while you're at the PC,
and rings your Android phone with the question when you've walked away. Answer from either; allow or deny Claude
Code's next step the same way. It works with any MCP agent (Claude Code, Codex, Cursor and others) and with their
hooks ([AI agents](#ai-agents-mcp)). You decide when agents may reach you: quiet hours, a pause, gaming mode and
muting one agent keep everything in the inbox. Coding mode (Windows) runs the PC on low power while agents work and you're away,
and its watchdog finds programs burning power.

### Use your phone without picking it up

Answer its calls, reply to texts and notifications, and clear them from your PC (Android). See its photos and its
screen on the PC, once you allow it. Can't find the phone? Ring it from any PC and see where it was last. Walk off
without your earbuds and every device tells you where they were.

### Reach your PC from the sofa

Wake, lock, sleep or shut down a PC, control its music, or see and use its screen from your phone or another PC.
Every session is confirmed on the PC, and a banner shows while the screen is shared.

### Move things between devices

Clipboard text and images, links, files and folders go both ways (up to 8 GB; a transfer resumes, and waits for a
device that's offline). With your phone or laptop on the desk beside you (Windows, Mac, Linux), move the mouse off
the side of the screen and it carries on there, with the keyboard and copy and paste.

### Keep notes that your agents can use

Orbithread Notes is a Markdown vault (Obsidian compatible) synced between your PCs, with an offline copy on the phone.
Agents search, read and write it, and can hand you a checklist to tick off on any device.

### Talk to it, and let it follow your meetings (Windows, Mac)

Say “Orbit, pause” or “Orbit, lock”, or ask Claude a question and hear the answer. In a call, Orbithread follows the
meeting, suggests what to say when you're asked, and, if you turn recording on, writes the notes into Orbithread Notes.
All of it is off until you turn it on; speech is turned into text on your PC.

### Get quiet when you need it

One switch quiets every device. Privacy mode keeps texts and codes off a screen you share, and you can pause Orbithread
for a few hours.

### Pick only what you want

Setup asks what you want Orbithread for and turns on only that. Every feature has its own switch, and every paired
device has its own Allow / Ask / Deny permissions.

Everything Orbithread does: [docs/FEATURES.md](docs/FEATURES.md). How it compares with NectarLink, TwinDesk, KDE
Connect, Phone Link, Coucou, CodeIsland and Claude Code Remote Control, including where Orbithread is behind:
[docs/COMPARISON.md](docs/COMPARISON.md).

## How it works

```mermaid
flowchart LR
    subgraph home["Your home network or your own Tailscale"]
        PC["PC<br>Orbithread agent + dashboard"]
        Laptop["Laptop<br>Orbithread agent"]
        Phone["Phone<br>Orbithread app"]
    end
    Agent["AI agent<br>Claude Code, Codex, Cursor"] -- "MCP and hooks, on the PC" --> PC
    PC <-- "paired, encrypted" --> Phone
    PC <-- "paired, encrypted" --> Laptop
    Laptop <-- "paired, encrypted" --> Phone
```

Each PC runs a small agent that serves its API only to your own devices. Each device is paired separately, with
a one-time code, and gets its own token and its own permissions. There is nothing in the middle.

### How Orbithread knows where you are

A coding agent can run for an hour and then stop on one question. A desktop island only helps while you're looking
at the screen. A push service buzzes your phone whether you're at the desk or not, and screen lock or idle time are
poor guesses (you read, you think, you leave the screen unlocked). Orbithread measures where you are: keyboard and mouse
input on the PC, plus your phone's Wi-Fi signal, access point and Bluetooth reach compared with a one-time reading
of the phone next to the PC ([docs/PRESENCE.md](docs/PRESENCE.md)). It also asks your other paired computers how long
they've been idle, so a message shows on the one you used last. Then it picks that screen or the phone call. An
agent's call rings through Silent and Do Not Disturb, at most 2 in 10 minutes and 4 an hour; quiet hours, a pause,
gaming mode and muting one agent keep everything in the Agent inbox, and you decide whether a call may ring
through them ([docs/NOTES.md](docs/NOTES.md#6-agent-messages-alerts-questions-reports-call-me)).

## Platforms

| | What you get | Status |
|---|---|---|
| **Windows 10/11** | The desktop agent: tray app, dashboard window, the island, voice, meetings | Full |
| **Android 8+** | The app, home-screen widgets, Quick Settings tiles, a share target, agent calls | Full |
| **Ubuntu 22.04/24.04** | The desktop agent; agent questions show as desktop notifications (no island) | Full, fewer extras |
| **macOS 14+** | The desktop agent with the island | Limited, untested on a real Mac ([details](#macos-limitations)) |
| **iPhone (iOS 26.1+)** | Device list, controls, text and links, agent questions while the app is open | Experimental ([details](#iphone-experimental)) |

## Install

Three steps: install Orbithread on a PC, install the app on your phone, pair them.

### What you need

- **Your home network.** Phones and PCs reach each other over your Wi-Fi or LAN (TLS 1.3, keys pinned at pairing),
  only on networks you said are home. Setup asks once per network ("Is ‘Home’ your home network?"); *Settings →
  Connections → Home network* lists them.
- **Away from home (optional): Tailscale.** [Tailscale](https://tailscale.com/download) on every device, signed in
  to the same account, lets Orbithread reach a device that isn't home, and turns on the left-behind alerts and agent
  machines. Orbithread accepts only devices owned by your own Tailscale account; shared-in and tagged devices are refused.

Downloads are on the GitHub **Releases** page. Each release has a `SHA256SUMS` file (`SHA256SUMS-linux` for the
Linux packages).

### Windows

**Microsoft Store**: install *Orbithread* from the Store. The Store updates it. A Store package can't limit its firewall
rule to Tailscale addresses, so it opens port 17800 on private networks instead. Orbithread itself still listens only on
loopback and your Tailscale addresses ([docs/WINDOWS-STORE.md](docs/WINDOWS-STORE.md#firewall)).

**GitHub download** (`Orbithread.exe`, or `Orbithread-arm64.exe` for ARM PCs):

1. Check the download against `SHA256SUMS`:
   `Get-FileHash .\Orbithread.exe -Algorithm SHA256` (PowerShell) or `certutil -hashfile Orbithread.exe SHA256`.
2. Run `Orbithread.exe`. The exe isn't code-signed, so SmartScreen may show *"Windows protected your PC"*. Click
   **More info → Run anyway**. The warning appears because the file is new and unsigned: SmartScreen has no
   download history ("reputation") for it yet. It is not a malware finding. If you'd rather not trust the download,
   compare the hash in step 1, or build it yourself ([docs/BUILDING.md](docs/BUILDING.md)).
   [docs/TRANSPARENCY.md](docs/TRANSPARENCY.md#why-antivirus-might-still-warn) explains antivirus warnings and how
   to check the file.
3. The first-run dialog lists exactly what installing does. It copies Orbithread to `%LOCALAPPDATA%\Programs\Orbit`,
   starts it with Windows, and adds a Start menu entry and a *Settings → Apps* entry. One UAC prompt adds a
   firewall rule that lets only your Tailscale devices reach port 17800. **Yes** installs Orbithread for your user only;
   **No** runs it once from where it is. Every change is listed in [docs/TRANSPARENCY.md](docs/TRANSPARENCY.md).

### Android

- **GitHub**: install `Orbithread-phone.apk` (allow "Install unknown apps" for your browser). To update, install the new
  APK over the app; Android only accepts it when it is signed with the same key.
- **Google Play**: install *Orbithread* from Play. Play updates it.
- **Orbithread Launcher** (optional): install `Orbithread-launcher.apk` from the same release for a home screen with Orbithread's
  controls one swipe away. It works with the GitHub build of Orbithread (both are signed with the same key) and has no
  internet access of its own.

Both builds share one app id (`dev.orbit`), so a phone has one or the other. To switch, uninstall first.
Neither build contains Google's libraries: the QR scanner is Orbithread's own, and location comes from Android's own
location service.

### Ubuntu

```sh
sudo apt install ./orbit_<version>_amd64.deb     # or _arm64.deb
systemctl --user enable --now orbit              # start it now and at every login
```

An AppImage is available for other distributions. Firewall (ufw), screen-sharing permission prompts, the optional
uinput rule and uninstalling: [docs/LINUX.md](docs/LINUX.md).

### Updating

Orbithread doesn't update itself. Install each new version yourself, on each device, the way you installed it: download
it from the Releases page and check it against `SHA256SUMS`, then run the new `Orbithread.exe` and answer **Yes**, install
the new APK over the app, `sudo apt install` the new `.deb`, or open the new DMG (Orbithread offers to update the app in
one click). Settings and pairings stay. The Microsoft Store and Google Play update their builds themselves.

### Pairing

On a PC, open **Pair a device** to see a one-time code and a QR code (valid for 5 minutes).

- **Phone**: tap **Scan QR** in the app (or enter the PC's address and the code), then confirm the PC's name. Pair
  each PC separately.
- **Another PC**: pick the first PC under *Other PCs on your tailnet* → **Pair**, then type the code. One pairing
  works both ways.

### Phone setup

To get notifications, rings and files in the background:

1. Allow **Notifications**.
2. Set *App info → Battery* to **Unrestricted**.
3. Turn on the features you want in Orbithread's Settings: notification access, *Calls & SMS*, location for left-behind
   alerts. Each one shows a short explanation first ("Before you allow"), then Android's own prompt.

On Android 13+, *Allow restricted settings* (*App info → ⋮*) may be needed before notification access or SMS can be
granted to an app that isn't from Play.

## AI agents (MCP)

`orbit mcp` is a small MCP server on stdin/stdout. Any agent that runs local MCP servers (Claude Code, Codex,
Cursor…) can use it to notify your devices, ask you a question that you answer from your phone or any PC, file a
report, ring your phone when something is urgent, and read and write Orbithread Notes. The first time an agent connects,
Orbithread asks you to allow *Orbithread MCP* once (*Settings → AI agents* shows it, with Revoke). Add it like
this:

```sh
claude mcp add --scope user orbit -- "C:\Users\<you>\AppData\Local\Programs\Orbit\Orbit.exe" mcp   # Windows
claude mcp add --scope user orbit -- /usr/bin/orbit mcp                                            # Ubuntu
claude mcp add --scope user orbit -- /Applications/Orbit.app/Contents/MacOS/Orbit mcp              # macOS
```

For `reach_me` to tell desk from away, record the benchmark once: put your phone next to the PC and click
*Settings → AI agents → At my PC or away → Put phone next to PC* (or let an agent call `calibrate_presence`). Without
it, Orbithread goes by keyboard and mouse input alone.

### Agents on another machine

Claude Code on a server, a cloud VM, a second laptop or a Raspberry Pi can reach you through the Orbithread on your PC, as
long as both are on your Tailscale account. That machine needs only the `orbit` program (the Linux build runs `mcp`
and `hook` headless), not the Orbithread app. On the PC: *Settings → AI agents → Agents on other machines →
Add*, pick whether it may ring your phone and use Orbithread Notes, and run the command it shows on the other machine:

```sh
orbit agent-pair desk.tail1234.ts.net K7QW-2M9X           # once: stores an agent-only token
claude mcp add orbit -- orbit mcp --remote desk.tail1234.ts.net
orbit hook install claude --remote desk.tail1234.ts.net --write   # optional: hooks too
```

The token only sends messages, questions, reports, alerts and hook approvals (plus calls and notes if you allowed
them); it never controls the PC, its files, screen or clipboard, or your phone. It works only from that machine.
Remove the machine in the same list and its token stops working at once.

### Approve Claude Code from the island or your phone (hooks)

`orbit hook` works with Claude Code's own hooks, no MCP needed. When Claude finishes or needs you, a short status shows
on the island when you're at the PC, or on your phone when you're away. When Claude asks to run a command or edit a
file, you get **Allow / Deny / Terminal** on the island (at the PC) or the question on your phone (away). When the
island can't show all of it (several lines, a long command, a file edit), it says **Review** instead of Allow: you
allow from the page that shows everything. If nobody
answers in time (90 s at the PC, 10 min away), Claude asks in its terminal as usual: Orbithread never allows anything by
itself. The Agent inbox lists the sessions running now, with each one's last steps (your prompts, the tools that ran).

**Follow a session and write to it.** Open a session in the Agent inbox, on the PC or on your Android phone. In
*Settings → AI agents* you can turn on two things, both off by default: seeing the code changes and output of Claude
Code sessions, and writing to them. An open session gets your message through its own hook, which Claude Code
marks as not typed by you, so Claude may refuse it or ask you to confirm at the PC; an ended one continues in the
background. A phone or another PC also needs its own *Write to AI agents* permission. Claude Code still asks before it
runs what it always asks about. Codex and the other agents can be followed, not written to.

Other agents work through their own hooks too. Codex's permission prompts get the same Allow / Deny; Gemini CLI,
Cursor, GitHub Copilot CLI and opencode (1.x) get status and steps only, and you approve in the agent.

```sh
orbit hook install claude            # print the hooks to add to ~/.claude/settings.json
orbit hook install claude --write    # or add them for you (backs up the file first; other hooks stay)
orbit hook uninstall claude --write  # take them out again
orbit hook install codex --write     # Codex: ~/.codex/hooks.json (then trust them once in Codex's /hooks)
orbit hook install gemini --write    # also: cursor, copilot, opencode
```

Claude Code in WSL with Orbithread on Windows: run the Windows program and tell it where things are:

```sh
/mnt/c/Users/<you>/AppData/Local/Programs/Orbit/Orbit.exe hook install claude --write \
  --exe /mnt/c/Users/<you>/AppData/Local/Programs/Orbit/Orbit.exe \
  --settings "$(wslpath -w ~/.claude/settings.json)"
```

The hooks use the same approval as `orbit mcp` (*Orbithread MCP*, Settings → AI agents): the first "finished" status asks for it.

You stay in charge of when they may reach you (*Settings → AI agents*): questions show on the island
and as a notification, never as a window over your work; quiet hours (set them to your sleep), a pause, muting single
agents, and gaming mode (by hand or during full-screen games) keep everything in the Agent inbox, and only an agent's
call rings through, if you allow it. Calls are priority calls: they ring through Silent and Do Not Disturb, a few an
hour at most.

Details: [docs/NOTES.md](docs/NOTES.md), [docs/PRESENCE.md](docs/PRESENCE.md). What changed in each release:
[CHANGELOG.md](CHANGELOG.md).

## Security

Orbithread can lock, shut down and, if you allow it, remotely control your devices, so it is built to be checked.

- **No way in from outside.** Orbithread listens only on loopback, the PC's Tailscale addresses and the home networks
  you confirmed, never on a wildcard or a public address. Over Tailscale it accepts only devices owned by your own
  account. On your home network it uses TLS 1.3 with keys pinned at pairing.
- **Every device is paired separately** with a one-time code, gets its own token, and has its own Allow / Ask /
  Deny switches for power, screen, clipboard, files, calls and more.
- **Screen view and control are off until you turn them on** (*Settings → Screen sharing*). Every session is
  confirmed on the PC, and a banner shows while the screen is shared. Admin mode needs its own password.
- **AI agents get a narrow set of tools**: messages, questions, approvals, notes and the files you share. They
  can't control the PC, its screen or clipboard, or your phone, and Orbithread never allows an agent's request by
  itself. Text other people wrote reaches an agent marked as data, and one-time codes are hidden from it.
- **Reviewed.** Version 5.1.0 went through a full security review, area by area, with end-to-end tests. It found
  nothing for a device that isn't paired, a web page or a stranger on the Wi-Fi; what it found for a paired device
  in the wrong hands was fixed in 5.1.1 ([CHANGELOG.md](CHANGELOG.md)).
- **No self-update.** You install each new version yourself and can check it against `SHA256SUMS`.

More: [SECURITY.md](SECURITY.md) (the security model, known limits, how to report a vulnerability) ·
[docs/TRANSPARENCY.md](docs/TRANSPARENCY.md) (everything Orbithread changes on your PC, why, and how to undo it) ·
[PRIVACY.md](PRIVACY.md) (what Orbithread keeps, where, and every case where something leaves your devices) ·
[docs/DATA-DELETION.md](docs/DATA-DELETION.md) (how to delete it) · [TERMS.md](TERMS.md) (terms of use).

Found a vulnerability? Report it privately as described in [SECURITY.md](SECURITY.md). Don't open a public issue.

## Limits, up front

- **Your home network** between your devices; nothing else to install or sign up for. To use Orbithread with a device
  that isn't home, add Tailscale (optional).
- **Agent calls ring Android phones.** The iPhone app is experimental and works while it is open; calls that ring a
  closed iPhone are an untested preview that needs a relay and a build signed for push.
- **The island** is on Windows and macOS. On Linux, agent questions show as desktop notifications.
- **Desktop downloads.** Windows may show SmartScreen for the GitHub build. The Microsoft Store signs its build.
  Check Windows downloads against `SHA256SUMS` and [Mac downloads](docs/MAC.md#downloads) against `SHA256SUMS-mac`.
- **The Mac app** is untested on a real Mac and has fewer features ([below](#macos-limitations)).
- **Phone calls stay on the phone.** The PC shows the call and can answer, decline or hang up, but you talk on the
  phone (PC call audio was removed in 4.7.2).
- **Agents on other machines need the `orbit` program there.** A server or VM reaches you through a PC that runs
  Orbithread, over the same Tailscale account ([below](#agents-on-another-machine)); there is no relay outside your tailnet.

<details>
<summary><b>More: phone as a PC microphone or webcam, clipboard on Android</b></summary>

### Using your phone as a PC microphone

*Use as PC microphone* sends the phone's microphone to a Windows PC, where it plays into a virtual audio cable that
PC apps can pick as a microphone ("CABLE Output"). The remote mic works the same way when you control another PC.
Both need **VB-CABLE**, a separate driver from VB-Audio that you download and install yourself:
<https://vb-audio.com/Cable/>. Orbithread never bundles or installs it. Without it, these features are unavailable.

### Using your phone or laptop as a PC webcam

*Use as PC webcam* on the phone, or *Use this PC's camera on …* on a Windows laptop, shows that camera in Teams, Meet or
Zoom on your Windows PC: pick **OBS Virtual Camera** as the camera there. It needs
[OBS Studio](https://obsproject.com/) installed on that PC, which you download yourself; OBS doesn't have to run.

### Clipboard on Android

Android 10 and later don't let background apps read the clipboard. Orbithread therefore sends what you copy while Orbithread
is open, or when you tap the **Send clipboard** Quick Settings tile, notification button or app shortcut. With
clipboard sync on, what you copy on a PC reaches the phone automatically.

Older Orbithread versions (before 3.0) had an optional "automatic in background" mode. You turned it on by granting
`READ_LOGS` over adb, and it used an overlay window to read the clipboard. That mode and both permissions were
removed. If you granted it back then, you can take the grant back:

```sh
adb shell pm revoke dev.orbit android.permission.READ_LOGS
```

</details>

## macOS limitations

The Mac app is the same agent as on Windows, but it is limited, and nobody has tested it on a real Mac yet
([docs/MAC.md](docs/MAC.md), [docs/MAC-FEATURES.md](docs/MAC-FEATURES.md)):

- **No reliable walk-away lock.** Phones rarely stay connected to a Mac over Bluetooth, so leave it off.
- The **Bluetooth link** to the phone is built but not yet tried on a real Mac.
- Prefer `Orbithread.dmg` or `Orbithread-mac.zip`. Gatekeeper may block downloads marked `-unnotarized`.
  See [Mac downloads](docs/MAC.md#downloads) for details.
- No hibernate and no power saver. Orbithread can't read or switch Focus / Do Not Disturb, and it shows no battery for
  Bluetooth accessories.
- Media control works with Music, Spotify and Cider only. The Wi-Fi name is blank on macOS 14.4+.
- Phone-as-microphone, remote mic and the audio links between the phone and the Mac are built but not yet tried on a
  real Mac; the microphone ones need BlackHole, a free virtual cable you install yourself.
- Voice commands, Ask Claude, meeting answers and meeting recording are built for the Mac but not yet tried on one.
  A call is noticed by itself only on macOS 14.2+, and a Mac saves no screenshots of the meeting window.
  The island's clock (*Show the time*) is built for the Mac but not yet tried on one.
- Screen view and control of the Mac use an API Apple has retired, so a future macOS may break them.

## iPhone (Experimental)

The iPhone app (iOS 26.1+) works **while it is open**: iOS suspends it in the background. Notifications while it is
closed come through iPhone push, a preview that is off by default and needs a relay and a build signed for push
(PROTOCOL 44). It works on your home Wi-Fi with nothing else installed; Tailscale is optional, to reach your PCs away
from home. iOS permissions are asked only when a feature needs them. Your data stays on your own devices.

| Android feature | iPhone today | Could be built on iPhone | Not possible on iPhone, and why |
|---|---|---|---|
| Devices with battery, online state and delay | Yes | | |
| PC actions: lock, sleep, shut down, keep awake, mute, wake, custom actions | Yes | | |
| Media player and volume of a PC | Yes | | |
| Scenes | Yes, with a confirmation for shut down and restart | | |
| Send text or a link to one PC or all | Yes, from the app (Paste button) and from any app's Share → Orbithread (to one PC) | | |
| Text, links and alerts from a PC | Yes, while open; while closed as notifications through iPhone push (a preview: needs a relay and a build signed for push) | | |
| Find my phone (a PC rings the phone) | Yes, while open; follows the ring / silent switch. While closed, a time-sensitive notification with the ringtone, through push (preview) | | Ringing through silent mode, or for longer than one notification sound, needs Apple's Critical Alerts entitlement |
| AI agent questions and messages | Yes, while open: answer, approve, deny or dismiss. While closed, notifications with answer buttons through push (preview) | | |
| Agent calls | Yes, while open. While closed through push (preview): a notification with answer buttons or, if you turn it on, a ringing call that speaks the question (CallKit; never tried on an iPhone, and App Review may refuse it) | Answering by voice; not built | A ringing call in China, where Apple doesn't allow CallKit: calls are notifications there |
| The phone's battery on the PCs | Yes, while open | | |
| Files to and from PCs | Yes: pick in Files or Share → Orbithread, in parts that go on after a drop; received while open, saved in Files › Orbithread | In the background (a background upload session); not built | iOS stops a transfer about half a minute after the app or the share sheet closes |
| Home-screen widgets, quick actions | Yes: devices, battery rings and bars, PC power and volume, accessories, now playing, clock, ticker, Find, Lock / Mute / scene buttons (small sizes also in StandBy), Shortcuts and Siri, quick actions on the app icon | | Widgets refresh when iOS lets them (about every 15 minutes or more) |
| Orbithread Notes | Yes: capture to Inbox, browse, search, read, edit, rename, delete, tick to-dos | A copy to read offline; not built | |
| Connect over the home network without Tailscale | Yes, with the PC's key pinned (Local Network permission); addresses come from the pairing code or the PC, and the iPhone tries them only on the same subnet | | Telling Wi-Fi networks apart needs location access and a special entitlement, and finding a PC whose address changed needs Apple's multicast entitlement: scan the code again then |
| QR scanner inside the app | Yes (Camera permission, asked when the scanner opens); the Camera app and a typed code work too | | |
| Home with six looks and Customise | Its own layout: tabs for Devices, Inbox, Notes and Search. The devices can be reordered and hidden | | |
| Use the phone as a PC microphone | Yes, while that screen is open (Microphone permission); the PC needs VB-CABLE | | Keeping it on after you leave Orbithread: not done on purpose (see PROTOCOL 29) |
| View and control a PC screen | Yes: H.264 (Windows) or the basic picture (Mac), touch or trackpad as the mouse, keyboard with shortcuts, Paste | | |
| Clipboard sync in the background | | | iOS lets only the app on screen read the clipboard, and apps don't run in the background |
| The phone's notifications on the PC | | | iOS gives apps no access to other apps' notifications |
| SMS, calls and call log from the PC | | | iOS has no API to read or send SMS, place calls or read the call log |
| The phone's screen on the PC, and control | | | No input control on iOS; view-only screen broadcast needs the user to start it every time |
| Bluetooth accessories' battery | | | iOS has no API for other devices' battery |
| Left-behind alerts and location | | Possible but not built: needs Always location and Bluetooth in the background, an App Review risk | |

It isn't in the App Store. `Orbithread-iOS.ipa` on the release is unsigned. Install it with a sideloading tool that signs
it with your Apple ID (AltStore, Sideloadly), install it from TestFlight when you are invited, or build and run it
from Xcode ([docs/BUILDING.md](docs/BUILDING.md)). To pair, tap **+** → **Scan the QR code** and scan the PC's
code, or scan it with the iPhone **Camera** app and tap **Open in Orbithread**, then **Pair**, with the iPhone on the same
Wi-Fi as the PC: no Tailscale needed. For a PC that isn't on this Wi-Fi, tap **+** → enter the PC's Tailscale address
or name (from the Tailscale app) and the pairing code. On Android, **Type a code instead** pairs with the
16-character code the PC shows, on the same Wi-Fi.

## Build from source and contribute

```sh
./build.sh windows    # Orbithread.exe + Orbithread-arm64.exe   (Linux, WSL or macOS; needs Go)
./build.sh linux      # .deb packages (+ AppImage)
./build.sh android    # Orbithread-phone.apk + Orbithread-launcher.apk (JDK 17 + Android SDK)
./build.sh mac        # Orbithread.dmg
./build.sh help       # every target
```

Prerequisites, signing and releases: [docs/BUILDING.md](docs/BUILDING.md). How to run the tests, send changes and
build a fork with your own signing key: [CONTRIBUTING.md](CONTRIBUTING.md). The wire protocol:
[docs/PROTOCOL.md](docs/PROTOCOL.md). Getting help: [SUPPORT.md](SUPPORT.md). How the project is run:
[GOVERNANCE.md](GOVERNANCE.md).

## License

Orbithread is free software under the **GNU General Public License v3.0 or later** ([LICENSE](LICENSE)). Third-party
components and their licenses: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md),
[docs/DEPENDENCY_LICENSES.md](docs/DEPENDENCY_LICENSES.md).

What this means for you and for forks: you may use, change and share Orbithread. If you share a changed version, you share
its source too, under the same license. Nobody can make Orbithread, or a fork of it, closed.

**Credit stays.** Under additional terms in section 7 of the GPL ([NOTICE.md](NOTICE.md)), every copy and fork keeps
this line, in its README and in its About screen, and the contributor list in [AUTHORS.md](AUTHORS.md):

> Based on Orbithread by Ayan Shrivastava ([@pyANSH](https://github.com/pyANSH)) and the Orbithread contributors.
> Original source: <https://github.com/pyANSH/Orbit>

A changed version must say that it is changed and must not present itself as the original Orbithread. The iPhone and Mac apps may also be
published through Apple's App Store and TestFlight, under an extra permission in
[LICENSE-APPSTORE.md](LICENSE-APPSTORE.md).

## Trademark

The license covers the code. The name **"Orbithread"**, its logo, and the official signed releases belong to the
maintainer. Official releases are the builds on this repository's Releases page and in the official store
listings, signed with the maintainer's keys. "Orbithread" is not a registered trademark; the name and logo may not be used
to sell or advertise a product or service.

You're welcome to fork Orbithread. If you distribute a modified version, use a different name and logo, and sign it with
your own keys. Android won't install an APK signed with another key over the app, so a fork can't replace the
official Android app, and the official app can't replace a fork. Details: [TRADEMARK.md](TRADEMARK.md).

