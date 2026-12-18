---
id: 02
title: How should the Island's animation be driven on macOS 14+?
labels: [wayfinder:research]
status: closed
assignee: claude
blocked_by: []
---

## Question

Today each morph step resizes the NSPanel with `setFrame:display:` from a `dispatch_after` timer every 16 ms on the main thread (`pill_darwin.go`, `mediaisland_darwin.go`), and the progress bar's fill gets a new frame once a second. Which approach gives display-synced, dropped-frame-free motion on macOS 14 and later?

Compare at least:

- a fixed-size transparent panel with the capsule drawn and animated by Core Animation layers, versus resizing the window every frame
- `NSView.displayLink(target:selector:)` / `CADisplayLink` (macOS 14+) versus `CVDisplayLink` versus timers, for any per-frame work left
- implicit or explicit `CAAnimation` (including `CASpringAnimation`) for the spring with overshoot and the progress bar glide

For each, state the cost and limits that matter here: window-server cost of resizing a window per frame, shadows on a transparent window, hit-testing and mouse tracking on a larger panel, behaviour across two displays with different scale factors, and what is usable from Go through the existing objc_msgSend bridge (`agent/internal/cocoa`) with no cgo.

## Resolution

Stop resizing the window while the Island moves; Core Animation runs the motion at the display's refresh rate.

- The panel stays a fixed size, big enough for the largest shape, and is resized only while hidden. The pill is a clipping view whose size and corner radius Core Animation animates. A layer shadow that animates with the pill replaces the window shadow.
- Opening is a `CASpringAnimation` (stiffness about 273.4, damping about 26.5), which reproduces today's spring. Closing is a 180 ms ease-out. Both layouts are built when the morph starts and cross-fade, so nothing is rebuilt halfway.
- The progress bar is one linear animation to the end of the track: a reading under about 1 s off glides to the new spot, a larger one jumps, and pause freezes it. The once-a-second refresh goes away.
- Remaining per-frame work (drag, swipe) uses `NSView.displayLink(target:selector:)`. `CVDisplayLink` is deprecated in macOS 15 and calls back off the main thread; the 16 ms timer is not tied to the display.
- The larger panel would swallow clicks around the pill, so `ignoresMouseEvents` switches with the pointer position. Click-through on transparent pixels is undocumented and reportedly broke on Sonoma.
- All of it is callable through `agent/internal/cocoa` with no cgo.

Open risks, not documented by Apple: whether an animated clip shapes the blurred background correctly, and the click hand-off at the pill's edge. Apple publishes no cost for a window resize, so the baseline should measure it.

Findings: branch `research/island-animation` (commit `0a7bcce`), file `docs/wayfinder/island-smoothness/research/02-how-to-drive-the-animation.md`.
