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
"Fixed" and "Built" below mean written: only `ios/Orbit/Core` was compiled and tested, on Linux.

The `parity/iphone` branch (`0f1e740`, `111cec5`) is already in the base in a later form. Nothing was brought over.

## Broken

| # | Finding | Where | State |
|---|---|---|---|
| B1 | A PC that stops answering keeps its last "Online" on Home when every paired PC is out of reach, across launches too: the device list is only replaced when some PC answered. | `Store.merge` | Fixed |
| B2 | Opening the app again while an old refresh hangs does nothing: a forced refresh is dropped while one runs. | `Store.refresh` | Fixed |
| B3 | A slow or dead push relay holds up the first refresh after opening the app: push is registered first. | `OrbitApp` | Fixed |
| B4 | Widgets, Shortcuts, the share extension and answers given on a notification only know a PC's Tailscale address, so they fail for a PC paired over the home network, which is the default pairing. | `SharedSnapshot.client`, `PushCenter.client` | Fixed: home network (pinned key) or Tailscale |
| B5 | An agent call that arrives by push can never be opened: PCs seal it as kind `call` and the iPhone only tries `alert`. It shows "New message" and no question. | `PushBox` | Fixed |
| B6 | Answer buttons on a notification are read back from the category's name, so an option containing a vertical bar or `+text` sends a cut-off answer. | `PushNotification.answer` | Fixed |
| B7 | An answer given on a notification that doesn't reach the PC is lost without a word. | `PushCenter` | Fixed: a notification says so |
| B8 | Tapping a question's notification opens Home, not the question. | `PushCenter` | Fixed |
| B9 | Removing a PC leaves its push address at the relay, and the PC goes on pushing, until the next sync. | `Store.unpair` | Fixed: removed at the PC and the relay at once |
| B10 | Two uploads of the same version have the same build number; App Store Connect refuses the second. | `ios/build.sh` | Fixed: `50107.<run or time>` |

## Half built

| # | Finding | State |
|---|---|---|
| H1 | Agent inbox: "No messages" also when the PC can't be reached; a question answered elsewhere (409) or gone (404) stays open with an error toast; nothing says when it expires; Allow and Deny look like any other option; the command being approved isn't shown; the list is empty until the first answer after a launch. | Fixed |
| H2 | An agent's call does nothing special while the app is open (`agent_call` is ignored). | Built: rings for 30 s in the app |
| H3 | A PC's page offers Files, Screen, Remote and Commands while the PC is off, and each fails on its own. | Fixed: says why, with Try again |
| H4 | `call_me` on a closed iPhone: designed in [IOS-PUSH.md](../../spikes/IOS-PUSH.md), relay and PC side built, no PushKit or CallKit in the app. | Built, off by default; the answer is a tap, not speech |
| H5 | The push entitlements exist but nothing wires them; doing it means editing `project.yml` by hand. | Fixed: `ORBIT_IOS_PUSH=1` |
| H6 | Pairing help names "Pair a device"; the PC's button is "Add a phone". | Fixed |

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
| R1 | Privacy manifest | App, widgets and share extension have one. The push extension has none; it uses no required-reason API, but an explicit "nothing collected" is cheaper than a question. | Fixed |
| R2 | Usage texts | The share extension's local network text says "over Tailscale" only. The widgets have none, and need one to reach a PC on the home network. | Fixed |
| R3 | In-app privacy text | Says the app never asks for photos and that nothing from the camera is sent. Both are untrue since screenshots, the calendar and the camera link were added (guideline 5.1.1). | Fixed |
| R4 | Background modes | None, correct without push. VoIP push needs `voip`, and every VoIP push must reach CallKit at once or iOS stops delivering them. | Fixed: `voip` and `audio`, only in the push build |
| R5 | Entitlements | App group only. Push needs `aps-environment` and a shared keychain group, and `production` for TestFlight; the committed file says `development`. | Fixed: `project-push.yml`. The archive stays `development`; Xcode's export signs `production` for TestFlight |
| R6 | App Transport Security | `NSAllowsArbitraryLoads` is on. Needed: PCs answer plain HTTP on 100.64.0.0/10 inside Tailscale's tunnel, which no narrower exception covers. The review notes below say so. | OK |
| R7 | Icon | 1024 x 1024, RGB, no alpha. | OK |
| R8 | Encryption | `ITSAppUsesNonExemptEncryption` is NO: TLS and Apple's CryptoKit. HPKE for push is CryptoKit too. The owner answers Apple's question, not this file. | Owner |
| R9 | CallKit | Not allowed on the App Store in China: calls there must be ordinary notifications, or the app isn't offered there. | Calls are notifications when the iPhone's region is China. Owner: offer the app there or not |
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

A first TestFlight build without push has no background modes and no push entitlements, and is the easier one to get
through review.

## Left out on purpose

- **Lock screen widget or Live Activity for a running agent.** It was to come only once the rest was solid, and none of
  this has run on an iPhone. The relay knows `update` pushes, but no PC sends them.
- **Answering a call by voice.** It needs the Speech framework and one more permission.

## What only the owner can do

1. **Compile it.** Run *Actions → Apple builds* on this branch, or `ios/build.sh` on a Mac. Expect compile errors: every
   changed file outside `ios/Orbit/Core` was only checked for syntax.
2. **Join the Apple Developer Program** (paid) and note the team id.
3. **Create the app in App Store Connect** with the bundle id `dev.orbit.ios` (or your own), and an App Store Connect
   API key that may create certificates and profiles.
4. **Give GitHub Actions the keys**: secrets `ORBIT_IOS_TEAM_ID`, `ASC_KEY_P8`, `ASC_KEY_ID`, `ASC_ISSUER_ID`;
   variables `ORBIT_IOS_EXPORT=app-store-connect`, `ORBIT_IOS_UPLOAD=1`, and `ORBIT_IOS_BUNDLE_ID` if it isn't the
   default ([BUILDING.md](../../BUILDING.md)). Every run with these uploads a build, pushes to `main` included.
5. **Try it on a real iPhone**: pair over Wi-Fi, close and open the app, turn the PC off, answer and deny a question,
   use a widget and Share.
6. **Answer Apple's forms**: encryption (R8), App Privacy ([APP_PRIVACY.md](../../APP_PRIVACY.md)), review notes, and a
   video of pairing (R10).
7. **Only for push and calls**: turn on Push Notifications and Time Sensitive Notifications for the App ID, make an APNs
   key (.p8), host `orbit-relay` behind HTTPS (decided on 2026-12-22: the maintainer runs none), set the variable
   `ORBIT_IOS_PUSH=1`, turn on *iPhone push* on each PC, and try a question and a call with the app closed, the iPhone
   locked and a Focus on ([IOS-PUSH.md](../../spikes/IOS-PUSH.md#building-with-push)).
8. **Decide**: push in the first TestFlight build or later; CallKit, and China (R9).
