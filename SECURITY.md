# Security

Orbithread can lock, shut down and, if you allow it, remotely control your devices. It is built so that only your own
paired devices can ask it to, and so that you can check that claim yourself. This page says how Orbithread protects
you, what it does not protect against, and how to report a problem. Security reports get the highest priority.

**On this page:** [How Orbithread protects you](#how-orbit-protects-you) · [Security review](#security-review) ·
[Reporting a vulnerability](#reporting-a-vulnerability) · [Scope](#scope) · [Known limits](#known-limits) ·
[Verifying releases](#verifying-releases)

## How Orbithread protects you

There is no Orbithread server and no account. Your devices talk to each other directly, so there is no company
database of your devices, messages or files to breach.

| Who | What stops them |
|---|---|
| **Someone on the internet** | Orbithread listens only on loopback, the PC's Tailscale addresses and the home networks you confirmed. It never listens on a wildcard or a public address, and needs no port forwarding. |
| **Someone on the same Wi-Fi** (a guest, a café network with your Wi-Fi's name) | The home-network listener runs only on networks you said are home. Connections use TLS 1.3 with the PC's key pinned at pairing. A device that isn't paired learns only that Orbithread runs here. |
| **Another device on a tailnet** | Orbithread accepts only devices owned by your own Tailscale account, and only after pairing. Shared-in and tagged devices are refused. |
| **A web page open in your browser** | The dashboard's API refuses requests from other origins, from other host names and without its session. |
| **A paired device in the wrong hands** | Each device is paired separately with a one-time code and has its own token and its own Allow / Ask / Deny switches. Sensitive requests ask on the PC or on the phone first. Unpairing ends its token and its open streams at once. |
| **An AI agent fed hostile text** | An agent gets a narrow set of tools and nothing is ever allowed by itself. Text that other people or apps wrote reaches it marked as data, one-time codes are hidden, "Ask Claude" reads only inside its own folder and your notes, and files an agent saves go only to safe places with names that can't run. |
| **A program already running as you on the PC** | It can't use Orbithread's agent tools until you allow *Orbithread MCP* once. It can't start an admin screen session: the helper that runs with system rights checks an admin password that only your phone proves. What it can still do is under [Known limits](#known-limits). |

What you control:

- **Everything risky is off until you turn it on**: screen view and control, admin mode, voice, meetings, the
  phone's notifications for agents.
- **Commands a phone can run are written at the PC.** *Commands* is off by default. Only the PC's own window can add or
  change a command; a phone you allowed starts one by its id and can't see its text or add anything to it.
- **Screen sharing is never silent.** Every session is confirmed on the PC, a banner shows while it runs, and a
  phone listening to the PC's sound shows on the PC too.
- **Orbithread never updates itself.** Nothing new runs on your devices until you install it.
- **Nothing hidden on the PC.** [docs/TRANSPARENCY.md](docs/TRANSPARENCY.md) lists every change Orbithread makes to
  your system and how to undo it; [PRIVACY.md](PRIVACY.md) lists every case where something leaves your devices.

## Security review

Orbithread 5.1.0 went through a full security review in six areas (the network perimeter and pairing, remote
execution, files and the notes vault, AI agents, the dashboard and media, the phone apps), with the perimeter
tested end to end against a running install: 309 routes without credentials, from loopback, the home network and
Tailscale.

- **Nothing was found for an attacker who isn't paired**: not for another device on the network, a web page, or a
  stranger on the Wi-Fi.
- It found 3 high, 13 medium and 17 low issues for a paired device in the wrong hands, a program already running
  as you, or an AI agent fed hostile text. All were fixed in 5.1.1, and a second pass over the fixes raised 15
  more points that were fixed in the same release. [CHANGELOG.md](CHANGELOG.md) lists each one.

Reports from security researchers are welcome (below).

## Reporting a vulnerability

**Report privately through GitHub private security advisories. Never open a public issue for a vulnerability.**

1. Open the repository's **Security** tab → **Report a vulnerability** (this creates a private advisory that only
   you and the maintainers can see).
2. Include:
   - the Orbithread version (`Orbit.exe version` / `orbit version`, or the phone app's *Settings → About*) and the OS
     version;
   - what an attacker needs (same tailnet? same Wi-Fi? a paired device? a local user account? Bluetooth range?);
   - steps or a proof of concept, and the impact you see.

Please don't put vulnerability details in public issues, discussions, pull requests or commits before a fix is
released. If private reporting isn't available on the repository for some reason, open an issue titled
"Security contact" **without any details** and we will set up a private advisory for you.

## What to expect

- **First response within 7 days** of your report.
- We confirm the issue, agree on severity with you, and work on a fix in the private advisory.
- We publish the advisory (with a CVE where it applies) when the fixed release is out, and credit you unless you
  prefer not to be named.
- Please give us 90 days, or until a fix ships if that's sooner, before publishing details yourself.

## Supported versions

Only the **latest release** receives security fixes. Older versions are not patched; update to the latest release
on Windows, Android, Ubuntu Linux and macOS. The iPhone app is experimental: reports are welcome and fixed in the
latest build only.

## Scope

In scope: the desktop agent on Windows, Ubuntu Linux and macOS (agent, dashboard, installer and packages), the
Android app (both the GitHub and Play builds), the experimental iPhone app, the protocol
(`docs/PROTOCOL.md`), and the build and release signing scripts.

Especially interesting:

- anything that lets a device that is **not paired**, or not on your own Tailscale account, run an action, read
  data, or pair silently;
- the home-network listener or discovery running on a network you didn't trust (for example a café Wi-Fi with the
  same name as yours), or an unpaired device on your home network learning more than "Orbithread runs here";
- on the home network, a PC token working without that PC's pinned key, a pairing code reaching a key other than
  the one its check characters name, or a PC trusting a key it learnt from a discovery answer (PROTOCOL 20.1b);
- escaping a paired device's permissions (allow / ask / deny), or a remote device making a prompt look like a local
  one;
- remote control outside the intended scope: phone → PC control over anything other than Tailscale or your home
  network, phone → phone control, or PC → phone control other than through ADB or the phone's own control stream
  (PROTOCOL 52: opened by the paired phone itself over its pinned link and carried out by its *Control from your
  PC* Accessibility service);
- phone control through the Orbithread app (PROTOCOL 52): `GET /api/control/stream`, `POST /api/control/reply` or
  `POST /api/control/screen` answering anything but the paired phone itself (not this PC's dashboard, another PC,
  another phone, or Bluetooth); a screen session id letting another device upload, or working twice or after 60 s;
  anything the dashboard sends reaching a phone other than through the placed arrangement or an open Phone screen;
- shared mouse and keyboard (PROTOCOL 51): `POST /api/sharemouse/in` taking input from anything other than a paired
  PC whose *screen control* permission isn't deny (and, on ask, after the person said yes) on a PC with *Let my other
  PCs use their mouse here* on; keys or clipboard text leaving over anything but that pinned link, the phone's adb
  link or the phone's own control stream, or reaching a log (screen frames from a phone included); the hooks staying in after the mouse came back or after Ctrl+Alt+Esc, or keys or buttons
  left held on a device the mouse left; this PC's mouse crossing while it is locked or on the secure desktop;
- the glass shell (PROTOCOL 70): its keyboard hook running without *Use the Win key and Alt+Tab* on, being switched on by
  anything but this PC's own window, taking a key that isn't listed in TRANSPARENCY, or a key press reaching a log, a file
  or another device; a notification, a window's title, or a network's, device's or other program's name reaching a log; its
  clicks passing on anything but the user's own;
- commands saved on a PC (PROTOCOL 57): anything but the PC's own window (a phone, another PC, an agent's token, MCP, a
  web page) reading a command's text or making, changing or switching on one; a phone starting one without
  `run_saved`, or one not marked for phones; anything a phone sends becoming part of what runs; output reaching
  another device or the log;
- heavy work on another PC (PROTOCOL 61): sound, a transcript or a prompt sent to anything but the chosen paired PC's own
  address on the home network or the tailnet, or readable on the way there (Tailscale's relays carry it encrypted); a helper doing it for a device without `heavy_work`, or
  keeping the sound or text after its job;
- agents' jobs on another PC (PROTOCOL 64): one starting without `agent_jobs`, or a command not marked for agents;
  anything the asking side sends becoming part of what runs; a job started twice after the connection failed;
- a local, unprivileged process abusing Orbithread (named pipe, D-Bus, toast activation, loopback API, files it opens)
  to do something the user didn't ask for;
- Orbithread changing the system in a way that isn't listed in [docs/TRANSPARENCY.md](docs/TRANSPARENCY.md) or isn't
  undone by uninstall.

Out of scope: attacks that need an already compromised Tailscale account, admin/root on the PC, or physical access
to an unlocked device; denial of service from devices you paired yourself; antivirus false positives (see
[docs/TRANSPARENCY.md](docs/TRANSPARENCY.md#why-antivirus-might-still-warn); tell us in a normal issue).

## Known limits

Things Orbithread does not protect against today. They are stated here so you can decide with them in view.

**Screenshots on the phone (by design).** Screenshots saved on a phone go to its public `Pictures/Orbit` folder,
readable by any app with photo access.

**A phone that may approve agents.** A paired phone keeps the permission *Approve what AI agents ask to run* by
default, so whoever holds it unlocked can approve an agent's command. On Android the phone must be unlocked before
it can answer. Set the permission to ask-first for a phone you don't trust that far.

**A phone that may run saved commands.** With *Commands* on and *Run saved commands* set to Allow for a phone, whoever
holds that phone unlocked can start the commands you marked for phones, as you, and read what they print. Use *Ask*,
leave the one-tap mark off and turn on the phone's app lock for a phone you don't trust that far, and don't let a
command print secrets. A time limit ends a command and what it started, but a process that detaches itself on Linux,
macOS or in WSL can outlive it, and so does a command still running when Orbithread quits.

**Shared PCs and the phone's screen over Wireless debugging.** While *Phone screen* over Wireless debugging is in use, Orbithread's own adb server
(`127.0.0.1:15037`) answers any program on the PC, including another user's, and adb has no way to tell them apart.
Through it, that program can reach the connected phone as adb does. Orbithread stops this server 2 minutes after the
phone's screen, its app windows and the shared mouse stop using it, and when Orbithread quits (PROTOCOL 24). On a PC that
other people also sign in to, use the *Orbithread app* setting for the phone's screen, which uses no adb.

**Admin mode for screen sharing (Windows, PROTOCOL 48.4).** Its SYSTEM helper starts a session only for a
device that proves the admin password, which is set at the PC and checked by the helper itself, so a program running
as you can't start one on its own. Such a program can, though, read one challenge and the device's answer to it from
Orbithread's memory and try passwords against them offline (PBKDF2-SHA256, 600,000 rounds): use a long password, such as a
phrase of several words. While you have an admin session open, such a program runs in the same account as Orbithread and
can interfere with that session. Closing that as well would need every input event signed by the viewing device.

**Admin mode set up by Orbithread 5.1.0.** If an older Orbithread (5.1.0) set admin mode up, its helper has no password and serves any program running as you until
you set a password or remove admin mode in Orbithread's Settings (both ask for Windows' permission). Orbithread can't remove it
on its own: until you do, it shows a security notification on that PC when it starts and once a day.

## Verifying releases

Every release publishes `SHA256SUMS`: check a download against it before you install it. Orbithread doesn't update
itself; each device installs new versions by hand from the release page, the Microsoft Store or Google Play. The
release signing keys (Android keystore, Authenticode, Apple) are never in this repository; release builds load them
from the build machine or CI secrets. Forks sign with their own keys (see
[CONTRIBUTING.md](CONTRIBUTING.md#signing-your-own-builds)).
