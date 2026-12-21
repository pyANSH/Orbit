---
id: 13
title: How does the Island notice a seek made in Music?
labels: [wayfinder:grilling]
status: closed
assignee: claude
blocked_by: []
---

## Question

Music and Spotify post a notification on play, pause and track changes but not on a seek (How can Orbithread hear Music and Spotify playback changes instantly?). The progress bar now glides on its own from the last reading, so a seek made in Music leaves it wrong until the next notification. Options include an in-process position read (about 10 ms) on a slow timer only while the card is open, a read when the card opens, or nothing. Which, and how often?

## Resolution

Two reads catch a seek made in Music's own window: a safety poll and a read when the card appears.

- **The 3 s safety poll stays** (`devicesPoll`). It now runs the compiled in-process script, about 60 to 110 ms off the main thread, instead of spawning `osascript` (about 260 ms). A seek nothing else reports shows within 3 s.
- **Each time the card appears** (opened or peeking), the Island reads the position once, off the main thread (about 10 ms). The bar starts from the last reading and corrects within a few frames if the read disagrees.
- **Correcting the bar:** a reading under about 1 s off glides to the new spot, and a larger one jumps (the standing decision).
- **No faster poll while the card is open.**
- **Spotify follows the same rules.** It isn't installed here, so whether it posts on a seek is unchecked. If it does, the notification simply corrects it sooner.

Facts from How can Orbithread hear Music and Spotify playback changes instantly? (Music posts no notification on `set player position`; the read costs).
