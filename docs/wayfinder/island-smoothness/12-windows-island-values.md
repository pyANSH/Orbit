---
id: 12
title: Which of the new timings apply to the Windows island too?
labels: [wayfinder:grilling]
status: closed
assignee: claude
blocked_by: []
---

## Question

The Mac now opens after a 100 ms rest, stays 550 ms after the mouse leaves and closes in 230 ms (How should opening from the bar feel?). Today both islands share these values in `mediaisland.go` (`islandDwell` 200 ms, `islandLeave` 700 ms, `mxGrowFor`/`mxShrinkFor` and the stretch lag), and the Windows island keeps its bar and dragging (Where can the notch-style Island go, if not the top centre?). Do the new values become shared, or Mac-only, and how is Windows checked to be no worse (Windows smoothness work stays out of scope)?

## Resolution

None of them: the redesign is Mac-only, and the Windows island looks and behaves exactly as today.

**Timings.** The Mac gets its own values; Windows keeps today's.

| | Mac | Windows (unchanged) |
|---|---|---|
| Rest before opening | 100 ms | 200 ms |
| Stay after the mouse leaves (media and call island) | 550 ms | 700 ms |
| Open spring | damping 0.70, response 0.22 s | damping 0.75, response 0.38 s |
| Close | 170 ms, plus the 60 ms stretch lag | 180 ms, plus the 60 ms stretch lag |
| Edge watching | events | 50 ms poll |

The shared constants in `mediaisland.go` (`islandDwell`, `islandLeave`) become per-system values. Windows keeps 200 ms on its edge because maximised windows keep their tabs and title bars there, and its 50 ms poll would make a 100 ms rest uneven anyway.

**Why so short on the Mac?** Its hover area is the notch, which nothing else uses.

**Shared code that changes without changing Windows:**

- **Pending presses:** the model lives in the shared `mediaisland.go`, but only the Mac Island uses it.
- **Play and pause:** the agent accepts explicit play and pause; Windows keeps sending its toggle.
- **Reset position:** the dashboard hides it only when it's served by a Mac.
- **Phone presses:** a press from the Mac Island to a phone expires after about 10 s. Presses from the Windows island and the dashboard keep 2 minutes. This narrows How do optimistic controls reconcile with the real state?.

**Checking Windows.** The shared island tests (run on every system) and the Windows render test (`mediaisland_render_windows_test.go`) must pass with Windows' values unchanged. No manual Windows check.
