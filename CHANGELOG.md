# Changelog

What changed in each Orbithread release (called Orbit up to 5.1.7). The same highlights show in the apps under **What's new**
(`agent/web/ui/src/lib/shared/releases.json`); [docs/FEATURES.md](docs/FEATURES.md) lists everything Orbithread does.

## Unreleased

- **The glass shell is easier to use** (Windows, off until you choose a style):
  - **The dock stays while there is room for it.** Settings → Glass shell → *When you are not using it* has a new choice, **When there is room**: all of
    the shell shows while no window is in its place, else only the small handle. It is recommended, and the default for who hasn't
    chosen yet. What you chose before stays. If you have the handle (*A notch*), pick *When there is room* there once.
  - **A click on an app brings back the window you used last.** Click again to go on through its other windows. Win+number does the same.
  - **Names and window previews in A and B too**, when you point at an app. Only C had them.
  - **Middle click** on an app opens a new window, on a preview it closes that window. **The wheel** over the status changes the volume.
  - **It doesn't come in when you only pass by.** The handle and the screen's edge wait a moment, and the shell stays a little longer when the
    pointer slips off it.
  - What you type right after the Win key reaches the launcher sooner.
  - An app that wants your attention has a warm mark, no longer a number that looked like unread messages. Labels in the quick actions stay on
    one line.

## 5.3.2

- **Live calls with your AI agents.** An agent can open one call and keep it open while it works. On Android you talk or
  type, on the dashboard you type, whenever you want: what you say reaches the agent in the middle of its work, so it can change
  course. You see what it does now, and can tap the answers it offers.
  - On Android the agent's lines are read aloud. Your words go out when you pause, and talking over the agent stops its voice.
  - On Silent, Vibrate or Do Not Disturb a live call is text only: no ring, no voice, no microphone. The same in your PC's quiet hours: it doesn't ring, and nobody
    gets the voice until they end.
  - Nothing you say or type in a call approves a permission request. That stays a tap.
  - What is said is never saved or logged by Orbithread. Your phone writes down your words, or your own PC does when the phone can't.
  - There is one live call at a time, for agents on the PC itself. Turn it off in Settings → AI agents → *Live calls*.
  - The iPhone app and older Android apps have no live call screen yet. They show the opening as a question, and your answer is the
    first thing the agent hears.

### The board

- **The board starts with what you have.** It shows your devices and only the cards that have a use here. A question,
  music or a photo gets its card when there is one. An earlier Home look isn’t carried over; its layouts are in *Customise*.
- **Make the dashboard yours.** Pick a starting layout in *Customise*, then drag the widgets you use most into
  place. A device opens under the bar. Press its button again to go back to the board. Your agents’ questions
  and phone notifications now share one Inbox.
- The board shows the same device pictures as your iPhone.
- **Every card lines up.** Cards come in half, one or more columns, show whole lines, and scroll with the page. Lines and buttons
  light up under the pointer. A board you arranged keeps its cards in their order.
- **Your iPhone's photos open on the computer** when it trusts it, with the iPhone app closed.
- **The power meter works without a plug** on a Mac laptop, and on a Windows laptop on battery.
- *Power use* always names the busiest programs, and *Agent limits* shows how much of each Claude and Codex plan is used.
- **Your iPhone shows its own Home Screen.** A Mac your iPhone trusts reads it over the cable or Wi-Fi and keeps it up to
  date on all your devices. You can also choose a wallpaper for any phone or tablet.
- Devices you left behind show above the board.

### Also in this release

- On iPhone, check Local Network, camera, microphone, notifications and Photos access at first launch or in
  Settings under Permissions and privacy. The PC tells you when to open Orbithread or allow access. Files
  wait in the PC's queue when the iPhone app is closed and push is unavailable.
- `orbit --demo` keeps to temporary folders of its own. It opened this computer's real agent inbox and notes before.

## 5.3.1

Home: smart lights and plugs, cameras that record when something moves, and routines for them. It is off until
you turn it on in Settings → Features. Your PC talks to the devices; your phone gets everything through your PC.

### What you will notice

- **The iPhone app has a new layout, in iOS 26's Liquid Glass.** Four tabs: Devices, Inbox, Notes and Search. A PC's
  page shows its state first, with its controls in a sheet that pulls up, and what a PC plays stays above the tab bar.
  Inbox keeps what your PCs sent for 30 days, on the iPhone only. Search runs actions too: type “lock” and a PC's name.
  The six Home looks are gone from the iPhone; you can still reorder and hide devices. It needs iOS 26.1.
- **The iPhone app catches up with Android.** Most of what only the Android app could do now works on the iPhone too:
  - **Notes** work without a PC: read, search and edit them anywhere, and your edits go to a PC when one answers. When a
    note changed in both places, both versions stay. Tick checklists, format with a bar over the keyboard, add photos
    and files, import folders and ZIP files, share into a note from any app, and open databases and Bases to read.
  - **Meetings**: record one on the iPhone with marks and photos. It is sent to the PC you choose, which writes the notes.
    It keeps recording when you leave Orbithread, lock the iPhone or change headphones, and goes on after a call.
  - **AI agents**: read their sessions with steps, changed files and output, and write to one, continue it or stop it once
    the PC allows it. Questions in a form are answered together, with one Send.
  - **Home**: live cameras with pan and zoom, recorded clips, colour and cover sliders, and routines you can switch, make
    and change. "I'm home" and "I left" are Shortcuts actions for your own automations.
  - **Outside the app**: Siri, Shortcuts and Action button actions, Control Center controls, widgets where you choose the
    PC and the buttons, battery on the lock screen, and your own shortcuts on the Devices tab and the app icon.
  - **The widgets Android has**: Now playing, Clock and devices, Ticker, Find, Battery rings and Battery bars are new. PC
    power shows a running timer with Cancel, and Wake for a PC that is off; PC volume has a dial and a small size;
    Accessories covers every PC; Devices has a button for each device; Shortcuts runs actions and scenes straight on the
    PC. Every small size also shows in StandBy, on an iPhone that charges on its side.
  - **On a PC's page**: choose where its sound plays, seek in a song, listen to the PC on the iPhone, take a screenshot,
    float its screen over other apps, shut it down later, and Undo for five seconds after Shut down or Restart.
  - **Pictures you copy** on a PC or the iPhone arrive on the other while Orbithread is open. PC screenshots can be saved to
    Photos; that is off until you turn it on. This needs this version on the PC too.
  - **Face ID before chosen actions**: Settings → *Action lock*. Off until you choose some.
  - With *Notifications while closed*, device alerts, left-behind alerts and news from agents, jobs and downloads can come
    too, each with its own switch. They need this version on the PC.
  - Text shared from another app arrives as a message, and you can name your iPhone.
  - With Clipboard sync on, the Devices tab notices when iOS asks before each paste and opens the setting that stops it.
  - Buttons have an outline, so they stand out from a card in the colours of your wallpaper. The Devices tab and a PC's page
    do less work while you scroll.
- **Your devices look like themselves on the iPhone.** Each PC is drawn as what it is (a laptop, a gaming laptop, a tower, an
  all-in-one, a mini PC or a server) with its wallpaper on the screen. Pick another drawing or your own photo on its page or in its
  Settings, or ask an AI agent on that PC to set one. The wallpaper goes only to devices paired with that PC. To stop
  that, turn off Settings → General → *Show this PC's wallpaper on your other devices* there.
- **Accessories have pictures too.** AirPods Max, AirPods Pro, a mouse, a keyboard and others each have their
  own drawing, side by side under their PC with name and battery. Those not connected wait behind one row. Choose
  another drawing or your own photo on an accessory's page, on the PC or the iPhone; both show it. Phones and tablets
  can have your photo too, and an AI agent on your PC can set any of them.
- **Sharp album covers.** The Mac and Windows island and the dashboard show the cover in full. To send it to your phone and
  other PCs too, turn on Settings → General → *Send full-size album covers to your other devices* on the PC that plays.
- **Your iPhone no longer lists itself.** With Tailscale on, a PC it talked to over the home network showed it a second time.
- **Orbit is now called Orbithread.** The apps, the installers and the downloads have the new name. Install it over
  what you have: your pairings, permissions, notes and settings stay. The `orbit` command, the wake word
  (“Orbit, pause”), your data folders and `Orbit.exe` / `Orbit.app` on your PC or Mac keep their names, so your
  agents' settings and your shortcuts keep working.
- **Control your PC from your iPhone, made over.** The screen turns to landscape, with a Rotate button that also works
  when rotation is locked. The pointer is precise when your finger is slow and crosses the screen when it is fast, a long
  drag goes on with a second finger, and scrolling is smooth and glides. Change the speeds under More → *Control settings*.
  The keyboard takes any language, swipe typing, dictation and a keyboard connected to the iPhone, and has a Mac's own
  keys when you control a Mac. Share one window instead of the whole screen, answer admin prompts with Admin mode, and
  come back within a minute without your PC asking again. The PC's page then shows the last picture of its screen. Smooth scrolling needs this version on the PC too.
- **Your phone or laptop is your PC's webcam.** A Teams, Meet or Zoom call on your Windows PC can show your phone's
  camera (*Use as PC webcam* in the Android app) or your Windows laptop's camera (*Use this PC's camera on …*, also in the
  toolbar while you control that PC), over your home network or Tailscale. Pick “OBS Virtual Camera” in the call app.
  It needs OBS Studio installed on that PC; OBS doesn't have to run.
- **A glass shell for Windows.** Settings → *Glass shell* puts Orbithread's own glass in place of the Windows taskbar,
  notification centre and quick actions, in one of four styles: A Float, B Bar and island, C Rail and sidecar, or
  D Nothing, then the hub. B is three tabs that hang from the top edge without a gap (your apps, the island, status), with your
  windows' title bars between them. At rest the shell is a small handle at the screen's edge: point at it and the style comes in over
  your windows, which keep the whole screen. *When you are not using it* can keep it always shown, small until you point at
  it, or show nothing at all. It has your apps, Windows, phone and agent notifications, what plays, and the quick switches.
  Its settings say how soon and how smoothly it opens on this PC. While the graphics card is too slow or too busy for the
  blur behind the glass, the shell goes without it and tries again later; *Lighter glass* always leaves it away.
  It hides for full-screen apps and with Ctrl+Alt+Shift+H. Explorer keeps running, so Windows' shortcuts keep working,
  and the taskbar comes back when you turn the shell off or quit Orbithread. Off until you choose a style; not on
  Windows on ARM.
  - **Keys.** With *Use the Win key and Alt+Tab* on, as it is from the start, Win opens the launcher (in D the hub, where Alt+Tab goes
    through the windows), Win+A the quick actions, Win+N the notifications and Win+Tab all open windows. Win+1 to 9 and 0 go to the first ten apps of the dock, with Shift
    to a new window; hold Win to see the numbers. Turn it off and these keys are Windows' again; all other shortcuts always are.
  - **Quick actions** on a panel that nothing shines through, with the volume and the brightness in numbers. Wi-Fi, Bluetooth and sound have a page: connect to a network Windows knows, see your Bluetooth
    devices, choose where sound plays. Mobile hotspot is a switch (not in the Microsoft Store version). New networks, pairing, airplane mode, night light, energy
    saver, project, cast and accessibility open Windows' own page or menu.
  - **Other programs' icons**, such as Tailscale, Discord and Steam, have a small panel of their own on Windows 11, five in a row. Those Windows
    keeps behind its arrow can only be clicked in the real taskbar: *Windows taskbar* in that panel shows it while you
    point at it.
  - **Also:** a calendar month under the clock, *New window* and *Close window* on an app's right click, a mark on an app
    that asks for attention, and a click that fails says why. So does the shell when Windows doesn't take its taskbar back.
- **Cider on your Mac's island.** Songs played in Cider show with their cover, and pausing, skipping and seeking in
  Cider shows at once. Press *Connect* in Settings → Island and allow Orbithread in Cider to control it from the
  island, your phone and your other PCs. It needs Cider 4 or newer.
- **Agents' messages find the computer you're using.** Notifications, alerts, questions and reports from AI agents show on
  the computer you used last, a laptop as well as a PC, and on your phones as before; the others stay quiet. When you
  haven't touched any computer for 10 minutes, they go to your phones only. A question comes with
  its answers: press one on the computer you're at. Update Orbithread on all your computers for it.
- **One Processing device for all heavy work.** Dictation, meetings, Claude's prompts, agents' jobs and recordings from
  your phone can run on another of your computers, a PC or a laptop: one you pick, or *Auto*, which takes the strongest
  one that is free. Off until you choose it in Settings → *Processing device*, where *Advanced* lets each of them go its
  own way, and allow it on the other PC (*Do heavy work for this device*). It goes over your home network or
  Tailscale only, the other PC keeps neither sound nor text, and when it can't be reached your PC does the work itself.
  Text for Claude still goes to Anthropic, whichever PC runs it; *Keep Claude out* stops that.
- **Two Windows PCs: who may do what, and who does the work, in one place.** The other PC's page has *Permissions and
  work*: what it may do here, what this PC may do there, and which device does dictation, meetings and Claude's prompts.
  *Ask … to allow* shows the question on the other PC, and someone there answers it. A refusal now names the PC and the
  permission. An action the other PC asks about first waits for the answer instead of saying it couldn't be reached.
- **Shared mouse between two Windows PCs: arrange everything as it stands on your desk.** A phone can sit beside the other
  PC's screens too, and the mouse goes on to it from there. The other PC's screens can be moved one by one, for example
  swapped, and the mouse follows the picture. Devices no longer lie on top of each other, which could also keep the mouse
  from reaching the other PC. A phone that touches both PCs' screens leads to both. “Will ask first” goes away as soon as you allow it on that PC, and the page
  says which PC decides and where to allow it.
- **Coding mode leaves your screen on.** It used to turn the screen off after 2 minutes without input, which also locked
  many Macs, and no setting showed it. Now it does that only with *Turn the screen off* on, in Settings → Coding and power.
  That is off, also if you already use Coding mode.
- **Watch a Mac whose screen is off.** Opening its screen from another device turns the display on first, and so does
  *Wake* sent to a PC that is running. A locked Mac stays locked.
- **Smoother shared mouse over Wi-Fi.** When the Wi-Fi holds the mouse up for a moment, the pointer glides to where your
  hand is instead of jumping. For that, both computers need this version. A Windows PC keeps its Wi-Fi from looking for
  other networks while a mouse is shared, and a Mac spends far less time on each movement.
- **A Mac's mouse without the short stops over Wi-Fi.** AirDrop's direct link takes the Mac's Wi-Fi away twice a second.
  Settings → Shared mouse and keyboard → *Keep the mouse smooth over Wi-Fi* turns that link off while a mouse is shared
  and for 5 minutes after. Off until you turn it on; macOS asks for your password once.
- **The shared mouse stays on the other PC.** It came back by itself after about 20 seconds of moving, because the other
  PC ended the link once 64 KB had arrived. The PC the mouse goes to needs this version.
- **Caps Lock no longer ends Orbithread on a Mac.**
- **A Mac's mouse wheel scrolls at full speed on your other PCs.** With Logi Options+ each step of the wheel counted as
  a quarter of one, as if it came from a trackpad. Settings → Shared mouse and keyboard → *Scroll speed* makes scrolling
  on your other devices faster or slower.
- **Two settings of the shared mouse no longer freeze Orbithread.** Choosing to play another PC's sound here stopped it
  from answering every time, and changing the pointer size could.
- **One pointer size on all your devices.** Settings → Shared mouse and keyboard → *Pointer size* makes the mouse pointer
  bigger on this PC, your other Windows PCs and your Android phones at once. A device that disconnects goes back to its
  own size, and *Use own sizes* does that for all of them. Your own Windows setting is never overwritten.
- **Change works on a recording's controls (Windows).** Clicking the recording icon and then *Change* showed the choice of
  window behind the controls, where nobody could see it. It now shows in front, and the controls come back after it.
- **Two Windows PCs find each other again after a network change.** When a laptop changes Wi-Fi or wakes up, the shared
  mouse links to it again within seconds. Until then the page says *Connecting…*, not *Offline*, for a PC that is there.
- **A folder of chapters reads as one book.** Notes in numbered folders (units, with chapters inside) show under *Books*
  in Notes on the PC, Mac and Linux. The last page of a chapter turns to the next, the contents list every unit, and the
  book opens where you stopped on that computer. *Book* on a chapter opens the whole book there. Bookmark a page (B),
  or select words to highlight them in four colours and add a note. Your chapters are not changed; bookmarks and
  highlights sync to your other PCs. An agent can make a book of any folder and read what you marked. Not on phones yet.
- **Give Claude the context of a meeting.** On the Meetings page, type what it is about or add files (PDF, Word,
  PowerPoint, text, pictures), before the meeting or while it is on. Claude reads them first and answers from them
  instead of searching. They are in the folder *Meeting context* in Notes, so you or an agent can also put notes there.
  A recorded meeting keeps them with its notes. Their text goes to Anthropic, like everything you ask Claude.
- **Your agents can use your strongest PC too.** An AI agent can start a test suite or build on another of your PCs: only
  a command you saved there and marked for agents. Off until you allow it on that PC.
- **Recordings notice when a meeting is over.** After 2 minutes without sound, when the call ends, or when you open the
  laptop again, the island asks whether to stop, also for recordings you started by hand.
- **See and change what a recording pictures.** The island shows the window's name and a small preview, with *Change*.
- **Only a small icon on the island while you share your screen**, where the share could show it.
- **Claude's answers are suitable for all ages.** What you dictate and what people say in a meeting stays as it was said.
- **Agents notify you only when they finish, if you want.** Settings → AI agents → *Notify me about agents* → *Only when
  finished* keeps permission requests and questions in the agent's own app. Messages and calls an agent sends through
  Orbithread still reach you.
- **An agent's questions in one form.** When an agent has several open questions, Orbithread shows them together:
  each question with its own answer buttons (and a box to type your own), sent with one **Send**. The dashboard and
  the phone apps show the whole form; the island's card opens it. Older apps show the first question
  and say where to answer the rest.
- **Meetings that turn into work.** On the Meetings page, **Add a recording** turns an audio or video file into a
  meeting with its transcript and notes. **Start a test session** (or "Orbit, start testing") records you while you
  try an app: say "this is broken", "why is this…", "galat hai", "kaam nahi kar raha" or "issue: …" (but not "no
  issues"), or press the Orbithread shortcut, and the screen from just before is kept with that issue. Afterwards Claude
  writes a test report with user stories, issues and tasks, and adds the problems you described in other words, each
  with its time and the screenshots of that moment. Pick the **App to test** when you start, and only its window is
  captured, even behind your coding tool (Orbithread's own window can be picked too); otherwise the window in front is, skipping T3 Code, terminals, the Claude
  app, VS Code and Cursor. **Routines** hand
  a meeting to a coding agent: a scheduled task in T3 Code or Claude Code picks it up through Orbithread's MCP tools
  (`meeting_job_take`), fixes what was found in the project's folder, opens a pull request and reports back, issue by
  issue. `orbit routine prompt` prints that task's prompt.
- **Back to your agent's chat.** A message, question or report from an agent running in T3 Code has an
  **Open in T3 Code** button on the island, the toast and in the Agent inbox: your PC wakes its screen and opens
  that very chat (after you sign in, if it was locked).
- **Follow a Claude Code session and write to it.** Open a session in the Agent inbox, on the PC or on your Android
  phone: its steps, the files it changed with their diffs, its output and replies, and a box to send it a message.
  Claude Code marks a message to an open session as not typed by you, so Claude may refuse it or ask you to confirm at
  the PC. An ended session goes on in the background. Both are off until you turn them on in Settings → AI agents, and each
  phone needs the new *Write to AI agents* permission. Claude Code still asks before it runs what it always asks about.
  Codex and the other agents can be followed, not written to. Hooks in WSL: run `hook install claude --write` again.
- **A black deck without a clock.** Orbithread Launcher's deck is keys and thin grid lines on plain black, always visible:
  its clocks are gone, and the keys get the room when nothing plays. The layout moves a little every minute, home's too.
  On its side, the deck also gets darker after a minute without a touch, and a touch or a new question lights it up.
  Launcher settings can make the dark deck draw once a second, so a screen that supports 1 Hz can go down to it.
- **The sideways deck moves.** A press tilts the key and sends light through the grid lines, a light runs around a key
  while its command works, and a hold fills like water. Songs, covers and words slide to the next. With Android's
  animations off, it stays still.
- **"Needs you" on home is for people.** Only apps with a message, a call, a mail, a reminder or the like show there.
  Other apps with a notification still get their dot; one marked as an offer or a recommendation gets neither.
- **Shortcuts keep their icon on Android.** Film, briefcase, home and coffee all showed as a play button there.
- **Your phone is a deck when you turn it sideways.** On Orbit Launcher's home, lay the phone on its side: music
  with an equalizer on the left, up to 12 of your shortcuts and commands as keys in the middle, and how much of
  your Claude Code and Codex limits is used, with how many agents are working, on the right. An agent's question
  shows there with its answers. Put a GIF, a photo or a pixel loop on any key. Settings → **Open the deck when
  turned sideways** turns it off.
- **Agent calls talk (Android).** Answer an agent's call and your phone reads the question and its answers aloud, on
  the earpiece or your headset, or on the speaker. Tap **Speak**, say your answer, then say “yes, send” or tap it.
  Approving a command or a file edit always takes a tap. It uses only voices that work without the internet.
  Settings → AI agents → **Read questions aloud** turns it off.
- **A Morning card after quiet hours.** Once a day, when you are first back at your PC or pick up your Android phone, one
  card says what your agents finished overnight, what failed and what waits for you. Tap a line to open it. It replaces
  the card that only counted messages. Settings → AI agents → **Morning card** turns it off.
- **Far fewer settings, on every device.** Each feature is one row in Settings with one switch and one short page.
  Files, photos and screenshots are together, so are screens, mouse and keyboard (*Screens and control*), and coding
  mode with the power saver (*Coding and power*). All keyboard shortcuts are on one page that warns when two clash.
  What you had set keeps working, also where its row is gone.
- **Settings file.** Settings → Settings file exports your settings as JSON and shows what would change before it
  imports one. *Copy prompt for an AI agent* gives an agent what it needs to write that file with you. Pairings,
  permissions, tokens and anything that runs a program are never in it.
- **On by default now:** full access for your own devices on the network you confirmed as home (a permission you set to
  Deny stays denied), PC screenshots to your devices' clipboard, the download watcher, and dictation that copies and
  shows at the pointer.
- **Notes read like a book.** A reading view with pages that turn, *Reveal* in the file manager and *Copy path for
  agent*. Phones have **Download** on notes and files.
- **Shared mouse between a Mac and a Windows PC.** The Mac's keyboard is laid out for Windows there: Command is Ctrl,
  Option is Alt, Control is the Windows key. Command+Shift+4 opens Windows' snipping overlay. UAC prompts and admin
  windows take the Mac's mouse once you type that PC's admin password. The volume keys turn down only the other PC's
  sound while the mouse is there, and a call or dictation on a PC whose sound plays here hears this PC's microphone.
- **Agent inbox:** **Delete all**, and messages delete themselves after 30 days. Open questions stay.
- **AI agents (5.1.5).** The phone's call screen scrolls whole and keeps a red **Decline**, **Type** and **Speak**
  (check and edit what was heard before it goes) always in reach; a typed answer works next to the buttons too. Calls
  and the island show the project folder, git branch, a one-line summary and the command. Agents can say what they
  will do if nobody answers (`fallback`); a permission asked while you're away is denied with a safe default when it
  runs out. Settings → AI agents gains *How far agents go* (island, notification or ring, per agent and urgency), *Tell
  agents when I step away* and the daily digest time. Codex, Gemini CLI, Cursor and Copilot CLI now hear when you
  leave the PC, like Claude Code; other agents hear it in Orbit's answers. A late answer from your phone wakes an idle
  Claude Code session. First-run setup offers to connect the agents it finds, Orbit's hooks update themselves at
  start, and agents running in T3 Code are labelled so.
- **Orbit Launcher:** no Orbit button next to the search bar; open Orbit from its icon like any app.
- **Orbit power saver (all PCs and Android).** One switch makes Orbit use as little as it can: the voice model
  unloads and voice commands pause ("Paused by Orbit power saver"), clocks lose their seconds, nothing animates or
  blurs, polls and scans slow down, cover art and screenshots to the phone stop. Meetings and recordings still record
  their sound; the transcript, Claude's notes and screenshots wait until the mode is off, also across a restart. A
  leaf chip on Home and the island shows it is on; Settings → Orbit power saver lists what it pauses. It can turn on
  by itself on battery below a level you pick (off by default) and off on the charger. Phones go easy while a PC has
  it on, and have their own switch that can follow Android's Battery Saver. Same places as Power saver before: Home
  and island shortcuts, Quick search ("power saver", "eco", "save power"), tray, phone shortcut and tile, scenes,
  Smart triggers, `Orbit.exe saver on|off|toggle|status`.
- **Moving on from Power saver:** the Power saver button no longer switches the system's power plan. Its actions
  (`power_saver_on` / `power_saver_off`, in your scenes and Smart triggers) now switch Orbit power saver; Coding mode
  is the only thing that still switches the system's power saver.
- **Run your PC's commands from your phone (Android).** Save a command or script on the PC in Settings → Commands,
  then start it from your phone, see whether it worked and read what it printed. It runs in PowerShell, Command
  Prompt, WSL or `sh`. Off until you turn it on. Commands are written on the PC only: a phone picks one from the list
  and can't see its text, change it or add to it. Each phone also needs the new **Run saved commands** permission,
  which every device starts without. Pin commands as shortcuts, widgets, tiles or keys on Orbit Launcher.
- **Voice can listen only when you ask (Windows and Mac).** Settings → Voice commands → *Listening*: *Live*, as before,
  always listens for "Orbit, …"; *On demand* leaves the microphone alone until you press a shortcut: Quick search's
  shortcut set to *Voice*, or the Ask Claude shortcut, which now opens the microphone for your question by itself. A
  follow-up after Claude's answer, Dictation and meetings work as before.
- **The permission for shortcuts' commands has a new name.** What was called "Run saved commands" (the commands of
  your shortcuts, and busy apps in Coding mode) is now "Shortcut commands & busy apps". Your choices for it stay.
- **Orbit Launcher (Android, optional).** A new home screen app next to Orbit. Home is a clock, one line from Orbit
  and your pinned apps; all apps come up with a pull and a search. One swipe away is a deck: agents' questions,
  your shortcuts as keys, what is playing and your Home devices. A phone or tablet on a stand can use it as a
  full-screen deck that rests on a clock. The launcher itself has no internet access: it shows what the Orbit app
  on the same phone gives it, and a button on Home, the deck and in settings opens Orbit. Install `Orbit-launcher.apk` from the same release as `Orbit-phone.apk`.
- **Orbit Launcher suggests your next app.** The home row holds six apps: your pinned ones, then the apps you are
  most likely to open next, from what you open, at what time of day, and what usually follows what. The app list
  starts with the same six. Turn on "Use notifications for suggestions" and an app with a notification waiting
  moves up and gets a dot. It is all worked out on the phone and stays there: the launcher can't go online, reads
  no notification's content, and "Clear suggestion history" forgets everything.
- **Orbit Launcher makes room for your routine.** Above the six, a quiet row shows the apps of the moment you are
  in: Study time, Work, Freelance (in the days and hours you set, night shifts included), On the move (while you
  walk) and Headphones on. A few short questions on first start set it up; skip them and only the last two are on.
  Tap the moment's name for Not now or to change its apps; mark your Wi-Fi as Home, Work or Study place, and turn
  on "Learn from all app use" to count apps opened elsewhere. Everything stays on the phone and is kept 60 days
  at most.
- **Removed: the control screen, the music screen and the desktop clock.** Their settings and code are gone. If
  you had the music screen on or the control screen opening at start, it is off now and stays off; the phone's
  sideways deck keeps its equalizer.
- **Home on the computer, redesigned.** A glance that says what matters now, devices by kind, four looks
  (Overview, Focus, Console, Rings) and Customise Home.
- **Lights with white and colour.** Bulbs say whether they have white, colour or both, with a White / Colour switch
  and warmth for white.
- **Island settings are back.** The island's look and timing rows, and a few voice, meeting and agent rows that had
  gone missing from Settings, show again.
- **Smart devices (Tuya / Smart Life).** Link your Smart Life account through a free Tuya IoT cloud project once,
  and Orbit lists your lights, plugs, switches and sensors. It switches them on your home network first (local
  protocol 3.1 to 3.5) and through Tuya's cloud only when a device can't be reached. Lights get brightness,
  colour temperature and colour. Scenes switch several devices at once.
- **Cameras (ONVIF / RTSP).** Add a camera by its address, user name and password, or let Orbit find cameras on
  your network. Watch it live on the PC and on your phone, from anywhere, and move it if it can pan and tilt.
- **Record on motion.** Arm a camera and Orbit records a clip whenever the camera sees motion, with 10 seconds
  from before the motion and 30 seconds after it. Clips are kept for 14 days or up to 20 GB, then the oldest go.
  Play and delete them on the PC and the phone.
- **Google Drive (optional).** Sign in with your own Google OAuth client and clips also go to an "Orbit Cameras"
  folder on your Drive. Orbit can only see the files it made there.
- **Routines for Home.** Smart triggers can start when a camera sees motion, a sensor opens or a device is
  switched, check that nobody is home, that it's dark or that Coding mode is on, and then switch devices, run a
  Home scene, arm or disarm cameras and sensors, wait, or tell your phones. For example: when you leave, arm the
  cameras and turn a lamp on; when you come home, disarm them.
- **Routines from your phone.** Make, change, turn on and off and delete routines on your phone, not only on the
  PC. A phone can only add what it is allowed to do itself: a routine that shuts the PC down needs the phone to have
  the power permission, one that runs a saved command the commands permission, and so on.
- **Philips Hue.** Orbit finds your Hue bridge, you press its button, and your Hue lights, rooms and scenes show up
  next to your other devices: on and off, brightness, white and colour, in scenes and routines.
- **Home Assistant.** Give Orbit your Home Assistant's address and a long-lived token, and its lights, switches, fans,
  air conditioners, blinds, locks and scenes work from Orbit and your phone; its motion and door sensors can start
  routines. That's also the way to use Matter, Zigbee and Z-Wave devices with Orbit.
- **Inverters.** An inverter or UPS on the Smart Life app (such as Microtek) shows whether it runs on mains or battery,
  the battery level, the load and the voltages. Routines can react to a power cut, the power coming back or the
  battery running low: turn off a lamp, or tell your phone.
- **Coming up.** Your phone shows when a routine is about to run, such as "Sleep Desk PC in 4:12" under the PC,
  counting down each second, and the routines page on the PC lists what's coming. A routine that waits for the PC to
  be left alone moves its time when you use the PC.
- **Routines on Home.** A Routines card on the dashboard and the phone's Home screen shows which routines ran in the
  last day, what set each one off ("Pixel 8 left home") and how long ago, marks one that didn't finish with what went
  wrong, says "Away since 18:04" while all your phones are away from home, and lists what runs next. Tap a routine
  to open it.
- **Screens off when you walk away.** While Coding mode is on, Orbit can turn your monitors off once the camera
  at your desk has seen nobody for 5 minutes, and back on when you come back. Off until you turn it on.
- **Find my devices** on Android. A device's page (or search) opens a list of where your PCs, other phones and
  accessories were last seen: how far away each is and which way, with an arrow that turns with your phone, how old and
  how accurate the position is, and **Navigate** to open directions in Google Maps or another maps app. Tap one for a
  big arrow that updates as you walk. With no PC in reach it shows the last positions it got. Positions come from your
  PCs, as before: only to phones a PC allows Location (the default for a paired phone).
- **Dictation: Copy it too.** What you dictate can also go on the PC's clipboard, to paste again. It's marked private,
  so it isn't synced or kept in the clipboard history. Off by default.
- **Dictation: Show at the pointer.** While you speak and while it writes, small dots follow the mouse pointer instead
  of showing on the island. Windows; off by default.

### Fixed

- **iPhone: Remote control and the basic screen stream work.** The iPhone couldn't read that stream and said
  "Unexpected stream". PCs without video, Admin mode and Remote control use it.
- **Remote control no longer leaves a mouse button or key pressed on your PC** when the connection drops in the middle of
  a drag. Two taps on a Mac are a double click there. A window sized to your phone goes back to its old size as soon as
  you view something else.
- **iPhone: nothing gets lost when a connection drops or the app closes.** Unsaved note edits, screenshots waiting to
  go to a PC, files still coming and what your PCs sent stay until they are done. A scene that failed says so, one that
  now shuts a PC down asks first, the remote screen moves between home Wi-Fi and Tailscale, and copying something a PC
  sent no longer sends it back.
- **A test report's Tasks tick themselves as the work gets done.** The agent ticks each task of the note's
  "## Tasks" list as soon as it's done (`meeting_job_update` `tasks`), a task is ticked when every issue it names is
  fixed or skipped, and **Mark done** ticks them all. Only the box changes, so your own edits to the note stay. The
  agent's steps now say to report as it goes and always end with a final done or partial update.
- **No scrollbar over another PC's screen.** The screen viewer showed one on its right edge. It still pans.
- **Home header in a narrow window.** When the row of buttons doesn't fit beside the PC's name and "Live", it goes
  under them starting at the left, not pushed to the right.
- **Meetings list: a meeting's length no longer runs over "Recording now".** "under a minute" was wider than its
  column and was drawn over the red "Recording now" of the meeting being recorded; it now wraps in its column.
- **Every routine can be picked for a new test session or recording.** **Hand to** listed only the routines that
  were on, from the list read when the page opened, so a routine turned off (or added since) couldn't be picked, even
  though Orbithread hands a recording to any routine chosen for it. It now lists them all (those off marked "(off)")
  and reads them again when it opens; an earlier hand-off's state never matters. **Hand to routine** in a meeting's
  menu lists them all too.
- **A hand-off that ended partial no longer stays "needs you" for good.** The agent that does the rest can take it
  again by its id and report on it (`meeting_job_take`, `meeting_job_update`), and you can answer it yourself: the
  hand-off card on the meeting and its entry under Hand-offs in Routines have **Mark done**, **Send back to the
  agent** (waiting again, so a scheduled agent picks it up; its issues keep their states) and **Dismiss**. Its status
  reads the same on the meetings list, the meeting and the Routines dialog.
- **Security: a paired device could write outside the screen clipboard's folder.** A device with screen control
  could name a staging folder like `../../.ssh` and drop a new file there. The folder name must now be the one the
  sending PC makes. Other checks from code scanning: bounded number parsing, unbiased window ids, a Secure session
  cookie over TLS, and every user-given file name confined to its folder.
- **Gaming mode no longer switches on during a call or a meeting.** Any full-screen window counted as a game, so a
  full-screen Teams or Meet call, a video or an F11 window turned gaming mode on and off every few seconds, and
  meetings could not be recorded. Now a call or a meeting on keeps it off, and the automatic switch waits: it comes on
  after a minute of full screen and goes off after 30 seconds without. Switching it on by hand is still at once.

### Privacy

- Camera passwords, device keys, the Tuya secret, Hue and Home Assistant sign-ins and the Google sign-in are kept in
  your system's secret store, never in plain text and never in Orbit's log. Video stays on your PC unless you turn on Google Drive.
- Orbit talks to cameras and devices only at the home-network addresses you added, and to Home Assistant only at the
  address you typed. Finding a Hue bridge asks Signify's discovery service only when you tick that box.
- Orbit Launcher now holds network state (to recognise a Wi-Fi you marked, kept only as a salted hash, never its
  name) and can use usage access if you turn on "Learn from all app use". It still has no internet permission and no
  location permission, and it now forgets an app you haven't opened for 60 days.

## 5.2.0

Coding mode: a PC that mostly runs AI agents while nobody sits at it uses less power. It is off until you turn it
on in Settings → Features (For developers). It is complete on Windows; a Mac only keeps itself awake and turns the
screen off; phones turn it on and off and show it.

### What you will notice

- **Coding mode.** Power saver, the PC kept awake with the screen off after 2 minutes, CPU boost off, the CPU
  capped at 70 %, and Windows' efficiency mode for browsers, chat and sync apps (never terminals, editors,
  runtimes or agents). Orbit saves every value before it changes it and puts each one back when the mode ends,
  also after a crash or a restart. Power saver or Keep awake that were already on stay on.
- **It turns on by itself.** In auto mode (the default) it comes on outside your cheap power hours (09:00–17:00
  to start with; set your own, across midnight too) once nobody has touched the PC for 10 minutes, and goes off
  when you are back or the cheap hours start. You can always turn it on or off by hand: with no end, for 30
  minutes, 1 or 2 hours, or until a time. Off by hand in auto mode lasts until the schedule's next turn.
- **Turn it on from anywhere.** Home's status chip and shortcut, the island's shortcut, the tray, Quick search
  ("coding 2h", "eco", "save power"), scene steps and Smart triggers, and `Orbit.exe coding on|off|status|dry-run`.
  On Android: a chip on the PC's page, a Quick Settings tile, the PowerPad widget and the PC card. On the iPhone:
  the PC's button.
- **Try it first.** Settings → Coding mode → **Test for 5 minutes** turns it on and puts everything back by
  itself; **Preview changes** lists what it would change and changes nothing. Recent activity shows every change,
  restore and kill.
- **Power hog watchdog.** A program over 25 % CPU or GPU for 10 minutes while you're away gets a card on the
  island and a question on your phones: Throttle, Kill (it asks again), Ignore or Always ignore. Home lists this
  PC's busiest programs with their estimated watts.
- **Auto-kill, in auto mode only.** While Coding mode is on by its schedule and you are away, a hog is first
  slowed down; if that doesn't help in 5 minutes, a 2-minute countdown shows on the island and your phones
  (Kill now, Keep, Always keep); then Orbit asks it to close and ends it after 15 seconds. At most 3 an hour, then
  it only asks. It never ends Windows' own processes, services, security software, the app in front or one you
  typed into in the last 30 minutes, and ends terminals, editors and agents only when what started them is gone.
  **Restart it** on the report starts the program again. Turn it off in Settings → Coding mode → Auto-kill.
- **AI agents and Coding mode.** New MCP tools: `coding_mode` lets an agent pause it for up to an hour for a full
  build (the island says who and why; you can forbid it), `power_hogs` lists the busiest processes, and
  `kill_process` ends a process the agent started itself, checked through Windows; anything else asks you first.
- **One admin prompt, only if needed.** Some PCs refuse the CPU settings without admin rights. Orbit then asks
  once on the island; **Allow once** shows Windows' permission prompt, **No** skips those two settings from then on.
- **Power meter (optional).** With a Tuya-type smart plug on your home network (read locally, no cloud) or a fixed
  wattage, the status chip shows the watts and today's cost at your cheap and normal rates. Hidden until you set
  it up. Settings shows a 30-day chart of the units used and what Coding mode saved, with this month's saving.

## 5.1.2

Fixes two things 5.1.1 broke on Windows.

### Fixed

- **The admin password window did not appear.** After Windows' permission prompt, the window that asks for the
  admin password stayed invisible and took the keyboard, so nothing seemed to happen and no password could be
  set. It now shows. A window nobody answers closes by itself after 9 minutes, and **Remove** waits until it is
  closed. If you tried this under 5.1.1, an invisible window is still waiting: sign out of Windows or restart
  to end it.
- **"Ask Claude" and meeting notes did not start when Claude Code runs in WSL.** Orbit refused the folder
  ("not a folder Claude Code may read"). A whole drive as the folder is still refused, also as WSL names it
  (`/mnt/c`).

## 5.1.1

A security release. Orbit 5.1.0 was audited area by area and tested end to end; nothing let a device that is not
paired, a web page or a stranger on the Wi-Fi in, but a paired device in the wrong hands, a program already
running as you, or an AI agent fed hostile text could do more than it should. This release closes those. A few
things now ask where they did not before; they are listed first.

### What you will notice

- **Saved commands started from a phone ask first.** Starting a saved command needs the "Run saved commands"
  permission, for phones as for PCs, and that permission asks on the PC by default. Choose **Always allow** once
  for your own phone.
- **Admin mode for screen sharing needs a password.** You set it once on the PC (Settings → the admin mode
  setting → **Set a password**, one Windows permission prompt, typed in its own window), then type it on the
  phone each time you turn admin mode on. Five wrong tries lock it for 5 minutes, then longer. Use a long
  phrase. A PC viewing another PC's screen no longer gets admin mode.
- **If you set up admin mode under 5.1.0, set a password now.** Phones cannot use it until you do, but the
  older helper stays on the PC and a program running as you can still use it. Orbit cannot remove it without a
  Windows permission prompt, so it reminds you until you set a password or remove admin mode in Settings.
- **Texts and calls from a PC ask on the phone (Android).** Sending a text, placing or answering a call, or
  replying to a notification from a PC shows "Allow?" on the phone until you choose **Always allow from** that
  PC, there or in Settings → Paired devices. **Always allow** counts only for requests that PC delivers to the
  phone itself; one passed on by another PC still asks. A PC you pair from now on reads your texts, contacts and
  call log,
  and is sent new texts and call state, only if you leave that on while pairing.
- **An AI agent's call is answered after unlocking (Android).** On a locked phone the call still rings and shows
  who is asking and the question; the details and your answer wait for the unlock.
- **"Ask Claude" no longer starts in your home folder.** With no folder set it works in an empty folder of
  Orbit's own, plus your notes. It reads only inside the folder it works in and your notes, and even there not
  SSH keys, cloud and tool sign-ins, browser profiles, `.env` files or Orbit's own settings. A whole drive
  cannot be its folder.
- **Notes keep what was replaced.** When a phone, another PC, an agent or sync replaces a note or file, the
  earlier version goes to the vault's `.trash`. Orbit now empties its part of `.trash` after 30 days; for what
  is in it today the 30 days start with this update. Once that part passes 2 GB, other devices, agents and sync
  cannot replace or delete notes until you empty the `.trash` folder in the notes folder; your own deletes on
  the PC still work and remove the oldest first.

### Fixed

- A paired phone could read the notifications every other phone mirrored to the PC, as a list and live. It now
  gets only its own.
- Running a scene from a phone could act on another PC without the "relay" permission.
- Any paired device with "notify" could approve a command an AI agent asked to run. That now needs the new
  permission **Approve what AI agents ask to run**: on for phones, ask-first for PCs, yours to change per device.
- A phone listening to the PC's sound showed nothing on the PC. It now raises a notification and the banner, with
  Stop.
- The `notifications` tool for AI agents let some one-time codes through (digits in other scripts, codes with
  letters, codes split in two or in the title, links without a path). A notification that names a code or a
  sign-in, in English, Russian, Japanese, Chinese or Korean, now reaches an agent with its whole text hidden, so
  some harmless ones ("Code review requested") are hidden too. It also leaves out authenticator,
  password-manager, bank and payment apps altogether.
- Text that other people or apps wrote (notifications, notes, files) now reaches an agent marked as data, not
  instructions.
- `files_get` could write a file that runs later (a PowerShell profile, `conftest.py`). It now writes only to the
  project folder, Downloads, Desktop and temp, plain documents to Documents, adds `.download` to anything
  that could run, and refuses names that end in a dot or a space or contain `~`.
- The notes vault took programs and shortcuts from other devices without Windows' "downloaded" mark, and refused
  nothing. They are now marked; `desktop.ini` and `autorun.inf` are refused.
- One device could empty every note on every PC by rewriting them. Every replaced note now keeps its earlier
  version in `.trash`, and the guard that stops a mass delete counts over 10 minutes, not per sync.
- "Control from your PC" kept accepting touches and keys on a locked Android phone.
- A link or QR code from outside the app could raise the pairing dialog on Android. It now only opens the Pair a
  device screen, which says what the PC will be able to do.
- Orbit's own adb server for the phone screen stayed running; it now stops two minutes after its last use and
  when Orbit quits.
- The "Remote control" feature switch did not stop a phone's mouse and keyboard input on the PC.
- Unpairing a device left its open control and command-output streams running.
- A timed pause did not shut paired devices out of Notes.
- Smaller ones: accessory triggers are tied to the phone that owns the accessory; paired devices no longer get an
  agent session's recent prompts; a muted agent stays muted under another name in the same session or on the
  same agent machine; hidden and right-to-left characters in an agent's request are shown as codes and such a
  request cannot be allowed from its summary; `/api/ping` over Tailscale refuses a foreign host name; `.py`,
  `.pyw`, `.pyz`, `.pyzw` and `.wsb` files are received with `.download` added; the notes folder cannot be a
  start-up or settings folder; `files_put` refuses `/proc`, `/sys` and `/dev`; on a Mac an agent's connect
  request is refused when Orbit cannot tell which user sent it.
- An open checklist, an open note and the Notes list on Android now follow changes made on the PC.
- An agent kept quiet now hears the true reason (a game, a pause, quiet hours), not always "Quiet hours".
- Android: Settings → Permissions lists each permission once; a note's link with an unsafe address shows as its
  text.
- Built with Go 1.27.5, which fixes five advisories in the standard library that reached Orbit's code.

### Known limits

- While you have an admin session open, a program running as you on the PC could still interfere with it. It can
  no longer start one. It could record one sign-in and try guesses against it on its own machine, which a long
  password defeats.
- All AI agents on one PC share one link to Orbit, so a local agent that changes the name it sends can still get
  around a mute outside one session.
- A phone that keeps **Approve what AI agents ask to run** can approve from anywhere. On Android it must be
  unlocked first; turn the permission to ask-first for a phone you do not trust that far.
- A new text or call alert for a PC the phone cannot reach directly still passes through the PC it can reach.
- The iPhone app's changes in this release were not built or run before it shipped.

## 5.1.0

Orbit gets simpler. You pick what it does, in a shorter list of features; an AI agent's call rings for 30
seconds with a softer tone and you can speak your answer; agents can give you a checklist to follow. This
release also carries everything built since 5.0.0: shared mouse and keyboard, Orbit on your home network
without Tailscale, and setup in two pages. Timers and focus sessions, the leaving checklist and order tracking
are gone; Do Not Disturb keeps their exceptions. The iPhone app's changes in this release were not built or run
before it shipped.

### Added

- **Checklists from AI agents.** An agent can give you a list of steps to follow, with the new `checklist` tool.
  You get a notification on the PC and your phones that opens it as a full page: tap a step to tick it, see how
  many are done, add a step. Notes shows your checklists at the top, and quick search finds them by title. They
  are short term: each one goes to the trash after 7 days, or what you choose in Settings → Notes → **Keep
  checklists for** (1, 3, 7 or 30 days, or until you delete them). **Keep longer** on a checklist adds 7 days.
  It is an ordinary note in `Checklists/`, so it syncs and opens in Obsidian too. Android has the same page; the
  iPhone shows it as a normal note, where the steps tick as tasks.
- **Pick what Orbit does.** Settings → Features is now two lists: **Turned on**, and **Add a feature**, a gallery
  of what's off, in seven groups (Everyday, Your phone on your PC, Screens and control, Desk tools, Notes, Voice
  and meetings, For developers). Each card says in a line what the feature does and what turning it on involves
  (a permission on your phone, a download). A whole group turns on or off from its heading, with Undo. The
  sidebar is down to Features, Devices, This PC and About; every setting is still on its feature's page and `/`
  still finds it.
- **Setup asks what you want Orbit for.** The first page of setup shows the same groups as cards, with three quick
  picks: Just the basics, Everything, I'm a developer. A new install turns on only what you pick. Running setup
  again from About starts from what's on and changes only what you change.
- **Speak your answer to an AI agent (Android).** On an agent's call or an open question, tap **Speak**, say your
  answer, and the PC that asked writes it down with the speech model it already has (Settings → Voice); nothing
  goes to the internet and nothing is kept. The text lands in the answer field, or the answer you named is
  highlighted, and you send it yourself. Without speech on that PC the phone's own on-device recognizer is used
  (Android 12 and later). Orbit asks for the microphone at the first tap on Speak, not before.

- **Shared mouse and keyboard (Windows, Mac, Linux).** Push the mouse off the side of the screen and it carries on on your
  Android phone or another of your PCs sitting there; the keyboard and copy and paste follow it. Drag your
  devices to where they really are in Settings → Features → Shared mouse and keyboard. **Ctrl+Alt+Esc** always
  brings the mouse back, and it comes back by itself when the other device stops answering or this PC locks.
  Off until you turn it on; everything is set up on the PC.
  - On a phone it uses Phone screen's link (Wireless debugging). The Orbit app draws the pointer, so Android
    lists “Display over other apps” for Orbit again: the PC grants it, the app never asks and uses it for
    nothing else. The phone wakes when the mouse arrives.
  - Another PC (Windows, Mac or Linux) takes the mouse only if its screen control permission for this PC
    allows it (*Ask* asks the first time) and “Let my other PCs use their mouse and keyboard here” is on.
    Mac and Linux PCs can be used this way but can't share their own mouse yet. The iPhone can't take a mouse.
  - No keyboard or mouse hook runs while the mouse is on this PC; they run only while it is on another device.
- **Control your phone without Wireless debugging.** Each Android phone now has one choice, used by Phone screen
  and by Shared mouse and keyboard: **Orbit app** or **Wireless debugging**. With Orbit app you turn on “Control
  from your PC” once on the phone (Android's Accessibility settings; the phone gets a notification that opens it
  the first time the PC tries) and nothing else: the app draws the pointer and does the taps, drags, scrolls and
  typing, and shows the phone's screen after you tap Start on it (Android 14 and later ask each time). While the
  PC controls the phone, a notification says which PC, with Stop. Wireless debugging keeps the phone's sound, app
  windows, the Apps list and dropping files. Phones already set up with Wireless debugging stay on it.
- **No device limit.** Pair and arrange as many PCs and phones as you own (the old limit of 32 paired devices is
  gone).
- **Orbit works on your home network, without Tailscale.** Say yes once when Orbit asks “Is ‘…’ your home
  network?” and your phone and your other PCs connect over your Wi-Fi: calls, notifications, clipboard, files,
  screens, notes, everything. A phone or another PC pairs with no Tailscale on either side, by QR or by typing
  the 16-character code shown under it (Android and PCs; the iPhone scans). At home the home network is tried
  first, then Tailscale, then Bluetooth, also when Tailscale is on. On the phones the Home network switch is on
  by default (also after updating, unless you turned it off); the PC serves only on networks you said yes to.
  - **Tailscale is optional: “Away from home”.** Settings → Connections starts with Home network, Away from
    home and Bluetooth. Without Tailscale three things say so in place and nothing else changes: a device that
    isn't at home reads “Not at home”, the left-behind alerts and “When I leave home” rules say “Needs
    Tailscale”, and so do agent machines. They come back by themselves when Tailscale is connected.
  - On the iPhone, files, screen sharing and the microphone work over the home network when Tailscale is off.
- **Setup is two pages.** On the PC and the Mac: “Set up this PC” (the home network question, only the
  permissions that are missing, only the checks that failed) and “Add your phone” (the QR and the code; the
  check runs by itself once the phone pairs), ending in **Open Orbit**. On Android: “Connect
  to your PC” and “Allow what you'll use”. It was seven slides and five pages. The iPhone no longer asks for
  Tailscale on its first page. Run setup again opens the same pages.
- **Meetings has its own page.** One click from Home on the PC and the Mac (the header button, or “Meetings” in
  Quick search): the meeting on now with Start, Pause and End; every meeting newest first, by day, with what is
  happening to it (“Reading… 118 of 341”, “No notes yet”) and a search; one meeting with its notes, transcript,
  pictures and sound, and Write notes or Write again, Read again, Download as PDF, Open in Notes, Delete the
  sound and Delete the meeting (both ask first and go to the Notes trash). The island's Open on meeting notes
  opens the meeting there. Settings → Recording keeps one “Open Meetings” row. Meetings are still stored in
  Orbit Notes.
  - On Android and the iPhone: a Meetings screen one tap from Home, to read: the same list and search, and a
    meeting's notes, transcript and pictures (Android also plays the sound). Each phone has its own Meetings
    switch in Features.
  - With Meetings off there is no button, no search row, no page and no route, on any device.
- **Features: turn off what you don't use.** Settings opens on **Features**, on every device: one row per
  feature, a line on what you get, a switch. A feature that is off does nothing, asks for nothing and is out of
  the way: its settings, Home tiles and Quick search commands hide on that device, and
  search says “Turned off in Features”. Its settings are kept for when you turn it back on. Calls, notifications,
  the island, voice and the others that already had a switch use that same switch, so nothing changes until you
  change it. 27 features on a Windows PC, 26 on a Mac, 21 on Linux, 17 on Android, 8 on the iPhone.
- **Every feature has its own page.** In Settings → Features each row has its switch and an arrow: open the row
  and everything you can set for that feature is on one page (Calls and texts, Meetings, Island, Battery alerts,
  AI agents…). The page has one switch, the feature's own; while it is off the page shows only that. The
  sections those settings came from are gone from Settings on the PC and on the phones (on Android: Calls &
  notifications, Sync & automation, Calendar, Clipboard & screenshots, AI agent calls); search, Quick search
  and every link open a setting on its new page. “Tell me when a device leaves home” is on the Battery
  alerts page. On the iPhone, Notifications while closed moved to its feature's page.
- **Turn Orbit off.** One switch on every device, off until you turn it on, also after a restart. While it is
  off nothing is sent, nothing received is handled, nothing shows, rings or vibrates, and the microphone is free.
  Orbit still opens, says “Orbit is off” and offers **Turn Orbit on**; then everything catches up.
  - Phones: on Home, at the top of Settings and (Android) a Quick Settings tile. Widgets, tiles, shortcuts and
    the share sheet say “Orbit is off”. The phone tells your PCs once as it goes.
  - PC and Mac: Settings → Privacy mode & pause → **Until I turn it on** (next to the timed pauses), the tray or
    menu-bar menu, Quick search, and a banner on Home. During a recorded or followed meeting it asks first.
  - A phone or PC where Orbit is off shows **Off** on your other devices, not as missing, and nothing waits to
    ring it (PROTOCOL 11.1).
  - On the iPhone a notification can still arrive while Orbit is off and closed, if the unregistering didn't
    reach the relay: iOS gives Orbit no way to stop that one.
- **Orbit counts what it spends.** Per day, on this PC only: meetings and their minutes (listened, recorded),
  each speech model's readings with the seconds of sound and of compute (and how often the chosen model was too
  slow), Claude Code's calls with the time waited, failures and the tokens and price it reports, and dictations.
  Numbers and known names only, never a word you said; never synced or sent. Settings → AI agents → **Usage**
  shows Claude's calls, tokens, price and average wait for today, the last 7 days and the last 30 days. An AI
  reads all of it with the Orbit MCP tool `usage`, your own session with `GET /api/usage`, and the log gets one
  `usage:` line a day. A one-time import from the log gives meetings and Claude's answer times from before.
- **AI agents can tell you what you missed on your phone.** Ask Claude Code or another agent “did Priya message
  me?” and it reads your recent phone notifications through Orbit's new MCP tool `notifications`. Off until you
  turn on Settings → AI agents → **Let AI agents read phone notifications**. Orbit cleans them on this PC first:
  the app, the sender or chat name, the text and the time stay; one-time codes, phone numbers and other numbers
  of 4 or more digits (cards, accounts, orders, tracking), e-mail addresses and links past their site are
  removed. Nothing while privacy mode is on, and never for an agent on another machine.
- **The exact command to connect Claude Code.** Settings → AI agents shows the `claude mcp add` line for this
  computer, whichever way Orbit was installed.
- **Settings search finds more.** About 25 dictation and Ask Claude settings it didn't list before.
- **Plain sentences in Quick search and voice.** Type (Alt+Space) or say “lock my
  laptop”, “put the desk to sleep in half an hour” or “ring my phone”: Orbit shows what it understood as the top row
  before you press Enter. It works offline and only for what Quick search and voice commands already do; text it
  doesn't understand can go to Ask Claude when that is on. Voice never shuts down, restarts or signs out.
- **Pause and stop on the island.** While voice commands listen, a meeting is followed or recorded, open the island
  for **Pause** / **Resume** and **Stop** (or **Turn off** for voice commands). While paused the microphone and the
  PC's sound are let go and nothing is written; the transcript says how long it was paused.
- **Claude follows the whole meeting.** With Ask Claude on, a meeting gets one Claude conversation from its start:
  Claude reads up on your Orbit notes and earlier recorded meetings, can read the whole live transcript, and remembers
  every question you asked in that meeting. A question asked while it reads up goes first. You can allow Claude Code's
  own MCP servers one by one (none by default).
- **Choose the model.** Settings → Integrations → Ask Claude: Opus (the default), Fable, Sonnet, Haiku or another
  model, for questions and the chat; meetings have their own. Codex isn't supported yet.
- **Phone apps in their own window.** Open an Android phone's app (say YouTube) in a PC window of its own: from the
  phone screen's Apps grid (**Open in its own window**), the phone's page (**Phone apps**), a Home shortcut or Quick
  search. The app runs on the phone but not on its screen, so the phone stays free; up to 4 at once. The window keeps
  its shape (Phone, Tablet or Wide), and zoom makes the app's content bigger or smaller. Needs Phone screen set up
  (Wireless debugging or USB), the new Orbit app on the phone and Android 11 or newer. Protected video shows black,
  some apps don't run outside the phone's screen, and the sound is the whole phone's. An app already open on the
  phone moves into the window and closes with it. Tried on an emulator only so far.
- **Ask Claude chat.** A conversation you can type in: Quick search → **Ask Claude chat**, or **Reply** on the
  island's answer. Spoken questions, Quick search and the chat share one conversation; typed questions aren't read
  aloud. The conversation goes on after a pause (a new one starts after 2 hours of silence, or with **New
  conversation**), and earlier conversations can be continued.
- **Continue a conversation elsewhere.** The chat shows the conversation's id. **Copy command** gives the line to
  paste in a terminal (`claude --resume …`), **Open in terminal** opens one (Windows). There it is your full Claude
  Code, as a copy: it and Orbit's conversation go separate ways from then on. Open in terminal hasn't been tried in
  a real window yet.
- **Claude Code inside WSL.** Ask Claude's settings → **Claude Code runs**: on this PC or in WSL (Windows), with the
  distribution and the folder there. Questions, meeting answers and meeting notes then use the Claude Code, sign-in,
  folders and MCP servers of your WSL. Tried with a native install in Ubuntu; not with an npm or nvm install, nor
  with the Store package of Orbit.
- **MCP servers outside meetings.** Ask Claude's settings → **MCP servers outside meetings**: None (the default),
  the ones ticked for meetings, or all the servers your Claude Code has. Claude answers without asking you first, so
  it can use anything those servers can do, and a web page it reads could steer it: choose with that in mind. A
  meeting's conversation never gets them (only the ticked ones, and no web).
- **Ask Claude shortcuts.** Five global shortcuts, each off until you pick one in Ask Claude's settings: ask a
  question without saying “Orbit, ask Claude”, open the chat, start a new conversation, continue in a terminal
  (Windows) and switch between English and Hindi + English. Quick search has a row for each, and the chat has its
  own keys (Esc stops an answer, Ctrl+Shift+O new conversation, Ctrl+Shift+C copies the continue command, Up brings
  back your last question). No real key press has been tried yet.
- **Hindi and English.** Settings → Voice → **Languages**: with Whisper large-v3-turbo or large-v3 chosen, questions
  to Claude can be in Hindi, English or both in one sentence, and Claude answers in the language you asked in.
  “Orbit, ask Claude” and all commands stay English, and so do meetings. A Hindi answer is read aloud only when
  Windows has a Hindi voice; otherwise it is shown. Tried on recordings only, not yet with a microphone.
- **Meeting notes with their screenshots, as rows of the Meetings database.** A recorded meeting's notes are saved
  as `Meetings/<date> — <title>.md`, a row of the Meetings database with its date, who it was with and a summary,
  and the recording (transcript, audio, screenshots) in a folder of the same name beside it. Screenshots that show
  what the notes talk about appear right there in the notes; those are kept when old recordings are cleaned up.
  Folders from earlier builds are moved to the new layout the first time Orbit starts.
- **Pictures in notes, and Download as PDF.** A picture written in a note shows where it is written, on the PC and
  on the phones (a tap opens it full screen). A note's "More" menu has **Download as PDF**: the note as it reads,
  on white A4. On Windows it goes straight to Downloads; in a browser the print window opens; not in the Mac window
  yet.
- **A new home screen on the phone, in six looks you can rearrange.** Home is one page of sections: at a glance,
  what needs you, your main PC, shortcuts, devices, agents and notes. Pick a look (Overview, Focus, Board, Console,
  Rings, Cards), then drag sections into your order, switch off what you don't need, choose each one's style and an
  accent colour: the layout icon on Home, or Settings → Appearance → Home look. Android was checked on an emulator;
  the iPhone version has not been seen running yet.
- **Dictation (Windows, off by default).** Hold a shortcut (Ctrl + Win suggested) or press one to start and stop
  (Ctrl + Space suggested), speak, and the words are typed into the app you're in: Settings → Voice → Dictation.
  It's offline, uses the speech model and languages of voice commands, and works with voice commands off. Filler
  sounds are dropped, nothing said runs as a command, and where it can't type the island shows the text with
  **Copy**. Nothing leaves the PC. Not yet tried with real keys and a real microphone.
- **Status on the island's right (Windows).** Closed, four small dots at the bar's right end show what Orbit is
  doing: they bounce with your voice while it hears you, run as a wave while it writes what you said or Claude
  thinks, settle into a check when a dictation is typed, and a recorded meeting shows a breathing red dot with its
  time. Merely waiting for “Orbit” shows nothing. Open, the same things float as icons beside the island, the
  mirror of the shortcuts on its left, and a click opens their controls; voice commands' Pause and Turn off live
  there, under their microphone, not in the island's list. Pointing at a sign says what it is. Settings → Island →
  Status on the right (on by default).
- **Files open inside Orbit Notes.** On the phone, sound plays in a player over the note (seek, 10 s back and
  forward, 1×, 1.5×, 2×), video plays full screen, PDFs show their pages and text files show as text, streamed from
  the PC or kept in a cache that trims itself; other files offer **Open with another app** and **Save to phone**.
  On the PC, sound and video play in the page with a speed control, a PDF shows in the page, and a sound link in a
  note gets its own small player, so a meeting's note can be listened to in place.
- **Speak from Quick search's shortcut.** Settings → This PC → Quick search → *The shortcut opens*: Voice. Alt + Space
  then listens for one sentence, no “Orbit” needed, and shows your words on the island; start typing to search
  instead, press it again to cancel. The search box has a microphone button too. Works with voice commands off.
- **Claude for what Orbit doesn’t know.** Settings → Voice → *Let Claude take what Orbit doesn’t know* (off by
  default): a sentence Orbit isn’t sure of goes to your Claude Code as text, which picks one of Orbit’s commands,
  answers it, or hands it to Ask Claude, instead of “Did you mean…?”. Locking, sleep, shutdown, ringing and a device’s
  own commands ask first. Never in a meeting.
- **Dictations stack, and the island stays shut.** Press again while the last dictation is still being written
  and nothing is lost: each is typed in the order you said it, back to back ones together (up to 5 waiting). While
  you dictate, held or hands-free, only the dots in the closed bar say so; click them to see everything you've
  said so far in a panel on the right, with **Stop** and **Cancel** hands-free.
- **Dictation's own language.** Settings → Voice → Dictation → Language: *As set for voice*, *English*, or *Hindi
  and English* (with a Whisper model that reads Hindi); the chip in the panel switches it too.
- **Your words in Dictation.** Dictation learns how you write the words it gets wrong. After a dictation is typed,
  click the check beside the island and press **Fix** to correct it right there: a small change that sounds like
  what was heard is learned (“Learned: ignite → Ignyte”, with **Undo**), and **Copy** puts the fixed text on the
  clipboard. With *Clean up with Claude* on, correcting yourself out loud (“ignite, no, Ignyte with a y”) is
  learned too; an instruction in what you say never is. Settings → Voice → Dictation → *Your words* lists them with
  how each was learned: search, add, change, delete. Applied to every dictation, with Claude or without; kept on
  this PC only.
- **A speech model for dictation.** Settings → Voice → Dictation → *Speech model for dictation*: the commands' one
  (the default) or another downloaded model, loaded at the first press and freed a minute after; Hindi follows it.
  A model used by meetings, dictation and commands is loaded once.
- **Dictation cleaned up by Claude.** Settings → Voice → Dictation → *Clean up with Claude* (off by default):
  punctuation, mishearings, “scratch that”, “new line” and “bullet” fixed before typing. The sound never leaves the PC;
  when Claude is slow or off, your words are typed as they are.
- **A model for each use.** Ask Claude, meetings, what Orbit doesn’t know and Dictation’s cleanup each pick their own
  Claude model; meetings can use their own speech model, loaded only while a meeting is listened to.
- **Write notes later.** A recorded meeting without notes can get them afterwards: **Write notes** on the island
  when they fail (with the reason), and Settings → Voice commands → Recording lists those meetings.
- **Nothing skipped in a recorded meeting.** A heavy speech model reads slower than people talk, and what it
  couldn't keep up with used to be dropped. Now it is read from the recording after the meeting, put into the
  transcript where it was said, and the notes wait for it (at most an hour), with progress and **Write notes now**
  on the island and in Settings. A new meeting, a dictation or a command always goes first, and it picks up again
  after a restart. Settings → Voice commands → Recording → Read what was skipped after the meeting (on by default).
  A meeting that isn't recorded keeps nothing, as before.
- **Read again from the sound.** A recording whose sound is still kept can be read again with the meeting speech
  model as it is set now, for a new transcript and new notes; the old ones are replaced only when it is complete.
- **Meetings are read side by side.** Read again on a second recording, or a meeting that ends while another is
  still being read, starts at once with its own progress and its own Stop / Write notes now; before, it waited
  until the first was stopped. One line on the island says them all (“Reading 2 meetings, 310 of 600, about
  8 min left”), and the time left shows once the speed is known. Claude writes several meetings' notes at once
  (three at most, the rest in order); questions and dictation cleanup never wait for them.
- **Read side by side.** Settings → Voice commands → Recording → *Read side by side*: how many stretches of sound
  are read at once after meetings (1 to 8, or let Orbit decide). Measured on a 24-thread PC with Whisper large-v3,
  two at once were slower than one, so Orbit reads one at a time unless you set more, and never beside a meeting
  or a dictation. On Windows that reading runs at below-normal priority.

- **A Mac and a Linux PC share their own mouse and keyboard too.** A Mac: push the pointer off a side of the
  screen; **Control+Option+Esc** brings it back, and Command+C, V, X, A and Z arrive as Ctrl shortcuts on Windows,
  Linux and phones (Command stays Command on another Mac). A Linux PC on X11: push the pointer off a side; on
  Wayland, **Ctrl+Alt and an arrow key** move it to the device on that side. The page lists what the PC must allow
  first: on a Mac Accessibility and Input Monitoring, each with Open settings; on Linux one udev command to copy.
  Until then the mouse stays home. Not yet tried on a real Mac or Linux desktop.

### Changed

- **Choose how often agents may call**: Rarely, Normal or Often, in Settings → AI agents, for all agents together
  (Normal: 2 in 10 minutes, 4 an hour, 15 a day). A question can ring a second time 10 minutes later if you're away;
  alarm mode still repeats every 2 minutes, now 5 times at most.
- **News rings as a normal call.** When an agent only has news for you while you're away, your phone rings the
  normal way (Silent and Do Not Disturb keep it quiet), at most once every 30 minutes.
- **A call that may not ring arrives as a notification** instead of being lost, and the agent is told when it may
  call next, in your local time.
- **An agent's call rings for 30 seconds, then is quiet for good (Android).** A call could keep sounding until its
  question ran out half an hour later when Android had put the app to sleep mid-ring. Now Android itself ends the
  ring, the call screen closes, and one silent "Missed call" notification stays that opens the question. Touching
  the call screen, typing or Speak picks the call up: the ringing stops and the screen stays.
- **A softer call tone (Android).** An agent's call plays Orbit's own tone, two soft notes every three seconds with
  two light taps, instead of the phone's ringtone. A priority call still sounds on Silent, but starts quietly and
  no longer pushes the alarm volume to 80 %.
- **The phone asks for less (Android).** First run asks only for notifications and staying connected in the
  background; "Allow all" is gone. Every other permission is asked when you turn on the feature that needs it.
  Calls and texts no longer asks for contacts or Bluetooth: contact names are their own switch. Settings →
  Permissions lists permissions by feature. Nothing changes for permissions you already gave.

- The phone no longer saves a file from Notes to Downloads when you tap it: only **Save to phone** does.
- Claude's answers stay on the island as long as they take to read (6 s and 0.35 s a word, 10 s to 2 min), wait
  while you point at them, and stay until closed after a click on the text. Settings → Island → Answers stay: *As
  long as they take to read* / *Until I close them*.
- Meeting notes put each screenshot under its own topic, right after the words it explains, with a caption saying
  what's on it; Claude looks at the screenshots before writing.
- Settings says when Claude Code in WSL can't read Orbit Notes because the vault's drive isn't mounted there.

### Fixed

- **Agent calls**: a call Orbit wouldn't ring no longer throws the question away; a message turned down for sending
  too fast no longer uses up a call; alarm mode no longer rings through Silent when "Ring through Silent" is off; a
  priority call in quiet hours isn't counted as a quiet message afterwards; the call limits are no longer reset by a
  restart, and agents on other machines share them; the inbox never drops a question still waiting for an answer.
- **Agents are told the truth about Do Not Disturb**: a notification kept quiet says so instead of "sent".
- **A spoken answer is read by the best speech model already loaded**, in your language, and the answer it names is
  found more easily ("the second one", the first words of an answer, Hindi words).
- **Checklists read the same on the PC and the phone**: tasks in a code block aren't steps, a checklist without
  `keep` is kept until you delete it, and a new step goes right after the last one.
- **Long meetings get their notes.** A meeting with many screenshots used to stop with “Claude took too long”.
  Orbit now puts the screenshots on sheets of up to 10, each labelled with its time and file name, leaves out
  ones almost the same as the one before (their files and links stay), and Claude opens a single screenshot full
  size only when it needs the detail. Claude gets more time for longer meetings (3 minutes, plus a minute per 10
  minutes recorded, up to 12), and if it still runs out, the notes are written from the transcript alone and say so.
- **A Mac using another PC's mouse and keyboard gets Shift, Ctrl and Alt** from a Windows PC, and the keypad.
- **A Mac with a Retina display and a second display** no longer shows its screens overlapping in the arrangement
  and in screenshots.
- **Meetings uses the whole window on a PC.** The page grows to the window’s width (up to 1680 px) instead of
  stopping at 1040 px, and a meeting’s notes fill the space beside the list.
- **Control from your PC turns back on.** Switching a phone to Wireless debugging and back to the Orbit app no
  longer leaves it stuck on “On the phone, turn on Control from your PC” while it is already on: the switch wakes
  the phone at once and the next push crosses, a phone that is briefly busy is asked again, and the phone never
  asks for a permission Android already shows as on.
- **Reading a meeting again finishes.** A pass's clock now counts only its own reading, never the time it waits
  for another meeting to be read, or for a meeting or a dictation to end. Read again may read for up to 24 hours
  (Whisper large-v3 reads about 3.2 times the sound on a fast PC, more than the old bound of 3 times allowed, so
  long meetings never finished); the notes after a meeting still come within the hour.
- **Meetings waiting to be read are read one after another** instead of a slice each: what a meeting skipped
  first, then Read again, each in the order it was started. The others say what they wait for ("Waiting for ‘…’
  to be read first", "Waiting for the meeting to end") and show a time left only once they read, from their own
  speed.
- **Read again keeps what it read.** Stopped, timed out, or interrupted by a restart or shutdown, the next Read
  again of that recording with the same speech model goes on from there ("Continuing: 118 of 341 already read")
  and gives the same transcript as a run that never stopped; another model starts over. The kept part is deleted
  when the pass completes or the recording's sound is deleted.
- **A Mac shows only what a Mac can do.** Settings and its search no longer show options that only
  work on Windows (gaming mode's auto-detect, the status dots' pill, shortcut tiles, the island outline). Clipboard
  history says ⌘ K, and moving notes to Google Drive shows a Mac path.
- **Claude reads your notes from WSL.** With Claude Code in WSL and Orbit Notes on a drive WSL doesn't mount (such
  as Google Drive's `G:`), Ask Claude, the chat and meetings used to answer without your notes. Claude now reads
  them through Orbit's own read-only notes tools (search, read a note, list a folder, a database's rows); nothing
  that writes is within its reach. Settings says Claude can't read Orbit Notes only when even those can't run
  (WSL's interop off), and why.
- A meeting's Claude can also list a notes folder and a database's rows, and reads a long note in parts.
- **A note's PDF looks like paper.** Download as PDF prints on white paper with real margins in either theme
  (Orbit's window painted the margins black). Text is set at a report's size so text and screenshots share pages,
  the properties are a few quiet lines under the title without repeating the summary or the date, and a meeting's
  screenshot links print as “69 screenshots, in shots/”. Links inside Orbit print as plain text.
- Dates in a note's properties read as dates (“Dec 9, 10:30”) in the reading view.
- Meeting notes are written even when Claude Code runs in WSL and the vault is on a drive WSL doesn't mount (such
  as Google Drive's `G:`): Claude reads a copy of the transcript and screenshots in Orbit's own folder, deleted
  afterwards. Before, such a meeting got no notes at all.
- With Claude Code in WSL, the notes gave Claude Windows paths for the screenshots, which it couldn't open.
- A screenshot Claude repeated inside a sentence took the whole sentence out of the notes.
- Nothing stays on the island for good: a half-written answer goes when Claude fails, Claude that never answers
  says so after 80 s (3 min 20 s while writing), and an old answer can't come back after a new question or Close.
- The recording consent message shows for 3 seconds and goes; **Copy** stays on the recording's island controls.
  *Ask before recording* waits up to a minute.
- Docs: agent settings are under Settings → AI agents, screen view under Settings → Screen sharing.

### Removed

- **Focus sessions and timers.** No more timers, focus timers or the Focus switch. Do Not Disturb now has the
  exceptions: Settings → Notifications → Do Not Disturb says when it's on (quiet hours, a pause, your phone's Do Not
  Disturb) and what still gets through (calls: everyone, starred contacts or no one; repeat callers; the apps you pick).
  Calls keep showing as before unless you change that, and your Focus choices move there. The Focus shortcut and "Orbit, focus" now turn on Do Not Disturb for an hour.
- **Leaving checklist.** "I'm leaving" and its checklist are gone. Low battery and left-behind alerts stay, and so
  do smart triggers for leaving home.
- **Order tracking.** Food and parcel orders no longer show on the island. One-time codes still do.

## 5.0.0

Talk to your PC, get help in your meetings, and make the island yours. The iPhone app finally pairs, Android asks
for every permission on one page, and a phone's screen on your PC keeps up. 4.9.1 was never released on its own:
its changes, listed under 4.9.1 below, reach you in 5.0.0 too.

### Added

- **Voice commands (Windows, off until you turn them on).** Say “Orbit, pause”, “Orbit, lock”, “Orbit, next track”
  and more, also in the middle of a sentence. Speech is turned into text on your PC by an open speech model
  (downloaded once when you turn voice on); no audio leaves the PC. Pick the microphone, teach Orbit how you say its
  name, and switch off commands you don't want. Turn *Commands in the middle of speech* off if Orbit reacts to
  ordinary talk.
- **Ask Claude (Windows).** “Orbit, ask Claude …” sends your question (text only) to Claude Code on your own
  account. The answer shows on the island and can be read aloud, with a natural voice if you install one. Claude can
  read the folder you choose and your Orbit notes, and search the web; it can't change, run or delete anything.
- **Help in meetings (Windows).** Orbit listens to a meeting (your microphone and the PC's sound) and, when you say
  “Orbit, answer that” or press the quick launcher's hotkey, suggests what to say in one to three sentences on the
  island. Claude looks in your Orbit notes first; when the answer isn't there it gives a safe, general one and never
  makes up facts. Add your own *Instructions for Claude in meetings*: who you are, your role, how you like to answer.
- **Orbit offers to follow a call (Windows).** When a call app (Zoom, Teams, Meet in a browser and others) holds the
  microphone, the island shows “Meeting detected”: press the Orbit hotkey (Alt+Space) or Start within 15 seconds and
  Orbit follows it; nothing is heard before. In Settings, *When a call starts* can also be Start by itself or Off.
- **Record a meeting and get the notes (Windows, off by default).** With *Record meetings* on, Orbit shows a consent
  message you can copy into the meeting chat and waits for **Start recording** (or **Skip**). It saves your
  microphone, the PC's sound, the transcript and screenshots of the meeting window (only when it changes) under
  `Meetings/` in Orbit Notes; when the meeting ends Claude writes the notes: summary, decisions, action items, open
  questions. Recording other people usually needs their consent. If your notes folder is in a synced folder (Google
  Drive, iCloud…), that sync uploads the recordings. Audio and screenshots are deleted after 30 days unless you
  change it.
- **Shortcuts for meetings (Windows and Mac, off until you pick one).** In Settings → Voice commands → Meetings,
  pick a key for *Meeting* (start or end listening) and one for *Recording* (start recording, asking first as
  always; press again to end the meeting and save it). Both are in Ctrl+K and quick search too. While recording, the
  island shows a red dot and the whole word “Recording”; while only listening, a green mic and “Meeting”.
- **Screenshots of recorded meetings you can find (Windows).** Every 10 seconds Orbit keeps a picture of the meeting
  when it changed, in the recording's `shots` folder; Settings shows how many, and the notes link each one. It finds
  the meeting window of Meet, Zoom and Microsoft Teams (new, classic and on the web: the meeting window, not the chat
  or the sharing toolbar) even when the call's tab isn't showing, and asks on the island when it can't tell. New under
  Recording: *Screenshots*: Meeting window, Whole screen or Off. When none are taken, Settings and the log say why.
- **A choice of speech models (Windows).** One choice for commands, questions and meetings. Light is quick and
  small; Heavy (NVIDIA Parakeet 0.6B, a 460 MB download, about 1.1 GB of memory) gets about a third fewer words
  wrong; three Whisper models (distil-large-v3.5, large-v3-turbo, large-v3) often hear accents better but are slower.
  Download any of them, keep several and delete the ones you don't want.
- **Choose the island’s shape, its layout and its colour (Windows and Mac).** At rest a Notch, a Pill, a Line or
  nothing; open, a Compact, Card, Wide or Cover player with the shortcuts in it, beside it or off, as icons or
  tiles; an accent of your own, a background that follows the music or stays dark, light or see-through, an
  outline and the corners. Settings → Island shows each choice as a small preview, with a live one on top and
  **Try it**.
- **A calmer Android Home.** Home is the “Good morning” glance, in two views: a simple one, and one with your
  devices as rings. Battery rings fill and move. The swipe between two home pages is gone.
- **Pin gaming mode as a shortcut**, on the PC and on the phone.
- **Gaming mode keeps Orbit small.** No meetings start, and voice commands rest: the speech models are unloaded and
  the microphone is let go until gaming mode ends. A meeting already running when a game starts carries on.
- **Orbit without Tailscale at home.** PCs now pair and talk to each other over your home network too: type the
  longer code another PC shows. Both PCs check each other’s key, so other devices on the Wi-Fi can’t get in. The PC
  lists your home networks in *Settings → Connections* (rename, remove), and setup asks “Is this your home network?”
  when there is no Tailscale. Older PCs keep working over Tailscale.
- **iPhone: much more of Orbit (experimental).** Media and volume, scenes, send text or a link to your PCs, text and
  links from your PCs, ring the iPhone, and AI agent questions you can answer, all while the app is open. A first
  page explains that the app needs no iOS permission, only Tailscale, and what leaves the device.
- **iPhone Home like Android's**: “Good morning” and how your devices are doing, then the devices as **Simple** cards
  or **Rings** with their batteries (Settings → Home view). Tap a device for its page.
- **iPhone: scan the pairing code in Orbit** (+ → Scan the QR code). The camera is asked for only then; the Camera
  app and typing the code still work.
- **iPhone over the home network, without Tailscale** (Settings → Home network, off by default): encrypted, and only
  to the key the PC showed at pairing. A PC without Tailscale pairs by scanning its code on the same Wi-Fi.
- **iPhone: Orbit Notes.** Capture a thought to today’s Inbox note, browse, search, read, edit, rename and delete the
  notes on your PCs, and tick to-dos, while the app is open.
- **iPhone: files to and from PCs.** Pick files in Files or use Share → Orbit in any app (files, photos, text,
  links); big files go in parts and go on after a drop. Files a PC sends are saved in Files › On My iPhone › Orbit.
- **iPhone: widgets and quick actions.** Home-screen widgets for your devices and battery, Lock, Mute and scene
  buttons (also in Shortcuts and Siri), and quick actions on the app icon.
- **iPhone: see and control a PC's screen** (experimental): the PC's picture full width, touch or trackpad as the
  mouse, the keyboard with Ctrl / Alt / Shift / Win and shortcuts, and Paste, as on Android.
- **iPhone as a PC's microphone** (experimental) while that screen is open, into the PC's virtual cable (VB-CABLE).
- **iPhone notifications while Orbit is closed** (preview, off by default): agent questions with answer buttons,
  agent calls, links, text, files and Find my phone, end-to-end encrypted through a relay you run. PCs push links,
  text, files and rings they send an iPhone too.
- **Every permission on one first page.** Android: what each one is for, its state and one button, with **Allow
  all** that asks for each in turn and never nags after a no. Nothing is required, and the same page is in Settings
  → Permissions, with **What leaves this device** in plain words. Mac: all macOS permissions with their state
  (Accessibility, Screen Recording, notifications, Bluetooth, Automation and Local Network) on the first page of
  setup.
- **A privacy page** ([PRIVACY.md](PRIVACY.md)): what Orbit keeps, where, and every case where something leaves your
  devices. Settings → About links to it on the PC, Android and iPhone.
- **Open-source licences inside every build**: Settings → About on the PC and on Android, in the Mac app and in the
  Linux packages.
- **Keep a phone's screen on top (Windows, Mac).** The pin in its toolbar keeps the window above your other windows
  without taking the focus; Orbit remembers your choice for the next time.
- **The iPhone app may be published in Apple's App Store and TestFlight**, by Orbit and by forks, under an extra
  permission to the GPL ([LICENSE-APPSTORE.md](LICENSE-APPSTORE.md)). Orbit's license stays GPL-3.0-or-later.
- **The island's clock on the Mac (not yet tried on a real Mac).** *Show the time* puts the time beside the notch,
  or in a small pill on a display without one, in your Mac's 12- or 24-hour format.
- **The date on the island (Windows, Mac).** *Show the date* puts the date with the time, short and the way your PC
  writes it: “Tue 8 Dec · 21:15”. On a Mac with a notch the date sits on the other side of the notch (not yet tried
  on a real Mac).
- **Bluetooth link on the Mac (not yet tried on a real Mac).** A phone paired with the Mac reaches Orbit over
  Bluetooth when there is no network, as on Windows. macOS asks for Bluetooth.
- **Audio between the phone and the Mac (not yet tried on a real Mac).** Play the Mac's sound on the phone (macOS
  asks for Screen & System Audio Recording), the phone's sound on the Mac, and use the phone or another computer as
  the Mac's microphone with BlackHole, a free virtual cable you install yourself. The Mac's own mic works as a remote
  mic (macOS asks for the Microphone).
- **Ring headphones and speakers connected to a Mac, and pick its microphone (not yet tried on a real Mac).**
- **Voice commands, Ask Claude and meetings on the Mac (not yet tried on a real Mac).** The same as on Windows,
  with all five speech models: macOS asks for the Microphone, and for Screen & System Audio Recording to hear the
  other side of a meeting. Answers are read by the Mac's own voices or the natural voice. A call is noticed by itself
  on macOS 14.2 and newer; earlier, say “Orbit, start meeting”. Recordings have no screenshots on a Mac.
  *Set up voice* does it all with one button: the download, the Microphone, the Mac's own microphone, a quick test;
  *Remove voice* deletes it all again. The speech runtime stays a separate download, not part of the app.

### Changed

- **Orbit has a logo of its own**: a ring with Orbit's island riding it. It's on every app and Store icon, the tray
  and menu bar, Android's launcher (with a themed icon) and notifications, the iPhone and the dashboard, which now
  has a tab icon too.
- **A smaller idle bar (Windows).** The idle bar no longer shows the date, battery or the next meeting. *Show the
  time* puts a small clock there if you want one, and *Show the island* turns the island off altogether.
- **The Mac island fits the notch.** The wings beside the notch are only as wide as what they show, instead of a
  fixed 300-point bar; without a notch it is a small pill. Nothing shows while nothing happens.
- **A phone's screen keeps up (Android).** On a slow link (Tailscale away from home), the screen fell seconds behind.
  The phone now drops late pictures and shrinks the picture until the link keeps up, and grows it back afterwards. A
  USB cable works too. Needs the 5.0 app on the phone.
- **No Google libraries inside Orbit (Android).** The QR scanner is Orbit's own (it asks for the camera the first
  time), and location and left-behind alerts use Android's own location service. Orbit is now free software all the
  way down.
- **Left-behind alerts save battery (Android).** While the phone is still on the same Wi-Fi, the left-behind watch
  takes no location fixes.
- **Pairing dialog.** It shows this PC's Tailscale name for typing, tells iPhone users to scan with the Camera app,
  and says so when Orbit can't read Tailscale instead of showing a code that can't work.
- **Settings rows on the PC** no longer squeeze their labels.
- **One version number** for every platform, from the `VERSION` file; the iPhone and Mac apps show the release's
  real version.
- **Focus timer** is the new name of the 25-minute timer with breaks: “Start a focus timer” in the search, with
  Focus and Break rounds as before. Typing its old name still finds it.

### Fixed

- **iPhone pairing works.** The iPhone refused every QR code made by current PCs and Macs. Scan the code with the
  Camera app, or type the PC's Tailscale name and the code.
- **iPhones and Macs connect.** On a Mac with Tailscale from the App Store or the standalone app, Orbit couldn't read
  Tailscale and refused every phone.
- **Clearer iPhone errors.** Tailscale off, a different Tailscale account, or a PC that removed this iPhone each get
  their own message instead of a timeout. What an iPhone can't do, and why, is listed in the README.
- **Security fixes** from an audit: a phone's screen over the home Wi-Fi now proves it is the same phone; the phone
  tells unpaired devices nothing but that Orbit is there; the phone link over the home network runs only at home.
- **A game that holds the pointer.** When a full-screen game (one with an anti-cheat) ignores Orbit's clicks and moves,
  Orbit notices, stops sending, and the phone says why. Control comes back by itself once the game is closed.

### Removed

- **Home Assistant over MQTT.** Voice commands take its place for controlling the PC by voice.
- **Port bridge** (opening another PC's localhost web app). *Watch Downloads* stays.
- **Send to my phone.** The PC no longer sends a pairing request to your phone. Scan the PC's QR code, or type its
  address and code in Orbit on the phone.

## 4.9.1

Mac fixes: macOS permissions and notifications now take, and phones stay connected over Tailscale IPv6.

### Mac

- **Accessibility, Screen Recording and notifications work.** The Mac app was signed only as `a.out`, so macOS
  never matched a grant to Orbit: Accessibility showed on in System Settings and off in Orbit, and notifications
  were refused without asking. The app is now signed as `dev.orbit.mac`.
- **Open Settings puts this Orbit in the list.** Pressing it for Accessibility or Screen Recording now asks macOS
  first, so the current Orbit shows up in System Settings instead of a row left by an older version.
- **Turned it on and Orbit still says no?** macOS gives the running Orbit the new answer only after a restart. The
  permission row now says to quit and reopen Orbit.
- **No more dropped connections over IPv6.** Orbit took the Mac's own Tailscale IPv6 address for broken (macOS
  never connects a Mac to itself over it) and reopened it every 30 seconds.

**Updating from an older Mac version:** macOS remembers the refused notifications. Turn Orbit on once in System
Settings → Notifications, and grant Accessibility again from Orbit (Open Settings, then quit and reopen Orbit).

### Everywhere

- **Privacy mode.** Turn it on from Settings → Privacy & security or a Home shortcut: phone notifications, texts,
  codes and clipboard previews stop popping up on this PC and stay out of the dashboard until it's off. It turns on
  by itself while you share your screen in Zoom, Teams, Meet and other apps, or with a device through Orbit; switch
  that off if you'd rather not.
- **Pause Orbit for 1, 6 or 8 hours.** Nothing pops up, rings or syncs, and your devices can't reach or control this
  PC until it's back on.
- **Admin mode for screen sharing (Windows).** Phones and PCs that view this screen can see and use admin prompts
  and apps that run as administrator. Windows asks for permission once.
- **Phone screen works on phones with a broken screen recorder.** Some Realme and OPPO phones ship a screen
  recorder that crashes ("The phone’s screen recorder keeps crashing"). Orbit now records the screen with the Orbit
  app instead; update the app on the phone to 4.9.1.
- **Hear your phone on the PC.** In a phone's screen, the speaker button plays the phone's sound here and keeps the
  phone quiet (Android 11 or newer, Orbit app 4.9.1).
- **A phone's screen is quicker and tidier.** At home it goes straight over Wi-Fi instead of through Tailscale; less
  delay between the phone and the PC, app names and icons in Apps,
  and a simpler toolbar: the rarely used buttons are under More.
- **Settings are easier to find your way around.** Grouped by what you want to do, with clearer wording; every
  setting is still there and search finds it.
- **The phone's Settings match.** The Android app uses the same groups (Privacy & security, Devices, Notifications &
  calls, Features, Advanced), screen sharing has its own page, and search finds more settings by other words.
- **A phone's screen on your PC stays connected.** Another adb on the PC (Android Studio, an older one on PATH, or
  one in WSL) could restart adb and drop the phone right after it connected: "Connected" for a moment on the phone,
  then an error here. Orbit now runs its own adb server, reconnects when the connection drops, and says what went
  wrong when the phone's screen recorder fails. You no longer need to type the Wireless debugging port: Orbit finds it,
  also after it changes, and tells you when Wireless debugging is off.
- A refused pairing (wrong or expired code, too many tries, a device id in use) is now logged on the PC with the
  reason.

## 4.9.0

Approve your agents from anywhere: Claude Code and Codex permission prompts on the island or your phone, status
from Gemini CLI, Cursor, Copilot CLI and opencode, and agents on your other machines through your PC. On the device
side: reply to phone notifications from a PC, images in clipboard sync, resumable transfers with folders, your
phone's photos on the PC, and the battery ring in the Windows taskbar.

### AI agents

- **Approve Claude Code from the island or your phone.** `orbit hook` plugs into Claude Code's own hooks, no MCP
  setup. When Claude wants to run a command or edit a file: Allow / Deny / Terminal on the island at your PC, or the
  question on your phone when you're away. When the island can't show all of it (several lines, a long command, a
  file edit) it says Review, and you allow from the page that shows everything. No answer in time and Claude asks in
  its terminal as usual; Orbit never allows anything by itself. Quiet hours, gaming mode and muted agents apply.
- **"Claude finished" and "Claude needs you"** on the island at the PC, on your phone when away.
- **Running now** in the Agent inbox: every agent session Orbit hears from (hooks and MCP), working, needs you or done.
- `orbit hook install claude --write` adds the hooks to `~/.claude/settings.json` (backup first, your other hooks
  stay); `orbit hook uninstall claude --write` takes them out. `orbit hook install codex` prints Codex's `notify` line.
- **More agents through their own hooks.** `orbit hook install codex|gemini|cursor|copilot|opencode --write` sets up
  Codex, Gemini CLI, Cursor, GitHub Copilot CLI and opencode (1.x, as a small plugin) the same way: backup first,
  your other hooks stay, `uninstall` takes them out. Codex's permission prompts get Allow / Deny on the island or your
  phone like Claude Code's (trust Orbit's hooks once in Codex's `/hooks`). The others show started, needs you and
  finished, and you approve in the agent: their hooks can't answer a prompt, or fire for every tool call.
- **Session steps.** Running now shows what each session did lately: your prompts and the tools that ran, one line
  each (the command, the file), the last 20. Kept in memory on the PC only (not sent to phones), never notified;
  no file contents or tool output, and tokens, passwords and URL queries are blanked out.
- **Agents on other machines.** Claude Code on a server, cloud VM, second laptop or Raspberry Pi of your tailnet
  reaches you through the Orbit on your PC: Settings → Notes → For AI agents → *Agents on other machines* → Add shows
  a one-time code; run `orbit agent-pair <pc> <code>` there, then `orbit mcp --remote <pc>` (and `orbit hook --remote
  <pc>`). Only the `orbit` program is needed there. Its token only carries messages (plus calls and notes if you
  switch them on), works only from that machine, and stops at once when you remove it.
### Your devices

- **Reply to phone notifications from your PC.** WhatsApp, Telegram, Signal, Messages and other apps with a reply
  button get a reply box in the notification centre (Enter sends, Esc cancels) and in the Windows toast.
- **Phone notification buttons on the PC.** Mark as read, Archive, Like… show in the notification centre too. The
  phone decides: buttons of banking and security apps and of notifications with a hidden code never reach a PC, and a
  request that didn't come from a paired PC's own screen asks on the phone first. Switch it off on the phone in
  Settings → Modules → Notifications → *Replies from PCs*.
- **Images in clipboard sync.** Copy a screenshot or picture on a PC and paste it on your other PCs and phones; on the
  phone, the Send clipboard tile and button send a copied image, and the share sheet has *Copy to clipboards*.
- **Clipboard history keeps images** too, with a thumbnail (the last 10, at most 40 MB); Settings → Clipboard →
  *Images* turns both off (PC).
- **File transfers resume.** A file that stops half way (the connection dropped, the phone moved between Tailscale
  and your home network, Orbit restarted) goes on from where it stopped, for up to 24 hours. Each file is checked
  with its SHA-256 when it arrives.
- **Folders.** Drop a folder on a device (or pick one with **Folder**, or *Send to* in Explorer) and it arrives as the
  same folder in `Downloads/Orbit`. Older Orbit versions get the files side by side.
- **Files up to 8 GB** (was 512 MB). Files over 25 MB still wait for **Save** on the phone.
- **Sending to an offline device waits.** It shows as "Waiting for <device>" and goes when the device is back while
  this PC runs, even after a restart. Files on this PC are sent from where they are, not copied first.
- **Transfers card** on Home with progress and Cancel for what is being sent, received or waiting. The phone's
  progress notification has Cancel, and a transfer that gave up has Retry.
- **Your phone's photos on the PC.** A paired Android phone's device view has **Photos**: its photos and videos by
  day (All, Camera, Screenshots, Videos), full size with ← / →, **Save to PC** (the original, into
  `Downloads/Orbit`), drag one out to the desktop, and **Delete**, which Android confirms on the phone (the photo goes
  to the phone's trash). Off until you pick the PC under *Share photos with* on the phone (Settings → PC media);
  only someone at that PC can browse.

### Island

- **Battery ring in the taskbar, by default.** Orbit's tray icon is now the battery ring (same arcs and colours,
  sharp at every display scale), and so is the dashboard window's taskbar button while it is open; the tooltip lists
  each device's level. The island no longer keeps anything on screen: the tucked-away bar and the pop-up on new songs
  are off by default (also after updating), and it comes out only for questions, calls, timers, meetings and
  deliveries. Turn them back on, or put the ring back on the island, in Settings → Island (`island.batteryRingAt`,
  `island.bar`, `island.popUp`; Windows).
### Fixed

- **Home network on a Mac or Linux PC trusted every Wi-Fi.** "Trust this network" stored the adapter's name
  (`en0`, `wlan0`), which is the same at a café. Networks are now told apart by their router, so you need to trust
  your home network once more: Settings → Connections asks when you're on it.
- **Home network ping said too much.** Any device on your home network could read this PC's name, OS and Orbit
  version without being paired. Now it only learns that Orbit runs here; paired devices still get the details.
- **Phone Markdown code blocks.** A note or agent question whose code block shows a line of three backticks no longer ends
  the block early on the phone: fences follow CommonMark (a longer fence, same character, nothing after it).

### Docs

- **How Orbit compares** with NectarLink, TwinDesk, KDE Connect, Phone Link, Coucou, CodeIsland and Claude Code
  Remote Control, including where Orbit is behind ([docs/COMPARISON.md](docs/COMPARISON.md)).
- Templates for a **Homebrew cask** and **winget** manifests of the GitHub downloads, ready to fill in for a release
  ([docs/BUILDING.md](docs/BUILDING.md#publishing-to-homebrew-and-winget)).

### Preview

- **iPhone push, off by default** (Settings → Labs → iPhone push). A first step so AI agents' questions and calls
  reach an iPhone while the Orbit app is closed: the PC seals them so only your iPhone can read them and sends them
  through a small push relay (`orbit-relay`) to Apple's push service. The relay sees only ciphertext and an address,
  never what the message says or which PC sent it. Android phones work as before. The iPhone side is not built yet,
  so nothing reaches a phone today ([docs/spikes/IOS-PUSH.md](docs/spikes/IOS-PUSH.md)).

## 4.8.0

Orbit and Forge are separate: no more extensions, agent questions go through Forge when it is installed, and agent
calls ring as priority calls.

### New

- **Orbit and Forge are separate.** Forge no longer plugs into Orbit. When Forge is installed on the same computer,
  AI agents ask you their questions through Forge's own `ask`: Orbit's MCP server no longer offers `ask`, and `ask` or
  `reach_me` with a question tells the agent to use Forge (and Orbit's `call_me` only when Forge says to escalate, or
  for an emergency). Notifications, island cards, alerts, reports, notes, presence and calls still come through
  Orbit. **Questions from AI agents** (Settings → Notes → For AI agents): *Through Forge when installed* (the default)
  or *Always Orbit*.
- **Agent calls are priority calls.** `call_me`, and `reach_me` while you're away, ring your phones through Silent and
  Do Not Disturb right away; no more "a normal call first, a priority call 15 minutes later". At most 2 calls in 10
  minutes and 4 an hour, one per question (alarm mode still re-rings every 2 minutes). **Calls break through** off
  makes them normal calls again; **Priority calls get through quiet time** and gaming mode work as before.
- **Orbit MCP in Settings.** Settings → Notes → For AI agents shows *Orbit MCP* connected, with **Revoke**, and a
  waiting request with Allow / Deny. The island card allows or denies it right there.

- **A slimmer, wider island on Windows.** The new *Minimal* layout (the default) is a slim, wide bar that shows what
  plays, a waiting card or the date; the open island is wider and lower, cards fit on one line with their buttons
  inline, and there are fewer borders. *Compact* shrinks the tucked-away island to a small battery ring; *Classic*
  keeps the old look. Settings → Island → Layout, or the island's own settings (`island.layout`).
- **Battery ring.** One ring on the island's right with an arc per device — phones, this PC, earbuds — amber when
  low, red when very low, green while charging. Point at it for each device's level (`island.batteryRing`).
- **Floating shortcuts.** Your Home shortcuts float in their own small pill beside the open island instead of a row
  inside it (`island.floatShortcuts`).

### Removed

- **Extensions**: Settings → Extensions, Home panels, extension commands in the palette, process extensions, the
  `orbit-ext-demo` sample and docs/EXTENSIONS.md. `/api/x/v1` now serves only Orbit's own MCP server. An older
  config keeps working: the extension list is dropped and an allowed *AI agents (MCP)* stays allowed as *Orbit MCP*.
- "Keep escalating" (repeated priority calls in alarm mode): every call is a priority call now.

## 4.7.2

The first open-source release: GPL-3.0-or-later, Ubuntu support, and a quieter, more polite way for AI agents to
reach you.

### New

- **Open source.** Orbit is GPL-3.0-or-later. Read the code, build it yourself, send fixes
  ([CONTRIBUTING.md](CONTRIBUTING.md)). The Orbit name and the signed releases stay with the maintainer
  ([TRADEMARK.md](TRADEMARK.md)).
- **Ubuntu 22.04 and 24.04.** The desktop agent as a `.deb` (systemd user service, firewall rule for Tailscale) or an
  AppImage ([docs/LINUX.md](docs/LINUX.md)).
- **Gaming mode** (Settings → Notes → For AI agents). On by hand for a few hours, or by itself while a full-screen game
  runs on Windows. AI agents stay quiet (their messages wait in the Agent inbox) and only a priority call, meant for
  emergencies, rings your phone.
- **Quiet hours for your sleep.** Daily hours (default 22:00 to 07:00) and a one-off pause for AI agents and for phone
  notification pop-ups, plus muting single agents. When the quiet time ends, one card says how many messages came
  in. New switch: **Priority calls get through quiet time**. Turn it off and nothing rings at night, not even an
  emergency.
- **Notifications from other devices: In Orbit only** (PC: Settings → Modules → Notification pop-ups; phone:
  Settings → Modules → From other devices). Another device's notifications stay in Orbit's own list instead of
  popping up; texts, calls, one-time codes, Orbit's own alerts and the apps you allow still pop up. Allow an app
  from the list ("Allow pop-ups") or from Settings.
- **Timer pill.** While a timer, focus timer or focus runs, a small pill on the island shows the time left.
- **Microsoft Store build** (MSIX) and a **Google Play build** of the Android app, next to the GitHub downloads.
- **iPhone app (Experimental):** devices, battery and basic controls while the app is open.
- **Home styles on the phone** (Settings → Appearance → Home style). **Minimal** (the default): how many devices,
  which are online, and a calm chip per device with its battery and a bolt while it charges. **Ring**: your devices
  around Orbit, each with its battery ring and a badge when something on it needs you. **Detailed**: the glance page
  as before. Minimal and Ring keep the full page one scroll down and pin a slim player while music plays; the classic
  grid stays one swipe right.

### Better

- **Agent questions stay on the island.** A question from an AI agent shows as an urgent island card with its
  first answers and a notification. It never opens a window over your work. Alerts and calls do the same unless you
  turn on **Open alerts and calls over everything**. Open on the card brings up the page.
- **Agent calls read well.** Titles are kept to one short line: a long question becomes its first sentence and the
  rest goes into the details, so the phone's call screen and the island never overflow. The MCP tools now tell agents
  to send a short question and put the context in `details`.
- **Steadier over Tailscale.** The PC rebinds its Tailscale listener by itself when it dies or the tailnet address
  changes. On the phone, Tailscale gets its full timeout when nothing else can answer, and Retry always starts a fresh
  attempt.
- **No more stuck island cards.** Sticky cards tuck away after 20 seconds, cards that arrive during a full-screen app
  wait for it to close, and the island keeps watching while the mouse rests on a card.
- **Android asks clearly** before each sensitive permission (location, notification access, SMS and calls).
- **A clearer home on the phone.** Orbit opens on a glance page: a greeting with one status line ("R is offline"),
  a Needs you section only when something does (agent questions, a pending shutdown, earbuds left behind, a low
  battery), the main PC with its most used actions as big buttons, the player, Shortcuts and every other device as one
  row with its one action. Swipe right for the classic grid, unchanged.

### Fixed

- **PC screen on the phone no longer runs forever.** It ends 20 seconds after you leave it (another app, the phone
  locked, the small window closed). The small window has an **End** button.
- **"Open Orbit" while viewing a PC screen** no longer leaves a window stuck on top that nothing closes.
- Phones could not connect over Tailscale until "Restart listening" after the PC's network changed.

### Security

- A full security pass: consent per detail (at most 3 waiting per device), location permission enforced, remote
  scenes never run by themselves and each step needs its own permission, broadcasts between phones filtered by
  permission, file relay consent, notes extension scopes, MCP path and endpoint checks, plain MQTT only on private
  networks.
- Remote control of a PC never runs over Bluetooth.
- See [SECURITY.md](SECURITY.md) to report a vulnerability.

### Removed

- **PC call audio** (answering a phone call on the PC over Hands-Free). Calls still show on the PC; you talk on the
  phone.
- Phone-to-phone control. Only a PC rings a phone or sets its Do Not Disturb.
- **Self-update.** Orbit no longer updates itself from your other devices, and the signed update manifest and update
  signing key are gone. Install each new version yourself from the release page, the Microsoft Store or Google Play.
