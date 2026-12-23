# Island timing bench

Measures the Mac Island against the targets in [SPEC.md](../SPEC.md) sections 1 and 9. Measure the Island baseline used it first; it was updated for the notch design (Core Animation motion, hover areas, pending press, playback notifications).

## What it measures

- `ORBIT_ISLAND_TRACE=<file>` makes Orbithread append one line per island event, `<unix ns> <event> <fields>` (`agent/internal/platform/islandtrace_darwin.go`). Without the variable nothing is traced. The events:
  - `hover <window> L T R B`: a display's hover area shown or moved (all zero: hidden). `drive.py` reads these to find where to point.
  - `edge.in <bool> L T R B x y`: the hover area's `mouseEntered:` or `mouseExited:`, with the area and the pointer. `edge.open`: the 100 ms rest ended and the pointer was still there.
  - `swell.start <growing> fromW fromH toW toH` and `swell.done`: the notch's first-contact swell and its spring back.
  - `morph.start <open> fromW fromH toW toH` and `morph.done <open>`: an open or close, from the Core Animation transaction to its completion block. There are no per-step events: the main thread no longer steps the motion.
  - `panel.fit L T W H`: a window moved or resized (only while tucked away, or when a bigger shape arrives).
  - `display "<name>"`: the card moved to another display.
  - `refresh <us> <phase> L T R B`, `build <us> <phase> <playing> "<title>" "<skip>"` (`skip` while a ⏮ or ⏭ waits), `btn <action> x y` (each control's screen centre), `bar L T R B` (the progress bar's track).
  - `press <button> <sent>` (the click and the command it sent, for example `play_pause pause`), `control.done "<error>"`, `item <playing> "<title>"` (a new state from the agent).
  - `progress <from> <to> <ms to the last key> <glide>`: the progress bar's animation re-planned.
  - `quiet.check <us> <windows>`: the full-screen check's window list, off the main thread.
  - `media.note <bundle> <state> "<name>"` (Music's or Spotify's notification arrived), `media.noted <app> <us>` (Orbithread's reading updated), and the in-process AppleScript reads `media.pos`, `media.now` and `media.art` with their cost in µs. `art <us> <bytes>`: the artwork turned into an image.
  - `main <us> <caller>`: a main-thread callback of 0.5 ms or more (the `cocoa.MainTrace` hook).
- A traced run makes the island's window capturable (read-only sharing instead of `NSWindowSharingNone`), so `frames.swift` can see it.
- `frames.swift` logs every frame each display shows, with the rects that changed, through ScreenCaptureKit. It counts the frames of the open and close, the swell's first frame, the ⏯ icon's frame and the progress bar's frames. `screencapture -v` is too slow for this (about 14 fps on the BenQ).
- `drive.py` moves the real mouse and clicks with `CGEventPost` (the calling process needs Accessibility), sends play/pause and next to Music, and writes its own marks.
- `analyze.py` joins the three into one figure per target. Each line names its target.
- `attribute.py` lists the main-thread work that overlapped any missed frame during a motion, and during each rest.

## Rerun

1. Build: `VERSION=4.1.5 agent/mac/build.sh <out>` and unzip `<out>/Orbit-mac.zip`.
2. Copy the executable out of the bundle (`Orbit.app/Contents/MacOS/Orbit` to `orbit-trace`). Run from any `.app` that isn't the installed one, Orbithread hands off to `/Applications/Orbit.app`.
3. Build the recorder: `swiftc -O frames.swift -o frames`. The terminal needs Screen Recording permission.
4. Quit the installed Orbithread, then `ORBIT_ISLAND_TRACE=trace.log GODEBUG=gctrace=1 ./orbit-trace 2>stderr.log &`. Wait for a `hover` line. Music should be playing, Reveal ("Open from the screen edge") on, and the opening style Swell (the default; the spec's numbers are Swell's).
5. `./frames frames.log &`.
6. `python3 -I drive.py trace.log marks.log [on=N] [open] [controls] [external] [switch] [nonext]` with hands off the mouse (about 2 minutes for the default three). It prints the hover areas it found; `on=N` picks the display (default: the main display's). `nonext` skips the next-track presses. `switch` opens the card on one display and then points at another's hover area.
7. Stop the recorder (SIGINT), then `python3 -I analyze.py trace.log marks.log frames.log` and `python3 -I attribute.py trace.log frames.log stderr.log`.
8. Stop `orbit-trace` (SIGTERM) and reopen the installed Orbithread.

For the other display, rerun from step 4 with another `on=N`. The Mac ignores `island.pos`, so there is nothing to change in the config.

## Reading the figures

| SPEC 9 measure | `analyze.py` lines | Target |
|---|---|---|
| Pointer at the hover area to the handler, and to the swell's first frame | `-> mouseEntered: handled`, `-> swell's first frame` (notch display only) | 16.7 ms at 60 Hz |
| First contact to the open starting | `first contact -> open starts` | 100 ms |
| Open and close frames | `open: frames missed`, `close: frames missed`, and their frame gaps | 0 missed |
| First contact to a settled card | `first contact -> card settled` | about 430 ms |
| Pointer leaves to the close starting, and the close's length | `pointer leaves -> close starts`, `close motion wall time` | 550 ms, then 230 ms |
| Click to the ⏯ icon flipping | `play_pause: release -> icon flipped` (the build) and `... on screen` (the frame) | within 1 frame |
| Music notification to the Island showing the change | `player notification -> item reaches the island`, `... island refreshed with it` | 100 ms |
| Progress bar movement | `bar frames missed` | 0 missed |
| Main-thread work during a motion | `builds during one`, `full-screen checks 450 to 550 ms apart` | 0, none timed |

How the figures are taken:

- A frame counts for a region when one of its changed rects overlaps it. A gap of n frame periods between two frames misses n − 1. The period comes from the display's refresh rate, or 60 Hz when the recorder reads 0.
- An open's frames are counted for its first 400 ms. The spring is within half a point of the card by about 390 ms, and its tail moves less than a pixel a frame, so a gap there isn't a drop. A close's frames are counted to its end. The card's region is its bigger end, centred on the hover area, plus room for the shadow.
- `morph.done` for an open comes at the spring's settling time, a little after the card looks settled.
- The buttons act on the release, so the click figures start at `click.up`. The icon's frame is the button's first changed frame after the build that flipped it, so the press highlight going away doesn't count.
- The progress bar's frames are counted while the card is open after its open has settled, so Music must be playing. A bar on a long track moves well under a pixel a frame. If its frames read as missed, look at whether its edge changes at all before calling it a drop.
- The recorder can't tell a frame the display dropped from one the capture dropped. A missed frame with "nothing traced" in `attribute.py` may be the capture.
- A full-screen check during a motion runs off the main thread and no longer costs the motion anything. The figure that matters is whether checks still follow a 500 ms timer.

Anything that moves the mouse during a run spoils that run (the analysis shows it as a long rest or an early exit).
