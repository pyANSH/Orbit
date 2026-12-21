---
id: 04
title: PC-side iPhone bridge over Bluetooth
labels: [wayfinder:research]
status: resolved
assignee: yash
blocked_by: []
---

## Question

Can Orbithread's Windows and macOS agents get an iPhone's notifications, media, texts and call alerts over Bluetooth, the way Microsoft Phone Link does on Windows? Investigate ANCS (Apple Notification Center Service), AMS (Apple Media Service), Bluetooth MAP for messages, and call control (answer, decline, dial): what each exposes, pairing and bonding requirements, which side advertises, and the platform APIs (WinRT Bluetooth LE / RFCOMM on Windows; Core Bluetooth on macOS, including whether macOS hides ANCS/AMS from apps). Note what Phone Link can and can't do with an iPhone as a reference point.

## Answer

Resolved 2026-11-05. Findings: branch `research/ios-pc-bluetooth-bridge` (local, not pushed), file `docs/research/ios-pc-bluetooth-bridge.md`. Nothing here has been tested on hardware.

- Windows can probably get all four, but only with a one-time step in the Orbithread iOS app. macOS effectively can't.
- ANCS: every notification, with only a "positive" and "negative" action whose meaning the iPhone picks (answer/decline a call, clear). No reply. iPhone is the GATT server, PC the client.
- AMS: now playing and basic commands (play, pause, skip, volume steps). No artwork, no seek.
- MAP: read and send SMS and iMessage; no attachments, no group ids, no history from before the connection (Phone Link's limits).
- Calls: answer and decline can go through ANCS; dialling from the PC needs a restricted capability and package identity that the unpackaged exe lacks. The call itself stays on the iPhone, as it does on Android.
- Windows blocker: iOS shows its sharing toggles only when the PC sends a solicitation advertisement that Windows' public API forbids (Phone Link is first-party). Workaround: Apple's iOS 13 option where an app on the iPhone connects to the PC and iOS asks the user to share notifications with it.
- macOS: Apple removed ANCS access on the Mac, the Mac can't send the solicitation, and the app opt-in is iOS-only. MAP APIs exist on the Mac, but without the opt-in the iPhone would likely refuse MAP.
- The iOS app's role: once, on Windows, for pairing and the permission prompt. Afterwards iOS serves the data itself; the Orbithread app never sees the notifications.

Open: whether the app opt-in also unlocks MAP and contacts; whether Windows can read ANCS over a connection the iPhone opened, and whether one bond covers Classic and LE; reconnection after a reboot. The only open-source Windows client (ImBridge) has never run against a real iPhone.
