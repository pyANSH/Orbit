---
id: 08
title: Mobbin survey of iOS patterns for Orbithread's areas
labels: [wayfinder:research]
status: resolved
assignee: yash
blocked_by: []
---

## Question

Use Mobbin (platform ios) to collect reference screens and flows for each Orbithread area: multi-device dashboard (smart home, Find My, device managers), device detail and actions, remote control / trackpad, now playing and media controls, messages and received files, QR pairing and onboarding, permission priming, settings, widgets and Live Activities. Prefer apps already on iOS 26 Liquid Glass. For each area: 3-6 references with mobbin_url, what pattern each shows and why it fits Orbithread. Download nothing; cite links.

## Answer

Resolved 2026-11-05. Findings: branch `research/ios-mobbin-survey` (commit 60298ca, local, not pushed), file `docs/research/ios-mobbin-survey.md`: 52 references, 5 or 6 per area, each checked against its image. Most Mobbin captures predate iOS 26, so references that visibly use Liquid Glass are tagged; the rest are for layout, states and wording.

Recurring patterns:
- Floating capsule tab bar with a separate round Search or action button (WHOOP, Apple News, Shopify, Linear).
- Round glass back, close and more buttons in the top corners opening glass menus; no opaque navigation bar.
- One status line per device: dot, state word, "last seen" or "synced", battery % (Fi, Fitbit, Ultrahuman).
- Remote commands show progress in their own row, then confirm with a toast (Rivian, Mercedes); no blocking modal.
- Remote playback names its target ("Playing on Bedroom TV").
- Paired-device lists: "This device" first, then others with last-active times, red remove behind a confirm.
- Permission priming gives one reason, says how to change it later, and handles denial inside the feature (Spotify, Lightyear).
- Destructive actions last, in red, behind a confirm.

Gaps (use Apple's docs instead): Control Center controls (none), rendered Home and Lock Screen widgets (none), Find My (none), expanded Dynamic Island (none), remote-desktop modifier keys and scroll mode (none).
