---
id: 06
title: Which main-thread work drops the Island's frames?
labels: [wayfinder:task]
status: closed
assignee: claude
blocked_by: [01]
---

## Question

Using the baseline from Measure the Island baseline, which work on the main thread lands during a morph or a refresh and costs frames?

Suspects to time: the full-screen check (`mxScreenWindows`, every 500 ms while tucked away), `mxScreens` and the shortcut list on every refresh, `mxMediaBuild` rebuilding the views, the full `mxMediaRefresh` run once a second only to move the progress bar, and artwork decoding. Start from the baseline's split of the 69 frame gaps over 20 ms (32 with a layout rebuild, 14 with a full-screen check, 23 with nothing traced) and find what the untraced ones are. Record which ones matter, with numbers, and which can move off the main thread or stop running per frame.

## Resolution

Measured on 2026-11-05: eight more opens and closes on the BenQ with every main-thread callback of 0.5 ms or more traced (`cocoa.MainTrace`), Go's GC traced (`GODEBUG=gctrace=1`), and the art and full-screen pieces timed alone. 21 of 368 morph steps came more than 20 ms after the previous one:

| Cause | Gaps | Cost | Matters? | What to do |
|---|---|---|---|---|
| Layout rebuild (`mxMediaBuild`) | 9 (one also during a GC) | 5 ms median, up to 29 ms (baseline) | Yes: the largest single stall, and it lands at the morph's midpoint | Build both layouts before the morph starts (the animation research's cross-fade), and keep the card's views built while tucked away, updating them in place when the item changes, so opening needs no build. |
| Full-screen check (`mxScreenWindows` + presentation options) | 4 | 2 ms median, up to 19 ms in the app; the window list alone 0.3 to 3 ms, once 37 ms | Yes: it runs on the main thread every 500 ms while tucked away, which is exactly when the first-contact reaction has to land | Read the window list off the main thread (`CGWindowListCopyWindowInfo` is a CoreGraphics call, not AppKit), and check when the active app, Space or screens change instead of on a timer. Presentation options (0.1 ms) can stay on the main thread. |
| The 50 ms mouse poll (`mxPoller`) | inside the above | 2.2 ms median per poll with the full-screen check, up to 19 ms | Yes, for the reaction time (34 ms median just to notice the mouse) | Replace with events: see Can the reveal zone be watched by events instead of a 50 ms poll?. |
| Nothing traced | 8 | | Probably | Inference, not measured: AppKit drawing and the Core Animation commit after each window resize (`setFrame:display:` forces a synchronous display), plus the 16 ms timer drifting against the 60 Hz display. The fixed panel with Core Animation removes both. The bench confirms this after the change. |
| Go GC | 1, alongside a rebuild | pauses under 0.1 ms; 53 cycles, longest 8 ms wall but concurrent | No | Nothing. |
| `mxScreens` and the shortcut list on every refresh | none | a whole refresh is 0.3 to 0.8 ms median | No | Nothing. |
| Progress bar refresh once a second | none | a refresh (under 1 ms) | Goes away | The progress bar becomes one Core Animation animation (animation research). |
| Artwork on a track change | not seen in the run | 0.1 ms decode, 0.1 ms tint, 1 ms PNG re-encode, about 0.1 ms NSImage (14 ms the first time, framework load) | Barely: 1.4 ms once per track | Optional: do the decode, tint and re-encode on the goroutine that receives the item, so the main thread only makes the NSImage. |

With Core Animation running the morph in the render server, main-thread stalls stop dropping morph frames. They still delay the first-contact reaction, the morph's start, hover and clicks, and display-link frames for drag and swipe, so the rebuild and the full-screen check still have to move.

How to rerun: [bench/README.md](bench/README.md) plus [bench/attribute.py](bench/attribute.py). The `cocoa.MainTrace` hook is in `agent/internal/cocoa/cocoa_darwin.go` (set only when `ORBIT_ISLAND_TRACE` is set), uncommitted on `mac-fixes`.
