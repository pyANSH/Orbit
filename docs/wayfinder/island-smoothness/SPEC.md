---
title: Mac Island responsiveness and smoothness, implementation spec
status: draft for review
map: MAP.md
---

# Mac Island responsiveness and smoothness

This spec is what the map [Make the Mac Island responsive and smooth](MAP.md) set out to produce. Every rule in it comes from a closed ticket or from the research notes those tickets cite. It adds no decisions. The details the first draft left open were settled in [Which details did the spec leave open?](17-close-the-specs-open-details.md) and are folded in below.

Terms follow the root `GLOSSARY.md`: Island, notch, invisible pill, wings, card, compact pill, peek, tucked away, pending press, progress bar, opening. "The Island's window" means the `NSPanel` that draws the Island; "card" always means the open Island. "Hover area" means the notch, or the invisible notch-sized area, that the pointer rests on to open the Island (the code calls it the reveal zone, `mxRevealZone`).

## 1. Summary and targets

On the Mac, the Island today takes 241 ms to show anything when the pointer reaches it, drops a frame on most steps of its motion, takes up to 4.8 s to show the result of a click, and moves its progress bar about once a second. The fix has five parts:

1. Pointer events replace the 50 ms mouse poll, and the Island opens after a 100 ms rest.
2. Core Animation runs the open and close motion inside a fixed-size window.
3. Controls show a pending press at once.
4. Music and Spotify notifications replace polling, and a notification wakes the Island directly.
5. The progress bar is one Core Animation animation.

Alongside this, the Island on the Mac becomes the notch on a display that has one and an invisible pill on every other display. The bar and dragging go away on the Mac. The Windows island does not change.

Targets are from the map's Destination. Baseline numbers are from [Measure the Island baseline](01-measure-the-island-baseline.md): Orbithread 4.1.5, macOS 27.2, M4, BenQ 4K and the built-in display, both 60 Hz.

| Interaction | Baseline | Target |
|---|---|---|
| Pointer reaches the notch or the invisible pill, to the first reaction | 241 ms median (223 to 262): 34 ms for the poll to notice, then the 208 ms rest; nothing moves before the motion | Within 1 frame (about 16 ms) |
| Open motion | 570 ms wall time; a step every 17.2 ms median; 84 to 85 % of steps over 16.7 ms; worst 35 ms (BenQ) and 50 ms (built-in) | The display's frame rate, no dropped frames on an M4 at 60 Hz |
| Close motion | Starts 750 to 790 ms after the pointer leaves (700 ms stay), runs 250 ms; 86 to 93 % of steps over 16.7 ms | The display's frame rate, no dropped frames |
| Click on ⏯ to the new icon | 0.65 to 4.8 s, median about 0.9 s (spinner after 70 to 85 ms); ⏭ to the new title 2.8 to 4.1 s | Icon flips within 1 frame of the click |
| A change made outside the Island (Music, media keys, AirPods) to the Island showing it | Play/pause 0.6 to 3.4 s, next 0.3 to 2.9 s | Within 100 ms of the player reporting it |
| Progress bar moves | Every 0.54 to 0.75 s median, p90 1.05 s, up to 3 s | Every frame |

Music itself reports a change 480 to 690 ms after a media key and 0.8 to 1.0 s after an AppleScript pause. Orbithread cannot see the change before Music reports it, so that delay is outside the target ([How can Orbithread hear Music and Spotify playback changes instantly?](03-hear-playback-changes.md)).

## 2. Scope

**Mac only.** The redesign and every new timing apply to the Mac Island. The Windows island looks and behaves exactly as today: its bar, its dragging, its 200 ms rest, its 700 ms stay, its spring, its 180 ms close and its 50 ms edge poll (from [Which of the new timings apply to the Windows island too?](12-windows-island-values.md)). Shared code changes only in ways that leave Windows unchanged (see [Agent, protocol and dashboard changes](#8-agent-protocol-and-dashboard-changes)).

**Call island.** It gets whatever improves the shared motion. In the notch layout it also moves into the card, from [How do the compact pill, the settings card and the call island look in the notch style?](10-other-island-shapes-in-the-notch-style.md) (see [Shapes](#shapes)).

**Out of scope** (from the map):

- Showing anything beside the notch while nothing plays, rings or waits. The wings appear only for the compact pill, a folded call and a waiting card.
- Dragging the progress bar to seek.
- Smoothness work specific to the Windows island.
- Network and phone-side delay for media on other devices. The pending press model still applies to them.
- Other behaviour specific to the call island.

## 3. The laggy interactions

### 3.1 Reaching the Island

From [Can the reveal zone be watched by events instead of a 50 ms poll?](08-watch-the-edge-by-events.md), [How should opening from the bar feel?](04-how-opening-should-feel.md), [Does the fixed panel and the edge watching hold on the external display?](11-recheck-on-the-external-display.md) [Which main-thread work drops the Island's frames?](06-main-thread-work.md) and [Which details did the spec leave open?](17-close-the-specs-open-details.md).

**Cause (measured).** While tucked away, `mxPoller` runs `mxMediaPoll` every `islandPollFast` (50 ms) on the main thread. It reads `NSEvent.mouseLocation`, tests it against `mxRevealZone` and feeds `mxEdge.sample`, which opens after `islandDwell` (200 ms). Noticing the pointer takes 34 ms median. Each poll costs 2.2 ms of main-thread time median and up to 19 ms when it includes the full-screen check (`mxScreenWindows`, every `islandPollQuiet`, 500 ms). The rest then takes 208 ms, and nothing on screen changes before the motion starts.

**Fix.**

1. **Hover area per display.**
   - On a display with a notch, the hover area is the real notch, read from the display with `NSScreen.auxiliaryTopLeftArea`, `auxiliaryTopRightArea` and `safeAreaInsets` (156 × 28 points on the M4's built-in display).
   - On a display without a notch, it is an invisible area 180 points wide and the menu bar's height, at the top centre (180 × 30 points on the BenQ).
   - While wings show, they are part of the hover area, with the same 100 ms rest. The hover-area window's frame and tracking area cover the wings for as long as they show.
   - The Mac's `mxRevealZone` returns this area. It ignores `island.pos` and the dragged flag (see [Where it lives](#where-it-lives)).
2. **Watch it with events, one hover-area window per display.** Each window is a borderless, non-activating `NSPanel` whose frame is exactly the hover area:
   - clear background, `hasShadow = false`, `ignoresMouseEvents = true`, level 25;
   - collection behaviour `canJoinAllSpaces | stationary | ignoresCycle` (`1 | 1<<4 | 1<<6`), without `fullScreenAuxiliary`;
   - a content view of a class made with `cocoa.Define` that implements `mouseEntered:` and `mouseExited:`;
   - one `NSTrackingArea` with `mouseEnteredAndExited | activeAlways | inVisibleRect` (`0x01 | 0x80 | 0x200`).

   The window must keep `ignoresMouseEvents = true`. A transparent window that accepts mouse events takes clicks on the top 1 to 3 points of the menu bar. Do not use a `CGEventTap` (it needs Input Monitoring, and ad-hoc builds lose the grant on every rebuild). No global mouse monitor is needed. The `NSEvent` global and local `mouseMoved` monitor is the fallback only if tracking areas on an ignoring window fail on macOS 14 or 15. It costs about 0.55 ms of Orbithread CPU for every mouse move anywhere on screen.
3. **Seed and rebuild.** When a hover-area window is shown or moved, read `NSEvent.mouseLocation` once, because an enter may not arrive until the pointer moves. Keep the windows and move them, rather than recreating them. Ordering a window in and out costs about 15 ms of CPU. Rebuild or move them from the existing `screensChanged:` observer (`pill_darwin.go`).
4. **First contact.** `mouseEntered:` starts the first-contact reaction at once (see [Open and close motion](#32-open-and-close-motion)) and arms the 100 ms rest. When the rest timer fires, one `NSEvent.mouseLocation` read confirms the pointer is still in the area, then the card opens. `mouseExited:` before then cancels the open, and the notch springs back.
5. **Rest at a visible size.** The invisible pill rests as a 120 × 1 point shape, with its clip and shadow fully transparent. It becomes opaque when the open starts. Resting at zero size delayed the open's first frame by 170 to 263 ms on the BenQ, or lost it until the close forced a redraw. Resting at 1 point fixed it in 3 of 3 runs.
6. **Timers the user feels fire on time.** `cocoa.After` uses `dispatch_after_f`, which lets libdispatch fire up to about 10 % late, so a 100 ms rest can land about 10 ms late. The rest, the 550 ms stay and the peek timer use an explicit leeway or a zero-tolerance timer (from [Does a fixed panel with an animated clip work on this Mac?](07-check-the-fixed-panel.md)).
7. **The poll goes on the Mac.** With the hover area and the card both reporting enter and exit by events, `mxMediaPoll` and its `islandPollFast` timer are no longer needed on the Mac. The full-screen check moves to events (see [Main-thread work](#main-thread-work-still-worth-removing)). Windows keeps its poll.

**Target.** `mouseEntered:` is handled, and on a notch display the swell's first frame is drawn, within 1 frame of the pointer reaching the hover area: 16.7 ms at 60 Hz. The spikes measured 0.06 to 0.15 ms from the event to the handler, worst 5 ms, and every crossing produced exactly one enter and one exit (108 on the built-in; 28 with another app active and 17 over a full-screen app on the BenQ). On a display without a notch nothing appears during the rest, so there the target is the handler time only. The open starts 100 ms after first contact, and the card has settled about 430 ms after first contact.

### 3.2 Open and close motion

From [How should the Island's animation be driven on macOS 14+?](02-how-to-drive-the-animation.md), [Does a fixed panel with an animated clip work on this Mac?](07-check-the-fixed-panel.md), [How should opening from the bar feel?](04-how-opening-should-feel.md), [Does the fixed panel and the edge watching hold on the external display?](11-recheck-on-the-external-display.md) [Which main-thread work drops the Island's frames?](06-main-thread-work.md) and [Which details did the spec leave open?](17-close-the-specs-open-details.md).

**Cause (measured).**

- `islandPanel.morph` (`pill_darwin.go`) resizes the window with `setFrame:display:` on every step and schedules the next step with `cocoa.After(mxFrameMs)`, a 16 ms `dispatch_after` that isn't tied to the display. The steps land at about 58 a second.
- At the motion's midpoint, `mswap` calls `mxMediaBuild`, which rebuilds the layout: 5 ms median, 13.5 to 15.7 ms p90, up to 29 ms. It was in 32 of the baseline's 69 frame gaps over 20 ms, and in 9 of 21 in the main-thread run.
- The full-screen check was in 14 of the 69 gaps.
- 23 of the 69 gaps had no traced work. The likely cause (inferred, not measured) is AppKit drawing after each resize plus the timer drifting against the 60 Hz display.
- One `setFrame:display:` costs 0.3 ms median, 0.8 ms p90, 4 ms worst on the main thread.

**Fix.**

1. **One fixed-size window per display.** It is large enough for the largest shape plus the spring's overshoot and the shadow, and clamped to its display so it never spans two. It is resized only while tucked away. If a bigger shape arrives while the card is open (an island card, the shortcut row), the window grows at once without moving the card. The window is always allowed over full-screen apps (collection behaviour `canJoinAllSpaces | stationary | ignoresCycle | fullScreenAuxiliary`, `1 | 1<<4 | 1<<6 | 1<<8`, as the call window has today) and shows nothing there except a call ([Full screen](#full-screen)). One window per display is needed because a ringing call shows on every display at once, and because one card closes while another opens (see [Where it lives](#where-it-lives)).
2. **The card's shape is an animated clip.** A layer-backed container view holds the content:
   - `clipsToBounds = true`, set explicitly, because Orbithread is linked against a macOS 14 or later SDK (26.2), where it defaults to `false`;
   - `masksToBounds` and a continuous `cornerCurve` on its layer;
   - corner radius 24 on the two bottom corners only, so the top stays square like the notch;
   - a solid black fill, flush with the top edge of the display.

   There is no behind-window blur. The blurred card lost in the opening prototype.
3. **Core Animation runs the motion.** Animate only the container layer's geometry (`bounds.size.width` and `bounds.size.height` as separate key paths, and its position). The main thread does no work per frame.
4. **Opening.**
   - `CASpringAnimation` with `mass = 1`, `stiffness ≈ 815.7` and `damping ≈ 40.0`. That is damping ratio 0.70 and response 0.22 s in `mxSpring` terms (`k = (2π / 0.22)²`, `c = 2 · 0.70 · 2π / 0.22`).
   - Set `duration` to the animation's `settlingDuration`, or the spring is cut short.
   - The height starts 60 ms after the width (`beginTime`).
   - It overshoots 4.6 % and is within half a point of the card's shape 327 ms after it starts, from the notch's 152 × 26 point resting shape to a 420 × 144 card.
   - On a notch display it starts from the resting black shape, 2 points in from each side and from the bottom of the real notch, so it stays hidden behind it (152 × 26 points for the M4's 156 × 28 notch). On a display without a notch it starts from the 120 × 1 point resting shape.
   - Order: set the container's frame to the end shape inside `CATransaction` with `setDisableActions(true)`, then add the animation with an explicit `fromValue`.
5. **First-contact reaction (notch display).**
   - The notch swells 16 points wider and 4 points taller on a spring with damping ratio 0.55 and response 0.22 s (`stiffness ≈ 815.7`, `damping ≈ 31.4`).
   - It brightens to white at 12 % opacity over 90 ms.
   - If the pointer leaves before the open starts, it springs back.
   - On a display without a notch, nothing appears during the rest.
6. **Closing.**
   - The card stays 550 ms after the pointer has left both the card and the hover area. Today it stays 700 ms.
   - It then folds back into the notch, or to the invisible pill's resting shape, with a 170 ms cubic ease-out: a `CABasicAnimation` with `CAMediaTimingFunction` control points (0.215, 0.61, 0.355, 1), passed as `float32` through `objc.Send`.
   - The width starts 60 ms after the height, so the close takes 230 ms in all.
   - The content fades out over the first 60 % of the close, while the card keeps its old size until the end.
   - **Keep the old size until the close ends.** Leave the model at the card's size and animate to the tucked shape with `fillMode = forwards` and `isRemovedOnCompletion = false`. Then set the frame and remove the animations in the transaction's completion block (`CATransaction setCompletionBlock:` with a `cocoa.Block`). Setting the small frame first, as the open does, makes AppKit stop drawing content outside it, and the content vanished on the first frame of every close. With this order, the last three frames of the hand-off were identical.
7. **Interruptions.** A new motion starts from the presentation layer's current value. A spring gets the current speed as `initialVelocity`. This replaces the jump in `islandPanel.stopMorph`. Pointing at the hover area during a close reopens the card at once, from wherever it is, with no rest.
8. **Shadow.** Set `hasShadow = false` on the window and drop the `invalidateShadow` call. Draw the shadow on a layer behind the container with an explicit `shadowPath` from `NSBezierPath`'s `cgPath` (macOS 14), and animate the path with the same timing as the container. **Build the path in the shadow layer's own y-up space.** A path built in flipped coordinates drew the shadow at the bottom of the window.
9. **Content.**
   - Build both layouts before the motion starts and cross-fade them with opacity animations. Nothing is rebuilt during the motion, so `mswap` goes.
   - Keep the card's views built while tucked away and update them in place when the item changes, so an open needs no build.
   - The content sits below the notch's height and fades in from 60 to 220 ms after the open starts.
10. **Code that goes from the Mac path.** The 16 ms step loop in `islandPanel.morph`, `mxMorphAt`, `mxFrameMs` and `mxGrowFor` go, along with the per-step work in `mxMediaMorph` (alpha, tint corner radius, re-centring with `mxMediaShape` and `mxMediaCentre`). `islandPanel.contains`, and every other check that uses the window's frame as the Island's shape, must use the container's current shape.
11. **Per-frame work that remains** (a swipe following the pointer, its fly-away and its spring-back) uses `NSView.displayLink(target:selector:)` (see [Platform and API notes](#7-platform-and-api-notes)). The swipe moves the card's shape inside the fixed window, never the window.
12. **The call island** uses the same `islandPanel` motion, so it gets all of the above.

Today's Reduce motion rule (no motion, `docs/SYNC.md` 2a) is unchanged.

**Target.** The open and close run at the display's frame rate with no dropped frames on an M4 at 60 Hz.

- In the spikes, the motion ran at 60 Hz (16.7 ms a frame) on the built-in display and 100 Hz (about 10 ms) on the BenQ.
- The first frame came 8 to 19 ms after the open started, then 33 to 35 frames in the first 400 ms at 100 Hz.
- The motion kept moving while the main thread was blocked for 120 ms mid-spring.
- The close starts 550 ms after the pointer leaves (baseline 750 to 790 ms) and runs 230 ms (baseline 250 ms).

#### Main-thread work still worth removing

With Core Animation running the motion, main-thread stalls no longer drop its frames. They still delay the first-contact reaction, the start of the motion, hover, clicks and display-link frames, so these move (from [Which main-thread work drops the Island's frames?](06-main-thread-work.md)):

| Work | Cost | Change |
|---|---|---|
| Layout rebuild (`mxMediaBuild`) | 5 ms median, up to 29 ms | Build before the motion and keep the card built while tucked away (above) |
| Full-screen check (`mxScreenWindows` plus presentation options) | 2 ms median, up to 19 ms; the window list alone 0.3 to 3 ms, once 37 ms | Read `CGWindowListCopyWindowInfo` off the main thread (a CoreGraphics call, not AppKit). Check when the active app, the Space or the screens change, not on the 500 ms timer. Presentation options (0.1 ms) stay on the main thread |
| 50 ms mouse poll (`mxPoller`) | 2.2 ms median per poll, up to 19 ms | Replaced by events ([Reaching the Island](#31-reaching-the-island)) |
| Progress bar refresh once a second | Under 1 ms | Goes away ([Progress bar](#35-progress-bar)) |
| Artwork on a track change | About 1.4 ms once per track (14 ms the first time, framework load) | Read, decode, tint and re-encode the artwork off the main thread, on the goroutine that receives the item; the main thread only makes the `NSImage` ([Which details did the spec leave open?](17-close-the-specs-open-details.md)) |
| Go GC, `mxScreens` and the shortcut list | GC pauses under 0.1 ms; a whole refresh 0.3 to 0.8 ms | Nothing |

### 3.3 Controls: the pending press

From [How do optimistic controls reconcile with the real state?](05-optimistic-controls.md), narrowed by [Which of the new timings apply to the Windows island too?](12-windows-island-values.md) and completed by [Which details did the spec leave open?](17-close-the-specs-open-details.md).

**Cause (measured).** A click shows a spinner after 70 to 85 ms and ignores further presses while the command runs. The command returns after 220 to 490 ms (play/pause) or 190 to 230 ms (next). The new state only appears when a reading comes back through the 2 s media caches and Music's own delay: 0.65 to 4.8 s for play/pause, 2.8 to 4.1 s for next.

**Fix.** A pending press model, pure state in the shared `mediaisland.go`, tested on every OS. The Mac Island is its only user. The Windows island keeps its spinner and toggle.

1. **Sending.**
   - ⏯ sends what the button shows: `pause` when it shows playing, `play` when it shows paused. This applies to every device; phones handle both (`PhoneMedia.kt`).
   - ⏮ and ⏭ send `previous` and `next`.
   - A middle click on the card is the same pending press as ⏯: explicit `play` or `pause`.
   - Each press goes out at once, in order per device. A press waits for the previous command to return, not for its confirmation.
2. **Showing.**
   - A ⏯ press flips the icon and freezes or resumes the progress bar on the click, with no spinner and no dimming. A play resumes from the frozen spot.
   - A ⏮ or ⏭ press dims the title, artist and art to about half and holds the progress bar at 0 until the track after the last press arrives.
   - The wings (compact pill) and the card both follow the pending press, on every display that shows them.
   - The busy spinner and the "ignore presses while busy" rule go from the Mac Island.
3. **Confirming.**
   - ⏯: a reading of the same track in the new state.
   - ⏭: any new track. In a run of ⏭ presses, each new track confirms one pending ⏭, oldest first. The title stays dimmed and the progress bar at 0 until the track after the last press arrives.
   - ⏮: a new track, or the same track with its position back near 0 (players often restart the track instead of going back).
   - On confirmation, the progress bar corrects by the glide-or-jump rule ([Progress bar](#35-progress-bar)).
4. **Conflicts.**
   - A pending press beats readings of the same track, so a stale reading can't flip it back.
   - A reading with a different track cancels a pending ⏯ press and shows the real state.
   - A pending press belongs to its device. If the Island switches to another device, the press is dropped from view; the command still goes through.
5. **Failing.**
   - If the command returns an error, the Island snaps back at once and shows the error line.
   - If the command succeeded but nothing confirms it within 2 s (this Mac's players) or 6 s (a phone or another PC), the Island quietly shows the real state. Both timeouts start when the command returns.
   - Presses from the Mac Island to a phone expire from the phone's inbox after 10 s instead of 2 minutes, so a press that snapped back can't fire later. Presses from the Windows island and the dashboard keep 2 minutes (see [Agent, protocol and dashboard changes](#8-agent-protocol-and-dashboard-changes)).

**Target.** The ⏯ icon flips within 1 frame of the click.

### 3.4 Changes made outside the Island

From [How can Orbithread hear Music and Spotify playback changes instantly?](03-hear-playback-changes.md) and [How does the Island notice a seek made in Music?](13-noticing-seeks-in-music.md). Detail is in the research note on `origin/research/playback-notifications` (`docs/wayfinder/island-smoothness/research/03-hear-playback-changes.md`).

**Cause (measured).**

- `current()` (`media_darwin.go`) spawns `osascript` for each player, about 200 to 260 ms a read, and caches the result for 1.5 s (`mediaTTL`).
- `readArt` spawns a second `osascript` for the artwork.
- `Server.nowPlaying` (`server/media.go`) caches on top of that for 2 s (`mediaTTL`).
- Nothing pushes. `watchDevices` ticks every `devicesPoll` (3 s), and `devicesChanged` waits `devicesEvery` (250 ms) before the Island's feed (`runMediaIsland`) sees anything.
- Baseline: 0.6 to 3.4 s for play/pause and 0.3 to 2.9 s for next.

**Fix.**

1. **Listen for the playback notifications.**
   - Define an observer class with `cocoa.Define` and one method, `playerInfo:`.
   - On the main thread, register it on `NSDistributedNotificationCenter` with `addObserver:selector:name:object:suspensionBehavior:` for `com.apple.Music.playerInfo` and `com.spotify.client.PlaybackStateChanged`.
   - Use suspension behaviour `NSNotificationSuspensionBehaviorDeliverImmediately` (`uint64(4)`), because Orbithread is a background app.
   - Do not also observe `com.apple.iTunes.playerInfo`; Music posts it as an exact duplicate.
   - Listening needs no permission.
2. **Use the payload at once.**
   - Music's `userInfo` carries `Player State` (`Playing`, `Paused`, `Stopped`), `Name`, `Artist`, `Album` and `Total Time` (ms). Update those at once.
   - Music's payload has no position or artwork, and no `PersistentID` for tracks outside the library. Orbithread's track key (`MediaInfo.Key`: app, title, artist, album) doesn't need it.
   - For Spotify, use `Player State` at once and re-read the rest with Orbithread's Spotify script. Its other keys are unverified.
3. **Read the rest in-process.**
   - After a notification, read the position, and the artwork when the track changed, with AppleScript compiled once inside Orbithread (`NSAppleScript`: `initWithSource:`, `compileAndReturnError:` once, `executeAndReturnError:` per read).
   - A position read takes about 10 ms (20 ms from Go), and 493 KB of artwork takes about 10 ms, against about 200 ms per `osascript` spawn.
   - Artwork comes back as `NSData` through the descriptor's `data`, not as hex text.
   - The reads need the same Automation permission as today. Release builds already have the Apple Events entitlement (`agent/mac/Orbit.entitlements`) and `NSAppleEventsUsageDescription` (`macapp.go`).
   - On macOS 27, AppleScript rejects `st` as a variable name.
   - The control scripts can keep using `osascript`. `executeAndReturnError:` can't pass `argv`, and controls are covered by the pending press.
4. **Wake the Island directly.**
   - A notification clears both media caches (`macMedia.at` in `media_darwin.go` and `s.media.at` in `server/media.go`) and sends on `runMediaIsland`'s `kick` channel (`server/media_island.go`).
   - The Island no longer waits for the 250 ms `devicesEvery` window. The device feed for everything else keeps its coalescing.
5. **Seeks.**
   - Music posts nothing for a seek or a volume change.
   - The 3 s safety poll (`devicesPoll`) stays and now runs the compiled now-playing script in-process, off the main thread: about 60 to 110 ms, against about 260 ms with `osascript`. A seek nothing else reports shows within 3 s.
   - Each time the card appears (opened or peeking), the Island reads the position once, off the main thread (about 10 ms). The progress bar starts from the last reading and corrects within a few frames if the read disagrees.
   - No faster poll while the card is open.
   - Spotify follows the same rules. If it posts on a seek, the notification corrects the bar sooner.

**Target.** The Island shows a change within 100 ms of the player reporting it. The research estimates about 50 ms: the notification arrives 20 to 50 ms before AppleScript sees the change, and the reads add 10 to 30 ms.

### 3.5 Progress bar

From [How should the Island's animation be driven on macOS 14+?](02-how-to-drive-the-animation.md) and the map's standing decisions.

**Cause (measured).** `mxMediaProgress` sets the fill's frame only on a full `mxMediaRefresh`, which `mxMediaTimers` schedules once a second while playing. The bar moved every 0.54 to 0.75 s median, p90 1.05 s, and up to 3 s apart.

**Fix.**

- The fill is a layer-hosting view with its own `CALayer`, `anchorPoint = (0, 0.5)`, so its width grows to the right.
- One linear `CABasicAnimation` animates the fill layer's `bounds.size.width` from the current position to the end of the track over the remaining play time. Animate the width, not `transform.scale.x`, which would stretch the rounded ends.
- On a new reading, a correction under about 1 s re-targets the animation from the presentation layer's current width (it glides). A larger one jumps.
- Pause freezes it: copy the presentation value into the model value and remove the animation. A play resumes from the frozen spot.
- A pending ⏮ or ⏭ press holds it at 0 ([Controls](#33-controls-the-pending-press)).
- The once-a-second refresh goes.

**Target.** The progress bar moves every frame.

## 4. Tucked away as the notch or the invisible pill

From [How should opening from the bar feel?](04-how-opening-should-feel.md), [Where can the notch-style Island go, if not the top centre?](09-dragging-a-notch-style-island.md), [How do the compact pill, the settings card and the call island look in the notch style?](10-other-island-shapes-in-the-notch-style.md), [Should the notch still open the Island over a full-screen app?](15-full-screen-on-a-notch-display.md) [Does a pause or a new reading close a hovered card?](14-card-closing-under-the-pointer.md) and [Which details did the spec leave open?](17-close-the-specs-open-details.md).

### Tucked styles

- **Display with a notch.** The tucked-away Island is the notch. Its hover area is the real notch read from the display. Orbithread's resting black shape is 2 points in from each side and from the bottom of the notch, so it stays hidden behind it: 152 × 26 points for the M4's 156 × 28 notch, as in the opening prototype. The card grows out of it in solid black.
- **Display without a notch.** The tucked-away Island is the invisible pill. Nothing is visible: it rests as a fully see-through 120 × 1 point shape, and pointing at the notch-sized hover area opens the same black card.
- **The bar is dropped on the Mac.** There is no bar setting. The Mac ignores `island.bar`, and the "Show the bar" chip goes from the Island's settings card (`islandmac.go`).

### Where it lives

- **Every display** has the Island at its top centre: the notch where there is one, the invisible pill elsewhere.
- **One card at a time.** The card opens on the display the pointer is on. Opening it on another display closes the first card at once, skipping the 550 ms stay. On the spike, the first card started closing in the same millisecond the second opened.
- **Display changes** (plugging in or out, rearranging, changing resolution) need nothing saved; the Island follows. A mirrored set counts as one display.
- **Peeks** appear on the display the pointer is on. So does the compact pill when the card never hides (Hide after: Never).
- **No dragging on the Mac.** The only drag left on the card is a swipe up of 24 points or more, which tucks it away as today. A drag in any other direction does nothing.
- **Saved positions.** The Mac ignores `island.pos` but never rewrites or clears it, because the Windows island still uses it.
- **The Position row** (its label and Reset position) is hidden in the dashboard when it is served by a Mac (see [Agent, protocol and dashboard changes](#8-agent-protocol-and-dashboard-changes)).

### Shapes

**Small shapes (wings).** The notch widens sideways at its own height. Nothing hangs below the menu bar until the card opens.

- **On a display without a notch,** the wings are a black pill the width of the wings and the menu bar's height, hanging from the top centre like a virtual notch with its wings. It shows only while there is something to show.
- **Which display.** The compact pill and a waiting card use the display the pointer is on, like peeks. A folded call stays on the display it was answered on.
- **Motion.** The wings come and go with the card's motion. They spread out of the notch on the open spring and fold back in with the 170 ms close (plus the 60 ms stretch lag).
- **Pointing at the wings.** While wings show, they are part of the hover area, with the same 100 ms rest. A click on them does nothing extra.

| Wings | Width | Left of the notch | Right of the notch |
|---|---|---|---|
| Compact pill (something plays, Hide after is Never) | About 300 points | Album art, 20 points | Playing indicator |
| Folded call (replaces the green pulsing bar) | About 250 points | Pulsing green dot | Call time |
| Waiting card (replaces the bar tinted with the card's colour) | About 250 points | The card's icon in its colour | A short word (for a sign-in code, "Code") |

**Big shapes.** Each is a black card 420 points wide that grows from the notch, with only its bottom corners rounded.

- **Media card:** art, title, controls, progress bar and shortcuts, as today.
- **Settings card:** the media card grows taller to hold the chips. It keeps its 1.5 s stay after the pointer leaves (`islandSetLeave`), on the Mac and on Windows, as today.
- **Call:** ringing, answering, active and ended replace the media card while the call lasts, as the call island takes priority today. There is no separate call window and no stacking. It moves with the same spring and close as the media card.
- **Island card** (a sign-in code, a meeting, a timer): shows in the same card, above the media part, as today.
- **Dial prompt and several calls.** The `tel:` dial prompt ("Call this number from your phone?") and several calls at once show the same content as today's call island, laid out in the black card. Several calls use one card that grows to hold them, as today's call island does.

**Where a call shows.** While it rings, it shows on every display's notch or invisible pill at once. Once answered, declined or folded, it stays only on the display the pointer was on.

The reference prototypes are `agent/mac/prototype-island-opening/` and `agent/mac/prototype-island-shapes/index.html`, on the local throwaway branches `prototype/island-opening` and `prototype/island-shapes` (not pushed).

### Full screen

Full screen counts per display, for both the notch and the invisible pill. On a display covered by a full-screen app:

- Pointing at the notch or the invisible pill doesn't open the card. Pushing to the top there brings back the menu bar, as today.
- No peek. If the pointer is on that display when a peek is due, there is no peek anywhere, as today.
- The wings (compact pill, folded call, waiting card) hide and come back when full screen ends.
- A ringing call still shows. An answered call stays open there until it folds, as the call island does over full-screen apps today.

The card's window is always allowed over full-screen apps (`fullScreenAuxiliary`) and shows nothing there except a call. Other displays carry on as normal. `mxQuiet` still decides the other quiet cases (games, presentations).

### The Reveal setting off

With the Reveal setting off (`island.reveal`, "Open from the screen edge"), no display reacts to hover, and the Island shows only for peeks.

### The hover area counts in every state

From [Does a pause or a new reading close a hovered card?](14-card-closing-under-the-pointer.md). The early close in the baseline was a peek running out while the pointer rested in the hover area. Today the area only counts while tucked away (`mxEdge.sample` dwells on `in && watch`, and `watch` is `mxw.tucked && Reveal && !quiet`). A reading never touches hover (`mediaMachine.feed`).

- Pointing at the hover area counts as pointing at the Island in every state:
  - tucked away, it starts the 100 ms rest;
  - peeking, it pauses the peek, as hovering the card does today, and the card stays;
  - open, it keeps the card open.
- The hover area lies inside the top of the card whenever the card shows. The hover-area window's tracking area and the card's tracking area both feed the same hover state. The card closes 550 ms after the pointer leaves both.
- A card whose layout shrinks out from under a pointer near its bottom edge (a row or card going away) counts as a leave, as today.

## 5. Click hand-off and hover tracking

From [Does a fixed panel with an animated clip work on this Mac?](07-check-the-fixed-panel.md) [Does the fixed panel and the edge watching hold on the external display?](11-recheck-on-the-external-display.md) and [Which details did the spec leave open?](17-close-the-specs-open-details.md).

The fixed window is larger than the card, and `ignoresMouseEvents` covers the whole window. Click-through on transparent pixels is undocumented and was reported broken on Sonoma. So the window switches clicks on and off by pointer position:

- **Only while open.** While the Island is tucked away, the card's window ignores mouse events, and a click where the card would be goes to the app underneath. This includes the wings: a click on them does nothing extra.
- **Enter and exit.** While the card is open, a tracking area (`mouseEnteredAndExited | activeAlways`) on the card's rectangle sets `ignoresMouseEvents = false` on enter and `true` on exit. Tracking areas fire while the window ignores mouse events, so no global monitor is needed. Enter and exit were handled about 0.1 ms after the event.
- **Checked results.**
  - Built-in display: clicks 1 point inside the edge reached the card and clicks 1 point outside reached the app underneath, 5 of 5 each.
  - BenQ: clicks in the middle and 2 points inside the edge reached the card, and a click 3 points outside reached the app underneath.
  - Nothing was missed or doubled. The card got hover, clicks and drags as normal.
- **Drags.** A drag that starts in the card and ends outside stays with the card, because AppKit holds `mouseExited` until the button is released. The card must not switch while a button is down; it switches on mouse-up outside. A drag that starts in another app stays with that app.
- **The known 10 to 20 ms limit.** The window server routes a press by the state it holds when the press arrives. The switch takes 10 to 20 ms to reach it, even though Orbithread's handler runs within 0.1 ms.
  - A press sent together with the crossing went to the wrong window 20 of 20 times.
  - With 10 ms between the move and the press, 9 of 10 went to the right window; with 20 ms or more, 20 of 20.
  - Orbithread cannot shorten this. It mostly matters when clicking just outside right after leaving, where the card swallows one click. The card must ignore a press that lands outside its shape.
- **The rectangle follows the shape.** The card's tracking rectangle switches to the target shape when a motion starts, not when it ends.
- **Corners.** The tracking rectangle includes the rounded corners. Within it, the card also tracks `mouseMoved` (moves are reported only inside the rectangle) and tests each position against the rounded shape. Outside the curve the window ignores mouse events, so a click in a corner outside the curve reaches the app below.
- **After another app's drag** ends over the card, the card doesn't know the pointer is there until the next move. Not fixed.

## 6. Timings: Mac and Windows

From [Which of the new timings apply to the Windows island too?](12-windows-island-values.md) and [How should opening from the bar feel?](04-how-opening-should-feel.md). The shared constants `islandDwell` and `islandLeave` in `mediaisland.go` become per-system values. The Mac motion values live in `islandmac.go` (`mxSpringDamp`, `mxSpringResp`, `mxShrinkFor`). Windows uses its own in `mediaisland_windows.go` (`spring`, `mediaShrinkDur`).

| | Mac (new) | Windows (unchanged) |
|---|---|---|
| Rest before opening | 100 ms | 200 ms |
| Stay after the pointer leaves (media card and call island) | 550 ms | 700 ms |
| Settings card stay after the pointer leaves | 1.5 s, as today | 1.5 s |
| Open spring | Damping 0.70, response 0.22 s (CA: stiffness ≈ 815.7, damping ≈ 40.0, mass 1); height 60 ms behind width; settles in about 327 ms | Damping 0.75, response 0.38 s |
| First-contact reaction | Notch display: swell 16 × 4 points (damping 0.55, response 0.22 s), white 12 % over 90 ms; invisible pill: nothing | None |
| Content fade-in | 60 to 220 ms after the open starts | Unchanged |
| Content fade-out | The first 60 % of the close | Unchanged |
| Wings | Spread out on the open spring, fold back with the 170 ms close | No wings (bar) |
| Tucked-away resting shape | Notch display: black, 2 points in from each side and from the bottom of the notch (152 × 26 for a 156 × 28 notch); invisible pill: 120 × 1 points, see-through | The bar |
| Close | 170 ms ease-out, plus the 60 ms stretch lag (230 ms) | 180 ms, plus the 60 ms stretch lag |
| Edge watching | Events (tracking areas) | 50 ms poll |
| Full-screen check | On app, Space or screen change, window list off the main thread | Every 500 ms |
| Progress bar | One Core Animation animation, every frame | Unchanged |
| Pending press quiet timeout | 2 s (this Mac's players), 6 s (a phone or another PC), from the command's return | Not used (spinner as today) |
| Phone press expiry in the phone's inbox | 10 s for presses from the Mac Island | 2 minutes (the dashboard also keeps 2 minutes) |
| Swipe to tuck away | Up, 24 points or more | Towards its edge, 24 px or more, as today |
| Safety poll | 3 s (`devicesPoll`), in-process read | 3 s, unchanged |

Windows keeps 200 ms because maximised windows keep their tabs and title bars at its edge, and a 50 ms poll would make a 100 ms rest uneven. The Mac can be shorter because its hover area is the notch, which nothing else uses.

## 7. Platform and API notes

- **macOS 14 (Sonoma) minimum.** Change `LSMinimumSystemVersion` from `12.0` to `14.0` in the Info.plist template in `agent/cmd/orbit-release/macapp.go`. `agent/cmd/orbit-release/macapp_test.go` expects `"12.0"` and changes with it. `NSView.displayLink`, `CADisplayLink` and `NSBezierPath.cgPath` need macOS 14. `docs/MAC.md` and `docs/MAC-FEATURES.md` still say macOS 12.
- **No cgo.** Everything goes through `agent/internal/cocoa`:
  - `cocoa.Send` for message sends, including `CGRect`, `CGSize` and `CGPoint` arguments;
  - `cocoa.Get[float64]` for `settlingDuration` and `targetTimestamp`;
  - `objc.Send` for the `float32` control points of `CAMediaTimingFunction`;
  - `cocoa.Define` for the hover-area view, the playback observer and the display-link target;
  - `cocoa.Block` for the transaction completion block;
  - `cocoa.Func` for C functions such as `CGWindowListCopyWindowInfo`.

  `mxPulse` (`pill_darwin.go`) already adds a `CABasicAnimation` from Go.
- **`NSView.displayLink(target:selector:)`** for the remaining per-frame work (a swipe following the pointer, its fly-away and its spring-back):
  - take the link from the Island's root view, with a target method made with `cocoa.Define`;
  - add it to the main run loop in `NSRunLoopCommonModes`;
  - compute positions from `targetTimestamp`;
  - call `invalidate` when the motion ends.

  The swipe moves the card's shape inside the fixed window, never the window. The link follows the window to another display and runs on the main thread. Do not use `CVDisplayLink` (deprecated in macOS 15, calls back off the main thread) or a `dispatch_after` loop.
- **Implicit animations aren't used.** AppKit turns them off for layer-backed views, and a `CAMediaTimingFunction` can't overshoot like a spring. Both the open and the close use explicit animations.
- **Layer-backed versus layer-hosting.** The container has subviews, so it stays layer-backed. Animate its backing layer with explicit animations, and keep relayouts out of a motion. The progress bar's fill and the shadow are layer-hosting views with their own layers and no subviews.
- **Timer leeway.** `cocoa.After` is `dispatch_after_f` on the main queue, which may fire up to about 10 % of the delay late. Timers the user feels (the 100 ms rest, the 550 ms stay, the peek) need an explicit leeway or a zero-tolerance timer.
- **AppleScript threading.** Apple's Threading Programming Guide says `NSAppleScript` is main-thread only. The AppleScript 10.6 release notes say it is thread-safe, one script connection per thread at a time. Off-main reads from Go worked in the research. The research suggests one goroutine locked to one OS thread (`runtime.LockOSThread`) that owns all compiled scripts and runs them one at a time, with the main thread as the fallback (a read then blocks it 10 to 30 ms).

## 8. Agent, protocol and dashboard changes

From [How do optimistic controls reconcile with the real state?](05-optimistic-controls.md), [Which of the new timings apply to the Windows island too?](12-windows-island-values.md), [Where can the notch-style Island go, if not the top centre?](09-dragging-a-notch-style-island.md) [How should opening from the bar feel?](04-how-opening-should-feel.md) and [Which details did the spec leave open?](17-close-the-specs-open-details.md).

**Agent.**

- `mediaIslandControl` (`server/media_island.go`) accepts `play` and `pause` (`model.MediaPlay`, `model.MediaPause`) as well as `previous`, `next` and `play_pause`. The Mac Island sends `play` or `pause`; the Windows island keeps sending `play_pause`. Update the `IslandHost.Control` comment in `mediaisland.go`.
- `media_control` presses queued from the Mac Island expire from the phone's inbox after 10 s. Today `inboxes.push` (`server/msg.go`) gives every `media_control` `ringTTL` (2 minutes). Presses from the Windows island and from the dashboard keep 2 minutes.
- The Music and Spotify observer clears `macMedia.at` and `s.media.at` and kicks `runMediaIsland` directly ([Changes made outside the Island](#34-changes-made-outside-the-island)).
- `devicesPoll` stays at 3 s; on the Mac its media read uses the compiled in-process script.
- The pending press model lives in the shared `mediaisland.go`. Only the Mac Island uses it.

**Protocol.** In `docs/PROTOCOL.md` 22.2, the sentence "`media_control` messages expire from an inbox after 2 min (like `ring`)" gains the Mac exception: presses from the media island on a Mac expire after 10 s, and presses from the dashboard and the Windows island keep 2 minutes. `play` and `pause` are already listed actions.

**Dashboard** (`agent/web/ui/src/components/Settings.svelte`, which already has `host.mac`):

- Hide the whole Position row (its label and the "Reset position" button) when the dashboard is served by a Mac.
- Hide "Show the bar" when served by a Mac, because the Mac has no bar setting.
- The Mac Island's own settings card drops its "Show the bar" chip (`islandmac.go`).

**Docs.** `docs/SYNC.md` sections 2 and 2a describe the bar, dragging, the 0.2 s rest, the 0.7 s stay and the mouse read "about 20 times a second". For the Mac they become:

- the notch or the invisible pill on every display;
- no bar and no dragging;
- a 0.1 s rest and a 0.55 s stay;
- tracking areas instead of reading the pointer position;
- full screen per display;
- calls in the card.

## 9. Verification

**Tests to add (shared machine, `mediaisland_test.go`, run on every OS with the Mac values).**

Hover and peeks:

- A peeking card with the pointer in the hover area is still open after `hideAfter`, and closes 550 ms after the pointer leaves both the card and the hover area.
- The hover area counts in every state: tucked away it starts the 100 ms rest, peeking it pauses the peek, open it keeps the card.
- Leaving before the 100 ms rest ends cancels the open.
- Pointing at the hover area during a close reopens at once.
- A card that shrinks out from under the pointer counts as a leave.
- While wings show, pointing at them starts the same 100 ms rest.
- The settings card closes 1.5 s after the pointer leaves.

Displays:

- One card at a time: opening on a second display closes the first at once, without the 550 ms stay.
- A peek, and the compact pill with Hide after set to Never, show on the pointer's display.
- On a display covered by a full-screen app, there is no hover, no peek and no wings, and other displays carry on.
- With the pointer on a full-screen display when a peek is due, there is no peek anywhere.
- A ringing call shows on every display, full screen or not. An answered call stays open on a full-screen display until it folds.
- After a call is answered, declined or folded, it shows only on the pointer's display. A folded call stays on the display it was answered on.
- The compact pill and a waiting card's wings show on the pointer's display.
- With the Reveal setting off, no display reacts to hover, and peeks still show.
- A saved `island.pos` is ignored on the Mac and left unchanged.

Pending press:

- ⏯ sends `pause` when showing playing and `play` when showing paused. A middle click on the card does the same.
- Presses go out in order per device, each after the previous command returns.
- A same-track stale reading doesn't flip a pending press back. A different-track reading cancels a pending ⏯.
- Confirmation rules for ⏯, ⏭ and ⏮, including ⏮ confirmed by the same track back near 0.
- In a run of three ⏭ presses, each new track confirms one press, oldest first, and the title stays dimmed until the track after the last press.
- An error snaps back at once and shows the error line.
- No confirmation within 2 s (Mac player) or 6 s (remote) of the command returning quietly shows the real state. A command that takes longer than 2 s to return doesn't snap back before it returns.
- Switching device drops the press from view.

Progress bar:

- A correction under about 1 s glides and a larger one jumps.
- Pause freezes the bar, and play resumes from the frozen spot.
- ⏮ or ⏭ holds the bar at 0 until the new track.

**Tests to add (agent).**

- `mediaIslandControl` accepts `play`, `pause` and `play_pause` (`server/media_island_test.go`).
- A Mac Island `media_control` expires after 10 s; one from the dashboard keeps 2 minutes.
- A playback notification clears both caches and kicks the Island.
- `macapp_test.go` expects `LSMinimumSystemVersion` `14.0`.

**Windows.** The shared island tests and `mediaisland_render_windows_test.go` pass with Windows' values unchanged. No manual Windows check.

**Bench rerun.** Rerun [bench/README.md](bench/README.md) (`drive.py`, `analyze.py`, `attribute.py`) on the M4 at 60 Hz, on the built-in display and the BenQ. Every number must hit its target:

| Measure | Baseline | Must hit |
|---|---|---|
| Pointer at the hover area to the handler, and to the notch swell's first frame | 241 ms to anything visible | Within 1 frame (16.7 ms at 60 Hz) |
| First contact to the open starting | 241 ms median | 100 ms |
| Open and close frames | 84 to 93 % of steps over 16.7 ms | No dropped frames at the display rate |
| First contact to a settled card | About 810 ms (241 ms plus 570 ms) | About 430 ms |
| Pointer leaves to the close starting, and the close's length | 750 to 790 ms, then 250 ms | 550 ms, then 230 ms |
| Click to the ⏯ icon flipping | 0.65 to 4.8 s | Within 1 frame |
| Music notification to the Island showing the change | 0.6 to 3.4 s from the AppleScript command | Within 100 ms |
| Progress bar movement | Every 0.54 to 0.75 s median | Every frame |
| Main-thread work during a motion | `build` in 32 of 69 gaps, `quiet.check` in 14 | No `build` during a motion; no timed `quiet.check` |

The bench needs updating before the rerun:

- The trace's `morph.tick` events and the `setFrame:display:` cost no longer exist, because the main thread no longer steps the motion. The external display check counted frames with a ScreenCaptureKit recorder, because `screencapture -v` was too slow (about 14 fps on the BenQ).
- The trace needs points for the hover-area enter, the notification arriving and the icon being set.
- Choosing the display through `island.pos.monitor` (step 6) no longer works, because the Mac ignores `island.pos`.
- The island trace (`ORBIT_ISLAND_TRACE`, `islandtrace_darwin.go` and its trace points, the `cocoa.MainTrace` hook) and `bench/` land with the implementation, updated for the new design, and stay off unless `ORBIT_ISLAND_TRACE` is set ([Which details did the spec leave open?](17-close-the-specs-open-details.md)).

## 10. Not checked and risks

Not checked:

- **Mixed scale factors.** Both displays in every run were 2×.
- **macOS 14 and 15.** Every check ran on macOS 27.2. Unchecked on older systems: tracking areas on a window that ignores mouse events, an animated clip, the playback notifications, and `NSView.displayLink` behaviour. If the tracking areas fail there, the fallback is the `NSEvent` mouse-moved monitor.
- **Spotify.** Not installed. Its notification name and keys come from other open-source apps. Whether it posts on a seek, a media key or an AirPods press is unverified, and so is whether it posts with `deliverImmediately`.
- **AirPods.** Inferred from the media-key test, not pressed.
- **Accidental opens.** How often passing over the hover area opens the card by accident (the brush count) wasn't measured. In the external display run each first crossing opened the card, and the card then stayed open.
- **Clicking through the hover area onto a menu item.** Checked only with the 3-point band on the built-in display, not with a menu-bar-height hover area.
- **Dropped frames versus capture.** The 60 fps recording caught 1 to 3 frame intervals of 33 ms per animation. The capture can't tell a dropped render frame from a dropped capture frame.
- **A fresh install.** On a fresh install, the in-process reads may ask for Automation permission. Ad-hoc local builds may ask again after every rebuild, as `osascript` does today.
- **A display stacked under another.** The pointer crosses its top edge without stopping, so the rest may not complete. This is the same as today's poll.

Risks:

- **Undocumented interfaces.** Neither Apple nor Spotify documents the playback notifications. The 3 s safety poll covers a release that stops posting.
- **Music's own delay** (0.5 to 1.2 s after a command) stays. The pending press hides it for Orbithread's own buttons only.

## 11. Release notes draft

**Orbithread for Mac: a faster, smoother Island**

- The Island now lives in the notch. On a display without one, point at the top centre of the screen. It works on every display, and the card opens on the one you point at.
- It answers on first contact and opens after a tenth of a second, then settles in about a third of a second. Opening and closing run at your display's refresh rate.
- Play, pause, next and previous respond on the click. If something goes wrong, the Island goes back and tells you.
- Changes you make in Music, with the media keys or with AirPods show on the Island within a moment of Music reporting them, instead of after a few seconds.
- The progress bar moves smoothly.
- Calls show in the notch too. A ringing call shows on every display.
- Over a full-screen app, the notch stays a notch. Only calls show there.
- The bar under the menu bar and dragging the Island are gone on the Mac. Swipe the card up to tuck it away. Your saved position stays for Windows.
- Orbithread now needs macOS 14 Sonoma or later.

## Addendum: opening style setting

Added after the spec at the user's request (2026-11-06). The Mac Island has an **Opening style** setting (`island.opening`) with the four animations from the opening prototype: Classic, Glow, Swell and Instant. Swell is the default and matches every value above. The other styles change only how the card grows open and folds closed: the spring, the stretch lag and the close. The contact swell and glow, the rest and the stay stay the same for every style. The style applies to the card only; the wings always move with the Swell motion. Their values are in `.scratch/island-smoothness/issues/12-opening-style-setting.md`. Windows ignores the setting.

## Addendum: content follows its edge, and four clearly different styles

After trying the dev build (2026-11-06), the user asked for two changes, which replace parts of the addendum above:

- **Content follows its edge.** During every motion, each element of the card moves with the side it sits on: left-half elements with the left edge, right-half elements with the right edge. Full-width elements stretch, centred ones stay centred, and content stays pinned to the top.
- **The opening styles are now Classic, Swell (default), Bouncy and Snappy.** Their values are in `.scratch/island-smoothness/issues/13-content-follows-its-edge-and-distinct-styles.md`. The prototype's Glow and Instant looked like Swell once the styles changed only the motion.

