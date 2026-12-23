---
id: 02
title: What an App Store iOS 26 app can do while suspended
labels: [wayfinder:research]
status: resolved
assignee: yash
blocked_by: []
---

## Question

For an App Store-compliant iOS 26 app with no push: how often and how reliably can it run in the background, and what wakes it? Cover BGAppRefreshTask/BGProcessingTask timing, background URLSession, Core Bluetooth state restoration and background modes, location wake-ups (significant change, regions, visits), AlarmKit, critical alerts (entitlement rules), Live Activities updated without push, the local network permission, the multicast networking entitlement (needed to send Wake-on-LAN broadcasts), reading the Wi-Fi name, and battery/network/media facts an app can read. For each: what Orbithread could use it for, and App Review risk.

## Answer

Resolved 2026-11-05. Findings (38 cited sources): branch `research/ios-background-budget` (local, not pushed), file `docs/research/ios-background-budget.md` (`git show research/ios-background-budget:docs/research/ios-background-budget.md`).

- Without push, a suspended iPhone can't hold a connection or be reached over the network. It runs only when opened or when iOS wakes it for a registered event. No equivalent of Android's 25 s inbox poll or 5-minute report (PROTOCOL 11).
- Wake sources: Bluetooth LE events (about 10 s each), location (significant change, regions, visits; needs "Always"), BGAppRefresh (up to 30 s, timing up to iOS, may never run), finished background downloads, widget reloads (about 40 to 70 a day).
- On a wake it can report battery, Low Power Mode, network type, Wi-Fi name (needs precise location), audio route and whether other audio plays. It can't read other apps' now playing. PCs should show iPhone status as "updated X min ago".
- The only push-free way for a PC to reach a suspended iPhone is a BLE link with the agent as a GATT peripheral. Works only in range; ends after a force quit or a Bluetooth toggle. Classic RFCOMM is unavailable.
- Ringing while suspended is weak: Time Sensitive notifications obey the silent switch; critical alerts are limited to medical, home security and public safety; AlarmKit breaks through silent but using it as a remote ring is an App Review risk.
- Wake-on-LAN broadcasts need the multicast entitlement (Apple approval). Routing wake through an awake PC on the same LAN avoids it.
- Live Activities update without push while the app runs, up to 8 h. `BGContinuedProcessingTask` (iOS 26) fits user-started large file sends.

Open: can AlarmKit alarms be scheduled from a background wake; can the Go agent be a BLE peripheral on Windows and macOS; do background URLSession downloads honour Orbithread's pinned key; can the iPhone see earbuds disconnect (left-behind); how App Review tests a self-hosted app without a PC.
