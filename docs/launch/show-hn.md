# Show HN

Post the repository URL as the link and the text below as the
first comment (or as the text of a text post).

## Title

Show HN: Orbithread – AI agents ask at your desk, ring your phone when you're away

## Text

Orbithread is a desktop agent (Go; Windows, Linux, macOS) and an Android app that let AI agents reach you where you are.
GPL-3.0.

It ships a stdio MCP server, so any MCP client can use it (Claude Code, Codex, Cursor). An agent calls `reach_me`
with a question. At the PC, it shows as a card on a small always-on-top island and a notification. Away, your
Android phone gets a full-screen incoming call with the question and answer buttons. You answer from the phone or
any PC.

"Away" isn't screen lock or idle time. Once, you put the phone next to the PC and Orbithread records its Wi-Fi RSSI,
access point and Bluetooth reach. Then: input in the last 2 minutes means at the desk; a different access point,
Bluetooth out of reach, or RSSI outside mean ± max(5 dB, 3·SD) means away (docs/PRESENCE.md).

Calls ring through Silent and DND, at most 2 in 10 minutes and 4 an hour. Quiet hours and per-agent mute hold them
in an inbox. Agents also get a Markdown vault synced between your PCs. The device side: batteries
including earbuds, lock, sleep, Wake-on-LAN, notifications, clipboard, files.

Devices talk directly over your own Tailscale network. No server, no account, no telemetry.

Limits: Tailscale is required. Calls ring Android only; the iPhone app is experimental and sideloaded. Builds aren't
signed or notarized, and the Mac app is untested on real hardware. Orbithread doesn't hook into permission prompts: the
agent has to call its tools.

https://github.com/pyANSH/Orbit
