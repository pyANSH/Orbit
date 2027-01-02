# The Windows glass shell

Orbithread can take the place of the Windows taskbar, the notification centre and the quick actions with a glass
shell of its own: Settings → **Glass shell** (Windows only). It is **off** until you choose a style.

Explorer keeps running underneath. The shell hides its taskbar, it doesn't replace the program: Win+E, Win+D, Win+L,
Win+arrow, Win+Shift+S and every other Windows shortcut keep working. With *Use the Win key and Alt+Tab* on, as it is until you turn it off, the shell takes a
few of them for itself ([The Win key](#the-win-key)).

## Styles

| Style | Its notch: what stays of it beside your windows | Comes in, and opens |
|---|---|---|
| **Off** | Windows' taskbar, and [the island](SYNC.md) as it is without the shell | |
| **A Float** (the default when the shell is turned on without naming one) | A notch at the middle of the bottom edge | A search capsule, the dock and a status capsule float at the bottom. The launcher grows out of the search capsule, notifications and quick actions out of the status capsule. Pointing at an app shows its name and previews of its windows above it |
| **B Bar and island** | A notch at the middle of the top edge | Three tabs that hang from the top edge: the Start button with your apps at the left, the island in the middle, the status icons with the clock and the bell at the right. The Start button opens the launcher, the status the quick actions, the island opens itself. Pointing at an app shows its name and previews of its windows under the tab. Between the tabs the windows' title bars stay visible and take clicks |
| **C Rail and sidecar** | A notch at the middle of the left edge | Apps on a rail at the left edge, with previews of their windows. The sidecar, also from the right edge alone, has the clock, devices, music, switches and notifications |
| **D Nothing, then the hub** | A small bright handle, the bead | The bead, the bottom edge or the Win key opens one hub with the open windows, pinned apps, switches and notifications |

**No style takes room from the windows.** A maximised window reaches all four edges, and the shell comes in over it.

While no window is in its place the whole style stands there (*When there is room*, the default; [other ways to rest](#when-you-are-not-using-it)). Beside
a window it is its notch.

The pointer that stays on the notch for a moment brings the style in: 0.08 seconds in A and C, 0.15 in B, where the title bars and browser tabs are near.
A tap on the notch does it at once, in B after 0.15 seconds: the window below gets the tap, and B's island comes to the same place. The bare edge beside the notch does it too, after 0.15 seconds in which the pointer moves
no more than 6 px along the edge (in B not at the right end of the edge, where a maximised window has its buttons). Moving further starts the wait again, so passing over the
notch or along the edge opens nothing. The shortcut brings the style in too and, with *Use the Win key and Alt+Tab* on, the Win key,
which opens the launcher with it. It goes back 0.4 seconds after the pointer has left it, 0.7 seconds while the pointer is no more than 24 px
beyond it, as after a slip, and 3 seconds after the shortcut when the pointer doesn't come. While a panel is open or a slider is held it stays.

In B the tabs lie on the screen's first row of pixels at every scale, with no gap and with square corners there. The island is as narrow as the date
when nothing plays. Apps that don't fit in the left tab are behind *+n* at its end, never the one in front. On a narrow screen the island gives way first.

Where another screen begins behind the notch's edge, no wait is shorter than 0.09 seconds, so that a pointer on its way to that
screen brings nothing. In A the pointer has 1.3 seconds from one of the three parts to the next. A sidecar that came from the
right edge alone goes with the pointer and leaves the keyboard where it is; a click in it keeps it open.

Once the style has come in and stood for 0.2 seconds, the few rows between it and the edge are its own (in B, whose tabs touch the edge, the two corners beside them): a click there, or in a corner near
its end, is one on what is next to it. The wheel still goes to the window below. *Always shown* and *Small* never take those rows.

In D the pointer opens the hub when it stays on the bead, or at the bottom edge, for a moment. As at every notch and edge,
clicks and the wheel there still reach the window below, until a style has come in and stood for a moment. A click on the bead just after the hub came, before the pointer has
left the bead, doesn't close it again. When the hub closes under a pointer on the bead, a click opens it once more, or the
pointer leaves and comes back.

### When you are not using it

What stays on the screen is your choice (`glassShell.rest`). It floats over the windows and takes no room from them.

| Setting | A, B and C | D |
|---|---|---|
| **When there is room** (`clear`, the default, recommended) | All of the style, in full size, while no window is where it stands. Else the notch | The bead |
| **A notch** (`notch`) | The notch, also on an empty desktop | The bead |
| **Small** (`small`) | A small form, about half the size. Its icons, bell and island take clicks as they are | The bead |
| **Always shown** (`always`) | All of the style, in full size | The bead |
| **Nothing** (`none`) | Nothing. The place where the notch would be brings the style in after a moment, and so do the shortcut and the Win key | Nothing. The bottom edge, the shortcut and the Win key open the hub |

With *When there is room* the style makes way 0.12 seconds after a window has come into its place, and comes back when the place was free for 0.5 seconds
without a break, so it doesn't flicker while you move windows. When the pointer is on the style as the window comes, the style stays until the
pointer has left it: a second click on an app in the dock reaches the dock, not the window the first one opened.

The default is for who hasn't chosen yet. What you chose stays, and so does *A notch* where it was saved, as every version before this one did.
If you have the notch and want the dock on an empty desktop, pick *When there is room* in Settings → Glass shell.

The small form of A is capsules 32 high: the search icon, the dock with icons of 24, the time and the bell with its count. B has
the same three tabs, 24 high: the round button with the app in front, the island and the time with the bell. C is a rail 40
wide. The pointer on it makes the style grow around the pointer, so what you point at stays under it, and 0.4 seconds after the
pointer has left, with no panel open, it is small again. A dock or rail that has hardly any room left spreads its small icons
further apart. In B, *Always shown* and *Small* leave the buttons of a maximised window free: the right tab ends 150 px before the corner (on screens at least 1200 wide).

All of them show running and pinned apps, Windows' and Orbithread's notifications (phones, AI agents and their
questions, with answers), what plays on any of your devices, brightness, volume, Wi-Fi, Bluetooth, Focus and Coding
mode. A switch this PC doesn't have says so.

In style B the island's cards show in the middle tab, and the separate island window stays away with its bar, its
peeks and its screen edge. The meeting you are being listened to or recorded in always shows there before music does.
While B is at rest, its black notch is green when something is live (a meeting is listened to or recorded, an agent works) and blue
when a card waits for an answer. In every other style the island is what it is without the shell. The call island is never changed.

## The Win key

Only with *Use the Win key and Alt+Tab* on, and the same in every style. Every other combination goes to Windows untouched.

| Keys | |
|---|---|
| **Win** alone | The launcher, in D the hub |
| **Win+A** | The quick actions, and closed again |
| **Win+N** | The notifications with the calendar: a panel of their own in A and D, the island in B, the sidecar in C |
| **Win+Tab** | The overview: the hub with all open windows, over a dimmed screen |
| **Win+1** to **9**, **0** | The first ten apps of the dock, in its order. Not running: it starts. One window: it comes to the front, or is minimised when it is there already. Several: the one you used last comes to the front. When one of them is there already, the one you haven't used for longest, so pressing again goes through them |
| **Shift+Win+number** | Another window of that app |
| **Win held** for a third of a second | The dock, in B the tabs, with the numbers on the icons, in every style. Letting go opens nothing then |
| **Alt+Tab** | In D, through the windows in the hub |

One of quick actions, notifications, sidecar and overview is open at a time. While a full-screen app is in front all keys are Windows' own.

## Quick actions and their pages

The switches: Wi-Fi, Bluetooth, Focus, Coding mode, airplane mode, night light, energy saver, mobile hotspot, project, cast, accessibility,
screenshot, microphone and lock. A tile that this PC can't do is dimmed and says why when you point at it. The screenshot begins when the
shell's panels have left the screen.

The panel is nearly solid: what is behind it can't be read through it. The four large tiles (with their state in words) and the round switches under them stay dark, and only the
circle of the icon is blue while something is on. Brightness and volume have their value as a number beside them, and a muted volume says *Muted*.

The arrow in the Wi-Fi and the Bluetooth tile and the one beside the volume open a page in place of the switches. A list is read only while its page is open.

| Page | Here | In Windows' own page, one click away |
|---|---|---|
| Wi-Fi | The networks in range with strength and lock. Connect to one Windows knows, disconnect | A new network, and every password: the shell never handles one |
| Bluetooth | Paired devices, whether they are connected, their battery | Connecting, pairing, removing |
| Sound | The outputs, and which is used | Volume per app |

These open Windows' own page or menu, and their tiles say so: airplane mode, night light, energy saver, project, cast, accessibility. So does the
hotspot in the Microsoft Store version, and Wi-Fi or Bluetooth when Windows doesn't let Orbithread switch them.

The time over the notifications unfolds a calendar month.

A click that fails says why in one line for a few seconds.

## Icons of other programs

The arrow beside the status icons opens a panel with the icons other programs have in Windows' notification area (Tailscale, Discord, Steam): the bare icons, five in a row, in
a panel that is only as large as they need. Point at one for its name. A click and a right click go to the program where Windows lets them: that is for the icons that stand on the taskbar itself.
Those behind Windows' own arrow can only be clicked there, so the shell shows the Windows taskbar for them.

**Windows taskbar** under the line in that panel shows the real one, on a click or when the pointer rests on the button. It stays while the pointer is on
the button, on its way, or on the taskbar and its menus, and is hidden again 0.7 seconds later. What of the shell would lie over it
steps aside. The taskbar's own setting isn't changed for that.

## Clicks on an app, and the wheel

A click on an app in the dock, tab or rail does what [Win+number](#the-win-key) does: it starts the app, or brings back the window you used last. While the app is in front, each
click goes on to its next window, and an app with one window is minimised.

- **Pointing at an app** in A, B and C for 0.26 seconds shows its name, and with windows open their titles and previews (in A and B a single one is as wide as the panel). A click on one brings that window. The
  panel doesn't come while another one is open, in the small form or in D, whose hub has the previews.
- **Middle click**: on an app a new window of it, on the preview of a window it closes that window. Elsewhere it does nothing.
- **The wheel** over the status (A's capsule, B's right tab, the lower end of C's rail) changes the volume by 4 % a notch and says the new value. Scrolling
  down while the sound is muted leaves it muted. Lists and sliders scroll as always.

## Right click

- On an app (dock, rail, launcher, hub): *New window*, *Close window* or *Close all windows*, and *Show Windows taskbar*. Pinning and unpinning is
  done there: Windows lets no other program do it.
- On another program's icon: that program's own menu, where Windows allows it.
- Elsewhere: *Show Windows taskbar*, *Hide*, *Settings*.

*Show Windows taskbar* is there while the shell hides the taskbar. It is a switch: the taskbar stays, ticked in the menu, also when other
settings of the shell change, and the shell makes room for it. Choose it again to hide the taskbar.

An app whose window asks for attention has a long warm mark on its icon, without a number, and the notch, the bead and B's round button have a warm end or dot,
not while Focus is on.

## Settings

| Setting | Default | |
|---|---|---|
| Style | Off | Applies at once |
| When you are not using it | When there is room | When there is room, A notch, Small, Always shown or Nothing (above). A saved choice stays. Applies at once |
| Hide the Windows taskbar | On | Only while the shell is on |
| Lighter glass | Off | A dark tint without the blur, and no light under the pointer. For a slow PC, or on battery. Applies at once |
| Use the Win key and Alt+Tab | On | [The Win key](#the-win-key) above, and in D Alt+Tab switches windows in the hub, the last used first. Orbithread reads the keyboard for this while it is on (below) |

**Ctrl+Alt+Shift+H** brings the shell in from its notch, pressed again it hides all of it, the notch too, and then brings it back. When another app has that shortcut the settings say so and
the rest works. The shell also hides while a full-screen app is in front and comes back after it; the shortcut brings it
over the app. A right click on the shell has *Show Windows taskbar*, *Hide* and *Settings* (on an app it has [others](#right-click)). *Hide* always hides it, whatever shows.

The settings are in `config.json` as `glassShell` and in the settings file as `glassShell.style`,
`glassShell.rest`, `glassShell.hideTaskbar`, `glassShell.light` and `glassShell.takeKeys`. A settings file can turn `takeKeys` off, never on again. Other devices
can't change any of them. The API is [PROTOCOL 70](PROTOCOL.md).

Under them is how soon the shell opens on this PC, and which glass is in use. When it is slow the line says what takes the time,
and *Copy details* copies the shell's record of its own speed (below).

## How the taskbar is hidden, and how it comes back

1. What the taskbar was set to (hide by itself or not) is written to `glass-taskbar.json` in Orbithread's data folder
   (`%LOCALAPPDATA%\Orbit`), before anything is changed.
2. The taskbar is set to hide by itself, so that Windows gives its strip of the screen back, and its windows are
   hidden on every monitor. When Explorer restarts or shows them again, they are hidden again. The shell looks again for 3 seconds after
   each hide, and every minute, in case Explorer did it late or didn't tell.
3. Turning the shell off, quitting Orbithread, an update, uninstalling and signing out show the taskbar, put its
   setting back and delete the file.

When Explorer doesn't take the taskbar back, the file stays and the next start of Orbithread tries again. While it runs,
the shell says so on the screen, and after it was turned off the settings say so.

When Orbithread is killed, or the PC loses power, the file is still there. The first thing Orbithread does at its next
start is to put the taskbar back from it, whatever the style is set to. In the direct download nothing does that before
the next start: until then the taskbar stays hidden. Without Orbithread, turn *Automatically hide the taskbar* off in Windows' settings
(Win+I → Personalisation → Taskbar) and restart *Windows Explorer* in Task Manager.

**The Microsoft Store version** is removed by Windows, which ends Orbithread and deletes its data, that file too, and there
is no next start. So it posts a guard before it hides the taskbar: `OrbitGuard.exe`, a small program that only waits. When
Orbithread ends without having put the taskbar back (an uninstall, a crash, *End task*), the guard does it within a moment,
deletes that file and ends. When Orbithread did it itself, the guard ends without doing anything. Windows ends every program in the
package's folder with the package, so the guard runs from a copy in the data folder (`glass-guard-….exe`). When it can't
start, because a security program blocks it for example, the taskbar isn't hidden and the settings say why. An Orbithread
that hangs is ended by Windows only after a minute or two, and the taskbar comes back then.

In the demo, with `--dry-run` and `--headless` the shell never starts and the taskbar is never touched.

## What it reads

- **Notifications**: Windows asks once whether Orbithread may read them. When it may not, the shell says so and shows
  Orbithread's own. Their text stays in memory. It is never written or logged. While privacy mode is on (it can turn itself
  on while you share the screen), the shell shows none, neither Windows' nor Orbithread's.
- **Networks, Bluetooth devices, sound outputs and other programs' icons**: only while their page or panel is open. Their names are shown there
  and never written or logged. In privacy mode the lists of networks and Bluetooth devices are empty, their switches say
  only *Connected*, the sound outputs are numbered and the icons have no names.
- **The keyboard**: a hook exists only while *Use the Win key and Alt+Tab* and the shell are on. It takes Win pressed
  alone, Win+A, Win+N, Win+Tab, Win+number with and without Shift, and in style D Alt+Tab. All other keys pass on unchanged, none is kept. Windows can
  drop a hook without saying so. It is installed again when the PC wakes up or is unlocked, and when it hears no key though there is input.

- **A click while the shell waits**: where the pointer has to stay for a moment (an edge, the bead, a notch) a click
  means the window below, and the shell stays away. For that moment alone, a quarter of a second at most, from the start again while the pointer moves along the edge and once more after a click, it asks
  Windows every 10 ms whether a mouse button is down (`GetAsyncKeyState`), nothing else. There is no mouse hook. A tap shorter than that can be
  missed; then the shell comes over the window that was clicked, which has the click all the same.

[TRANSPARENCY.md](TRANSPARENCY.md) has these in its table.

## Limits

- Windows 10 version 1903 or later, and the x64 Orbithread.
- The shell is on the main display only. The Windows taskbar is hidden on all of them.
- Of other programs' icons, only those that Windows says are there show in the shell, so the panel may have fewer than the real taskbar. Only those on the taskbar itself can be clicked from the shell. The others need the real taskbar
  ([above](#icons-of-other-programs)). They can't be moved or hidden from here. Windows 10 doesn't say which icons there are: its panel
  has only *Windows taskbar*.
- The open island of B may lie over the last apps of the left tab, never over the Start button or the status. Apps there don't rise under the pointer: they would be
  cut at the edge.
- Not in the shell: virtual desktops, jump lists, dropping files on an app, progress on an app's icon, the input language, snoozing a
  notification. Windows' own shortcuts for them (Win+Ctrl+D, Win+Space, Win+Alt+number) keep working.
- Windows' own notification banners still appear at their corner.
- The Microsoft Store version can't show Windows' notifications: Windows gives them only to a package that declares the
  `userNotificationListener` capability, and this one doesn't. No Windows setting changes that. Phone and agent
  notifications come as always, and Windows' own stay in its notification centre: Win+N, or with *Use the Win key and Alt+Tab*
  on, the clock of the real taskbar.
- Airplane mode, night light, energy saver, project, cast and accessibility open Windows' own page or menu: there is no supported way to switch them.
- *Ask an agent* opens quick search with the words typed in the shell. While Orbithread is locked, or where quick search has no
  window of its own (no WebView2), it opens without them.
- While the graphics card is too slow, or too busy with something else, to draw the blur behind the glass, the glass is a dark tint
  without it. Every opening is judged by the display's own pace: when three of the last five stuttered (a quarter of the frames
  missing, or 25 ms without one), the glass becomes the tint, as soon as nobody uses the shell. After 2 minutes the blur is tried
  again, and twice as late each time it is no better, a day at most. `glass-look.json` in Orbithread's data folder remembers it for
  that screen. *Lighter glass* in the settings chooses the tint for good.
- With Windows' animation effects off, panels only fade. With its transparency effects off, or high contrast on, the
  glass is a solid colour.

## When the screen changes

Everything is laid out for one size and scale. When the main screen becomes another one (a monitor wakes later than the one beside it, a game
changes the resolution) the shell notices at once, hides, and is made again: nothing made for the last screen shows or opens. What you ask for in
that moment comes right after. Keys, shortcuts and letters that arrive while the shell is made again, also after the PC
woke up, are kept in order and acted on when it stands. With *Use the Win key and Alt+Tab* on, what you type after
the Win key goes to the launcher (in D the hub) once the shell has the keyboard. It asks Windows for it right after the first frame of the panel. Letters typed in
the few dozen milliseconds before that, or longer on a busy PC, still go to the program in front: the shell doesn't hold back or replay any key but those [above](#the-win-key). A panel that only the pointer held open
closes when the pointer has left meanwhile. Windows also moves windows by itself when a screen goes, and not back, so each part is checked for its place
before it opens (`geometry.go`, `TestStaleGeometry`).

## How it moves

Everything is quick, with one small bounce when something opens and none when it goes. The numbers are in one place,
`agent/internal/glass/core/motion.go`, and its test holds them to these limits (settled is within 1 %):

| | Settled within | Too far by |
|---|---|---|
| A panel opens, a style comes in | 0.4 s | 3 to 8 % |
| Small things: a lifted icon, a press, a switch | 0.3 s | 3 to 8 % |
| Closing, also the island that becomes its pill again | 0.25 s | nothing |

- The compositor takes a spring's `Period` as the time of one radian, not of one swing as its documentation has it
  (`springPeriod`). `TestSpringCurve` compares the screen with `core.Spring`.
- Panels are made ahead, in small steps while nothing else happens, and kept when they close. Nothing waits for letters or
  pictures: what isn't drawn in 10 ms comes a moment later, into a panel that moves already. What the pointer can reach first is made
  first, and the shape of the window that takes the pointer is cut out ahead too: that alone took as long as the rest.
- The first frame shows something: a fade starts at a quarter (`FadeHead`), and what comes over the screen's edge sets off a third of its size from its place.
- What sinks gives up the pointer only when what comes in its place has it: a click while the small form grows is never lost between the two.
  Each update ends with a look at all of these windows (`settleInputs`): what stands takes the pointer, whatever hid or moved its window.
  Clicks that wait already for a window that grows or is replaced are handed to the one in its place, in their order.
- Windows draws the previews of windows itself, over the glass, so they can't grow with a panel. The app's icon does, and the
  preview fades in over it when no part of the panel is more than 3 px off its place any more, or has faded in where animation effects are off.
  On a PC too slow for a fade each comes at once. The record has under `previews` when they were made, asked for and there.
  It goes before the panel does. A preview fills its tile: what doesn't fit is cut off, at the bottom or at both sides. Windows can't round
  it, so a thin frame of the tile stays around it.
- Every piece of glass costs the graphics card a blur of the desktop and a large shadow. So their number doesn't grow with your lists:
  all notifications stand on one glass, as cells (`TestGlassDoesNotGrow`).
- Text and icons are drawn in software. On the graphics card they were no faster and took 50 MB more.

- The shell shows itself when it can answer: when Windows has said once what is in the panels (at the latest after 2 s, until then its
  own taskbar is there) and the panels are made (at the latest after 0.4 s). That also goes for making everything again after the PC woke up.
  A panel that opened before would grow and jump while its contents come in.
- The keyboard is taken, and given back, 16 ms after the panel began to move: Windows needs longer for that than for the first frame. A panel that takes text and was
  opened by a key has you typing already, so there it is 1 ms. When Windows refuses, the shell tries once more some 30 ms later. An action
  that closes the panel starts after that: it may minimize the window that gets the keyboard back.
- Timers are the shell's own (`alarm_windows.go`): Windows' come up to 16 ms late.
- What the PC or the agent reports without a difference makes no frame.

## Its record of its own speed

The running shell notes how fast it is, always (`agent/internal/glass/core/record.go`). It has no timer for that and does nothing at
rest.

- For each thing you do with it (the style comes in or goes, a panel opens or closes, another style, a click's action): the time from
  the input to the first frame that shows it, until the frame in which it stands, and until all in it is drawn, how many of the display's
  frames Windows left out meanwhile, and the longest time between two. The moment the pointer has to stay at an edge is noted apart.
  What you close while it still moves, or what doesn't stand after 3 seconds, is noted as unfinished: over the budget it counts as at
  least that long, below it says nothing. A thing the screen showed no picture of at all is kept the same way. The last 200 are kept.
- A closing panel stands when it is clear. It goes on getting smaller for some 40 ms, but Windows draws nothing of that and no frame of it
  is missing (`TestClosedIsClear`). `longestFrameAtMs` says when the longest time without a frame began.
- The frames are the pictures that the shell's own screen got, by the statistics Windows' compositor keeps for each screen
  (`frames_windows.go`, Windows 11; `framesBy` is `screen`). So a desktop that stands still while the display goes on counts as missing
  frames, and a second screen with another refresh rate changes nothing. Older Windows doesn't say that. There (`pace`) only the time
  between two returns of `DwmFlush` is judged: it shows a compositor that is late, not a frame in which nothing was drawn. With a slower
  screen beside the shell's, the shell first looks once, after an opening stands, whose time that is (`countsEveryMs`), and judges no
  opening by its frames until then, or when it is the other screen's. `-check frames` measures by `DwmFlush` too.
- Nothing is kept while the PC is locked: what is drawn then is the lock screen.
- The 20 longest stops of its thread over 16 ms, with what it was busy with, and how much of it was work.
- How long reading what to show took, and how often something said that it changed.
- The PC: processor, graphics, screen, scale, power, Windows' effects, which glass and why.

It is in `GET /api/app/glass/perf`, behind *Copy details*, and in `glass-perf.json` in Orbithread's data folder, written at most once a
minute while you use the shell, and when it ends. When the slowest twentieth of the openings is over a budget, or more than a twentieth
stutter, `orbit.log` gets one line, at most one an hour. One such opening alone is a bad moment and never makes the PC a slow one. Only openings with the glass and the style of now are judged.
**No window title, app name, notification or file name is in any of them, and nothing of it leaves the PC.**

## Budgets

Windows' compositor draws and animates. Orbithread only tells it what changed, so nothing runs at rest. Each style has to
stay within these (`agent/internal/glass/core/perf.go`):

| | At most |
|---|---|
| CPU at rest, over 20 s | 0.5 % of one core |
| Private memory of the shell's process | 80 MB |
| Time between two frames while panels move, 95th percentile | 16.7 ms |
| Frames of the display that are missing while panels move | 25 % |
| Between two frames of an opening (on a display under 100 Hz: two and a half of its frames). For the running shell's record | 25 ms |
| Frames missing while a panel closes, on a PC that isn't slowed down and whose graphics card has nothing else to do (`TestPace`, `installed-slow.sh` with `plain`) | 2 %, and at most two frames' time between two |
| CPU while they move | 10 % of one core |
| The keyboard hook's decision, 99th percentile | 1 ms |
| From the input to the first frame that shows a panel, 95th percentile, and the first time after the start | 50 ms |
| From the input until the panel stands still, 95th percentile | 450 ms |
| D: from the pointer on the bead until the hub stands with its previews (`TestHubWholeInTime`, `TestInstalled`) | 500 ms |

`agent/cmd/orbit-shell` checks them. It is a development program, never packaged, that runs the real shell with made-up
content and without your settings:

```sh
# from agent/, on Windows or in WSL
GOOS=windows CGO_ENABLED=0 go build -o orbit-shell.exe ./cmd/orbit-shell
GOOS=windows CGO_ENABLED=0 go build -ldflags "-H windowsgui" -o OrbitGuard.exe ./cmd/orbit-guard   # for -check uninstall
orbit-shell.exe -style float              # look at a style until Ctrl+C
orbit-shell.exe -check styles             # what shows at rest, panels, pages, the Win key's combinations and numbers, the menu on an app, B's tabs flush
                                          # at the top with nothing between them, the look at the real taskbar, hiding, windows keep the whole screen, nothing left behind
orbit-shell.exe -check taskbar            # hides and restores the real taskbar, also after a kill: as this PC has it, and always shown
orbit-shell.exe -check uninstall -guard OrbitGuard.exe  # kills and removes a package with the shell on (Developer Mode; 2 minutes)
orbit-shell.exe -check idle               # CPU, memory and handles at rest
orbit-shell.exe -check frames             # how soon a click shows, and rests; frame times and CPU while panels open and close
orbit-shell.exe -check frames -slow       # the same with the shell slowed down to a quarter
orbit-shell.exe -shot DIR                 # pictures of every style, at rest, open, each further panel, and small, over the mockups' wallpaper
orbit-shell.exe -tour DIR                 # a film of every style: JPEG frames named by their milliseconds
```

Add `-style NAME -only` for one style, and `-rest small`, `always`, `none` or `clear` for the other ways to rest (the default is
`notch`): `styles`, `idle`, `frames` and `-shot` run with it. `taskbar` sets the taskbar to always shown for its second half and puts
this PC's own setting back at the end, however it ends. If it is killed, the next run of `orbit-shell` does that. Each check prints a JSON line per style with the numbers and the budgets, and
exits with 1 when one is over or couldn't be tested. `frames`, `-shot` and `-tour` need an unlocked screen that is on, and so
do the full-screen part of `styles`, its look at the taskbar and at the edges of B's tabs: on a locked PC they fail and say why. `idle` and `frames` also fail when the shell isn't
on the screen, behind a full-screen app for example. `styles` covers the screen for a second or two for each style. How soon a panel shows and rests is read from the screen itself, over a still picture. Where Direct3D has no graphics card at all, as on most
virtual machines, `frames` compares how evenly and how soon the frames come with a plain window there instead, measured before and after the shell, and says so (`relative`). `-slow` stops
the shell's process for 3 of every 4 ms. It says how a slow processor does. Windows' compositor and the graphics card run at
full speed, so it says nothing about a weak graphics card. The numbers are of the shell with made-up content, for `frames` as much as
a PC in use has: 26 notifications, 12 windows and 12 pinned apps. In
Orbithread it shares the process with everything else the agent does. For that there is `cmd/orbit-shell/installed-slow.sh`: the installed
Orbithread with your own apps and notifications, as on a weak laptop on battery (Windows' efficiency mode, a scale of 125 %, a quarter of the
time), judged by its own record: 95 % of the openings show within 80 ms and stand within 500 ms. No turn of the shell's thread takes over 50 ms,
but the one that gives the keyboard back has 120 ms: it waits for the window before to answer. At rest, with windows coming to the front, the
shell's own threads take at most 0.3 % of a core. The whole process may take at most 2.5 % of a core more than with the shell off, the lowest
of up to three measurements, which overlap: a coarse guard, as the agent's own work moves by 1 to 2 % by chance. Without the shell it is measured in the same
efficiency mode. It runs two styles at a time. Each style has a share of the time: one that is stuck ends in its share and says what it waited for,
the others go on, and there is always time to put your own style back: an Orbithread that doesn't quit is ended first. A run ends after 18 minutes at
most. With `plain` as its third argument nothing is slowed down. `installed.sh DIR TestInstalledStart` opens the installed shell's panels 0 to 8 s after it started and after
the PC woke up, and holds each opening to the budgets above. `ORBIT_GLASS_SLOW=background,scale=1.25` in the environment is what slows
it down. It is read at the start and is no setting.
