---
id: 05
title: How do optimistic controls reconcile with the real state?
labels: [wayfinder:grilling]
status: closed
assignee: claude
blocked_by: [03]
---

## Question

Controls flip at once and every press counts. What is the exact state model behind that?

- What the Island shows between a press and the confirmation: play/pause icon and progress bar, and for next or previous the dimmed title.
- How repeated presses are sent: each one at once, or coalesced (next three times).
- When a pending press counts as confirmed, and when it times out and snaps back, given what the playback notifications carry (state and track, but no position, and nothing for seeks).
- What wins when a notification or a reading arrives while a press is pending and disagrees with it.
- How this works for a phone or another PC, where confirmation comes over the network.

## Resolution

Decided with Yash on 2026-11-05. The term is **Pending press** (in `GLOSSARY.md`).

1. **Sending.** ⏯ sends what the button shows: `pause` when it shows playing, `play` when it shows paused, for every device (phones handle both, `PhoneMedia.kt`). ⏮ and ⏭ send previous and next. Each press goes out at once, in order per device; a press waits for the previous command to return, not for its confirmation. The Island's control path (`mediaIslandControl`) accepts `play` and `pause` instead of `play_pause`.
2. **Showing.** A play/pause press flips the icon and freezes or resumes the progress bar on the click, with no spinner and no dimming; a play resumes from the frozen spot. A ⏮ or ⏭ press dims the title, artist and art to about half and holds the progress bar at 0 until the track after the last press arrives. The bar's tint, the compact pill and the card all follow the pending press. The busy spinner and the "ignore presses while busy" rule go.
3. **Confirming.** Play/pause: a reading of the same track in the new state. ⏭: any new track. ⏮: a new track, or the same track with its position back near 0 (players often restart the track instead of going back). On confirmation the progress bar corrects by the map's rule: glide under about 1 s off, jump otherwise.
4. **Conflicts.** A pending press beats readings of the same track, so a stale reading can't flicker it back. A reading with a different track cancels a pending play/pause and shows reality. A pending press belongs to its device: if the Island switches to another device, the press is dropped from view (the command still goes through).
5. **Failing.** The command returns an error: snap back at once and show the error line. It succeeded but nothing confirms it within 2 s (this Mac's players) or 6 s (a phone or another PC): quietly show the real state. Mac Island presses to a phone expire from its inbox after about 10 s instead of 2 minutes (the Windows island keeps 2 minutes; Which of the new timings apply to the Windows island too?), so a press that snapped back can't fire later; the dashboard keeps 2 minutes. This is a protocol change (PROTOCOL 22.2).
6. **Code.** The model is pure state in the shared `mediaisland.go`, tested on every OS. The Mac Island is its only user in this effort; Windows can adopt it later.
