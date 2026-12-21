# How Orbithread compares

As of 2026-12 (checked 2026-12-03). Every row for another project comes from its own README or documentation, linked
under [Sources](#sources). Where their docs don't mention something, the cell says so; it may still exist. If a row
is wrong or out of date, please open an issue or a pull request.

✓ yes · partial = works with a limit (the cell says which) · – no, or not in their docs

Orbithread is two things in one app: a way for AI agents to reach you, and a remote for all your devices. Each half has
strong open-source neighbours, so there are two tables.

## AI agents reaching you

| | **Orbithread** | Coucou | CodeIsland | Claude Code Remote Control |
|---|---|---|---|---|
| Agents | Any MCP client that runs a local stdio server (Claude Code, Codex, Cursor…); hooks for Claude Code, Codex, Gemini CLI, Cursor, Copilot CLI and opencode (1.x) | Claude Code, Codex, Cursor, Gemini CLI, Antigravity and more, through hooks | 30+ coding tools, through hooks | Claude Code only |
| How it learns the agent needs you | The agent's hooks fire (`orbit hook install <agent>`), or the agent calls an MCP tool (`reach_me`, `ask`, `call_me`) | Hooks fire on permission prompts and questions | Hooks fire on permission prompts and questions | Built in |
| Approve tool-permission prompts from elsewhere | ✓ Claude Code and Codex: island, Android phone, dashboard (hooks); multi-line or long input opens in full before Allow. Gemini CLI, Cursor, Copilot CLI, opencode: "needs you" only, you approve in the agent | ✓ notch, iPhone, Android | ✓ notch, iPhone, Watch | ✓ phone and browser |
| Follow the session live (steps, diffs) | ✓ dashboard and Android: state and last 20 steps for every agent with hooks; diffs, tool output (cut to 8 KB) and sending new messages for Claude Code, each off until you turn it on. Not on iPhone yet | ✓ | ✓ | ✓ full session, and send new messages |
| Card on the desktop | ✓ island (Windows, macOS); notification on Linux | ✓ notch (macOS), top of screen (Windows, Linux) | ✓ notch (macOS) | – (terminal) |
| Phone notification | ✓ Android | ✓ iPhone (Live Activity), Android | ✓ iPhone and Watch app; Bark, ntfy, Telegram, Slack and more | ✓ Claude app (iOS, Android) |
| Phone rings like a call | ✓ Android: full-screen call with answer buttons or a text box; rings through Silent and DND by default, at most 2 calls in 10 min and 4 an hour | – | – | – |
| How it decides you're away | Keyboard / mouse input, plus the phone's Wi-Fi signal, access point and Bluetooth reach, compared with a benchmark taken at the desk | Mac screen locked (iPhone takes over) | Screen locked, screen saver, displays asleep, or 5 min without input | Skips pushes while you type in the connected terminal; a presence file you maintain yourself |
| Escalation if you don't answer | ✓ the agent can turn an unanswered question into a call; opt-in alarm mode re-rings every 2 min | – | partial: opt-in follow-up reminders | – |
| Quiet hours, pause, mute one agent | ✓ quiet hours, pause, gaming mode, muted agents | partial: Android island hides in Do Not Disturb | partial: sound quiet hours, mute while away, silence rules | – (relies on the phone's Focus / DND) |
| Agents on other machines | ✓ any machine on your tailnet: `orbit mcp --remote <pc>` (just the `orbit` program there, paired once with a code) | – | ✓ SSH remote hosts | ✓ wherever you run Claude Code |
| A notes vault agents read and write | ✓ Orbithread Notes (Markdown, Obsidian compatible, synced between PCs) | partial: Memory of your Claude sessions (macOS) | – | – |
| Desktop platforms | Windows, Ubuntu, macOS (limited, untested on a real Mac) | macOS, Windows, Linux | macOS 14+ | Wherever Claude Code runs |
| Server or account in the path | None: your own Tailscale network | iPhone: your iCloud (CloudKit) and an APNs relay; optional paid Coucou Cloud | None by default; pushes go through the service you pick | Anthropic account on a Pro, Max, Ultra, Team or Enterprise plan; traffic goes through the Anthropic API |
| License | GPL-3.0-or-later | MIT (name and artwork reserved) | MIT | Part of Claude Code (not open source) |

**Where Orbithread is behind.** Orbithread answers permission prompts for Claude Code and Codex only. Gemini CLI, Cursor,
Copilot CLI and opencode get status and steps but you approve in the agent: their hooks either can't answer a prompt
or fire for every tool call. opencode works with its 1.x plugins, not opencode 2 yet. Coucou and CodeIsland hook
into more tools (Antigravity, Droid, Kimi and others). Orbithread shows each session's last steps as one line each, but not
diffs or tool output, and you can't type a new prompt into a session the way Remote Control lets you. Orbithread's island isn't on Linux, and calls
ring Android phones only (iPhone push is a preview that needs a relay). Agents on another machine need the `orbit`
program there and a PC with Orbithread on the same tailnet; CodeIsland follows SSH hosts and Remote Control follows
Claude Code anywhere.

**Where Orbithread is different.** It is the only one here that rings your phone like a call, and the only one that
decides "at the desk or away" from where your phone is rather than from screen lock or idle time. The choice
between island and call, the call limits and quiet hours are rules Orbithread enforces, not settings each agent has to
respect. It needs no account and no relay: only your own Tailscale network.

Other tools that call your phone, without presence: [agentring](https://github.com/mutonby/agentring) (VoIP calls
to an Android or iPhone app with a voice AI; hosted at agentring.io or self-hosted) and
[call-me](https://github.com/ZeframLou/call-me) (a Claude Code plugin that places a real phone call through Telnyx or
Twilio). Both let you talk the decision through by voice; Orbithread's call shows the question with answer buttons or a
text box and has no voice.

## Your devices

| | **Orbithread** | NectarLink | TwinDesk | KDE Connect | Sefirah | Microsoft Phone Link |
|---|---|---|---|---|---|---|
| Computers | Windows, Ubuntu 22.04/24.04, macOS (limited) | Windows, Linux, macOS (preview) | macOS, Windows, Linux | Linux; Windows (Microsoft Store); macOS unofficial | Windows (Linux limited) | Windows |
| Phones | Android; iPhone experimental (sideload, works only while open) | Android | Android, iPhone and iPad, any browser | Android, iPhone | Android | Android; iPhone (Windows 11, fewer features) |
| Account | None (Tailscale account for the network) | None | None | None | None | Microsoft account (Android) |
| How devices connect | Tailscale; phones also on the home network | Local network, USB, Tailscale; opt-in relay over mobile data | Wi-Fi, USB, Tailscale, Bluetooth, Wi-Fi Direct | Local network | Same network | Microsoft's service; Bluetooth for calls |
| Telemetry | None | Anonymous daily count (can be turned off) | None | – (not stated) | – (not stated) | – (not stated) |
| Several PCs and phones at once | ✓ every phone with every PC, PCs with each other | – (not stated) | ✓ Mesh | ✓ any paired devices | – | – |
| Phone notifications on the PC | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Reply to a notification | ✓ and press its buttons | ✓ | – (not stated) | ✓ | – | – |
| Texts | ✓ SMS | ✓ SMS, MMS, RCS and chat apps | ✓ SMS and chat apps | ✓ SMS, MMS | ✓ SMS | ✓ |
| Talk on a call through the PC | – (the PC answers, declines and hangs up; you talk on the phone) | partial: answer, decline, hang up | ✓ | partial: alerts, mute | ✓ over Bluetooth | ✓ over Bluetooth |
| Clipboard | ✓ text and images; Android sends while Orbithread is open or from a tile | ✓ text and images | ✓ text and images | ✓ text | ✓ | – (not stated) |
| Files | ✓ with resume, folders up to 8 GB, queued for offline devices; browse the phone's photos | ✓ with resume | ✓ | ✓ | ✓ | partial: photos |
| Phone screen on the PC | partial: over your own adb, local dashboard only | ✓ up to 120 fps, phone apps in windows | ✓ | – | ✓ through scrcpy | ✓ some phones |
| PC screen and control from the phone | ✓ (the PC asks before each session) | ✓ | ✓ | partial: touchpad and keyboard | – | – |
| One mouse and keyboard across computers | – | – | ✓ | partial: a `shareinputdevices` plugin (not in the README) | – | – |
| Phone as webcam | partial: camera view in the PC dashboard (Windows) | ✓ | ✓ | – | – | – (not stated) |
| Phone as microphone | ✓ Windows, with VB-CABLE | ✓ with VB-CABLE | ✓ | – | – | – |
| Lock, sleep, shut down a PC | ✓ | ✓ lock, sleep, wake | ✓ | partial: lock, plus commands you set up | – | – |
| Wake-on-LAN | ✓ | ✓ | ✓ | – | – | – |
| Bluetooth accessory batteries (earbuds, mice…) | ✓ from phones and PCs | – (not stated) | – (not stated) | – (not stated) | – | – |
| Left-behind alerts | ✓ | – | – | – | – | – |
| Ring a lost phone | ✓ | ✓ Find my device | partial: rings the other computer; phone not stated | ✓ (`findmyphone` plugin) | – | – |
| AI agents | ✓ reach you, Orbithread Notes | ✓ agents read notifications, texts and photos, send files and messages (Read / Everyday scopes, local agents only) | partial: Deck page shows coding agents | – | – | – |
| Updates | By hand, or Microsoft Store / Google Play | Updates itself from GitHub | Updates itself; Homebrew, APT | Distribution, stores | Microsoft Store, Play, F-Droid | Windows |
| License | GPL-3.0-or-later | GPL-3.0-or-later (apps), MPL-2.0 (core) | GPL-3.0 | GPL (2.0-or-later and 3.0 files) | GPL-3.0 | Proprietary |

**Where Orbithread is behind.** NectarLink and TwinDesk do more between one phone and one PC: phone apps in windows,
fast mirroring, a real webcam, chat apps beside SMS. TwinDesk also shares one mouse and keyboard across computers and
supports iPhone properly. Orbithread's iPhone app is experimental and must be sideloaded. Orbithread needs Tailscale between
PCs; the others work on a plain home network. Orbithread's builds aren't code-signed (neither are NectarLink's or
TwinDesk's), it doesn't update itself, and its Mac app hasn't been tested on a real Mac.

**Where Orbithread is different.** It is built around many devices at once: every PC and phone you own on one screen,
with the Bluetooth accessories each one sees, their batteries, and an alert when you walk away without them. And it
is the device app that agents use to reach you.

## Sources

Read 2026-12-03. Star counts are from GitHub that day.

- Coucou (7.6k stars): <https://github.com/Louis-CFM/coucou> README
- CodeIsland (2.6k stars): <https://github.com/wxtsky/CodeIsland> README
- Claude Code Remote Control: <https://code.claude.com/docs/en/remote-control> (requirements, mobile push
  notifications, security)
- NectarLink (8.4k stars): <https://github.com/thtbee/nectarlink> README and
  [docs/guide/ai-agents.md](https://github.com/thtbee/nectarlink/blob/main/docs/guide/ai-agents.md)
- TwinDesk (5.4k stars): <https://github.com/InukaAsith/TwinDesk> README, including its own comparison tables
- KDE Connect (GitHub mirror, 4.2k stars): <https://github.com/KDE/kdeconnect-kde> README and its `plugins/`
  folder
- Sefirah (3.1k stars): <https://github.com/shrimqy/Sefirah> README (the author has paused pull requests during a
  rewrite)
- Microsoft Phone Link: <https://www.microsoft.com/en-us/windows/sync-across-your-devices>
- agentring: <https://github.com/mutonby/agentring>; call-me: <https://github.com/ZeframLou/call-me>
- Orbithread: [FEATURES.md](FEATURES.md), [PRESENCE.md](PRESENCE.md), [NOTES.md](NOTES.md), [LINUX.md](LINUX.md),
  [MAC-FEATURES.md](MAC-FEATURES.md)
