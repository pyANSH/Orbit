---
id: 17
title: Which details did the spec leave open?
labels: [wayfinder:grilling]
status: closed
assignee: claude
blocked_by: []
---

## Question

Drafting the spec (Assemble the implementation-ready spec) surfaced details no closed ticket decides: the wings on displays without a notch, which display the wings use and whether pointing at them opens the card, a run of ⏭ presses, when the quiet timeouts start, middle-click play/pause, the settings card's stay, the close's content fade, the dashboard's Position row and Show the bar chip, whether the island trace is committed, and engineering defaults (tracking rectangle, corners, fixed window resizing, swipe, calls over full-screen apps, artwork reads, the notch and invisible pill sizes). Settle each so the spec leaves nothing open.

## Resolution

All settled as recommended.

1. **Wings on a display without a notch:** a black pill the width of the wings and the menu bar's height, hanging from the top centre like a virtual notch with its wings. It shows only while there's something to show.
2. **Which display shows the wings:** the compact pill and a waiting card use the display the pointer is on, like peeks. A folded call stays on the display it was answered on.
3. **Pointing at the wings:** while wings show, they're part of the hover area, with the same 100 ms rest. A click on them does nothing extra.
4. **A run of ⏭ presses:** each new track confirms one pending ⏭, oldest first. The title stays dimmed and the progress bar at 0 until the track after the last press arrives.
5. **The quiet timeouts** (2 s on the Mac, 6 s remote) start when the command returns.
6. **A middle click on the card** is the same pending press as ⏯, explicit play or pause.
7. **The settings card** keeps its 1.5 s stay after the mouse leaves, Mac and Windows as today.
8. **On a close,** the content fades out over the first 60 % of the close, while the card keeps its old size until the end.
9. **Dashboard on a Mac:** the whole Position row (its label and Reset position) and the "Show the bar" option are hidden. The Mac Island's settings card drops its "Show bar" chip.
10. **The island trace** (`ORBIT_ISLAND_TRACE`, the `cocoa.MainTrace` hook, `bench/`) is committed with the implementation, updated for the new design. It's off unless the variable is set.
11. **Engineering defaults:**
    - **Tracking:** the card's tracking rectangle switches to the target shape when a morph starts. Within it, pointer moves test the rounded shape, so a click in a corner outside the curve reaches the app below.
    - **The fixed window:** it's resized only while tucked away. A bigger shape arriving while the card is open (an island card, the shortcut row) grows it at once without moving the card.
    - **The swipe** moves the card's shape inside the fixed window, never the window.
    - **Calls over full screen:** the window is always allowed over full-screen apps (`fullScreenAuxiliary`) and shows nothing there except a call.
    - **Artwork** is read off the main thread.
    - **The notch:** its hover area is the real notch read from the display (156 × 28 points here), and the resting black shape is 2 points smaller so it stays hidden behind it.
    - **The invisible pill** rests at 120 × 1 points, fully see-through.

**Follow-up (the three gaps the spec draft still had):**

12. **Call states without a card layout yet:** the `tel:` dial prompt ("Call this number from your phone?") and several calls at once show the same content as today's call island, laid out in the black card. Several calls use one card that grows to hold them, as today's call island does.
13. **Wings come and go with the card's motion:** they spread out of the notch on the open spring and fold back in with the 170 ms close.
14. **The notch's resting shape** is 2 points in from each side and from the bottom: 152 × 26 points for this Mac's 156 × 28 notch, as in the opening prototype.
