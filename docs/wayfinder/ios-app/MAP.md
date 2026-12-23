---
title: Plan a native iOS app that matches the Android app
labels: [wayfinder:map]
status: open
---

## Destination

`docs/IOS.md`: a build-ready spec for a native iOS 26+ Orbithread app that matches the Android app wherever iOS allows. It holds an iOS verdict (✅ / ⚠️ substitute / ❌ with reason) for every Android feature, the stack and architecture, the agent and protocol changes it needs, and Liquid Glass screen designs that use Orbithread's tokens and cite Mobbin references. Building the app is a separate effort.

## Notes

- Tracker: local markdown in `docs/wayfinder/ios-app/` (the repo's convention, as in `docs/wayfinder/island-smoothness/`). Frontier: tickets with `status: open`, no assignee, and every `blocked_by` ticket resolved. Research findings live on local `research/<name>` branches that are never pushed.
- Settled while charting (2026-11-05):
  - An iPhone is a **phone** in Orbithread's model (`platform: ios`), differing from an Android phone only by its caps. See `GLOSSARY.md`.
  - The iPhone is a full participant (reports status, receives files, links and clipboard, can be rung), as far as iOS allows.
  - App Store-compliant, distributed through TestFlight on team DYYRXL27UK first.
  - iPhone only, iOS 26 minimum. iPad runs the iPhone app.
  - Orbithread stays self-hosted. A cloud component for APNs is open to research and proposals, decided as its own ticket.
  - The spec may change the Go agent and the contracts (`docs/PROTOCOL.md`, `docs/V3-API.md`), including a PC-side Bluetooth bridge to the iPhone.
  - The iPhone talks to Android phones' direct link (port 17802) as a client only.
  - Design: strictly Liquid Glass, with Orbithread's design tokens (`design/tokens.json`, `docs/DESIGN.md`). Mobbin (iOS) is the source for UX patterns.
- Skills: `grilling` + `domain-modeling` for grilling tickets; `prototype` for prototype tickets; `research` for research tickets; Mobbin tools for UX references; `mobile-ios-design` for SwiftUI/HIG.
- Read first: `docs/FEATURES.md`, `docs/PROTOCOL.md`, `docs/V3-API.md`, `docs/PHONE-LINK.md`, `docs/SYNC.md`, `docs/DESIGN.md`, `docs/MAC-FEATURES.md` (the verdict format to copy).

## Decisions so far

<!-- one line per resolved ticket: [title](NN-slug.md): gist -->

- [Complete inventory of the Android app's features](01-android-feature-inventory.md): 236 features in 21 areas, in `assets/android-feature-inventory.md`; the row list for the verdict table.
- [What an App Store iOS 26 app can do while suspended](02-ios-background-budget.md): no push means no connection while suspended; only BLE, location, refresh and widget wakes; a BLE link from the agent is the only push-free way in, and remote ringing is weak.
- [How an iPhone can connect to Orbithread](06-iphone-transports.md): Tailscale works unchanged; home network needs Bonjour advertising; RFCOMM is out, a BLE GATT fallback with the PC as peripheral is possible but new on both agents; live connections only in the foreground.
- [How much of android/shared depends on Java-only APIs](05-shared-module-portability.md): little overall but all in the network core, so KMP still rewrites networking and has weak Swift interop; recommends Swift-only with shared JSON fixtures.
- [Push to iPhone with no hosted Orbithread server](03-apns-without-hosted-server.md): APNs is unavoidable for background delivery and every sender holds the Orbithread key; recommends a small maintainer-run relay forwarding only encrypted alerts, plus a bring-your-own-account mode.
- [PC-side iPhone bridge over Bluetooth](04-pc-bluetooth-bridge-to-iphone.md): Windows can probably get notifications, media, texts and call alerts after a one-time opt-in from the Orbithread iOS app; macOS effectively can't; untested on hardware.
- [Mobbin survey of iOS patterns for Orbithread's areas](08-mobbin-pattern-survey.md): 52 references; floating capsule tab bar, glass corner buttons, one status line per device, inline progress plus toast for commands; no Mobbin coverage for Control Center, widgets or expanded Dynamic Island.
- [iOS 26 replacements for Android surfaces, and Liquid Glass with Orbithread tokens](07-ios-surfaces-and-liquid-glass.md): surfaces map to widgets, controls, App Shortcuts and a Share Extension; the ongoing notification has no counterpart; glass only on controls, Orbithread colour on solid content; most tokens carry over, the `glass` token goes.
- [Is the iPhone app ready for TestFlight?](14-testflight-readiness.md): the audit of 2026-12-22: what was broken, what review would refuse, draft review notes, and what only the owner can do.

## Not yet specified

- Screen designs per area after the navigation structure: screen viewer and trackpad, messages and received files, pairing and onboarding, settings, home-screen widgets, Control Center controls, Live Activities.
- The full list of agent and protocol changes (iOS caps, any push registration, the Bluetooth bridge), once the verdicts, push and transport decisions are in.
- App lock on iOS (Face ID) and which actions it guards.
- How releases reach iPhones (TestFlight vs App Store) and how that replaces Android's update-from-your-devices (removed in 4.7: Android now updates from the release page or Google Play).
- How a received file or link is handed to the user on iOS (Files app, share sheet, notification actions).
- A hands-on check of the Windows Bluetooth bridge (app opt-in, ANCS over an iPhone-opened link, MAP after the opt-in) before the spec relies on it; depends on the verdict ticket keeping it in v1.

## Out of scope

- Building the iOS app (a later effort that starts from `docs/IOS.md`).
- The Mac app: it is run separately.
- iPad-specific layouts.
- An Apple Watch app (Wear OS was dropped on 2026-11-04 for the same reasons).
