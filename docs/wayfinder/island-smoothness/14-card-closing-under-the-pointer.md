---
id: 14
title: Does a pause or a new reading close a hovered card?
labels: [wayfinder:task]
status: closed
assignee: claude
blocked_by: []
---

## Question

In the baseline runs the card once closed while the pointer rested on it, just before Music reported a pause (Measure the Island baseline). Reproduce it with the island trace and `bench/` (pause and resume Music, change tracks and let a new reading arrive while the pointer rests on the card) and find what closes it, so the spec can say what must keep a hovered card open. Mouse and Music driving need the user's approval for the run.

## Resolution

Neither a pause nor a new reading closes a hovered card. The card that closed was peeking, and the pointer was resting in the reveal zone above it, which doesn't count during a peek. Found from the baseline trace and the code, with no new run.

**What happened** (`islandbench` trace on the BenQ, first play/pause press):

- The card was peeking: `hideAfter` was 5 s in the test config, and Music had just started playing.
- The driver had parked the pointer in the reveal zone at the top edge (960, 1), above the card (top 40 to 156), not on it.
- The peek ran out and the close started 949 ms before the click. The pointer then moved down to ⏯ and clicked on the bar.
- The pause in that run (`item false`) came 743 ms after the close started, so it wasn't the cause.

**Why.** The reveal zone only counts while the Island is tucked away: `mxEdge.sample` dwells on `in && watch`, and `watch` is `mxw.tucked && Reveal && !quiet` (`islandmac.go`, `mediaisland_darwin.go:291`). During a peek, a pointer in the zone isn't "on the island", so nothing pauses the peek. `mediaMachine.feed` never touches hover, so a reading can't close a hovered card.

**For the spec:**

- **Pointing at the hover area counts in every state.** The notch, or the invisible area, counts as pointing at the Island whether it's tucked away (it starts the rest), peeking (it pauses the peek as hovering does today, and the card stays) or open.
- **In the notch style the two areas overlap.** The hover area lies inside the top of the card whenever the card shows, so both of their tracking areas feed the same hover.
- **A test for the shared machine:** a peeking card with the pointer in the hover area is still open after `hideAfter`, and closes 550 ms after the pointer leaves both.
- **A shrinking card is still a fair leave.** If the card's layout shrinks out from under a pointer near its bottom edge (a row or card going away), that counts as leaving, as it does today.
