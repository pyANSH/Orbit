---
id: 01
title: Measure the Island baseline
labels: [wayfinder:task]
status: closed
assignee: claude
blocked_by: []
---

## Question

What are the Island's numbers today, and how will each fix be measured against the targets on the map?

Add timing instrumentation (behind a debug flag or a test build, not shipped on by default) and record, on this Mac (M4, 60 Hz built-in display plus an external 4K):

- time from the mouse entering the reveal zone to the first visible change, and to the morph starting
- frame pacing during the open and close morph: the gap between steps and how many exceed 16.7 ms, on both displays
- time from a play/pause and a next click to the icon or title changing
- time from a change made in Music (play/pause, next) to the Island showing it
- how often the progress bar visibly moves
- the cost of one `setFrame:display:` resize of the panel (Apple publishes no number; the animation research needs it)

Record the numbers and how to rerun the measurement, so later tickets and the final spec reuse it.

## Resolution

Measured on 2026-11-05 with Orbithread 4.1.5 (`mac-fixes`), macOS 27.2, M4, on the BenQ 4K (main display, 1920 × 1080 points) and the built-in Liquid Retina, both 60 Hz. Eight opens and closes per display, four play/pause and two next clicks on the BenQ, four play/pause on the built-in, and two each of play/pause and next sent to Music with AppleScript. Both displays gave the same numbers within noise.

| What | Now | Target |
|---|---|---|
| Mouse at the edge → first visible change | 241 ms median (223 to 262): 34 ms to see the mouse (50 ms poll), then the 208 ms rest; nothing moves before the morph | 1 frame (16 ms) |
| Open morph | 570 ms wall time; a step every 17.2 ms median, 84 to 85 % of steps over 16.7 ms, worst 35 ms (BenQ) and 50 ms (built-in) | display rate, no dropped frames |
| Close morph | starts 750 to 790 ms after the mouse leaves (700 ms hold), runs 250 ms; 86 to 93 % of steps over 16.7 ms | display rate, no dropped frames |
| One `setFrame:display:` resize | 0.3 ms median, 0.8 ms p90, 4 ms worst (main-thread cost only; window-server compositing isn't visible to the trace) | n/a |
| Click → spinner on the button | 70 to 85 ms | n/a (goes away) |
| Click → command returned | play/pause 220 to 490 ms, next 190 to 230 ms | n/a |
| Click → new state shown | play/pause 0.65 to 4.8 s (median about 0.9 s), next 2.8 to 4.1 s | 1 frame |
| Change in Music → Island shows it | play/pause 0.6 to 3.4 s, next 0.3 to 2.9 s (two samples each) | 100 ms after Music reports it |
| Progress bar moves | every 0.54 to 0.75 s median (refreshes add extra moves), p90 1.05 s, up to 3 s | every frame |

Main-thread work, for Which main-thread work drops the Island's frames?:

- Layout rebuild (`mxMediaBuild`): 5 ms median, 13.5 to 15.7 ms p90, up to 29 ms. 32 of the 69 frame gaps over 20 ms contain one; it runs at the morph's midpoint, when the layout switches.
- Full-screen check (`mxScreenWindows`, every 500 ms while tucked away): 1.9 ms median, 4.7 to 6.8 ms p90, up to 17 ms. 14 of the 69 gaps contain one.
- 23 of the 69 gaps contain no traced work: timer drift (the 16 ms `dispatch_after` steps land at about 58 per second, out of step with the display), GC, or something untraced.
- A whole refresh is under 1 ms median, up to 23 ms when it rebuilds.

After a control's command returns, the new state reaches the Island 160 ms to 4 s later: the 2 s media caches plus Music's own delay, as the playback research found.

Two runs were thrown out. On the built-in display, something besides the script moved the cursor, so one open took 4.3 s. On the BenQ, the card had already closed 0.7 s before the first play/pause click, just before Music reported a pause, so the click landed on the bar.

How to rerun: [bench/README.md](bench/README.md) (`drive.py`, `analyze.py`). The trace is `agent/internal/platform/islandtrace_darwin.go` plus trace points in `mediaisland_darwin.go` and `pill_darwin.go`, uncommitted on `mac-fixes`, off unless `ORBIT_ISLAND_TRACE` is set.
