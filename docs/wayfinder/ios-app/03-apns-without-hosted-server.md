---
id: 03
title: Push to iPhone with no hosted Orbithread server
labels: [wayfinder:research]
status: resolved
assignee: yash
blocked_by: []
---

## Question

Orbithread is self-hosted with no cloud service. What are the options to send APNs pushes to the Orbithread iOS app? Compare: (a) each PC agent sends APNs directly with token-based auth (.p8 key on every PC: what a leaked key allows, can a key be scoped to one app/topic, rotation); (b) a tiny relay the user hosts (Cloudflare Workers, Fly.io, a home server), how it authenticates agents, cost; (c) existing services that relay APNs for third-party apps, and whether any keep the payload private. Cover end-to-end encrypted payloads decrypted in a Notification Service Extension, push types Orbithread would need (alert, background, Live Activity, pushToTalk/VoIP rules), rate limits, and what each option means for 'ring my iPhone' and live alerts.

## Answer

Resolved 2026-11-05. Findings: branch `research/ios-apns-options` (commit 576a9d4, local, not pushed), file `docs/research/ios-apns-options.md`.

- A suspended iOS app can't keep a socket to a PC, so APNs is required for background delivery. Local Push Connectivity (no APNs) works only on listed Wi-Fi networks and needs Apple's approval.
- Only a key from the team that owns the bundle id can push to the app. With one App Store build, every sender (each PC, a user's relay, FCM) ends up holding the Orbithread key. A user-run relay helps only if that user also builds the app on their own paid account; free accounts can't use push.
- A topic-specific, production-only key limits a leak to Orbithread's topics but can't be limited per device or rate. (Bark publishes its key; it works but goes against Apple's guidance.)
- ntfy, Pushover and Bark deliver into their own apps, not Orbithread's. FCM still needs the Orbithread key, a Google credential on every sender, and Google's SDK in the app.
- Alert pushes can be end-to-end encrypted and decrypted in a Notification Service Extension. Live Activity pushes can't.
- Orbithread needs `alert` and `liveactivity` pushes. Background pushes are throttled to about two or three an hour and not guaranteed. VoIP pushes are off-limits: iOS kills apps that don't report each one to CallKit as a call.
- "Ring my iPhone" can't beat the silent switch without the Critical Alerts entitlement or AlarmKit.
- Recommendation: a small open-source relay run by the maintainer that only forwards to APNs. It holds one topic-limited key, forwards only encrypted alerts, and accepts a push only with a per-phone send ticket. A bring-your-own-account mode keeps a fully self-hosted path. This contradicts `docs/TRANSPARENCY.md` ("no server of its own"), which would need rewording.

Open: whether Cloudflare Workers can reach APNs over HTTP/2; whether a push can trigger AlarmKit; whether Apple would grant Critical Alerts.
