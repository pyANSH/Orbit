---
title: Make the Mac Island responsive and smooth
labels: [wayfinder:map]
status: open
---

## Destination

An implementation-ready spec for the Mac Island. For each laggy interaction it names the cause, the fix and a measured target, so it can be handed off and built with no decision left open.

Targets:

- The tucked-away Island reacts within 1 frame (about 16 ms) of the mouse reaching the notch or the invisible pill.
- The open and close morph runs at the display's frame rate with no dropped frames on an M4 at 60 Hz.
- Play/pause flips its icon within 1 frame of the click.
- A change made outside the Island (Music, media keys, AirPods) shows within 100 ms of the player reporting it. Music itself reports 0.5 to 1 s after a media key, which Orbithread cannot shorten (see the playback research).
- The progress bar moves every frame.

## Notes

- Domain: the Mac media island in `agent/internal/platform` (`mediaisland_darwin.go`, `islandmac.go`, `pill_darwin.go`, shared logic in `mediaisland.go`) and the agent side in `agent/internal/server` (`media_island.go`, `media.go`). Terms are in the root `GLOSSARY.md`.
- Mac only: the Windows island looks and behaves exactly as today (Which of the new timings apply to the Windows island too?).
- The call island gets whatever improves the shared morph, nothing call-specific.
- The minimum macOS may rise from 12.0 to 14 (Sonoma): the current release plus three back is enough.
- Tucked style (decided 2026-11-05, while prototyping the opening; details in How should opening from the bar feel?):
  - The Island is notch-style on every display. On a display with a notch it is the notch; on others it is an invisible notch-sized area at the top centre. Either way the card grows out of the top edge in solid black.
  - The visible bar is dropped.
- Standing decisions from charting:
  - Opening: the Island reacts on first contact and opens after a shorter rest (100 ms, settled by the opening prototype).
  - The open spring keeps its overshoot but settles in about 300 to 350 ms instead of 500 ms.
  - Controls are optimistic: the icon flips at once, repeated presses all count, a failure snaps back and shows the error. This applies to every source, including phones and other PCs.
  - Changes made outside the Island must arrive by notification, not by polling.
  - The progress bar glides; a correction under about 1 s glides to the new spot, a larger one jumps.
  - Measure first: every fix is checked against the baseline numbers.
- Tracker: local markdown. One file per ticket in this folder; frontmatter holds `labels`, `status` (open or closed), `assignee` (the claim) and `blocked_by` (ticket ids). A ticket is unblocked when every ticket in `blocked_by` is closed. Resolutions go under a `## Resolution` heading in the ticket.

## Decisions so far

- [How should the Island's animation be driven on macOS 14+?](02-how-to-drive-the-animation.md): a fixed-size panel with a Core Animation clip and spring, a layer shadow, a linear progress-bar animation, `NSView.displayLink` for drag and swipe.
- [How can Orbithread hear Music and Spotify playback changes instantly?](03-hear-playback-changes.md): listen for the Music and Spotify notifications, read position and artwork with in-process AppleScript (about 10 ms), and let a notification wake the Island directly instead of going through the 250 ms device feed.
- [Measure the Island baseline](01-measure-the-island-baseline.md): 241 ms before the bar shows anything, morph steps late on 85 % of frames, 0.7 to 4.8 s from a click to the new state, a progress bar that moves about once a second; rerun with `bench/`.
- [How do optimistic controls reconcile with the real state?](05-optimistic-controls.md): a pending press sends explicit play or pause, shows at once everywhere, beats same-track readings, confirms on the new state or track, and quietly snaps back after 2 s (Mac) or 6 s (remote); phone presses from the Island expire after 10 s.
- [Which main-thread work drops the Island's frames?](06-main-thread-work.md): layout rebuilds (up to 29 ms) and the full-screen check (up to 19 ms, every 500 ms) are the stalls to remove; GC, refresh bookkeeping and artwork don't matter; the untraced rest is likely AppKit drawing after each window resize.
- [Can the reveal zone be watched by events instead of a 50 ms poll?](08-watch-the-edge-by-events.md): a 3-point click-through band panel with a tracking area, no permission and no CPU while the mouse is elsewhere; the `NSEvent` mouse-moved monitor is the fallback.
- [Does a fixed panel with an animated clip work on this Mac?](07-check-the-fixed-panel.md): yes; the blur follows the animated clip, and the band caught all 108 crossings with no fallback. A close keeps the old size until it ends, the shadow path uses the layer's own space, and a press within 10 to 20 ms of crossing the pill's edge can land in the wrong window.
- [How should opening from the bar feel?](04-how-opening-should-feel.md): notch-style everywhere (the real notch, or an invisible notch-sized area) with no bar; the notch swells 16 pt on contact, opens after a 100 ms rest into a black card on a spring that settles in about 330 ms with 4.6 % overshoot, and closes in 230 ms after a 550 ms stay.
- [Where can the notch-style Island go, if not the top centre?](09-dragging-a-notch-style-island.md): every display, at its top centre, with one card open at a time on the display you point at; no dragging on the Mac (only a swipe up to tuck); peeks go to the pointer's display; the saved position is left for Windows.
- [How do the compact pill, the settings card and the call island look in the notch style?](10-other-island-shapes-in-the-notch-style.md): wings, so the compact pill, a folded call and a waiting card widen the notch sideways at its own height; settings, calls and island cards are the black card from the notch; a ringing call shows on every display.
- [Does the fixed panel and the edge watching hold on the external display?](11-recheck-on-the-external-display.md): yes at 100 Hz, once the invisible pill rests as a see-through 1-point shape (resting at zero size delayed or lost the open's first frames); hover, the click hand-off and one-card-at-a-time all held; mixed scale factors still unchecked.
- [Which of the new timings apply to the Windows island too?](12-windows-island-values.md): none; the redesign is Mac-only, the shared timings become per-system values with Windows unchanged, and only Mac Island presses to a phone expire after 10 s.
- [How does the Island notice a seek made in Music?](13-noticing-seeks-in-music.md): the 3 s safety poll stays (now an in-process read) and the position is read once whenever the card appears; no faster poll; Spotify the same.
- [Should the notch still open the Island over a full-screen app?](15-full-screen-on-a-notch-display.md): no; over a full-screen app there is no hover, no peek and no wings on that display, while a ringing or answered call still shows.
- [Does a pause or a new reading close a hovered card?](14-card-closing-under-the-pointer.md): no; the early close was a peek running out while the pointer rested in the reveal zone, which only counts while tucked away; the hover area must count as pointing at the Island in every state.
- [Which details did the spec leave open?](17-close-the-specs-open-details.md): wings on a display without a notch are a black virtual notch; wings follow the pointer's display and open the card when pointed at; ⏭ runs, timeouts, middle click, fades, dashboard rows, the trace and engineering defaults settled.

## Not yet specified

- Nothing left: the remaining fog became tickets.

## Out of scope

- Showing anything beside the notch while nothing plays, rings or waits: a new feature, not responsiveness. The wings appear only for the compact pill, a folded call and a waiting card.
- Dragging the progress bar to seek: a new feature, not a responsiveness fix.
- Smoothness work specific to the Windows island.
- Network and phone-side delay for media on other devices (the optimistic controls still apply to them).
- Behaviour specific to the call island.
