# Media island + cross-device sync (v3.1 spec)

Decisions 2026-11-04 (user): media playing on **any** device shows on top of the PC like the call island, can be
snoozed (from the island and from Settings), is movable to any position on any monitor and remembers where.
Two optional sync flags: **media sync** (start playing anywhere → everything else pauses) and **Do Not Disturb
sync** (turn DND on/off on any device → all devices follow). Phones show other devices' media as a media-style
notification (no overlay window for this: SYSTEM_ALERT_WINDOW is used only for the shared mouse's pointer, PROTOCOL 24).

## 1. Config (PC: `GET/PUT /api/config`, published in the `config` event)

```json
{"island": {"media": true, "thisPc": true, "snoozeUntil": "RFC3339|null", "snoozedDevices": ["<deviceId>"],
            "pos": {"monitor": "\\\\.\\DISPLAY2", "x": 0.5, "y": 0.02}},
 "sync":   {"media": false, "dnd": false}}
```

- `island.media`: show the media island at all (Settings switch). `thisPc`: also for this PC's own media.
- `snoozeUntil`: island hidden until then (snooze 1 h / until tomorrow 07:00 / until I turn it back on = far
  future). `snoozedDevices`: never show for these devices (island menu "Don't show for <device>").
- `pos`: last drop position — monitor device name + position of the pill centre as a fraction of that monitor's
  work area. Missing monitor → primary monitor, top-centre. Stored on drag end.
- `sync.media` / `sync.dnd`: default **false**. Changing a flag on any device broadcasts `sync_settings` (§3) so
  every device shows the same switch state.

As built (agent): `sync` also carries `"at"` (RFC 3339, omitted until the first change) — when the flags last
changed, here or by a received `sync_settings`, so newest-wins works across restarts. `PUT /api/config` takes partial
`island` / `sync` objects (absent members unchanged; `"snoozeUntil": null` un-snoozes, `"pos": null` resets);
`snoozeUntil` "until I turn it back on" = `9999-01-01T00:00:00Z`. Validation: `pos.x`/`pos.y` within 0..1, `monitor`
≤ 64 bytes, `snoozedDevices` ≤ 64 ids (deduplicated). Only a PUT that changes `sync.media`/`sync.dnd` stamps `at` and
broadcasts. Go: `cfg.Get().Island` / `.Sync`; `Store.SnoozeIsland(t)`, `Store.SetIslandPos(*IslandPos)`,
`Store.HideIslandFor(id, bool)` (all go through `Store.Update`, so the `config` event follows);
`Island.Snoozed(now)`, `Island.HiddenFor(id)`. The `config` event and `hello.config` carry `island` and `sync`.

Phone settings mirror the two sync flags and have their own "Show other devices' media" switch + snooze
(notification action) — phone-local, stored in OrbitSettings.

## 2. Media island (PC, native window, same pill engine as the call island)

- Source: now-playing of every device in the registry (`Device.media`, PCs + phones + phone-link phones), plus
  this PC (if `thisPc`). Shows the device whose media most recently changed to `playing`.
- States: hidden → **expanded** (art, title · artist, "on <device>", prev / play-pause / next, progress; 6 s after
  a new track or a play-start) → **compact** pill (art, title, play-pause) → hidden 30 s after everything is
  paused/stopped. Hover expands, mouse leave compacts after 2 s. Click title = open that device in the dashboard.
- Controls route through the existing media actions (local, other PC, phone via `media_control`, phone-link direct).
- Windows: drag anywhere with the mouse (any monitor, DPI-aware per monitor), snap to the top/bottom edges and
  centre of a monitor within 24 px, position saved to `island.pos` on drop. The Mac Island can't be dragged: it
  lives at the top centre of every display and ignores `island.pos` without changing it (2a, "The Mac Island").
  Right-click / ⋯ menu: Snooze 1 h · Snooze until tomorrow · Don't show for <device> · Island settings… · Hide.
- The call island has priority: while a call is shown, a media island in its way hides (it never moves down out of
  the way: the island stays on its edge), and comes back at its spot after the call. On the Mac the call takes the media card's place in the same
  card instead.
- Never takes focus, hidden from screen capture (like the call island), honours Windows "Show animations" off,
  keyboard reachable via the tray (no global hotkey added).

## 2a. Quiet island (3.3): the bar, edge reveal, auto-hide, settings inside the island

Decisions 2026-11-04 (user): "no noise on my screen, but easy to reach". Like Wispr Flow's bar: the island lives as
a small bar and comes out when the mouse goes to the screen edge; media pops up for a few seconds and tucks itself
away; it can be closed with × or swiped away; calls stay up (or fold after 10 s); everything is configurable from the
island itself.

Config (`island`, PUT partial like the rest; defaults in brackets):

| key | meaning |
|---|---|
| `hideAfter` [10] | seconds a new song / play-start shows the card before it tucks into the bar. `0` = keep showing: the card for 6 s, then the compact pill while something plays (the 3.1 behaviour). Allowed `0` or `3..60`; the island offers 5 / 10 / 15 / 30 / Never |
| `callHideAfter` [0] | seconds the call island stays open before it folds into a bar; `0` = open until the call ends. Allowed `0` or `5..60`; offered: Keep showing / 10 s |
| `bar` [true] | show the resting shape (2f) while the island is tucked away; off is *Hidden* at rest. A PUT of `rest` sets it (`hidden` off, any shape on). Since 5.0 new installs have it on, on both OSes; a config from before 5.0 keeps its value, and on the Mac one moved from the old designs is off (it had nothing there) |
| `reveal` [true] | rest the mouse against that screen edge (above / below the bar) to open the island. On the Mac: point at the notch or the invisible pill |
| `popUp` [true; Windows: false] | open by itself on a new song / play-start; off = only when you go to it. Songs only: cards (2c) always peek (since 4.9). Off by default on Windows since 4.9 (2e) |
| `shortcuts` [true] | Home's shortcuts as a row on the open island (2b) |
| `opening` ["swell"] | how the island opens: `classic` (a slower, softer spring), `swell`, `bouncy` (a springier open that passes its size by about 12 %) or `snappy` (quick, with no overshoot). It sets only how the card grows open and folds closed (the open spring, the stretch lag and the close); first contact, the rest, the stay and the wings are the same in every style (`docs/wayfinder/island-smoothness/SPEC.md` addendum). Since 5.0 both islands follow it (2f). Any other value is refused; a missing or unknown stored value is `swell`, including the retired `glow` and `instant` |
| `layout` ["minimal"] | the 4.8 layouts (2e), kept for older Orbits: written from the look (`compact` for the Compact player, `classic` for the Card, else `minimal`). A PUT with only `layout` (an older dashboard) puts on the nearest look (2f). Any other value is refused |
| `design` ["notch"] | the 5.0 designs, kept for older Orbits: written from the look (`notch` when it rests as the Notch, else as `layout`). A config without `rest` takes the nearest look from it once (2f, the table); a PUT with only `design` does the same. Any other value is refused |
| `rest` ["notch"] | the shape at rest (2f): `notch`, `pill`, `line` or `hidden` (= `bar` off; `rest` wins over `bar` when both are sent). Any other value is refused |
| `player` ["card"] | the open island's player (2f): `compact`, `card`, `wide` or `cover` |
| `shortcutStyle` ["icons"] | the shortcuts as `icons` or `tiles` (2f; Windows only for now) |
| `background` ["art"] | `art` (follows the music), `dark`, `light`, `system` or `glass` (see-through) (2f) |
| `outline` ["thin"] | `none`, `thin`, `accent` (a ring in the accent) or `glow` (2f; Windows only for now) |
| `corners` ["round"] | `round`, `soft` or `square` (2f) |
| `accent` [""] | the island's accent as `"#rrggbb"`; `""` is Same as Orbithread (2f). Any other value is refused |
| `showTime` [false] | the resting shape shows the time (24-hour, "14:05") in every look (2f). Off: just the small bar. Windows only for now: the Mac ignores it |
| `showDate` [false] | with `showTime`, the date before the time, short and in the user's own words and order ("Tue 8 Dec · 21:15", "Tue, Dec 8 · 9:15 PM"); on the Mac in the left wing beside a notch (2f). Ignored without `showTime` |
| `batteryRing` [true] | the battery ring (2e); `false` turns it off wherever `batteryRingAt` points |
| `batteryRingAt` ["taskbar"] | where the battery ring shows (2e, Windows): `taskbar` (Orbithread's notification-area icon becomes the ring; the default since 4.9) or `island` (the island's right, in every look). Any other value is refused; a missing or unknown stored value is `taskbar`. Dashboard → Settings → Island → *Battery ring*: In the taskbar / On the island / Off (= `batteryRing` false, the place kept). The Mac and Linux ignore it |
| `floatShortcuts` [true] | Home's shortcuts float in their own pill beside the open island, in every player (2f: *Beside it*); off = in the island (*In the island*). Windows only for now |
| `floatStatus` [true] | what is on (voice listening or paused, a meeting heard, recorded or paused with its time, Claude thinking) shows on the island's right: closed, four dots at the bar's right end; open, icons in a pill, the mirror of `floatShortcuts`, with voice commands' mic (PROTOCOL 49.19); a click opens that icon's controls. Off = in the island as before. Dashboard → Settings → Island → *Status on the right*. Windows only for now |
| `answerStay` ["read"] | how long Claude's answers stay on the island (PROTOCOL 49.19): `read` (6 s + 0.35 s a word, 10 s to 2 min, held while pointed at) or `closed` (until closed). Any other value is refused; a missing or unknown stored value is `read`. Dashboard → Settings → Island → *Answers stay* |
| `timerPill` [true] | the timer pill (2d). Timers and focus were removed in 5.1: the value is kept and still reaches `IslandPrefs.Mini`, but no pill uses it and the dashboard has no row for it |
| `side` ["center"] | where on the top edge the Mac Island sits: `center` (the notch, or the invisible pill at the top centre), `left` or `right` (always the invisible pill, flush with the top at 22 % / 78 % of the display's width, 8 points clear of a notch; whatever opens grows out of it and stays on the display). The menu bar stays usable (the hover area takes no clicks). Set from the island's own settings (Position) or the dashboard (Position on the top edge). Any other value is refused; a missing or unknown stored value is `center`. Windows ignores it (its island uses `pos`) |

States of the media island (`platform/mediaisland.go`, `mediaMachine`, tested on every OS):

- **off**: `island.media` off or snoozed — no window, no mouse polling.
- **bar** (Windows): the look's resting shape (2f; 48–96 × 4–10 px, dimmed) at the island's spot, or the time
  in it with `showTime`. Without `bar` the window stays hidden,
  but with `reveal` the spot still answers the mouse. On the Mac the island tucks away into the notch or the
  invisible pill instead.
- **peek**: the card, on a play-start / new track with `popUp`, for `hideAfter` s. The mouse on it pauses the timer;
  1 s after it leaves, back to the bar.
- **open**: the mouse on the bar, or resting ~0.2 s against the screen edge within the card's width of the spot (a
  3 px band at the work area's edge). Shows the current or last media — or "Nothing playing" — and stays while the
  mouse is on it; 0.7 s after the mouse leaves, back to the bar (or the compact pill). The Mac rests 0.1 s on its
  hover area and stays 0.55 s.
- **settings**: ⚙ on the card or right-click → *Island settings*: chips for Hide after, Calls, Pop up on new songs,
  Shortcuts, Show bar, Snooze 1 h / Until tomorrow / Turn off, and *All settings…* (dashboard). The Mac has no Show
  bar chip and adds Open from the screen edge and Opening. Changes apply at once. Done, or 1.5 s after the mouse
  leaves, closes it.
- **width / screen shares** (dashboard only): `island.width` (`normal` 420, `wide` 500, `wider` 580 logical px or
  points) sets the open card's and the settings card's width on both platforms. `island.inShare` (default off) lets
  both islands — media and call — show in screen shares, recordings and screenshots; off keeps them out
  (`WDA_EXCLUDEFROMCAPTURE` on Windows, `NSWindowSharingNone` on the Mac). A card's buttons shrink to fit the row
  (the widest first, their labels cut with …), so an agent's long answers never run off the island.
- **× / swipe**: × on the card, or dragging it ≥ 24 px towards the edge it lives on and letting go, tucks it into the
  bar (it follows the mouse and fades while swiping). It doesn't peek again for that track; the mouse must leave
  before hovering reopens it. On the Mac only a swipe up of 24 points or more tucks it away; a drag in any other
  direction does nothing.

Placement (Windows): the island lives at the top or bottom edge of any display — a drag snaps to the nearer of the
two (and to the centre); default primary display, top-centre. The bar and the card share that spot; the card grows out of
the bar. While a full-screen app, game or presentation runs (`SHQueryUserNotificationState` busy / D3D full screen /
presentation mode; on the Mac: another app's window covers the display, from `CGWindowListCopyWindowInfo` frames only) there is no peek, no bar and no reveal. On the Mac this counts per display ("The Mac Island" below).

Calls (Windows): the call island shows as before. With `callHideAfter`, it folds into a green, softly pulsing bar
at its spot that many seconds after the calls last changed state (a new call, ringing → active, …); the mouse on the
bar or against the top edge unfolds it while the mouse stays. The ended card still shows for 2 s. The media island
stays out of its way (as before). On the Mac calls show in the card ("The Mac Island" below).

Quick use: a click on the art or title opens that device in the dashboard; a middle-click anywhere on the island
plays / pauses; the mouse wheel does nothing. Every button answers within at least 32 px.

Controls (Windows and Mac): ⏮ ⏯ ⏭ show at once as a *pending press* (`pressModel`, `mediaisland.go`): ⏯ sends
`play` or `pause` (what it shows) and flips its icon on the click, ⏮ / ⏭ hold the progress line at 0 until the new
track arrives, and a device's presses go out in order. If the command fails the island snaps back and shows the
error; if nothing confirms it within 2 s (this PC's players) or 6 s (a phone or another PC) it shows the real state.
No spinner. Presses to a phone expire from its inbox after 10 s (PROTOCOL 22.2). Before the Windows parity port the
Windows island sent `play_pause` and showed a dimmed button until the command returned.

Look (with the background *Follows the music*; the other choices in 2f): the card is tinted with the album art's dominant colour (computed once per cover; dark or light with the
system theme, so text stays readable; grey covers stay neutral), with a hairline edge, a soft shadow on Windows, and
the progress line, the playing bar and selected chips in that colour.

Look on the Mac: a solid black card with square top corners and rounded bottom ones (the look's, 8–24 points),
flush with the top of the display; on a display without a notch, the look's dark ink instead of black. The
progress line keeps the art's colour.

Animation: the card grows out of the bar with a spring (≈ 0.4 s, slight overshoot) and its content fades in once
the shape has nearly arrived; closing is quicker (no overshoot). The Mac's motion is in "The Mac Island" below.
"Show animations" off (Windows) / Reduce motion (macOS): no animation.

Mouse position: on Windows, only while the island is a bar (or hidden) with `reveal` on, the island's own window
reads the pointer position about 20 times a second (`GetCursorPos`) to see whether it rests at that edge. The Mac
doesn't read it on a timer: each display's hover area is a small window with a tracking area, which macOS tells
when the pointer enters or leaves. The Mac reads `NSEvent.mouseLocation` once when a hover area appears or moves,
and once when the rest ends, to check the pointer is still there. Nothing is stored or sent; no hooks or event taps
are installed (docs/TRANSPARENCY.md).

### The Mac Island (notch design)

Since the island-smoothness work (`docs/wayfinder/island-smoothness/SPEC.md`). The notch shape, the wings, every
display and the event-driven hover area are Mac only: Windows has no notch and keeps its bar, dragging, 50 ms edge
poll, 200 ms rest and 700 ms stay (SPEC 6: maximised windows keep their tabs at that edge). Ported to Windows: the
opening styles (`island.opening`, `winMotions` in `islanddesign.go`) and the pending press controls (above). Logic in `platform/islandmac.go` and `platform/mediaisland.go` (tested on every OS), drawing
in `mediaisland_darwin.go`, `callisland_darwin.go` and `pill_darwin.go`.

- **Every display.** Each display has the island at its top centre: the notch on a display with one, an invisible
  pill on every other display. Tucked away, the notch is a black shape just inside the real notch, so nothing
  shows; the invisible pill rests as a see-through 120 × 1 point shape. There is no bar and no dragging, and
  `island.bar` and `island.pos` are ignored (`island.pos` stays as it is for Windows).
- **Hover area.** The real notch (from `NSScreen` `auxiliaryTopLeftArea`, `auxiliaryTopRightArea` and
  `safeAreaInsets`), or on a display without one a 180-point-wide area the menu bar's height at the top centre.
  While wings show, they are part of it. It counts in every state: tucked away it starts the rest, peeking it
  holds the peek, open it keeps the card.
- **Opening.** On first contact the notch swells 16 × 4 points and brightens (nothing shows on the invisible
  pill). After a 0.1 s rest the card opens on the display the pointer is on, as a black card that grows out of
  the notch on a spring (Core Animation, at the display's frame rate). Leaving before the rest ends cancels it.
  The card stays 0.55 s after the pointer leaves both the card and the hover area, then folds back in 0.23 s.
  Pointing at the hover area while it folds reopens it at once. While the shape changes size, the content stays
  at its top and each part moves with the side it sits on: the art and the title with the left edge, the controls,
  × and a card's countdown with the right edge, the progress bar and the hairline stretch, and the grab handle
  stays centred. The wings do the same (the art with the left wing, the indicator with the right). `island.opening`
  picks how the card grows and folds: Classic, Swell (the default), Bouncy or Snappy. The settings card keeps its
  1.5 s.
- **One card at a time.** Opening the card on another display closes the first one at once, without the stay.
  Peeks, the compact pill and a waiting card appear on the display the pointer is on.
- **Wings.** Small shapes widen the notch sideways at its own height instead of hanging below the menu bar, each
  wing as wide as what it holds (at least the look's Wings, 48–56 points): the compact pill (the art and a
  playing indicator: 44 points a side, about 252–268 points in all beside a 156-point notch), a waiting card (the
  card's icon and a short word such as "Code": 52 a side) and the timer pill (a time like 1:02:03: 64 a side); a
  folded call keeps about 250 points (a pulsing green dot and the call time). On a display without a notch they
  are a small pill the menu bar's height in the look's ink, only the two wings and a 20-point gap each (about
  136–168 points, no longer a 300-point bar). Clicks on the wings go through to the menu bar. Before 5.0 the
  wings were a fixed 250–300 points whatever the notch, a waiting card stayed as wings until dismissed, and on a
  display without a notch that was a black 300 × 24 bar over the menu bar's centre: the "big bar".
- **Calls in the card.** There is no separate call window. Ringing, answering, active, ended, the
  dial prompt and several calls show in the same 420-point black card, in place of the media card. A ringing call
  shows on every display at once; once answered, declined or folded, it stays on the display it was handled on
  (or the pointer's). `callHideAfter` folds it into wings.
- **Controls.** ⏯ sends `play` or `pause` (what the button shows) and flips the icon on the click; ⏮ and ⏭ dim the
  title and hold the progress line at 0 until the new track arrives. A pending press beats stale readings of the
  same track. If the command fails the island snaps back and shows the error; if nothing confirms it within 2 s
  (this Mac's players) or 6 s (a phone or another PC) it quietly shows the real state. There is no spinner. Presses
  to a phone expire from its inbox after 10 s (PROTOCOL 22.2).
- **Playback changes.** Music's and Spotify's playback notifications update the island at once, and the position
  and artwork are read in-process. The 3 s device poll stays as the safety net for seeks, which post nothing; the
  position is also read once each time the card appears.
- **Progress line.** One Core Animation animation, so it moves every frame. A correction under 1 s glides; a larger
  one jumps. Pause freezes it.
- **Full screen, per display.** On a display covered by a full-screen app, its hover area, peeks and wings are off
  (and a peek due while the pointer is there doesn't show anywhere); calls still show. Other displays carry on. The
  check runs when the active app, the Space or the screens change, with the window list read off the main thread.
- **Clicks.** The window only takes clicks while the pointer is on the open card's shape; everywhere else,
  including the tucked-away notch and the wings, clicks go to the app underneath.
- Needs macOS 14 or later.

## 2b. Shortcuts on the island

Home's shortcut row (the dashboard hands it over: `PUT /api/app/shortcuts`, `homeShortcuts`, at most 12) shows as a
row of round icon buttons under the open card — also on the "Nothing playing" card, so the island is a quick
launcher without music. Up to 6 buttons; with more, the 6th is ⋯ and lists the rest in a menu. Hovering a button
names it and its device next to the row. A click runs the shortcut on this PC's agent (`RunHomeShortcut`: the same
built-ins, scenes and device actions as Home; opening a screen or an app goes through the dashboard window): a
spinner while it runs, then a green ✓ for a moment, or a red ✕ with the error for a few seconds. Shortcuts that
Home asks to hold (destructive: sleep, shut down …) arm on the first click (red, "Click again to run") and run on a
second click within 3 s; any other click, or the mouse leaving the island, disarms them. Picking one from the ⋯
menu runs it at once (the menu is the confirmation). `island.shortcuts` (the *Shortcuts* chip in the island's
settings, or right-click → *Hide shortcuts* / *Show shortcuts*) hides the row; without shortcuts there is no row.
The Mac island has the same row with SF Symbols.
Built-in ids: `find`, `lockall`, `clip`, `focus` (Do Not Disturb for an hour, or end that pause; PROTOCOL 25.3), `privacy`,
and `gaming` (gaming mode on
this PC for 3 hours, or off when it was switched on by hand; PROTOCOL 18.1). `leave` and `leave:<minutes>` (the
Leaving checklist, removed in 5.1) are dropped from a stored list.

## 2c. Cards on the island

Features put short cards on this PC's island (`platform.IslandCard`, server `ShowCard(card, onButton)` /
`HideCard(id)`): a one-time code (`otp`, `Secret`: the code shows only with the mouse on the card), a meeting about
to start (`meeting`, `Ends`: counts down), an alert (`alert`: low battery, left behind), a
finished job (`job`), or anything else (`info`). A new card opens the island like a new song (whatever `popUp` says, since 4.9) and
folds back after `hideAfter` (`Sticky`: after 20 s) and waits there; `Until` removes it by itself. Up to 3 buttons; × dismisses (the
feature hears `""`). The first card shows above the media card; more wait behind it ("+2"). Urgent kinds (otp,
meeting, alert) go first. At most 8.
A `Quiet` card (controls: pausing a meeting or voice commands, PROTOCOL 49.12) never opens the island, waits on it or
tints its bar; it comes after the others and shows when the island is opened (above the media part or the idle text);
a click doesn't take it away.

As built (3.8, Windows + Mac; logic in `platform/mediaisland.go`, tested on every OS): a card is "new" when the first
card's ID, kind or title changes (a meeting turning into "now" re-opens the island; its countdown, text or buttons
changing don't). It peeks for `hideAfter` (6 s with "keep showing"); a `Sticky` one for 20 s
(`islandStickyPeek`; `hideAfter` when that is longer). After its peek every card waits tucked away (Windows tints
the bar, the Mac shows its wings) until × on the island, a swipe, or the card going; hovering a card ends its peek
like a song's, a Sticky one too. No peek over a full-screen app: a card that came then has its peek when that app is
gone. Layout, from the top of the open card: a round icon tinted with the card's accent (`live` green,
`warn` amber, `bad` red, else the island's accent), the title, the text (`Secret`: "••••••" in the title font until
the mouse is on the island), the countdown to `Ends` at the right ("4:59", "1:02:03"; redrawn every second, gone once
`Ends` passed), × with "+N" under it, the buttons under the text (pills ≥ 64 px wide, 30 px high answering within
36 px; `Primary` filled with the accent); a hairline, then the media part — or, with nothing playing, the card alone
(no "Nothing playing"), with the shortcut row under either. While a card waits and nothing plays, the tucked-away
bar takes the card's accent (Windows). On the Mac a waiting card shows as wings beside the notch: its icon in its
colour and a short word ("Code", "Event", "Timer"). Clicks go to `host.Card(cardID, buttonID)` on their own goroutine; the agent updates
the cards. The render test draws card frames 23–30 (`mediaisland_render_windows_test.go`).

## 2d. The timer pill (steady pills since 5.1)

Timers and focus were removed in 5.1, so no timer pill shows any more. The slot stays for steady pills (voice
commands' controls, a meeting, a dictation: PROTOCOL 49): the tucked-away island stays a small pill instead of the
bar (Windows: 112 × 30 px at the island's spot) or the notch (the Mac: wings beside it), on top of everything, while
one is on. It goes before the compact pill and a waiting card, except on the Mac, where a waiting sign-in code,
meeting or alert shows its wings first. None over a full-screen app. Agent: `server/timer_pill.go`
(`platform.SetIslandMini`); phase `phaseMini` in `platform/mediaisland.go`. `island.timerPill` is kept but steady
pills show whatever it says. The render test draws it in frames 36–40.

## 2e. Layouts and the battery ring (4.8, Windows)

Since 5.0 the look's choices (2f) replace these layouts; `layout` is still written for older Orbits, and the
battery ring works in every look. `island.layout` picked how the Windows island looks; behaviour (peeks, cards, calls, the edge, drag and drop, the
timer pill) is the same in all three. Sizes in logical px:

| | tucked away | open | compact pill / timer pill |
|---|---|---|---|
| `minimal` | a 216 × 26 slim bar 8 px from its edge: what plays (round art and title), else a waiting card's icon and title; the battery ring at its right. With nothing of these: the design's small bar, the time (`showTime`) or the ring alone | island.width + 100 wide (520 / 600 / 680), the media part 64 high: art, title / sub / a thin progress line, ⏮ ⏯ ⏭, the ring, ⚙; a card is one 54-high row with its buttons inline at the right when they fit (else a row under it); cards with progress keep their own section | 280 × 32 / 104 × 26 |
| `compact` | a 40 × 26 pill with only the ring (the thin bar when there is no battery to show) | like minimal, at island.width | as minimal |
| `classic` | the 48 × 6 bar | the 84-high card with the shortcut row inside (2, 2b) | 248 × 40 / 112 × 30 |

**Battery ring.** One ring, an arc per device that reports a battery, outer to inner: online phones, this PC (a
laptop), other PCs, then accessories (earbuds, a watch); at most 4, hidden devices left out (agent:
`server/island_idle.go` `islandBatteries`, `platform.SetIslandBatteries`). Each arc is the level on a faint track:
the text colour normally, amber at 30 % or less, red at 15 % or less, green while charging. On the open island the
mouse on the ring names them in the text column (a column per device: name, level, a bolt while charging); the
window title (screen readers) lists them too. `island.batteryRing` off hides it.

**In the taskbar.** With `island.batteryRingAt` `taskbar` the island doesn't draw the ring; Orbithread's tray icon becomes it instead, whether or not the media island is on: the same
arcs, order and tones on a faint track around a small Orbithread dot, the dot and normal arcs in the taskbar's text colour
(white on a dark taskbar, near-black on a light one, from `SystemUsesLightTheme`). The tooltip's first line names the
levels ("Pixel 8 64% · Buds 40% · This PC 81% charging"; names shortened, then left out, to fit the 127-character
tooltip), then Orbithread's usual status when both fit. No device with a battery: the normal Orbithread icon. The icon is drawn
in pure Go (`platform/trayring.go`, anti-aliased) at 16, 20, 24, 32, 40, 48 and 64 px into one `.ico` with PNG
entries — the tray library loads the icon at the large-icon size and the shell halves it, so both sets are native —
and only when what it shows changes: each level to the nearest 5 %, its tone, the taskbar's theme (checked on the
island's refresh, no timer of its own). The tray library writes each icon to `%TEMP%\systray_temp_icon_<md5>`; Orbithread
deletes the previous ring's file when it changes. Agent: `server/media_island.go` → `platform.SetTrayBatteries` →
`tray.SetRing`. `ORBIT_TRAY_PREVIEW=<dir> go test -run TrayRingPreview ./internal/platform` writes previews.

While the dashboard window is open its taskbar button and title bar show the same ring (`WM_SETICON`, small and big
at the window's DPI, drawn by the same code), and Orbithread's own icon again when there is no ring. The ring follows the
island's refresh: at once on start, on every `devices` event while the media island is on, else within 2 s (a phone
that reports later included).

**Quiet by default (4.9, Windows).** The ring is in the taskbar, so the island keeps nothing on screen: `bar` and
`popUp` are off by default. A config written before 4.9 (no `batteryRingAt`) is moved once at start
(`config.migrateRingTaskbar`): `batteryRingAt` `taskbar`, and on Windows `bar` and `popUp` off; storing
`batteryRingAt` keeps it from running again, so turning them back on sticks. The island still comes out for what
happens: every card peeks whatever `popUp` says (an agent's question, a meeting, a delivery, a code), the timer pill
stays (2d), calls show as before, and the screen edge still opens it (`reveal`). Settings → Island has *Show the bar
while tucked away* next to the ring's choice, and *Pop up on new songs*; with the ring in the taskbar and the bar on,
the ring's row offers *Hide the bar* (never switched by itself). The Mac keeps `bar` and `popUp` on.

**Floating shortcuts.** With `island.floatShortcuts` on, the row (2b) leaves the card and floats as its own pill
10 px to the left of the open island, level with its first row (on the right when the screen's edge is too near).
It is drawn into the island's own layered window, so the mouse moving between the two keeps the island open, and
its buttons are hit-tested like the rest. A shortcut's name, "Click again to run" and how a run went show in the
island's text column while it is there. Code: `platform/mediaisland_slim_windows.go`; the render test draws every
frame in each layout (`<layout>-<theme>-<dpi>-<frame>.png`), frames 41–46 for the slim layouts.

## 2f. The island's look (5.0)

The island's look is a few separate choices, on Windows and the Mac. One compose function
(`platform/islanddesign.go`, `composeIsland`) turns them into what both renderers draw, and one layout function
(`playerLayout`) places the player's pieces; the dashboard's previews are drawn from the same data
(`GET /api/island/look`, this PC only: `{choices: {rest, player, shortcutsAt, shortcutStyle, background, outline,
corners: [{id, name, desc, preview}], openings, widths, sampleArt}, default}`), so it hard-codes no geometry.
Behaviour (peeks, cards, calls, the edge, drag and drop, the timer pill) is the same in every look.

| key | values [default] | |
|---|---|---|
| `rest` | `notch`, `pill`, `line`, `hidden` [`notch`] | the shape at rest. Notch: a black tab hanging from the top edge (96 × 8), the open island hangs from it too. Pill: a floating capsule (64 × 10, 8 px from the edge) that shows what plays or a waiting card. Line: a thin short line (48 × 4). Hidden is `bar` off: nothing until there is news (a PUT of `rest: "hidden"` turns `bar` off and keeps the stored shape; any other shape turns it on; `rest` wins when both are sent). On a Mac display with a notch the notch itself is the rest shape |
| `player` | `compact`, `card`, `wide`, `cover` [`card`] | the open island's media part. Compact (56 high): one row, small art, title over artist, ⏮ ⏯ ⏭ at the right, the progress as a ring round ⏯. Card (128): big art at the left, title, artist, a progress line with the times, the controls centred under it. Wide (48, island.width + 100): low and wide, "title · artist" on one line, a thin progress line along the bottom. Cover (104, + 40): the art edge to edge at the left, the rest on its tint, the controls in a row from the left |
| `shortcutStyle` | `icons`, `tiles` [`icons`] | the shortcuts as round buttons, or rounded squares (64 × 52; narrower when six share the row) with their names. Where they are is `shortcuts` (off) and `floatShortcuts` (beside the island, else in it): the settings call these *In the island*, *Beside it* and *Off* |
| `background` | `art`, `dark`, `light`, `system`, `glass` [`art`] | Follows the music (tinted by the album art), Dark, Light, Same as system, See-through (82 %; Cover always takes the art's tint) |
| `outline` | `none`, `thin`, `accent`, `glow` [`thin`] | none, a hairline a shade off the body, a 2 px ring in the accent, a soft glow of the accent |
| `corners` | `round`, `soft`, `square` [`round`] | the open island's corners: 20, 12 or 4 px (the Mac: its bottom ones, 8 to 24 points), and the bar's ends |
| `accent` | `"#rrggbb"` or `""` [`""`] | the accent: `""` is Same as Orbithread (Settings → Appearance's colour, else the album art's). It colours what the accent colours (progress, the bar while something plays, rings, glows), moved towards white or black until it reads at 3:1 on the island and its chip text at 4.5:1 |

`island.width` and `island.opening` (how it opens: `classic`, `swell`, `bouncy`, `snappy`; both islands follow it
since 5.0) are as before. Cards, calls' folded wings, voice and the recording pill take the look's corners,
colours and outline; the incoming call's own island (Windows) is not restyled yet. Text keeps 4.5:1 and icons 3:1
against what is under them in every combination (the render tests check every label, below).

**From the twenty designs.** A config written before these keys (no `rest`) takes the nearest combination of its
`design` (or, before designs, of `layout`) by this table, once, when it loads; `design` and `layout` stay as they
were. Changing a choice writes the nearest old `design` and `layout` back (`notch`, `minimal`, `compact` or
`classic`), so an older Orbithread reading the same config or a synced one draws something close and ignores the new
keys. A PUT with only `design` or `layout` (an older dashboard) puts on the table's look and keeps `bar`. On the Mac
the migrated look rests Hidden (`bar` off): it had nothing there before. New installs get Notch, Card, Follows the
music, Thin line, Round, with `bar` on.

| design | rest | player | background | outline | corners | accent |
|---|---|---|---|---|---|---|
| minimal | pill | wide | art | thin | round | |
| compact | line | compact | art | thin | round | |
| classic | line | card | art | thin | round | |
| notch | notch | wide | dark | none | soft | |
| tab | notch | wide | system | thin | soft | |
| ink | pill | wide | dark | thin | soft | |
| paper | line | card | light | thin | soft | |
| frost | pill | wide | glass | thin | round | |
| outline | line | compact | system | accent | round | |
| halo | pill | wide | dark | glow | round | |
| slate | line | card | dark | thin | soft | |
| ember | pill | wide | dark | thin | round | #f59e0b |
| mint | pill | compact | light | thin | round | #10b981 |
| split | pill | cover | system | thin | soft | |
| underline | line | card | system | none | soft | |
| capsule | pill | wide | art | thin | round | |
| block | line | card | system | thin | square | |
| double | pill | wide | system | thin | round | |
| mono | line | compact | system | thin | round | #71717a |
| neon | pill | wide | dark | accent | round | |

**Windows.** The motion is `island.opening`'s spring: classic 0.38 s / 0.75 damping / 180 ms close, swell 0.30 /
0.70 / 170 ms, bouncy 0.34 / 0.55 / 200 ms, snappy 0.20 / critically damped / 120 ms. `showTime` puts the time in
the bar (as wide as "00:00" in the bar's font plus at least 10 px a side, the shape's text height, the ring beside
it); it changes on the minute, and the Pill showing what plays or a waiting card shows that instead. The Notch keeps
its own black with the time on it. `showDate` puts the date before the time: the order from the long date format
(Region settings) without the year, the weekday and month abbreviated in the user's language (GetDateFormatEx "ddd"
/ "MMM"), the weekday in front when the format has none; the bar is as wide as its widest names, so it never
changes size with the date, and the date changes at midnight. The battery ring and floating shortcuts work in every
player. The island's own settings have a Layout row (Compact, Card, Wide, Cover).

**The Mac.** Beside a real notch the island stays the notch's black (it must look like the notch); the look sets the
card's bottom corners, its width (never wider than `island.width`) and how wide its wings are (2a, The Mac Island).
On a display without a notch the rest shape is the look's: the Notch hangs from the top edge, the Pill and the Line
sit in the middle of the menu bar, in the look's ink (always dark: the content is light); Hidden is the see-through
pill, as before. The open card lays its media part out in the player layout (the same places as Windows); its
progress is a line (Compact's ring is a line under the text) and the Card shows no times. The accent follows
`accent`. Outlines, tiles and the shortcuts beside the island are Windows only for now; the Mac's settings card
has no Layout row (the dashboard sets it).

**"Show the island"** is `island.media`. Off, the media island doesn't show in any look. Calls still show in their
own call island (Windows) or the notch (Mac); meeting reminders come as notifications, agent questions as
their urgent notification; codes (OTP) don't show.

**Dashboard.** Settings → Island: a live preview of the look (at rest and open) with *Try it* (`POST
/api/island/try`, this PC only: a sample card, "Your island", for 8 s; 409 while the island is off or snoozed;
`DELETE` takes it down early), then
three groups, each choice a row of small previews with its name (a radio group: arrows, Home and End move and
pick): *At rest* (Shape, Show the time, Show the date, the battery ring on Windows, How it opens), *Open* (Player,
Shortcuts, Shortcut style, Width) and *Colour* (Accent: Same as Orbithread, the theme's swatches or your own colour;
Background, Outline, Corners).

**Proof.** The Windows render tests run offscreen (`platform.test.exe`): `TestIslandLookLegibility` draws every
player × background × corners at 96 and 144 dpi in both themes (with each rest shape, outline, shortcut place and
style, custom accents and three album covers in turn), a long title and artist, the longest date and the battery
ring, and fails when a label is cut by its box or by the island's edge or corners, or reads below 4.5:1 (icons
3:1); `ORBIT_RENDER_LOOKS=<dir> platform.test.exe -test.run RenderIslandLooks` writes the contact sheets' frames.

## 3. Sync messages (PROTOCOL `Msg`, `to: "*"`, relayed PC ↔ phones, and directly over the phone link)

| type | body | sent when | receivers do |
|---|---|---|---|
| `sync_settings` | `{media:bool, dnd:bool, at}` | a sync flag changed by the user | store flags (newest `at` wins), update UI |
| `media_sync` | `{device, app?, title?, at}` | **local, user-initiated** play-start on `device` while `sync.media` is on | pause own local media if it is playing and started before `at` |
| `dnd_sync` | `{on:bool, device, at}` | **local, user-initiated** DND change while `sync.dnd` is on | set own DND to `on` if different |

Rules (both sides must implement them identically):
- **Echo suppression**: a change that a device makes *because of* a sync message is remembered for 5 s
  (`appliedFromSync`) and never re-broadcast. Only play-*starts* trigger `media_sync`; pauses never do.
- **Ordering**: newest `at` wins (clock skew tolerance 2 s; PCs clamp `at` like other msgs). A device ignores
  `media_sync` whose `at` is older than its own latest play-start.
- **Orbithread's own sounds are not media**: ring tones and find tones never trigger sync.
- **Calls**: while a call is active, media sync pauses but never auto-resumes anything.
- Permissions: `media_sync` → media; `dnd_sync` / `sync_settings` → notify-free "control" level (map to the media
  permission in `msgPerm`) so "control" trust devices participate. **Turning DND sync on** (a `sync_settings` with
  `dnd:true` while it is off here) and a `dnd_set` with `on:true` also need the notify permission ("full" trust)
  of the sender — and of the PC that relayed it (`relayedBy`, PROTOCOL 19.3): they quiet this PC's toasts. Without
  it the rest of the message applies and DND sync stays off.
- Security toasts (blocked failed attempts, a new pairing, screen sharing started) always show, whatever DND sync,
  following another device's DND or Do Not Disturb (PROTOCOL 25.3) would quiet.
- Dedupe: the same message may arrive via PC relay and phone link — dedupe by message id (existing `seen` set).

As built (agent, `server/sync.go`):
- Bodies are `model.SyncSettingsBody`, `MediaSyncBody`, `DNDSyncBody`; `at` missing = the message `time`. Received
  `at` is clamped to ±5 min like every message and to **at most now + 2 s** (the skew tolerance).
- `sync_settings` applies when its `at` is strictly newer than the stored `sync.at`; it is relayed (phones' inboxes,
  other PCs) but never re-sent by the receiver.
- `media_sync` with `device` = this PC is ignored; otherwise the PC pauses its Windows media if playing and its own
  latest play-start is not newer than `at` (a play-start from before Orbithread looked counts as oldest). It also drops a
  call's pending "resume media after the call". `media_sync` waits in a phone's inbox for 2 min only (like `ring`).
- Play-start detection: while `sync.media` is on the PC reads its media session every second (through the 2 s
  cache); a paused/stopped/none → playing transition is a play-start. The first reading after switching on is a
  baseline. Not sent: within 5 s of a media command Orbithread issued on this PC (`POST /api/media`, the play/pause /
  next / previous / pause_media actions, a call pausing or resuming media) or of a pause it applied from
  `media_sync`, and while a call is in progress (answered/placed, not ringing).
- PCs never send `media_sync` for a phone: a phone's report going to `playing` is only shown. Phones send their own.
- DND: read every 3 s; the first reading is a baseline; a change within 5 s of one Orbithread applied from `dnd_sync` is
  not sent. `dnd_sync` older than the newest DND change this PC has seen (local or received) is ignored.

Extra message (dashboard DND switch for one device): `dnd_set` `{on:bool}`, `to` = that device id, permission media.
Sent by `POST /api/devices/{id}/dnd {"on":bool}` (local session) to a paired phone whose `dndSettable` is true;
`409` for this PC when Windows can't switch it. The phone switches its DND (with access) — a user's request, so with
`sync.dnd` on it then sends `dnd_sync` as for any local change.

## 4. Do Not Disturb per platform

- **Android**: `NotificationManager.setInterruptionFilter(PRIORITY / ALL)` — needs DND access (already requested
  by the phone-link control switch); listen with `ACTION_INTERRUPTION_FILTER_CHANGED`. Without access: show
  "Allow Do Not Disturb access to sync" in settings, never fail silently.
- **Windows**: read the state with documented APIs where possible (`SHQueryUserNotificationState` → QUNS_QUIET_TIME,
  or the Focus/DND state the shell exposes); set it with the most transparent available method — document the
  exact mechanism (registry value / API) in docs/TRANSPARENCY.md. If Windows offers no safe way to *set* DND on a
  given build, the PC still *sends* its DND changes and, on receive, only suppresses Orbithread's own toasts + shows
  "Phone is in Do Not Disturb" — say so in the settings row instead of pretending.
- Dashboard + phone show each device's DND state (`dnd` on the Device, V3-API).

As built: flat fields on `Status`, phone `Report` (also phone-link phones, same `POST /api/report`) and `Device`:
`"dnd": bool` (absent = unknown), `"dndSettable"?: true`, `"dndFollowing"?: "<device name>"`. `dndSettable` = Orbithread
can switch it there → `caps` gets `"dnd"` (phones: send it while DND access is granted; Android currently sends only
`dnd`, so phones show their state without a dashboard switch). `dndFollowing` (PCs only): this PC can't switch
Windows' DND and keeps Orbithread's own toasts quiet because that device is in DND (`dnd` is then true). Times (`at`,
`time`) may carry fractions of a second (RFC 3339 with milliseconds, as Android sends).

**Windows, as built** (`platform/dnd_windows.go`): Microsoft documents no API for the Do not disturb toggle. Orbithread
uses the shell's own out-of-process `QuietHoursSettings` COM server (CLSID `f53321fa-34f8-4b7f-b9a3-361877cb94cf`,
interface `IQuietHoursSettings` `6bff4732-81ec-4ffb-ae67-b6c1bc29631f`, undocumented) — what Settings and the
notification centre's bell call. Read: `UserSelectedProfile` other than `Microsoft.QuietHoursProfile.Unrestricted`,
or `SHQueryUserNotificationState` = `QUNS_QUIET_TIME` (documented; automatic rules). Set: `UserSelectedProfile` =
`.PriorityOnly` (on) / `.Unrestricted` (off), read back to confirm. Publishing the WNF state
`WNF_SHEL_QUIETHOURS_ACTIVE_PROFILE_CHANGED` is ignored by Windows 11's shell (tested on 26300) and the CloudStore
blob doesn't apply live, so neither is used to switch. Where that server is missing, Orbithread falls back to Windows
11's documented `Windows.UI.Shell.FocusSessionManager` (22H2+): on = start a focus session (DND comes on with it
when Settings → System → Focus → *Turn on do not disturb* is on, the default; Orbithread checks it did and ends the
session again if not), off = end it (an error when DND is on for another reason). Reading then also counts a
running focus session, and without the COM server it uses the shell's *active* profile read from that WNF state
(`NtQueryWnfStateData`, read only; it counts automatic rules such as gaming or a full-screen app, so it isn't used
while the COM profile reads). The COM route is checked on Windows 11 26H2 (build 26300), where it still drives the
Do not disturb toggle. Probe a machine with `ORBIT_PROBE=1 … -test.run TestDNDProbe -test.v`. `settable` = a
route answered (a failure is retried after a minute, since Orbithread may start before the shell). Where neither is
there: no `"dnd"` cap; on a received `dnd_sync` the PC
follows by silencing Orbithread's own toasts and shows "Do Not Disturb · following <device>"; the Settings row says
"Windows can't switch Do Not Disturb automatically on this PC".
