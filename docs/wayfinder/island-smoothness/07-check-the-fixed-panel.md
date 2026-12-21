---
id: 07
title: Does a fixed panel with an animated clip work on this Mac?
labels: [wayfinder:task]
status: closed
assignee: claude
blocked_by: []
---

## Question

The animation research recommends a fixed-size panel whose pill is an animated clipping view. Two parts of that are undocumented. Check both on this Mac (macOS 27, M4, built-in display plus external 4K) with a throwaway spike, not product code:

- Does the blurred material behind the pill follow the animated clip and corner radius cleanly during the spring, with no square corners, flashes or lag on either display?
- Does switching `ignoresMouseEvents` with the pointer position let clicks right next to the pill reach the app underneath, while the pill itself still gets hover, clicks and drags, with no missed or doubled events at the edge?

- Does a 3-point transparent band panel with `ignoresMouseEvents` and an `activeAlways` tracking area (Can the reveal zone be watched by events instead of a 50 ms poll?) get `mouseEntered` and `mouseExited` on every crossing, fast and slow, on both displays, while another app is active and while one is full screen, with menu bar clicks still passing through? Apple doesn't document tracking areas on a window that ignores mouse events, and the research saw only one crossing. If it is unreliable, record whether the `NSEvent` mouse-moved monitor fallback is needed.

Record what worked, what didn't, and any workaround, so the opening prototype and the final spec build on a checked approach.

## Resolution

Yes, with three adjustments. Checked on macOS 27.2, M4, built-in display only (2×, 60 Hz): the external 4K wasn't connected. The spike was Swift (AppKit and Core Animation only) and is not product code. Its source, recordings and logs are in the session scratchpad, not the repo.

**The blur follows the animated clip.** A fixed 520 × 240 panel held a layer-backed container with `clipsToBounds`, a continuous `cornerRadius` and `masksToBounds`. It contained a full-size behind-window `NSVisualEffectView` (popover material), a tint and a label. Its `bounds`, `position` and `cornerRadius` were animated with `CASpringAnimation` (stiffness 273.4, damping 26.5) to open and a 180 ms ease-out to close. A 60 fps screen recording over a striped backdrop showed rounded corners on every frame, blur only inside the shape, and no flashes or square corners. That held through opens, closes, a close that interrupted an open, and a reopen that interrupted that close (each animation starting from the presentation values).

- The animation kept moving smoothly while the main thread was blocked for 120 ms in the middle of a spring. The motion runs in the render server, so main-thread stalls no longer drop frames.
- The recording caught 1 to 3 frame intervals of 33 ms per animation. The capture can't tell a dropped render frame from a dropped capture frame.

**Adjustment 1: a close must keep the old size until it ends.** If the container's frame is set to the bar first and the close is then animated from the presentation (the open's order), AppKit stops drawing the content outside the new, small frame. The label vanished on the first frame of every close. Fix (checked): for a close, leave the model at the card's size, animate to the bar with `fillMode = forwards` and `isRemovedOnCompletion = false`, and set the frame and remove the animations in the transaction's completion block. The content then stays until the clip covers it, and the hand-off at the end shows no jump: the last three frames are identical. Opening keeps the model-first order.

**Adjustment 2: the layer shadow's path is in the shadow layer's own, y-up space.** A `shadowPath` built in flipped coordinates drew the shadow at the bottom of the panel. With the path in the layer's own space, the shadow followed the clip through the spring.

**Clicks next to the pill reach the app underneath.** A tracking area (`mouseEnteredAndExited`, `activeAlways`) on the pill's rectangle sets `ignoresMouseEvents` to false on enter and true on exit. Tracking areas fire while the panel ignores mouse events, so no global monitor is needed. Enter and exit were handled about 0.1 ms after the event.

- Clicks 1 point inside the edge went to the pill and clicks 1 point outside went to the app underneath: 5 of 5 each, nothing missed or doubled.
- The pill got hover, clicks and drags as normal.
- A drag that starts in the pill and ends outside stays with the pill: AppKit holds `mouseExited` until the button is released. So the pill must not switch while a button is down, and switches on mouse-up outside. Checked.
- A drag that starts in the other app stays with that app.

**Adjustment 3: a press in the first 10 to 20 ms after crossing the edge goes to the wrong window.** The window server routes a press by the state it holds when the press arrives, and the switch takes 10 to 20 ms to reach it, even though Orbithread's handler runs within 0.1 ms. A press sent together with the move went to the wrong window 20 of 20 times. With 10 ms between the move and the press, 9 of 10 were right, and with 20 ms or more, 20 of 20. An aimed click on a button inside the pill comes long after the edge crossing, so this mostly matters when clicking just outside right after leaving. There the pill swallows one click, and must ignore a press that lands outside its shape.

Smaller gaps, not fixed in the spike:

- The tracking rectangle includes the rounded corners, so a click in a corner outside the shape goes to the pill. Suggested: also track `mouseMoved` inside the rectangle and test the rounded shape (moves are reported only inside it).
- After another app's drag ends over the pill, the pill doesn't know the pointer is there until the next move.
- The tracking rectangle has to follow morphs. Not tested.

**The edge band works; no fallback needed.** A 3-point panel across the top edge with `ignoresMouseEvents` and an `activeAlways` tracking area got exactly one `mouseEntered` or `mouseExited` for every one of 108 crossings: slow, fast, a single jump, and sliding along the edge from the side. That held while another app was active and while it was full screen. Median latency was 0.06 to 0.1 ms, and the worst was 5 ms. Clicks on the active app's menu title through the band opened its menu 3 of 3 times, including in full screen, and the band never received a click. The `NSEvent` mouse-moved monitor isn't needed.

**Side fact for the spec.** `cocoa.After` uses `dispatch_after_f`, which lets libdispatch fire up to about 10 % of the delay late (the spike's `asyncAfter` steps drifted until switched to timers with zero tolerance). A 200 ms rest can fire about 20 ms late. Timers whose timing the user feels should use an explicit leeway or a zero-tolerance timer.

**Not checked:** the external 4K display, mixed scale factors, macOS 14 and 15.
