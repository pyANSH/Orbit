---
id: 01
title: Complete inventory of the Android app's features
labels: [wayfinder:task]
status: resolved
assignee: yash
blocked_by: []
---

## Question

List every user-facing feature of the current Android app (4.1.x): screens, actions, background behaviour, widgets, tiles, shortcuts, notifications, permissions it needs, and what it reports to PCs. `docs/FEATURES.md` stops at 2.0, so read the code (`android/app`, `android/shared`) and the later protocol sections (`docs/PROTOCOL.md` 20-33, `docs/SYNC.md`, `docs/PHONE-LINK.md`). The output is the row list for the iOS verdict table: one row per feature with the Android API or permission it depends on. Asset: `docs/wayfinder/ios-app/assets/android-feature-inventory.md`.

## Answer

Done (2026-11-05). The inventory is in [assets/android-feature-inventory.md](assets/android-feature-inventory.md): 236 rows in 21 area tables, each row with a stable id (for example DEV-01), the Android API or permission it depends on, and the code or doc it comes from.

Facts later tickets depend on:

- Four features compile but are switched off in code, so they have no rows: the Bluetooth data transport, charge-limit reminders, power-saver switching, and the call-log push.
- The received-items inbox is still saved but no screen shows it (row SEND-10); it may be dead code.
- The 2.0 "Ring PC" and "Favourite scene" tiles are gone.
- Open for the verdict ticket: whether Labs screen view (turned on from the PC) and app-window pins (likely PC dashboard only) count toward iOS matching Android.
