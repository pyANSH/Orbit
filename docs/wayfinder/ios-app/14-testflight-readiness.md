---
id: 14
title: Is the iPhone app ready for TestFlight?
labels: [wayfinder:audit]
status: open
blocked_by: []
---

## Question

What in the iPhone app is broken, half built or missing next to Android, and what would App Store review reject?

Read from the code on 2026-12-22 (base `f3a38f5`). Nothing here was tried on an iPhone: there was no Mac, simulator
or Apple Developer account. CI (`.github/workflows/apple.yml`) had compiled and tested the app as it was before
this work; the changes made for this audit have not been through it.

The `parity/iphone` branch (`0f1e740`, `111cec5`) is already in the base in a later form. Nothing was brought over.

## Broken

| # | Finding | Where | State |
|---|---|---|---|
| B1 | A PC that stops answering keeps its last "Online" on Home when every paired PC is out of reach, across launches too: the device list is only replaced when some PC answered. | `Store.merge` | |
| B2 | Opening the app again while an old refresh hangs does nothing: a forced refresh is dropped while one runs. | `Store.refresh` | |
| B3 | A slow or dead push relay holds up the first refresh after opening the app: push is registered first. | `OrbitApp` | |
| B4 | Widgets, Shortcuts, the share extension and answers given on a notification only know a PC's Tailscale address, so they fail for a PC paired over the home network, which is the default pairing. | `SharedSnapshot.client`, `PushCenter.client` | |
| B5 | An agent call that arrives by push can never be opened: PCs seal it as kind `call` and the iPhone only tries `alert`. It shows "New message" and no question. | `PushBox` | |
| B6 | Answer buttons on a notification are read back from the category's name, so an option containing a vertical bar or `+text` sends a cut-off answer. | `PushNotification.answer` | |
| B7 | An answer given on a notification that doesn't reach the PC is lost without a word. | `PushCenter` | |
| B8 | Tapping a question's notification opens Home, not the question. | `PushCenter` | |
| B9 | Removing a PC leaves its push address at the relay, and the PC goes on pushing, until the next sync. | `Store.unpair` | |
| B10 | Two uploads of the same version have the same build number; App Store Connect refuses the second. | `ios/build.sh` | |

## Half built

| # | Finding | State |
|---|---|---|
| H1 | Agent inbox: "No messages" also when the PC can't be reached; a question answered elsewhere (409) or gone (404) stays open with an error toast; nothing says when it expires; Allow and Deny look like any other option; the command being approved isn't shown; the list is empty until the first answer after a launch. | |
| H2 | An agent's call does nothing special while the app is open (`agent_call` is ignored). | |
| H3 | A PC's page offers Files, Screen, Remote and Commands while the PC is off, and each fails on its own. | |
| H4 | `call_me` on a closed iPhone: designed in [IOS-PUSH.md](../../spikes/IOS-PUSH.md), relay and PC side built, no PushKit or CallKit in the app. | |
| H5 | The push entitlements exist but nothing wires them; doing it means editing `project.yml` by hand. | |
| H6 | Pairing help names "Pair a device"; the PC's button is "Add a phone". | |

## Missing next to Android

Left as they are unless the table above lists them. iOS allows no more for the first group.

- Not possible on iOS: call and text relay, reading notifications of other apps, a permanent connection in the
  background, clipboard sync in the background, ringing through the silent switch without Apple's Critical Alerts
  entitlement, updating from another device.
- Possible, not built: app lock (Face ID), the direct phone-to-phone link, speaking the answer to a call, a Live
  Activity for a running agent.

## App Store review

| # | Item | Finding | State |
|---|---|---|---|
| R1 | Privacy manifest | App, widgets and share extension have one. The push extension has none; it uses no required-reason API, but an explicit "nothing collected" is cheaper than a question. | |
| R2 | Usage texts | The share extension's local network text says "over Tailscale" only. The widgets have none, and need one to reach a PC on the home network. | |
| R3 | In-app privacy text | Says the app never asks for photos and that nothing from the camera is sent. Both are untrue since screenshots, the calendar and the camera link were added (guideline 5.1.1). | |
| R4 | Background modes | None, correct without push. VoIP push needs `voip`, and every VoIP push must reach CallKit at once or iOS stops delivering them. | |
| R5 | Entitlements | App group only. Push needs `aps-environment` and a shared keychain group, and `production` for TestFlight; the committed file says `development`. | |
| R6 | App Transport Security | `NSAllowsArbitraryLoads` is on. Needed: PCs answer plain HTTP on 100.64.0.0/10 inside Tailscale's tunnel, which no narrower exception covers. The review notes below say so. | OK |
| R7 | Icon | 1024 x 1024, RGB, no alpha. | OK |
| R8 | Encryption | `ITSAppUsesNonExemptEncryption` is NO: TLS and Apple's CryptoKit. HPKE for push is CryptoKit too. The owner answers Apple's question, not this file. | Owner |
| R9 | CallKit | Not allowed on the App Store in China: calls there must be ordinary notifications, or the app isn't offered there. | |
| R10 | Minimum use (4.2) | Without a PC the app does nothing. The reviewer needs a PC to pair with, or a video. See the notes. | Owner |

## Review notes (draft, for App Store Connect)

> Orbithread links your own computers with your iPhone. There is no account and no server of ours, so there is no
> sign-in to give you. To try it you need a computer: install Orbithread from the releases page on Windows, macOS or
> Linux, connect the iPhone to the same Wi-Fi, choose "Add a phone" on the computer and scan the code. A video of
> pairing and use is attached.
>
> NSAllowsArbitraryLoads: the app talks only to computers the user paired. Over Tailscale (a VPN) they answer plain
> HTTP inside its encrypted tunnel, on addresses in 100.64.0.0/10 that the local networking exception doesn't cover.
> On the home network the app uses TLS 1.3 and accepts only the key shown when pairing.
>
> Camera: scans the pairing code, and shows the camera on the user's computer when they allow it. Microphone: only
> while the user uses the iPhone as their computer's microphone. Calendar and Photos: two optional features, off by
> default; both send only to the user's own computers.

If the build has push (`ORBIT_IOS_PUSH=1`), add:

> Notifications while closed is optional and off. It needs the address of a relay the user or someone they trust
> runs; we run none. The relay and Apple carry only encrypted messages. VoIP pushes are used for one thing: an AI
> agent on the user's computer calling with a question. Each is shown with CallKit at once, the app speaks the
> question, and the user answers on the call's screen.
