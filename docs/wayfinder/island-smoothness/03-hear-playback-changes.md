---
id: 03
title: How can Orbithread hear Music and Spotify playback changes instantly?
labels: [wayfinder:research]
status: closed
assignee: claude
blocked_by: []
---

## Question

Today Orbithread polls Music and Spotify by spawning `osascript` (cached for 1.5 s in `media_darwin.go`, read through a 2 s cache in `server/media.go`). What can tell Orbithread the moment playback changes, and what does it carry?

Find out:

- the distributed notifications Music (`com.apple.Music.playerInfo`) and Spotify (`com.spotify.client.PlaybackStateChanged`) post: when they fire (play, pause, next, seek, media keys, AirPods), what `userInfo` holds (state, title, artist, album, position, duration, persistent id, artwork), and whether they still fire on macOS 14 to 27
- whether an unsandboxed, ad-hoc or Developer ID signed app needs any permission to observe them, and how to observe them from Go through the existing objc bridge (`agent/internal/cocoa`, no cgo)
- how much an in-process `NSAppleScript` (compiled once) saves over spawning `osascript` for the remaining reads (position, artwork), and whether it needs the same Automation permission

## Resolution

Stop polling. Listen for the playback notifications, and read only position and artwork with AppleScript compiled once inside Orbithread.

- On macOS 27.2, Music posts `com.apple.Music.playerInfo` for play, pause, skips, shuffle and media keys. It carries state, title, artist, album and duration (ms), but no position or artwork, and no persistent id for tracks outside the library. Seeks and volume changes post nothing.
- Listening needs no permission and works through `agent/internal/cocoa` (a throwaway Go probe received it on the main thread). Register with "deliver immediately", because Orbithread is a background app.
- The notification arrives 20 to 50 ms before AppleScript sees the change. Music itself reports 480 to 690 ms after a media key and 0.8 to 1.0 s after an AppleScript pause; Orbithread cannot see the change before Music reports it.
- AppleScript compiled once in-process reads position in about 10 ms (20 ms from Go) and 493 KB of artwork in about 10 ms, against about 200 ms per `osascript` spawn. Same Automation permission; release builds already have the Apple Events entitlement.
- In the agent, the device feed's 250 ms coalescing window eats most of the budget. A notification clears both media caches and wakes the Island directly.
- Result: the Island shows a change about 50 ms after Music reports it.
- Untested: Spotify (not installed; findings from other open-source apps) and AirPods (inferred from the media-key test).

Findings: branch `research/playback-notifications` (commit `71281aa`), file `docs/wayfinder/island-smoothness/research/03-hear-playback-changes.md`.
