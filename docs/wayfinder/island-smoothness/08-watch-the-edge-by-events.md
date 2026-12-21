---
id: 08
title: Can the reveal zone be watched by events instead of a 50 ms poll?
labels: [wayfinder:research]
status: closed
assignee: claude
blocked_by: []
---

## Question

Today the tucked-away Island polls `NSEvent.mouseLocation` every 50 ms on the main thread (`mxPoller` in `pill_darwin.go`, `mxMediaPoll` in `mediaisland_darwin.go`). It takes 34 ms median just to notice the mouse at the edge, and each poll costs about 2 ms of main-thread time (Which main-thread work drops the Island's frames?). The target is a visible reaction within 1 frame.

On macOS 14 and later, which event-driven way of knowing the mouse entered a 3-point band at the top (or bottom) edge of one display works for an unsandboxed background app (LSUIElement, never active), and what does each need?

Compare at least: `NSEvent.addGlobalMonitorForEvents(matching: .mouseMoved)` plus a local monitor (does it need Accessibility or Input Monitoring permission, and does it fire while another app is active or full screen?); an `NSTrackingArea` on a thin, transparent, click-through window over the band (does a window that ignores mouse events still get `mouseEntered`, and does it interfere with the menu bar or the notch?); and a `CGEventTap` listen-only tap (permission). For each: latency, cost while the mouse moves elsewhere, multi-display behaviour, and whether it can be done from Go through `agent/internal/cocoa` with no cgo (blocks, subclassing).

## Resolution

Yes. Watch the band with a 3-point transparent panel over the reveal zone that has `ignoresMouseEvents` set and an `activeAlways` `NSTrackingArea`; `mouseEntered` starts the visible reaction at once, and the rest before opening (set by the opening prototype) runs from there.

- **Band panel (recommended).** On this Mac, a click at the top edge still reached the menu bar, and Orbithread used no measurable CPU while the mouse moved elsewhere. No permission. Everything it needs is already in `agent/internal/cocoa` (`cocoa.Define`, `cocoa.After`). The one observed crossing arrived 0.19 ms after the event's hardware timestamp.
- **Weak point.** Only one crossing was observed (the probes were passive and the Mac was mostly idle), and Apple does not document tracking areas on a window that ignores mouse events. Checked further in Does a fixed panel with an animated clip work on this Mac?.
- **Fallback: `NSEvent` global plus local monitor for `mouseMoved`.** Documented, no permission. 2 to 4 ms median latency, 9 to 13 ms p99, but about 0.55 ms of Orbithread CPU for every mouse move anywhere on screen.
- **Rejected: a band that accepts mouse events.** It takes clicks on the top 1 to 3 points of the menu bar even when fully transparent (confirmed with Apple's hit test).
- **Rejected: listen-only `CGEventTap`.** Without Input Monitoring the tap is created but stays disabled and gets no events, and ad-hoc builds would lose the grant on every rebuild.
- **Not tested.** Both displays report 2× scale here, so mixed scale factors weren't exercised.

Findings: branch `research/edge-events` (commit `b8feadb`), file `docs/wayfinder/island-smoothness/research/08-watch-the-edge-by-events.md`.
