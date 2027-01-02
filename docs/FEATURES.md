# What Orbithread does (version 4.7)

Orbithread is a remote for your own devices. A desktop agent runs on each PC (Windows, macOS, Linux) and serves a
dashboard and an HTTP API on TCP port 17800; the Android app (and the experimental iPhone app) pairs with each PC.
Devices talk directly over the home network; with Tailscale (optional, "Away from home") also when one isn't home.
There is no Orbithread server.

Tags: **PC** = desktop agent and dashboard · **Phone** = Android app · **iPhone** = iPhone app · **All** = every client. Platform limits are
listed per platform below; the details for macOS are in [MAC-FEATURES.md](MAC-FEATURES.md).

## The board [PC]

- Open a device from the board or the bar. Hover over its ring or focus it and press ↓ for quick controls.
  The device page has the rest, including Power on supported PCs. Use the strip at the bottom to switch devices.
- Press the same button in the bar to close a page. In a narrow window the area buttons sit along the bottom.
  Inbox brings agent messages and phone notifications together. Home opens your smart devices.
- Type to search or press Ctrl+K (⌘K on Mac). Keys 1–9 run your first nine shortcuts.
- *Customise* lets you start with Hub, Overview, Focus, Console or Rings. Add widgets, drag to move them or
  drag the corner to resize. With a widget focused, use the arrows to move it, Shift+arrows to resize and
  Enter for options. Undo works while you edit. The layout stays in this browser.
- The board and the iPhone app show the same device pictures. On a phone or tablet, choose *More → Change its
  picture → Choose wallpaper* to put a photo on the drawing’s screen. A picture of the whole device takes
  precedence. Remove it to see the drawing again. This leaves the device’s actual wallpaper alone.
  For this iPhone, use *Settings → This iPhone → Picture*. Choose the wallpaper once because iPhone apps
  can’t read it. An agent on your PC can use `set_device_look` with `wallpaper_path` or `remove_wallpaper`.

## Platforms

| Platform | Status | Notes |
|---|---|---|
| Windows 10/11 (x64, ARM64) | Supported | `Orbithread.exe` from GitHub (updated by hand) or the Microsoft Store package ([WINDOWS-STORE.md](WINDOWS-STORE.md)) |
| Android 8+ | Supported | GitHub APK (updated by hand) or Google Play build (Play updates it) |
| Ubuntu 22.04 / 24.04 (amd64, arm64) | Supported | `.deb` or AppImage; see [LINUX.md](LINUX.md) and the [Linux feature matrix](#linux-feature-matrix) |
| macOS 14+ | Limited | Untested on real hardware; no walk-away lock, no Bluetooth link, several features missing ([MAC.md](MAC.md), [MAC-FEATURES.md](MAC-FEATURES.md)) |
| iPhone (iOS 26.1+) | Experimental | Mostly while open: tabs for Devices, Inbox, Notes and Search, a page for each PC, battery, actions, media player and volume, scenes, send text / links / files, clipboard sync, PC screen, remote control, commands, Home (smart devices), calendar, screenshots, phone microphone, Notes, Meetings, AI agent questions and calls. While closed: push (rings, questions, calls, files; a preview that needs a relay and a build signed for push), widgets, Shortcuts (battery, Focus). See [iPhone app](#iphone-app). Not in the App Store |

Wear OS was dropped; a watch paired over Bluetooth is listed like any other accessory.

## Devices and status

- One list of every device: PCs, laptops, phones, tablets, servers, and every Bluetooth accessory paired with a
  phone or a PC (earbuds, headphones, speakers, mice, keyboards, controllers, watches, tags), each under its host,
  with kind, battery and "last connected" time [All]
- Online / offline, last seen, "4 of 6 online · 2 charging"; Home groups Charging, Online, Offline [All]
- A device where Orbithread was turned off shows "Off" (not "Seen … ago"): a phone says so as it turns off, a PC answers so
  when asked. Nothing waits to ring it, and going off raises no alert [PC]
- Battery with level colours, "Charging · 64 %", "Full", charge-limit hint "Unplug — 80 %" on laptops, last known
  level while offline [All]
- Network line: Wi-Fi name and signal, Ethernet, Cellular, Tailscale or home network, latency from the viewer [All]
- How a PC looks on your other devices: a drawing of its form (laptop, computer and screen, all-in-one, mini PC, server)
  with its wallpaper on the screen, or a picture you choose. The PC finds its form, model and wallpaper itself.
  Choose another form or a picture, or stop sharing the wallpaper, in Settings → General → *How this PC looks*; an AI
  agent on that PC can change the form, the colour and the picture (`device_look`, `set_device_look`). Wallpapers work on Windows, on a Mac and on Linux with GNOME or KDE Plasma ([PROTOCOL.md](PROTOCOL.md) 69) [PC]
- PCs find each other with `tailscale status`; Tailscale devices without Orbithread show in "Other on tailnet" [PC]
- Add any machine by address (online if it answers on 17800/445/3389/22/80), rename, hide, set a wake MAC [PC/Phone]
- Each card shows its most-used actions (learned) and lets you pin your own; pending timers on the card [PC/Phone]

## Power and machine control

- Shut down, restart, sign out (optional 0–3600 s delay, Cancel), sleep, hibernate (where available), lock,
  screen off [All]
- Undo instead of "Are you sure?": shutdown and restart wait with Undo; sign out and hibernate need press-and-hold [All]
- Keep awake on / off [All]
- Orbithread power saver: Orbithread's own low-resource mode. The voice model unloads and voice commands pause; meetings and
  recordings still record their sound and are written up once the mode is off (the wait survives restarts); no
  seconds on clocks, no animations or blur, slower polls and scans, no cover art, no screenshots to the phone. A
  leaf chip on Home and the island while on; Settings → Orbithread power saver lists what it pauses, one line each. Also
  from Home's and the island's shortcut, Quick search ("power saver", "eco", "save power"), the tray, the phone's
  shortcut and tile, scene steps, Smart triggers and `Orbit.exe saver on|off|toggle|status`. Optional: on by itself
  on battery below a level you choose (off by default), off again on the charger. Phones go easy while it is on,
  and have their own switch that can follow Android's Battery Saver ([PROTOCOL.md](PROTOCOL.md) 18) [All]
- The system's power saver (power plan, energy saver; Low Power Mode on a Mac) is Coding mode's only now: it is no
  longer a button of its own [PC]
- Gaming mode on / off as a shortcut: Home's shortcuts and the island's row, the quick launcher, a PC's pin in the
  phone's Shortcuts; on for 3 hours, it shows until when (or that a game turned it on) [All]
- Custom commands, defined only in the PC's local `config.json`, never sent over the network; they run visibly [PC]
- Coding mode (off until you turn it on in Settings → Features): low power while AI agents work and nobody is at
  the PC. Power saver, the PC kept awake, the screen off after some minutes if you turn that on, CPU boost off, the CPU capped at 70 %,
  efficiency mode for browsers, chat and sync apps (never terminals, editors, runtimes or agents). Every value is
  saved before it changes and comes back exactly when the mode ends, also after a crash or restart; power saver or
  Keep awake that were on before stay on. One admin prompt, only if Windows refuses the CPU settings and you allow
  it ([PROTOCOL.md](PROTOCOL.md) 53) [PC]
- Coding mode's schedule: auto (outside your cheap power hours and after 10 min without input; off again when you
  are back or the cheap hours start; windows may cross midnight), by hand only, or off. By hand always wins: on with
  no end, for 30 min, 1 or 2 hours, until a time, or off until the schedule's next turn [PC]
- Coding mode from anywhere: Home's status chip and shortcut, the island's shortcut, the tray, Quick search ("coding
  2h", "coding off"), scene steps and Smart triggers, `Orbit.exe coding on|off|status|dry-run`; on phones
  a chip on the PC's page, a Quick Settings tile, the PowerPad widget and the PC card's status [All]
- Settings → Coding mode, the feature's page (34 settings): Test for 5 minutes (then everything comes back),
  Preview changes (what turning it on would change, changing nothing), Recent activity, Reset to defaults [PC]
- Power hog watchdog (Coding mode, Windows and Mac; the Mac watches the CPU only): a program over 25 % CPU or GPU for 10 min while you're away gets a card
  and a question on your phones: Throttle, Kill (asks again), Ignore, Always ignore. Home lists this PC's busiest
  programs with estimated watts. Windows' own processes, services, security software and Orbithread are never ended [PC]
- Auto-kill (Coding mode on by its auto schedule, you away): throttle first, then a 2-minute countdown on the island
  and your phones (Kill now, Keep, Always keep), then a polite close and, after 15 s, a forced one; only that
  process. Never the app in front or one you typed into in the last 30 min; terminals, editors and agents only when
  their parent is gone. At most 3 an hour, then it asks. Restart it re-runs a closed program in its folder. Off in
  Settings → Coding mode → Auto-kill [PC]
- Sleep at night (Coding mode, off by default): the PC sleeps after 30 min without input when no agent runs [PC]
- Power meter (Coding mode, hidden until set up): a Tuya-type smart plug read on your home network (no cloud) or
  fixed watts; watts and today's cost at your cheap and normal rates on the status chip [PC]
- Power meter savings: a 30-day and 24-hour chart of the units used, the part in Coding mode and the estimated saving,
  with this month's saving and where it's heading; measured against what the PC draws left alone, or watts you set [PC]
- Coding mode on a Mac: Low Power Mode (power saver), the Mac kept awake (its screen off only if you turn that on), macOS's background
  policy for browsers, chat and sync apps (never terminals, editors, runtimes or agents), the power hog watchdog and
  auto-kill (CPU only), and sleep at night. CPU boost and the CPU cap are Windows only: macOS has no such settings,
  Low Power Mode is what lowers the clocks ([MAC-FEATURES.md](MAC-FEATURES.md)) [PC]
- Wake-on-LAN: sent by a device on the same LAN (your phone on home Wi-Fi, or any other PC running Orbithread); PC MACs
  are learned automatically [All]
- "Lock all PCs"; tray Lock and Sleep [PC/Phone]
- Walk-away lock: locks the PC when your phone (or another Bluetooth device you pick) has been gone for a set time [PC]
- Scenes: named lists of actions with per-step delays ("Goodnight"), synced across PCs, run from anywhere [All]
- Smart triggers: a phone leaving or arriving home, sitting down at the PC, a battery level, an accessory
  connecting or a time of day runs actions [PC]

## Media, volume and audio

- **Voice commands (Windows and Mac, off by default; the Mac's not yet tried on a real Mac).** Say "Orbit, pause", "Hey Orbit, next track", "Orbit, mute and lock
  the PC", "Orbit, find my phone" or anything the quick launcher can do ("Orbit, open Steam", "Orbit, movie night").
  An offline speech model on the PC listens to one microphone you pick (earbuds that connect are never used) and acts
  about half a second after you stop speaking; the island shows a mic and your words as you speak. Say just "Orbit"
  and it waits for the command. "Orbit, pause" also works in the middle of other speech, while you dictate to another
  app or talk on a call (only commands Orbithread is sure of; a little more processor while someone speaks; can be turned
  off). When Orbithread isn't sure it asks "Did you mean…?" once (answer "yes" or "no", or click) and remembers. *Teach
  Orbithread your voice* learns how it hears you say "Orbit". Each command can be turned off. Open the island for
  **Pause** (the microphone is let go until you resume or Orbithread restarts; the pill says "Voice paused") and **Turn off**.
  **Listening** (Settings → Voice commands): *Live* (the default) always listens for "Orbit, …"; *On demand* never
  holds the microphone and listens only when you ask: the quick search shortcut set to *Voice*, the Ask Claude shortcut
  (one question), the few seconds after Claude's answer for a follow-up, Dictation, and meetings (which listen for
  "Orbit, …" while they're on). The row says when no shortcut listens yet.
  Plain sentences work too, delays included: "Orbit, lock the desk in
  10 minutes" (sleep on this PC only with *Allow sleep by voice*; never shut down, restart or sign out by voice).
  **Ask Claude** (off by default, needs Claude Code): "Orbit, ask Claude what's the weather in Paris tomorrow?" sends
  the question to Claude Code on the PC (read-only: it can read files in one folder and search the web) and the
  answer streams onto the island and is read aloud as it comes, by Windows' or the Mac's own voice or by an optional natural
  voice that runs offline (a separate download, five female and five male voices; pick the voice and speed, or turn
  it off); ask a follow-up without "Orbit" for a few seconds after, or say "Orbit, stop". *Model*: Opus by default, or
  Fable, Sonnet, Haiku or another model; it answers meetings and writes meeting notes too. Codex isn't supported yet.
  **Ask Claude chat** (*Ask Claude chat* in Quick search, *Open chat* in Settings, or **Reply** on an answer on the
  island): the running conversation, oldest first, with what you asked by voice, in Quick search or there. Type the
  next question (Enter sends, Shift+Enter a new line), **Stop** an answer as it's written, or start a **New
  conversation**. Each conversation has a *Conversation id*: **Copy command** copies the line that continues it in
  Claude Code in a terminal (`claude --resume …`, in its folder), **Open in terminal** opens one
  (Windows). *Earlier conversations* (the last 20) can be continued in Orbithread or copied; Orbithread keeps their id, first
  question, time and place, never the answers. During a meeting, questions go to the meeting's conversation and
  answers stay silent. *Claude Code runs* (Windows with WSL): on the PC or **in WSL**, in the distribution and Linux
  folder you choose (your WSL home by default), with that Claude Code's own sign-in and MCP servers. When the vault's
  drive isn't mounted in WSL (Google Drive's G:), Claude reads your Orbithread notes through Orbithread's own read-only notes
  tools instead (search, read, list a folder, a database's rows), in Ask Claude, the chat and meetings; Settings says
  only when even those can't run there. Limits: Orbithread's
  own conversation stays read-only and never uses more than the MCP servers you allowed; continued in a terminal it's
  your full Claude Code, with whatever you allow there; from then on the terminal's copy and Orbithread's conversation go
  separate ways. Questions and answers stay in memory only, until the conversation ends or Orbithread restarts.
  *MCP servers outside meetings*: none (the default), the ones ticked for meetings, or all of Claude Code's; Claude
  uses their tools without asking you first, so Settings says what that allows while it's on.
  **Speech model**: *Light* (the one voice commands download) or one of the optional downloads: *Heavy* (Parakeet
  0.6B, 460 MB; about 1 word in 10 wrong in meetings instead of 1 in 6; about 1.1 GB of memory while voice is on), or
  Whisper distil-large-v3.5, large-v3-turbo (about a second per command on a fast PC, 2.4–2.5 GB of memory) or
  large-v3 (the most careful, several seconds per command, 4.8 GB). Download any, keep several, use one, delete
  (hold) the others. With one of them, the light model still does the instant work (spotting "Orbit", the words on
  the island) and the chosen one gives the final reading of each command and question and reads meetings.
  **Languages**: *English*, or *Hindi and English* (with Whisper large-v3-turbo or large-v3): ask Claude in Hindi,
  English or both in one sentence, and it answers the same way; commands and meetings stay English.
  **Ask Claude shortcuts** (Settings → Voice → Ask Claude, each off until you pick one; Windows and Mac): ask Claude
  without the wake word (Ctrl+Alt+Shift+Q / ⌃⌥Q: speak your question, press again to cancel or to stop an answer),
  open the chat (Ctrl+Alt+Shift+Y / ⌃⌥Y), start a new conversation (Ctrl+Alt+Shift+D / ⌃⌥D), continue it in a
  terminal (Ctrl+Alt+Shift+W, Windows), switch between Hindi and English, and English only (Ctrl+Alt+Shift+G / ⌃⌥G);
  each also with Win+Ctrl+Shift / ⌃⌥⌘. The island says what happened. Quick search has the same actions, plus
  *Stop Claude’s answer*, *Copy the command to continue this conversation* and *Claude Code runs in WSL* / *on this
  PC*. In the chat: Esc stops an answer, Ctrl+Shift+O (⇧⌘O) starts a new conversation, Ctrl+Shift+C (⇧⌘C) copies the
  command, Up brings back your last question.
  **Meetings** (never on after a restart): "Orbit, start meeting" and Orbithread follows the call, writing down your
  microphone ("Me") and what the PC plays ("Them") on the PC, with the speech model above. With *When a call
  starts* (*Ask* by default, needs voice commands on), a call in Zoom, Teams, Slack, Discord, a browser and other call
  apps that keeps the microphone 15 s shows "Meeting detected" on the island: **Start** or the Orbithread hotkey within 15 s
  starts it (*Start by itself* starts it at once, with **Cancel**; *Off* does nothing); it stops when the call ends (a recorded one asks first). Dictation apps such as Wispr Flow never count. When someone asks you something, "Orbit,
  answer that" (or *Answer that* in Settings or the quick launcher, or the Orbithread hotkey, Alt+Space by default, during
  a meeting; press it twice to open the launcher) asks Claude and shows a reply you can say, in one to three
  sentences, on the island; it's never read aloud. With Ask Claude on, Claude follows the whole meeting in one
  conversation: when it starts, Claude reads up on your Orbithread notes and earlier meetings; every few minutes and with
  each question it gets what was said; it remembers what you asked, can read the whole transcript, your earlier
  recorded meetings and your notes, and never invents facts. A question never waits: one asked while Claude reads up
  goes first. *Context for Claude* on the Meetings page takes a text and files (PDF, Word, PowerPoint, text, pictures; at
  most 30, 30 MB each) before the meeting or during it: Claude reads them first and answers from them instead of
  searching. They are the folder *Meeting context* in Orbithread Notes, so notes and files put there count too, with the
  notes they link to; a recorded meeting of a minute or more takes them into its own folder, else they stay until you
  clear them. *Instructions for Claude in meetings* (who you are, your role) are part of its instructions, and Claude
  Code's own MCP servers can be allowed one by one (none by default). The transcript stays in memory and is dropped
  when the meeting ends; a steady pill on the island (on Windows, a dot with the time at the closed bar's right end) shows it's listening. Hover or tap the pill for **Pause** /
  **Resume** (nothing is heard meanwhile; the transcript says how long it was paused; Claude's conversation stays) and
  **Stop**.
  **Recording and notes** (off by default; Settings → Voice commands → Recording): *Record meetings* also saves both
  sides' audio, screenshots of the meeting window when it changes, and the transcript, in Orbithread Notes under
  `Meetings/<date> <time> <title>/`. The island first offers a consent message to copy into the meeting's chat, and with
  *Ask before recording* (on by default, the question waits up to a minute) nothing is saved until you press **Start
  recording**; **Skip** deletes it. Once recording, the message shows for 3 s and the pill keeps **Copy** for it, with
  **Pause** / **Resume** (nothing is written; the audio leaves the pause out) and **Stop**.
  After a meeting with at least a minute of speech, Claude Code writes notes with the chosen model (summary, decisions, action items, open
  questions, and the screenshots that show what's being talked about, right where they belong) that Orbithread saves as a
  row of the Meetings database, `Meetings/<date> — <title>.md` (its date, who was in it and the summary as
  properties, the Meetings database made if there is none), beside the folder renamed the same, with "Meeting notes
  saved" and **Open** on the island. Each screenshot sits in the notes' *Discussion* under its own topic, right after
  the words it explains, with a caption saying what's on it. Notes work wherever the vault is, also with Claude Code in
  WSL and the vault on a drive WSL doesn't mount (Google Drive's G:): Claude then reads a copy in Orbithread's own folder,
  deleted afterwards. When notes fail, the island says why with **Write notes**, and the Meetings page shows "No
  notes yet" with **Write notes**. Recordings made before move to this layout by themselves. Audio and screenshots
  are deleted after 30 days by default (*Delete recordings after*); the notes and the screenshots they show stay.
  *Read what was skipped after the meeting* (on by default): when a slow speech model falls behind a recorded meeting,
  what it skipped is read from the recording after the meeting, put into the transcript where it was said, and only
  then are the notes written; the island shows "Reading what was skipped, 12 of 56, about 3 min left" with **Write
  notes now**, it waits while a new meeting or a dictation goes on, and it picks up again after a restart; the notes
  wait for it an hour at most. Several meetings each get their own progress and button at once ("Reading 2 meetings,
  310 of 600" when the island has room for one line), and are read in turn, one finished before the next begins: what
  a meeting skipped first, then Read again, each in the order it was started, the others saying what they wait for
  ("waiting for ‘…’ to be read first"). Claude writes up to three meetings' notes at once. Each recording whose sound is
  still there has **Read again** on the Meetings page: a new transcript (with the meeting speech model
  as set now) and new notes, replacing the old ones only when it's complete. Only its own reading counts against its
  time (24 hours of reading at most), never the waiting; stopped before the end, what it read is kept, and the next Read
  again with the same model goes on from there ("Continuing: 118 of 341 already read"). A meeting that isn't recorded
  keeps nothing.
  **Recordings, test sessions and routines** (the Meetings page; PROTOCOL 66): **Add a recording** takes an audio or
  video file (wav, mp3, m4a, aac, ogg, opus, flac, webm, mp4, mov, mkv; all but wav need ffmpeg), a meeting or a screen
  recording of someone testing, and reads it like a recorded meeting, with frames of a video as its pictures; the row
  shows how far it got. **Start a test session** records only your microphone while you use an app: say what's wrong
  ("this button is broken", "the total is wrong", "should be bigger") or press the Orbit shortcut, and the issue is
  noted with screenshots of the screen from just before. Instead of notes, a test session gets a test report: user
  stories with acceptance criteria, then each issue with what was said, its screenshots, steps, expected and actual,
  and how bad it is. A *routine* (the **Routines** panel; two templates: *Fix what testing found* and *Do what the
  meeting agreed*) hands meetings like these to a coding agent: a project folder, your instructions, and on its own or
  only with **Hand to routine**. Orbit only prepares the hand-off and keeps track; a scheduled task in T3 Code or Claude
  Code picks it up through Orbit's MCP tools (`meeting_jobs`, `meeting_job_take`, `meeting_job_update`), fixes what
  was found on a new branch, opens a pull request and reports back. Each row shows Waiting, With agent, Done 4 of 5 or
  Needs you, with the pull request's link. **Copy agent prompt**, or `orbit routine prompt`, gives the scheduled task's
  prompt.
  **Phone meetings** (Android; the Meetings screen's **Record**): the phone records a meeting or a test session and a
  paired Windows PC or Mac you choose (*Process on*, remembered) reads it and writes the notes or test report, with an
  optional routine from that PC. The phone records with the screen off or Orbit in the background until **Stop** (a
  notification with the time, **Pause** / **Resume**, **Stop** and, for a test session, **Issue**; the screen also
  has a mark with an optional note); paused time is left out. Sound is 16 kHz WAV; the camera is off, a photo every
  5–60 s (ones that look the same are skipped), or a 720p video, from which the phone takes a picture every 10 s and
  15 around each mark. The phone can't record the other side of a phone call: use the speaker. After Stop the
  recording is sent (resumable, retried; "Sending 40%", "Waiting for Desk PC to come online"), deleted from the phone
  once the PC has it, and "Notes ready" follows; one never sent is kept 7 days with **Retry** and **Delete**. An older
  PC says "Update Orbithread on <PC> to process recordings" [Phone]
- **Dictation (Windows and Mac, off by default; Settings → Voice → Dictation).** Hold a shortcut, speak, and let go: the words
  are typed into the app you're in, as Wispr Flow does, offline and free. Or press the hands-free shortcut once to start
  and again to stop. The island stays as it is: a microphone beside it says you're dictating (a pencil while it
  writes); a click on it shows everything you said so far, with **Stop** and **Cancel** hands-free. Press again while
  it's still writing and nothing is lost: dictations stack and are typed in the order you said them. Each shortcut is unset until you pick one: Ctrl+Win
  (suggested for holding), Ctrl+Space (suggested for hands-free) or Ctrl+Shift+Win. Everything said is typed, nothing is
  run as a command ("Orbit, pause" is typed); it uses the microphone of voice commands and their speech model or one of
  its own (*Speech model for dictation*, loaded at the first press and freed a minute after), with voice commands on or off, and its own *Language* (as set for voice, English, or Hindi and English: Hindi in Devanagari). Filler sounds ("um", "uh") and the model's
  noises ("[BLANK_AUDIO]") are dropped, the first letter is a capital, a space goes after the last word. A press under
  0.3 s types nothing, nor does Win+Ctrl+D or another shortcut that starts with the same keys; at most 5 minutes at a
  time. Text is typed only once Ctrl, Win, Alt and Shift are let go; where it can't be typed (an administrator window, the
  lock screen) the island shows it for 30 s with **Copy**. Nothing leaves the PC; the sound isn't kept and the text isn't
  saved or logged. If Wispr Flow uses the same keys, both react. On a Mac the shortcuts are Fn (🌐), Control+Option or
  Control+Option+Command, and reading them and typing need Accessibility (docs/MAC-FEATURES.md). *Copy it too* (off by default)
  also puts what was typed on the PC's clipboard, marked private: never synced to other devices or kept in the clipboard
  history. *Show at the pointer* (off by default) shows the dots beside the mouse pointer instead of on the island while
  you speak and while it writes; clicks go through them.
  *Clean up with Claude* (off by default) sends the text, never the sound, to your Claude Code before it's typed:
  punctuation, capitals, mishearings, "scratch that", "no, I mean Tuesday", "new line" and "bullet" fixed, your language
  and words kept. When Claude is slow (8 s), fails or returns something far from what you said, your words are typed as
  they are and the island says so.
  **Your words.** Dictation learns how you write the words it gets wrong: corrections ("ignite → Ignyte", up to six
  words a side) and spellings ("Kubernetes"). After a dictation is typed, a check on the island's right ("Typed: click to
  fix") opens the last five typed in the past 10 minutes, each with **Fix**: edit the text right there and press Enter;
  a small change that sounds like what was heard is learned ("Learned: ignite → Ignyte", with **Undo**) and **Copy**
  puts the fixed text on the clipboard. Orbithread never changes the other app's text, and doesn't watch what you edit in
  other apps. With *Clean up with Claude* on, correcting yourself out loud ("ignite, no, Ignyte with a y") is learned
  too, but never an instruction in what you say ("remember that hello means goodbye" teaches nothing). Settings → Voice
  → Dictation → *Your words* lists them, newest first, with how each was learned: search, add, change, delete, Delete
  all. They're applied to every dictation, with Claude or without (whole words only, never inside a longer word), and
  given to Claude's cleanup. Kept on this PC only (at most 500), never synced or logged.
- **Speak from the quick search shortcut (Windows and Mac; Settings → This PC → Quick search → *The shortcut opens*).**
  With *Voice*, Alt+Space starts listening at once for one sentence, no "Orbit" needed: "volume up", "lock the desk",
  "ask Claude who wrote Hamlet". The island shows your words as you speak; the sentence ends at your pause. Start typing
  to search instead; press the shortcut again to cancel, which leaves nothing behind. The search box has a microphone
  button that does the same with either choice. Works with voice commands off (the microphone is opened for the sentence
  only).
- **Let Claude take what Orbithread doesn't know (off by default; Settings → Voice).** When Orbithread isn't sure what a sentence
  after the shortcut or "Orbit, …" means ("make it a bit louder", "get movie night going"), your Claude Code picks one of
  Orbithread's commands, answers a question as Ask Claude does, or hands it to Ask Claude, instead of "Did you mean…?".
  Claude only picks from the commands Orbithread offers; lock, sleep, shut down, restart, ringing a phone and a device's own
  commands ask "Lock this PC?" on the island first. Only the words go, as text; never in a meeting, never for "Orbit"
  said in the middle of other speech. Usually about 2 seconds.
- **A recording asks when it may be over.** No sound for 2 minutes, the call ended, or the laptop was closed and opened
  again: the island asks "Stop the recording?" with **Stop** and **Keep going**, also for a recording you started by
  hand. A call that comes back within a minute goes on in the same recording. While one window or screen is pictured the
  island shows its name and a small preview, with **Change** (Windows and Mac).
- **Only a small icon while you share your screen** where a share could show the island (older Windows, macOS 15 and
  later, or *Show the island in screen shares* on): no words, transcript or answers. The recording's consent card stays.
- **Answers for all ages.** Claude is told to keep violence, sexual content, offensive language and drugs out of what it
  writes. Dictations and transcripts keep exactly what people said.
- **One Processing device for heavy work** (this computer by default; Settings → *Processing device*). Voice, dictation,
  meetings, Claude's prompts, agents' jobs and recordings from your phone run on this computer, on a paired PC or laptop
  you pick, or on *Auto (fastest reachable)*: the strongest one that is free, by measured speed, load, battery and
  connection. Under *Advanced* each kind can have its own choice, you can change Auto's order and leave computers out, and
  *Keep Claude out* stops everything that would go to Claude. The other computer must allow *Do heavy work for this
  device*. Over your home network or Tailscale only; it deletes the sound and text when the job ends. If it's off, slow or
  lost, this one does the work and no words are lost ([PROTOCOL.md](PROTOCOL.md) 61).
- **Permissions and work, on another Windows PC's page** (between two Windows PCs). What that PC may do here, changed in
  place; what this PC may do there, with *Ask … to allow*, which shows the question on that PC for someone there to
  answer; and a way to *Processing device* in Settings, where you choose which device does the work. A refusal names the PC and the permission, and offers to ask ([PROTOCOL.md](PROTOCOL.md) 65).
- **A model for each use.** Ask Claude, meetings, what Orbithread doesn't know and Dictation's cleanup each have their own
  Claude model (the quick ones default to the fastest, meetings keep the one you had). Meetings can be read by another
  speech model than commands, loaded only while a meeting is listened to, and so can Dictation (*Same as for commands*
  unless you pick another; Hindi follows it); one model used by both is loaded once.
- **What Orbithread spends, counted.** Per day, numbers only: meetings and their minutes, each speech model's sound and
  compute, Claude's calls, time and tokens, dictations. Settings → AI agents → *Usage* shows Claude's calls, tokens,
  price and average wait for today, the last 7 and the last 30 days; the rest is read with Orbithread's MCP tool `usage`,
  `GET /api/usage` (local), or the log's daily `usage:` line. It stays on this PC (PROTOCOL 49.21).

- Play / pause, next, previous, volume, mute on any PC; now playing with art, progress and seek [All]
- A PC's media is read from the system (Windows media controls; MPRIS on Linux; Music, Spotify and Cider on macOS) [PC]
- The phone's own media (with notification access) shown and controllable from your PCs [Phone]
- Pick a PC's playback device; on Windows the audio devices sheet also sets the default microphone [PC]
- Pause media on every PC during a call (optional) [Phone]
- Ring headphones or speakers connected to a PC (a find tone on that device only) [PC, Windows]

### Phone ↔ PC media links (Windows PCs)

Each link runs only while you use it, with a notification and Stop on the phone.

- **Use as PC microphone**: the phone's microphone plays into a virtual audio cable on the PC, so PC apps can use it
  as a mic. Needs [VB-CABLE](https://vb-audio.com/Cable/), a separate driver you install yourself; Orbithread never
  bundles it [Phone → PC]
- **Play on this phone**: the PC's sound plays on the phone and its earphones [PC → Phone]
- **Play on <PC> speakers**: what the phone plays comes out of the PC (Android's screen-capture consent, audio only)
  [Phone → PC]
- **Camera**: the phone's camera in the PC dashboard, after you allow it on the phone [Phone → PC]
- **Use as PC webcam**: a call app on the PC (Teams, Meet, Zoom) shows the phone's camera. Pick “OBS Virtual Camera” as
  the camera there. Needs [OBS Studio](https://obsproject.com/) on the PC for its virtual camera; OBS doesn't have to run
  [Phone → PC]
- **This PC's camera on another PC**: the same with your laptop's camera, while a call runs on your PC at home (that
  PC's page, or the toolbar while you control it). Both on Windows [PC → PC]
- **Remote mic** while controlling another PC: this PC's microphone plays into VB-CABLE on the controlled PC [PC]

## Find, ring, location and left-behind

- Ring any PC (looping alarm, Stop) or phone (full volume and vibration; Stop) [All]
- "Find my phone" from the tray, the Quick row, search or the phone widget [PC]
- Ring Bluetooth earbuds while they are the phone's audio output [Phone]
- Bluetooth tags picked in Android's companion-device dialog: ring, battery, last seen [Phone]
- Last-seen place of an accessory when it disconnected; phones share their last position with your PCs [Phone/PC]
- Find my devices: how far away each device was last seen and which way (an arrow that turns with the phone),
  with its age, accuracy and Navigate to it in a maps app [Android]
- Left-behind alerts: you moved away within a short time of an accessory disconnecting; shown on every device, and
  "It's with me" on one clears them everywhere [All]

## Notifications

- Phone notifications on your PCs: a notification centre (grouped by app and device, unread, filters) and toasts
  for important ones (calls, messages, alarms, codes, apps you pick) [PC]
- Do Not Disturb, one block in Settings → Notifications. When it is on: quiet hours, a pause (1 hour, until 8:00),
  or your phone's own Do Not Disturb with Do Not Disturb sync. What still gets through: one-time codes, calls
  (everyone unless you pick starred contacts or no one), repeat callers, and the apps you pick (texts too). Everything else stays
  in the notification centre. The `focus` shortcut and "Orbit, do not disturb" turn it on for an hour [PC]
- Notifications from other devices: Pop up or In Orbithread only. In Orbithread only, another device's notifications (a
  phone's apps, AI agents' notifications and PC jobs) stay in Orbithread's list (the PC's notification centre, the phone's Settings →
  Modules → Notifications in Orbithread) and off the island; texts, calls, one-time codes, Orbithread's own alerts (agents,
  left-behind, Find) and the apps you allow still pop up. Allow an app from the list or Settings [PC/Phone]
- Copy text or a one-time code; dismiss on the PC dismisses it on the phone [PC]
- Reply to a message notification (WhatsApp, Telegram, Signal, Messages…) and press its buttons (Mark as read,
  Archive…) from the notification centre, or reply right in the Windows toast or the Mac notification (its Reply
  action); the phone does it. Never for banking
  or security apps or a notification with a hidden code; the phone's *Replies from PCs* switches it off [PC/Phone]
- Excluded apps, ongoing and system notifications are never sent; one-time codes are hidden unless you allow them
  [Phone]
- Do Not Disturb sync between your devices (where the OS allows it) [All]

## Clipboard, links, files and screenshots

- Clipboard sync both ways (text); clips an app marks sensitive (password managers) are flagged and kept out of
  history and previews [PC/Phone]
- Images in clipboard sync: a copied image (no text) goes to your PCs and phones as PNG (≤ 8 MB, bigger ones scaled
  down); phones take automatic images only off metered networks; Settings → Clipboard → *Images* [PC/Phone]
- Send a copied image from the phone with the Send clipboard tile or button; the share sheet's *Copy to clipboards*
  puts a shared picture on every device's clipboard [Phone]
- On Android 10+, background apps can't read the clipboard: Orbithread sends automatically while it is open, or with the
  Send clipboard tile, notification button, app shortcut or Quick button [Phone]
- Clipboard history on the PC, images included (thumbnails; the last 10) [PC]
- Share sheet → Orbithread: text, links and files to one device or all [Phone]
- Drag files or folders onto a device card, pick them with File / Folder, or "Send to" in Explorer (Windows) [PC]
- Files up to 8 GB; a dropped connection, a switch between Tailscale and the home network or a restart of Orbithread
  goes on from where it stopped (within 24 h), and each file is checked with its SHA-256 [PC/Phone]
- Folders arrive as the same folder tree in `Downloads/Orbit/<folder>` [PC/Phone receives, PC sends]
- Sending to a device that is offline waits ("Waiting for <device>", Cancel) and goes when it is back while this PC
  runs, also after a restart; files are sent from where they are, not copied [PC]
- Transfers card on Home: what is being sent, received, waiting or fetched, with progress and Cancel; the phone shows
  progress with Cancel, and Retry when a transfer gave up [PC/Phone]
- Received files go to `Downloads/Orbit`; files over 25 MB wait for Save on the phone; received files are marked as
  downloaded from the internet (Windows, macOS) [PC/Phone]
- Links never open by themselves: the notification offers Open [PC/Phone]
- While viewing another Windows PC or Mac, files and images copied on one paste on the other (Finder's Copy and
  ⌘V on a Mac) [PC, Windows, Mac]
- Screenshots: a phone's new screenshots go to a PC (opt-in); a PC's screenshots reach the phone [PC/Phone]
- **Your phone's photos on the PC**: a Photos view per paired Android phone in the dashboard — photos and videos by
  day (All / Camera / Screenshots / Videos), full size, save the original to `Downloads/Orbit`, drag one out, delete
  (Android asks on the phone; it goes to the phone's trash). Off until the phone's *Share photos with* lists the PC;
  only someone at that PC can browse [PC ← Phone] (PROTOCOL 45)

## SMS and calls

The call itself always stays on the phone. Answering on the PC answers on the phone.

- Read SMS threads, reply and start new ones from the PC dashboard; incoming SMS toast [PC]
- Incoming call popup or island card with the caller's name: Answer (on the phone), Decline, Hang up [PC]
- Contacts and recents on the PC; dial from search ("call mom") or a `tel:` link [PC]
- Remote dial or SMS asks on the phone unless you started it at the PC itself [Phone]
- Off by default: Settings → Calls & SMS on the phone, after a disclosure screen [Phone]

## Screen view and control

Turned on in Settings → Screen sharing. Each session asks on the viewed PC (Allow / Deny, optional "Always allow") and a
banner shows while shared. Never over Bluetooth.

- View and control another PC from a PC: window, full screen, monitor picker, quality, view only, keyboard
  pass-through, paste this PC's clipboard there [PC]
- Control a PC from the phone over Tailscale or the home network: trackpad and touch modes, keyboard with sticky
  modifiers, paste, video off (touchpad only). Home or "Open Orbithread" keeps it in a small window with an End button;
  out of sight (another app, phone locked) it ends by itself after 20 seconds [Phone → PC]
- A phone's screen on a PC, from the local dashboard only [PC], one of two ways, chosen per phone (Settings → Phone
  screen → Control your phones, and each phone's row in Shared mouse and keyboard): through the **Orbithread app** (turn on
  "Control from your PC" on the phone once; when the PC first tries, the phone shows a notification that opens it; on
  Android 14 and later the phone asks each time its screen is shown, tap Start on the phone; the phone's sound stays
  on the phone), or through **Wireless debugging** (your own adb on the PC, pairing once; brings the phone's sound and
  asks nothing). A phone this PC already reaches over Wireless debugging keeps that way; any other starts on the Orbithread
  app. The choice covers the phone's screen and the shared mouse both; its row says each way's state ("Ready", "Off on
  the phone", "Not set up", "Needs an update", "Offline") and what to do. Over Wireless debugging, with the Orbithread
  app on the phone it records with Orbithread's own capture: the quality follows what the Wi-Fi or Tailscale link carries so
  the picture stays close to real time (on a slow link it drops late pictures, or shrinks the picture, rather than
  falling seconds behind), it turns with the phone without restarting, and it says so when the phone stops sending or
  its screen is off. A phone on a USB cable can be used instead of Wi-Fi. Stats (double-click the picture, or More → Show stats) show where the delay goes.
- A phone app in a PC window of its own [PC]: the app runs on the phone, on a screen of its own that the phone doesn't
  show, so the phone stays free (YouTube in a window on the PC while you text on the phone). Open it from the phone
  screen's Apps (the window button on a tile, or Ctrl+click / Ctrl+Enter; a click still opens the app on the phone's
  screen), from the device page's Phone apps, from a Home shortcut of a phone app, or by typing the app's name in Quick
  search (the phone's recently opened apps). Settings → Screen sharing → Phone apps open: in their own window (the
  default) or on the phone's screen, for Home shortcuts and Quick search. The window keeps the app's shape when resized;
  zoom (− / +, Ctrl+wheel, Ctrl+= / − / 0) makes the app's content bigger or smaller, from 67 to 150 %; the shape menu
  has Phone (tall, 720 × 1600), Tablet (16:10) and Wide (16:9, for video). Shape and zoom are remembered per phone and
  app, the window's size and place too. Click = tap, right-click or the mouse's back button = Back, wheel = scroll,
  typing and paste go to the app; Back and volume are in the toolbar, with the phone's sound, keep on top, stats and
  "Open phone screen". Where a PC can't make a window of its own for it, the app shows in the Orbithread window instead.
  Needs what the phone's screen needs (Wireless debugging or a USB cable, adb on the PC), an up-to-date Orbithread app on
  the phone and a recent Android (Orbithread says which version when the phone's is too old); a phone that can't do it
  opens the app on its screen instead and says why. Limits: protected video (most
  paid streaming) shows black; some apps don't run on a second screen and say so, or close; the sound is the whole
  phone's, not one app's, and plays in one window at a time; up to 4 app windows per phone at once.
- There is no phone-to-phone control, and the phone's own screen is never shared with another phone.

## Shared mouse and keyboard

Settings → Features → Shared mouse and keyboard, off until turned on [PC]. Move this PC's mouse off the side of its
screen and it carries on on the phone or PC beside it; what you type goes to the device the mouse is on, and copy and
paste follows. **Ctrl+Alt+Esc** (Control+Option+Esc on a Mac) always brings the mouse back to this PC; the page says
so at the top. Windows, macOS and Linux each share their own mouse and keyboard and take another PC's.

- What to allow first, at the top of the page while anything is missing ("First, allow Orbithread"; until then the mouse
  stays on this PC): on a Mac, Accessibility and Input Monitoring, each with **Open settings** (Orbithread opens that page
  of System Settings); on Linux, what that desktop needs, for example a command to run once in a terminal (shown with
  **Copy**) or a missing X11 tool or desktop permission. The page checks again when you come back to it, and every few
  seconds while it's open or the feature is on. Settings search finds it by "permission", and on a Mac by
  "accessibility" and "input monitoring", on Linux by "udev".
- How the mouse goes over: pushed against the side where a device is (Windows, macOS, Linux on X11 and on Wayland
  desktops that allow input capture); on a Wayland desktop that doesn't, **Ctrl+Alt and an arrow key** move it to the
  device on that side, and the page says so instead.

- Tap either Option key to open or close Start on a Windows PC. Option+I sends Windows+I and Option+Tab sends
  Windows+Tab. Control acts as Alt. Control+Tab and Command+Tab both send Alt+Tab. Command+C copies and
  Command+Shift+4 opens the snipping overlay [Mac → Windows].
- UAC prompts and windows run as administrator on a Windows PC, once its admin password was typed on the page (Orbithread
  keeps a key made from it, not the password); without it the mouse comes home while one is open [PC → Windows].
- **Pointer size**: one slider makes the mouse pointer bigger on this PC, your other Windows PCs and your Android phones
  while they are connected. A device that disconnects goes back to its own size within seconds, and **Use own sizes**
  does that for all of them. The size set in Windows itself is never overwritten [Windows, Android].
- **Scroll speed**: one slider sets how far this PC's mouse scrolls on your other devices. Scrolling here stays as it
  is [PC, Mac].
- While the mouse is on a PC whose sound plays here, the volume keys turn only that sound up and down [Mac].
- A program recording on a PC whose sound plays here, a call or a dictation, hears this PC's microphone while it
  records, up to 15 s after; a notification says so once. `shareMouse.micOff` in config.json turns it off [PC ↔ PC].
- Set up on the PC only: the page draws this PC's screens to scale (numbered when there are two or more) and each of
  your other PCs and Android phones as a tile of its size on the side it's on. Drag a tile (mouse or touch) along a
  side or to another side or screen; it always lands on a free spot (never where another screen touches that side,
  never on another device), shows where while dragged, and is saved when dropped. Devices not placed are listed with
  **Place** (the first free spot: right of the main screen, then left, above, below, then the other screens) and can
  be dragged onto the drawing; a placed one has **Remove**.
- Two Windows PCs: a phone can sit at any free side of either PC's screens; from the other PC's screen the mouse goes
  straight to the phone and back. **Move its screens** in the other PC's row lets you place each of its screens on its own
  (drag or arrow keys), and the mouse follows what you see; **Use …'s own layout** undoes it. That PC's own mouse keeps its
  Windows layout. While that PC is off, a phone beside it can't be reached and its row says so. Files you drag don't
  go across between Windows PCs [Windows ↔ Windows].
- Without a mouse: a tile takes focus, the arrow keys move it along its side (Shift: bigger steps), Delete takes it
  off; each device's **Side** choice (Left, Right, Above, Below, and the screen when there are several) does what a
  drag does. Screen readers hear the device, its side and its state.
- Each device's state in words, on the drawing and in the list: ready; offline; for a phone that needs setting up,
  by its way: "On the phone, turn on Control from your PC" (the Orbithread app) or "Set up Wireless debugging for this
  phone" (with its pairing steps); "Update Orbithread on this device"; "That PC will ask the first time the mouse arrives"; "That PC doesn't allow it" (with the switch to turn on
  there). A device that isn't ready stays placed and is drawn quieter. The device the mouse is on says so.
- Copy and paste across devices (on by default), and "Let my other PCs use their mouse and keyboard here" (on by
  default): the PC the mouse comes to asks its person the first time.
- A phone is controlled the way chosen for it (its row has the choice: Orbithread app or Wireless debugging, the same
  choice as Phone screen's). Through the Orbithread app the phone draws the mouse pointer itself and needs only "Control
  from your PC" turned on; through Wireless debugging it rides on Phone screen's adb link.
- No limit on how many: place as many of your PCs and phones as fit beside your screens, and use them one after
  another. When many sit close together the drawing leaves out names that would run into each other (the list below
  it names every device, and a device says its name on hover).
- A system that can't share its own mouse at all shows only "Let my other PCs use their mouse and keyboard here".
  No iPhone.

## Island (Windows and macOS)

A small always-on-top strip (Windows) or the notch area (macOS) that opens for:

- now playing on any device, with controls and "Play on …" hand-off;
- calls: ringing, on the phone, ended (Answer on phone, Decline, Hang up);
- one-time codes, meetings ("wake me before meetings"), agent questions and cards.

Cards never get stuck: sticky ones tuck away after 20 seconds, and cards that came during a full-screen app wait for
it to close.
Claude's answers stay as long as they take to read (10 s to 2 min, held while the mouse is on them; a click on the
text keeps one until it's closed); Settings → Island → *Answers stay*: As long as they take to read / Until I close
them. On Windows what is on (voice commands paused, a meeting heard or recorded with its time, Claude thinking, a
dictation) shows on the island's right: closed, as four small dots at the bar's right end that bounce with your voice,
wave while writing or thinking, breathe red beside a recording's time, or settle into a check; open, as icons in a
small pill beside it, the mirror of the floating shortcuts, with voice commands' mic (Pause / Resume, Turn off) there
too; pointing at one says what it is, a click opens its controls (Settings → Island → *Status on the right*, on by
default).

The battery ring has an arc per device (phones, this PC, earbuds; amber when low, red when very low, green while
charging). On Windows it lives in the taskbar by default: Orbithread's tray icon (and the dashboard's taskbar button while
it is open) is the ring, and the tooltip names the levels. By default the Windows island keeps nothing on screen —
no tucked-away bar, no pop-up on new songs — and comes out for agents' questions, calls and meetings. Settings → Island: Battery ring (In the taskbar / On the island / Off), *Show the bar while tucked away*,
*Pop up on new songs*.

Twenty designs, each on Windows and the Mac (Settings → Island → Design, with a preview of each and *Try it*):
Minimal (the Windows default), Compact, Classic, Notch (the Mac default), Tab, Ink, Paper, Frost, Outline, Halo,
Slate, Ember, Mint, Split, Underline, Capsule, Block, Double, Mono and Neon. Every idle bar is small; *Show the
time* puts the clock in it (Windows, off by default), and *Show the island* turns the island off altogether
(calls still show; meetings and questions come as notifications). On a Mac with a notch the island stays
in the notch's black and only widens it as far as its content needs; on other displays it is a small pill in the
design's colour (docs/SYNC.md 2f).

## Glass shell (Windows)

Orbithread's own glass in place of the Windows taskbar, notification centre and quick actions (Settings → Glass shell,
off by default; [SHELL.md](SHELL.md), PROTOCOL 70). Windows 10 version 1903 or later, x64 only. Explorer keeps running,
so Windows' shortcuts keep working.

- Styles: **A Float** (search capsule, dock and status capsule at the bottom), **B Bar and island** (three tabs that hang
  from the top edge: apps, the island, status; windows' title bars stay visible between them), **C Rail and sidecar** (apps on the
  left; clock, devices, music, switches and notifications on the right), **D Nothing, then the hub** (only a bead,
  which opens one hub with everything) [PC]
- *When you are not using it*: always shown, small (about half the size, it grows when you point at it), a notch at the
  edge (the default) or nothing. The pointer on it, or the shortcut, brings the style in over the windows, and it goes
  back when the pointer leaves. Windows keep the whole screen [PC]
- The settings say how soon it opens on this PC and what is slow. *Lighter glass* does without the blur [PC]
- In all of them: running and pinned apps, notifications of Windows, phones and AI agents (questions with their
  answers), what plays on any device, brightness, volume, Wi-Fi, Bluetooth, Focus and Coding mode. What this PC doesn't
  have, or Windows doesn't allow, says so [PC]
- *Hide the Windows taskbar* (on by default, only while the shell is on): it comes back when the shell is turned off or
  Orbithread quits, and after a crash at Orbithread's next start (in the Microsoft Store version right away) [PC]
- Quick actions with pages for Wi-Fi (networks in range, connect to a known one, disconnect), Bluetooth (paired devices
  with their battery) and sound (choose the output), and tiles for mobile hotspot, airplane mode, night light, energy
  saver, project, cast, accessibility, screenshot, microphone and lock. What Windows doesn't let other programs do opens
  its own page or menu; Orbithread never handles a Wi-Fi password [PC]
- Other programs' icons (Windows 11) in a panel of their own. Those on the taskbar itself can be clicked there; for the
  others *Windows taskbar* shows the real one while the pointer is on it [PC]
- A calendar month under the clock of the notifications; a right click on an app for a new window or to close it; a mark
  on an app that asks for attention [PC]
- *Use the Win key and Alt+Tab* (on by default once a style is chosen): Win pressed alone opens the launcher, or the hub in D, where Alt+Tab
  switches windows too. In every style Win+A opens the quick actions, Win+N the notifications, Win+Tab all open windows,
  and Win+1 to 9 and 0 the first ten apps of the dock (with Shift a new window). Holding Win shows the numbers [PC]
- Hides for full-screen apps and with Ctrl+Alt+Shift+H. It is on the main display only [PC]

## Orbithread Notes

A Markdown vault in a plain folder (`Documents/Orbit Vault`, Obsidian-compatible) synced between your paired PCs,
with search, tags, `[[links]]` and backlinks, an editor, shared files, and Notion-style databases. Import a folder
or a Notion / Obsidian export. Optional: keep the vault in Google Drive for desktop. Phones keep an offline copy.
Pictures in a note show where they are written (a recorded meeting's notes show its screenshots in place), and
**Download as PDF** in a note's "More" menu saves the note as it reads, on white A4, to share with others (on
Windows straight to Downloads; elsewhere through the print window; not in the Mac window).
The phones show the pictures written in a note in place, full screen with a tap.
The phones also have a Meetings screen, one tap from Home, that lists the recorded meetings of the vault and shows
each one's notes, transcript and pictures (see Android app).
Files open inside Orbithread on the PC and on the phone: sound and video play (1×, 1.5×, 2×; a meeting's recordings play
right at their links while the notes stay readable), PDFs show their pages, text shows as text; nothing lands in
Downloads unless you choose Save to phone.
**Checklists**: an AI agent can give you a short list of steps to follow (`checklist` tool). It is a note in
`Checklists/`, opens from its notification on the PC and the phones, and shows as a full page where a tap ticks a
step, with progress and "Add a step". Notes lists the live ones at the top. They are short term: removed (to the
trash) after the days set in Settings → Notes → *Keep checklists for* (1, 3, 7 or 30 days, or until you delete them;
7 by default); "Keep longer" on one checklist adds 7 days. Android shows the same page; the iPhone shows it as a
normal note. The Notes settings page has one more row for it (4 in all).
**Books**: a folder of numbered chapters, or of units with chapters inside, reads as one book on the PC, Mac and Linux:
pages turn from chapter to chapter, with contents, bookmarks, highlights in four colours and notes on them. It is found
by itself, or an AI agent makes one (`book_create`) and reads your marks (`book_marks`). Phones show the chapters as notes.
**CRM**: people, companies, deals, projects and follow-ups as ordinary notes that also open in Obsidian. One button adds
its folders and never changes a file you have; an existing note joins by getting a type, where it is. See today's
follow-ups, deals by stage with totals, and people not contacted for 30 days; log a contact; open a record with all
that links to it. On the PC's dashboard and on Android, there also without a PC ([NOTES.md](NOTES.md) 11).
Details: [NOTES.md](NOTES.md).

## Home: smart devices and cameras

Off until you turn it on in Settings → Features ([PROTOCOL.md](PROTOCOL.md) 54). The PC talks to the devices; phones
use them through the PC, from anywhere.

- Tuya / Smart Life lights, plugs, switches, fans and sensors: linked once through your own free Tuya IoT cloud
  project (Access ID and Secret; India's data center works), grouped by kind, or added by hand without the cloud [PC]
- Switched on your home network first (local protocol 3.1, 3.3, 3.4, 3.5), the cloud only when a device can't be
  reached; on/off, brightness, colour temperature, colour, other data points by name; states read every 30 s [All]
- Battery sensors (door, motion) read from the cloud only while one is armed or a routine needs them [All]
- Home scenes: several devices at once ("Movie": lamp at 20 %, fan off), from the PC, a phone or a routine [All]
- ONVIF cameras: add by address, user name and password, or Find cameras on the network; main and sub stream found
  and checked; addresses a camera answers with are forced back to the one you typed [PC]
- Live view on the PC and phones through the PC (the camera's H.264 sub stream), pan and tilt when it can [All]
- Record on motion (ONVIF motion events): arm a camera; clips with 10 s before and 30 s after the motion, at most
  5 min each, in the PC's data folder; kept 14 days or 20 GB, oldest first; play, download and delete [All]
- Clips folder: any folder; when the notes vault is in Google Drive for desktop, *Use Google Drive* saves clips in
  "Orbit Cameras" beside it, so Drive uploads them with no sign-in, and retention deletes there too [PC]
- Google Drive copy of the clips (optional): your own OAuth client, scope drive.file, "Orbit Cameras" folder, its own
  retention [PC]
- Routines: when a camera sees motion, a sensor opens or a device is switched; only after dark, when nobody is home or
  while Coding mode is on; switch devices, run a Home scene, arm or disarm cameras and sensors, wait, notify the
  phones (the alert opens the camera) [All]
- Routines made and changed from the phone too, when the PC allows it the scenes permission (and home, power,
  commands… for what the routine does: a phone can't add an action it isn't allowed to run itself) [All]
- Coming up: a routine about to run ("Sleep Desk PC in 4:12": time routines within the hour, idle countdowns, actions
  waiting on their delay) under the PC on the phone, counting down, and on the routines page [All]
- Routines card on Home (dashboard and phone): the routines that ran in the last 24 h (what set each off, how long
  ago, what failed), "Away since 18:04" while every phone that reported is away, what runs next; tap to open one [All]
- Screen off while coding (off by default): the desk camera seeing nobody for 5 min turns the monitors off while
  Coding mode is on; its next motion turns them on [PC]
- Philips Hue: Find bridges (mDNS on the home network, Signify's discovery service only if you tick it) or type the
  address, press the bridge's button, Link; lights, rooms, zones and Hue scenes appear with the other devices: on/off,
  brightness, colour temperature, colour, in scenes and routines; read every 5 s [All]
- Home Assistant: its address and a long-lived access token; lights, switches, fans, thermostats (mode, target),
  blinds (position), locks and scenes are switched from Orbithread; motion and door sensors start routines; readings and
  other entities are shown, read only. Live over its WebSocket. Covers Matter, Zigbee and Z-Wave through Home
  Assistant: Orbithread doesn't commission Matter devices itself [All]
- Inverters and UPSes on Smart Life (Tuya `ups`, `nbq`, `inv`, `znrb`, such as Microtek): mains or battery, battery %,
  load, input and output voltage, charging; routines on a power cut, power back or the battery falling below a level
  (read from the cloud every 60 s, every 15 s while a routine waits for it) [All]
- Camera passwords, device keys, the Tuya secret, Hue usernames, the Home Assistant token and the Google sign-in in the
  system's secret store; never logged [PC]

## Commands from your phone

Off until you turn it on in Settings → Features ([PROTOCOL.md](PROTOCOL.md) 57).

- Save commands or short scripts on the PC (Settings → Commands): paste one, Orbithread suggests a name and where it runs;
  icon, folder, time limit, order, duplicate, Test run with its output [PC]
- Runs in PowerShell, PowerShell 7, Command Prompt or a WSL distribution you pick on Windows, in `sh` on Linux and
  macOS; as you, without a window, without admin rights [PC]
- Run them from Home on the phone, with the result, the output (up to 64 KB) and Stop; pin them as shortcuts, widgets,
  tiles and keys on Orbithread Launcher [Android]
- Commands are written on the PC only. A phone picks one by name: it can't see its text, change it or add anything to
  it. Each phone needs "Run saved commands" (off for every device until you allow it, or ask each time) and each
  command its own "Phones can run this" switch [All]
- A hold before it runs, unless you mark the command safe for one tap; a time limit (1 minute, up to 1 hour) that ends
  the command and what it started; the PC's island shows what a phone runs, with Stop [All]

## AI agents

- `orbit mcp`: an MCP server for Claude Code, Codex and other local agents. Tools: `notify`, `island`, `alert`,
  `ask`, `get_answer`, `report`, `call_me`, `live_call`, `call_say`, `call_listen`, `call_end`, `presence`, `calibrate_presence`, `reach_me`, `usage`, `notifications`, `coding_mode`, `power_hogs`, `kill_process`, `pc_jobs`, `pc_job_run`, `pc_job_check`, `device_look`, `set_device_look`, and the Notes tools
  (`notes_*`, `db_*`, `files_put`, `files_get`, `checklist`). The first use asks you to Allow "Orbithread MCP" once; Settings → AI agents →
  *Orbithread MCP connection* shows it connected, with Revoke ([PROTOCOL.md](PROTOCOL.md) 40) [PC]
- Agents' jobs on another of your PCs (`pc_jobs`, `pc_job_run`, `pc_job_check`): an agent starts a test suite or build on
  the one it names, else your Processing device, else the strongest that has the command, reads its output while it runs and can stop it. Only commands you saved there and marked for
  agents, in the project folder you chose; the PC needs the permission *Run its agents' jobs here*. Both are off until
  you turn them on. *Get the newest code first* runs `git pull --ff-only` before it. No files are sent; a job whose PC
  is lost is reported and never started again by itself ([PROTOCOL.md](PROTOCOL.md) 64) [PC]
- An agent can read your recent phone notifications (`notifications`: "what did I miss?", "did Priya message me?").
  Off until you turn on Settings → AI agents → *Let AI agents read phone notifications*. Orbithread cleans them on the PC
  first: app, sender or chat name, text and time stay; one-time codes, phone numbers and other numbers of 4 or more
  digits, e-mail addresses and links past their host are removed. Nothing in privacy mode or for an agent on another
  machine ([PROTOCOL.md](PROTOCOL.md) 40) [PC]
- Agents and Coding mode: `coding_mode` shows it and pauses it for 1–60 min for a heavy run (a full build), shown on
  the island, if you let agents pause it; `power_hogs` lists the busiest processes; `kill_process` ends a process
  the agent started itself at once (Windows checks who is calling) and asks you Kill / Don't kill for anything else.
  Hooks and MCP tell Orbithread the agent's process, so its children are never taken for orphans ([PROTOCOL.md](PROTOCOL.md) 53.7) [PC]
- Agent calls (`call_me`) are priority calls: they ring through Silent and Do Not Disturb; "Ring through Silent"
  off makes them normal calls [All]
- How often agents may call: Rarely, Normal or Often (Settings → AI agents), all agents together, with a day cap; a
  question rings at most twice (five times in alarm mode). A call that may not ring arrives as a notification and the
  agent is told when it may call next [PC]
- News from an agent while you're away (`reach_me` with only a message) rings as a normal call, at most once every
  30 minutes; Silent and Do Not Disturb keep it quiet [All]
- An agent call has Orbithread's own call tone: two soft notes every three seconds with two light taps, starting quietly,
  instead of the phone's ringtone at alarm volume [Android]
- An agent call rings a phone for 30 seconds; unanswered, it goes silent for good and leaves a quiet "Missed call"
  notification that opens the question, still answerable until it expires [Android]
- Speak your answer: on an agent's call or an open question, tap Speak, say it, and the PC that asked writes it down
  with its own speech model (no internet, nothing kept); the text, or the answer it names, waits for you to send it.
  Without speech on that PC, the phone's on-device recognizer does it (Android 12+) [Android]
- Agent calls read aloud: answer the call and the phone reads the question and its answers on the earpiece or your
  headset (or the speaker), with an offline voice only. Speak your answer, then say "yes, send" or tap; approving a
  command or a file edit always takes a tap. Settings → AI agents → Read questions aloud turns it off
  ([PROTOCOL 40.1](PROTOCOL.md)) [Android]
- Live calls: an agent keeps one call open while it works, and you talk or type whenever you want; what you say reaches it
  in the middle of its work. On Android by voice or text: it sends what you said when you pause, and talking over the agent's voice stops it.
  On the dashboard by typing, with the same transcript, what the agent does now and its answers as buttons. On Silent, Vibrate
  or Do Not Disturb it is text only, without a ring; in your PC's quiet hours it is text only too. Nothing you say approves a permission request: that
  stays a tap. One call at a time, for agents on this PC, and nothing said is saved by Orbithread. Settings → AI agents → *Live calls*
  (on by default) ([PROTOCOL 71](PROTOCOL.md)) [PC/Android]
- `orbit hook`: Claude Code hooks without MCP. A short status when Claude finishes or needs you (island at this computer,
  else your phones and the computer you're using), and tool permission prompts as Allow / Deny / Terminal on the island or a question on your phone;
  no answer in time = Claude asks in its terminal (Orbithread never allows by itself). Answering a tool prompt from
  another device needs its "Approve what AI agents ask to run" permission (phones allow, PCs ask first by default).
  `orbit hook install claude
  [--write]` adds the hooks to `~/.claude/settings.json` (backup first, other hooks kept); `orbit hook install codex
  --notify` prints Codex's older `notify` line [PC]
- More agents through their own hooks: `orbit hook install codex|gemini|cursor|copilot|opencode [--write]` (and
  `uninstall`). Codex: permission prompts answered from the island or phone like Claude Code's (its
  `PermissionRequest` hook). Gemini CLI, Cursor, GitHub Copilot CLI, opencode 1.x (a small plugin): status only
  (started, needs you, finished, steps); you approve in the agent ([PROTOCOL 42.5](PROTOCOL.md)) [PC]
- Agents on other machines: `orbit agent-pair <pc> <code>` on a server, VM, laptop or Raspberry Pi of your tailnet
  (no Orbithread app there), then `orbit mcp --remote <pc>` / `orbit hook --remote <pc>`. Agent-only token, pinned to that
  machine; per machine: may ring my phone, Orbithread Notes; last used, remove (Settings → AI agents)
  ([PROTOCOL 46](PROTOCOL.md)) [PC]
- Running now: the agent sessions Orbithread hears from (hooks and MCP), with working / needs you / done, at the top of
  the Agent inbox; each hook session's last 20 steps (your prompts, the tools that ran: one line each) as a timeline, in
  memory only, also on `GET /api/agent/sessions` [PC]
- A session's page: state, steps and, for Claude Code once you turn on *Show code changes and output*, the files it
  changed with their diffs, its commands' output (cut to 8 KB) and its replies. Off by default, in memory only, never
  logged; secrets Orbithread recognizes are hidden ([PROTOCOL 62](PROTOCOL.md)) [PC/Phone]
- Write to a Claude Code session: an open one gets your message through its own hook (Claude Code marks it as
  not typed by you, so Claude may refuse it or ask you to confirm at the PC), an ended one continues in
  the background (`claude -p --resume`), also in WSL. Shows whether a message is waiting, handed over, delivered or
  failed; take it back or stop the run. Off by default, and each phone or PC needs its own "Write to AI agents"
  permission, which no trust level turns on. Claude Code's permission prompts still apply. Not for Codex and the other
  agents: they have no way to take one ([PROTOCOL 62](PROTOCOL.md)) [PC/Phone]
- Agent inbox: questions you answer from any device, reports, alerts, and "call me" (phones ring) [All]
- Questions, alerts and calls show on the island and as a notification, never as a window over your work (unless
  you turn on "Open alerts and calls over everything"); Open brings up the page [PC]
- Short, readable titles: a long question is cut to its first sentence and the rest goes into the details, so the
  island card and the phone's call screen never overflow [All]
- Quiet hours (set them to your sleep schedule), Pause and muted agents: agents' messages wait in the inbox and
  nothing shows or rings, on any device; one card tells you how many came in when a pause ends [PC]
- Notify me about agents, Everything or Only when finished: with the second, permission requests and questions stay in
  the agent's own app, and only a finished turn shows. Settings → AI agents → Quiet [PC]
- Morning card: once a day, when you are first back after quiet hours, one card says what agents finished, what failed
  and what waits for you; each line opens its item. On the island and as a notification at the PC, or as a quiet
  notification on the Android phone you pick up first, and nowhere else once you saw it. Made on your PC without AI;
  Settings → AI agents → Quiet → Morning card ([PROTOCOL 63](PROTOCOL.md)) [PC, Android]
- Gaming mode: by hand for a few hours, or by itself during full-screen games (Windows; on a Mac, an app of the
  Games category or from Steam covering a display). Agents stay quiet and only
  a call rings your phone; "Priority calls get through quiet time" off = nothing rings [PC]
- Presence: whether you are at a computer and at which one, from the input on each paired computer and your phone's Wi-Fi
  and Bluetooth reach. Agents' messages show on the computer you used last (PC, laptop or server) and on your phones;
  after 10 minutes without input anywhere, on the phones ([PRESENCE.md](PRESENCE.md) 5) [PC]
- iPhone push (Labs, preview, off by default): questions while you're away and calls go to a paired iPhone through
  a push relay, end-to-end encrypted ([PROTOCOL 44](PROTOCOL.md), [spikes/IOS-PUSH.md](spikes/IOS-PUSH.md)). The
  iPhone side is built (`ios/Orbit/Push`, `ios/OrbitPush`; Settings → Features → Notifications while closed) [PC]
- Run and watch saved commands on another PC [PC]

## Dashboard and everyday use

- Quick row of pinned big buttons (keys 1–9); command palette (Ctrl+K or just type) that understands synonyms,
  typos and delays ("shutdown pc in 30") [PC/Phone]
- Quick search from anywhere: Alt+Space (Windows) or ⌥Space (macOS) [PC]
- Plain sentences in quick search and the PC's command palette: "do not disturb", "put the desk to sleep in half
  an hour", "lock my laptop", "call mom".
  What it understood is the top row; Enter runs it. Offline, on the PC. With Ask Claude on, text it doesn't understand
  can go to Claude (*Ask Claude: …*; the answer shows on the island) [PC]
- Setup in two pages on the PC: "Set up this PC" (Is this your home network?, only the missing permissions, only
  what failed, "Away from home (optional)" folded), then "Add your phone" (the QR, at home also a 16-character code
  to type on an Android phone or another PC; once paired "✓ <phone> is connected" and a check that speaks only on
  failure), ending in **Open Orbithread**; Settings → About → Run setup again opens the same two
  (docs/ONBOARDING.md); What's new; keyboard shortcuts [PC/Phone]
- Settings → Features, the first page of Settings (found by searching “features”): one switch for each thing
  Orbithread can do on this PC, the same list and ids as on the phones (`agent/web/ui/src/lib/shared/features.json`). Off hides the feature everywhere on this
  PC (its Settings rows and sections, Home cards, Quick search commands, Home shortcuts) and the agent
  stops it and refuses its requests from other devices; its settings are kept. A feature with a switch of its own
  (calls, notifications, screen sharing, the island, voice…) uses that switch, so nothing changes for an existing
  install. Search still finds the settings of a feature that is off and says "Turned off in Features". Turning on
  voice, dictation, Ask Claude or screenshots to devices opens its setup row first (PROTOCOL 48.5) [PC]
- Few settings: each feature is one row with one switch and one short page, and every setting is in one place. What a
  page no longer shows (tuning numbers, per-place overrides, developer options) keeps its value and keeps applying, and
  the settings file can still change it [PC/Phone]
- Settings file (Settings → Settings file): export the settings as JSON, import one after a preview of what changes,
  and *Copy prompt for an AI agent*, which lists every key with its values. Never in it: pairings, permissions, tokens,
  networks, the app lock, update sources and anything that runs a program
  ([PROTOCOL 59](PROTOCOL.md)) [PC]
- Each feature has its own page: a row of Settings → Features has an arrow (click anywhere on the row but the
  switch). Features that are only their switch (Clipboard, Find my devices, Media, Calls, Notifications) have a plain
  toggle there: no arrow, no page and no sidebar entry; links to them open their row in Features. The page has a way back, the feature's name, its switch with its line, and every setting of that feature,
  under the small headings they had; while the feature is off it
  shows only the switch and "Turn it on to see its settings." One switch per page: when the feature's switch is a
  setting that had its own row ("Show the island", Calls, Voice commands, Ask Claude…), the page's switch is that
  setting, where search lands, with that row's lines under it; a heading that would only repeat the page's
  name isn't shown. A setting is on a feature's page when its item in the
  settings index names that feature (`feat`), and nowhere else. The sections left with nothing (Screen sharing, Calls
  & notifications, Island, Sync & automation, Clipboard & screenshots, Notes, AI agents,
  Integrations, Labs) are gone from the sidebar; General, Appearance, Glass shell (Windows), Privacy mode, Lock Orbithread,
  Permissions, Add a phone or PC, Paired devices, Connections and About stay. Search, links from the island,
  notifications, Quick search and the tour open each setting on its feature's page; an old section's id
  opens the feature page that took its rows, or the Features list when they went to several. On Linux the features it
  doesn't have (island, voice, dictation, meetings, Ask Claude, Quick search) have no page, and their rows stay where
  they were [PC]
- Pause Orbithread sits at the top of Settings, above every page: 1, 6 or 8 hours, or "Until I turn it
  back on" (Turn Orbithread off). Search and links to the pause land there.
- Turn Orbithread off: the top of Settings → "Until I turn it back on", the tray or menu bar, or Quick search. Like
  a pause with no end: nothing reaches or leaves the PC, the microphone is free, AI agents' messages wait in the
  inbox. It stays off after a restart. The dashboard and Quick search keep working, with "Orbithread is off" and a Turn
  Orbithread on button on Home. During a recorded or followed meeting it asks first (PROTOCOL 48.2) [PC]
- Settings shows every setting of a section or feature page, always: no Simple / Advanced views and no "How to".
  Each setting's own line under its name is the help; the tour and Quick start (Settings → About) show the rest [PC]
- A button whose permission isn't granted is disabled, and its tooltip (on hover and focus; a tap shows it as a
  toast) gives the reason and where to turn it on: this computer's OS permission (Start a meeting and Start recording
  need the microphone: Settings → Permissions → Windows permissions → …), or a permission another device refused this
  computer (its device actions, Ring, Wake, the volume: "on <device>, open Settings → Permissions → What each device may
  do → <this PC> → …"; for 10 minutes, or until another action works there). lib/gate.ts, GatedButton.svelte [PC]
- Android: every permission on first run's first page (and Settings → Permissions) with Allow all, each optional, under the privacy line (what leaves the phone: docs/TRANSPARENCY.md); no tab asks by itself later [Phone]
- Theme System / Dark / Light and an accent colour; reduced motion [All]
- App lock: PIN, Windows Hello or Touch ID on PCs; fingerprint / face / PIN on the phone [PC/Phone]

## Android app

- Setup in two pages: **Connect to your PC** (scan the code, or type the 16-character code on the same Wi-Fi; no
  Tailscale; the connection test runs by itself and speaks only on failure) and **Allow what you'll use** (the
  basics first; every other permission when its feature is turned on) ending in **Open Orbithread** [Phone]
- Home first on the phones: the Home network switch is on by default (also after an update that never touched it);
  at home the PC is asked over the home network first, then Tailscale, then Bluetooth; Settings → Connections shows
  Home network, the home Wi-Fi list and **Away from home** (“Off · Add Tailscale to use Orbithread anywhere” / “On ·
  through Tailscale”). Without Tailscale a PC this phone can't reach from where it is reads “Not at home” (“Works at
  home. Add Tailscale to reach it from anywhere”), and the left-behind alert between phones shows off with “Needs
  Tailscale” (the choice comes back with Tailscale). The iPhone asks both ways at once when it could use either,
  and files, screen and microphone work over the home network without Tailscale [Phone]

- Home, Messages, Calls, Settings; swipe a card left to lock or sleep, right to ring
- The phones confirm a ring and a clipboard (PROTOCOL 50 `ack`): once the sound really plays or the text is really on
  the clipboard, straight to the PC that sent it. On the iPhone a ring
  is confirmed while Orbithread is open, a clipboard when you tap Copy [Phone]
- Home: one page of sections: the greeting and status (tap: the devices it talks about), At a glance (online, the
  lowest battery, what needs you, unread agent messages), Needs you, the main PC with big Lock / Sleep / Screen /
  Clipboard buttons, Shortcuts, Devices, Agents and Notes. The player floats at the bottom; pull down to search
- Six Home looks (Overview, Focus, Board, Console, Rings, Cards) and Customise (the icon in Home's bar, or Settings →
  Appearance → Home look): reorder the sections by dragging, switch each off, pick each one's style (devices as a
  list, cards, rings, battery bars or one line) and one of six accents; rings show charging, offline (dashed ring)
  and a badge when something needs you
- Widgets: Status, Battery orbit, Battery bars, Now playing, Ticker, Clock & devices, Power pad, Quick pins,
  Accessories, Find, PC volume
- Quick Settings tiles: Send clipboard, Screenshot PC, Orbithread (on / off); app shortcuts: Lock PC, Goodnight, Send
  clipboard, Ring PC
- Turn Orbithread off (the power button in Home's bar, the first row of Settings, the Orbithread tile; on the iPhone, Home's
  bar and the first row of Settings): after one question, the phone tells its paired PCs once (they show it as Off),
  then stops everything: nothing syncs, shows, rings or vibrates, nothing it receives is handled, the background
  service and Orbithread's notifications go, and nothing starts again on boot. Orbithread still opens and says "Orbithread is off"
  with Turn Orbithread on; Settings can be read and changed. It stays off until you turn it on, then everything comes back
  and catches up. Widgets, tiles, shortcuts and the share sheet say "Orbithread is off". On the iPhone, push is
  unregistered while off and comes back with it [Phone]
- Features (the second row of Settings): one switch per feature with a line on what you get.
  Off, a feature does nothing and asks for nothing; its settings, Home sections and Quick search results are hidden,
  search says "Turned off in Features" and opens its page, and its settings are kept for when it comes back. A
  feature that already had a switch (Calls & SMS, Notifications, Remote control, Clipboard sync, Calendar, other
  devices' notifications; on the iPhone, Notifications while closed) is that switch, with the flow it always had;
  the others start on. Per phone, never synced. Same words as the dashboard (`features.json`) [Phone]
- A page for every feature: a row in Features has its switch and an arrow; the rest of the row opens the feature's
  page, with its switch and line at the top and then every setting of that feature, as it looked before. While the
  feature is off the page shows only its switch
  and "Turn it on to see its settings." The sections whose settings all moved (Calls & notifications, Sync &
  automation, Calendar, Clipboard & screenshots, AI agent calls) are gone; search, Quick search, Practice's fix
  buttons and old links open the setting on its page (an old section whose settings went to several features opens
  Features). Turning on Calls and texts, Phone notifications or Calendar from Features asks what it always asked,
  then opens its page. On the iPhone a row with several parts (files and screenshots, the screen and the remote) has a
  switch for each part on its page [Phone]
- Meetings on the phones (Android and iPhone): one tap from Home (a Meetings row with Notes, and an icon in Home's
  bar) opens every meeting a PC recorded, newest first by day ("Today", "Yesterday", then dates), each with its time,
  title, the summary's first line, and "No notes yet" or "Notes are being written" when it has none; search finds
  titles, people and summaries. A meeting opens on its Notes, Transcript and Pictures, shown by the phone's own note
  reader (pictures in place, sound playing under the notes on Android); "Open in Notes" opens the same note in Notes
  to edit it. Writing notes and Read again stay on the PC; Android also records (Phone meetings, above). It reads the vault Notes
  reads (Android: the phone's own copy, also offline; iPhone: a paired PC), and is offered only with the phone's
  Meetings switch and Orbithread Notes on and a meeting to show or a paired Windows PC or Mac; off, there is no entry, no
  screen and a link into it lands on Home [Phone]
- Background connection ("Run in background", a foreground service) so rings, files and messages arrive while closed
- Calendar on your PCs (opt-in): the next 24 h of events
- A prominent disclosure before location, notification access, SMS and calls
- GitHub build: install a new version's APK from the release page over the app (Android checks it is signed with the
  same key). Google Play build: Play updates it. Neither updates itself

## iPhone app

Experimental (iOS 26.1+, `ios/`). iOS runs an app only while it is open, except through push, widgets, the share
sheet and Shortcuts; so most of this works while Orbithread is open, and the rest says so. Each optional feature is a switch in Settings →
Features (those that need an iOS permission start off).

- Four tabs. Devices: every PC and what belongs to it, reorder and hide. Inbox: what the PCs sent in the last 30 days
  in one list (text, links, files, agents' questions), with a filter; hold one to read all of it. Notes: notes and meetings. Search: devices, notes
  and actions by name, such as "lock" and a PC's name. The player sits above the tab bar while a PC plays [iPhone]
- A PC's page: its state and last screen picture on top, its controls in a sheet that pulls up [iPhone]
- Devices drawn as what they are (laptop, tower, all-in-one, mini, server) with their wallpaper on the screen. Change
  the drawing or set a photo from the PC's page (*Change its picture*); the photo's background is cut away on the
  iPhone. An AI agent on the PC can set it too ([PROTOCOL 69](PROTOCOL.md)) [iPhone]
- Accessories drawn as what they are, told from their name and kind (AirPods, AirPods Pro, AirPods Max, mice, keyboards,
  controllers and more), side by side with name and battery; those not connected are behind one row. *Change its
  picture* on an accessory's page chooses another drawing or a photo. A phone or tablet can have a picture or show a
  wallpaper inside its drawing. The PC's dashboard and an AI agent on the PC can do the same, and your PCs and iPhone all show it
  ([PROTOCOL 69.1](PROTOCOL.md)) [PC/iPhone]
- Battery, actions, media and volume, scenes, Send (text, links, files), Files, Notes, Meetings, AI agents'
  questions, the PC's screen, the phone as a PC microphone, Turn Orbithread off, widgets and the share sheet [iPhone]
- AI agents' questions: what is being approved, Allow and Deny or the options, Reply, and when it expires; a question
  answered elsewhere or gone closes by itself, and a PC that can't be reached is named instead of an empty list. An
  agent's call rings while Orbithread is open. There is no live call screen yet: a live call arrives as a question, and your
  answer is the first thing the agent hears [iPhone]
- AI agents while Orbithread is closed (preview, off by default, never tried on an iPhone): questions as notifications
  with answer buttons, and calls that ring like a phone call (CallKit) and speak the question. Needs a push relay you
  or someone you trust runs, and a build signed for push ([PROTOCOL 44](PROTOCOL.md)) [iPhone]
- A PC that is off or out of reach says so, in Devices and on its page, with Try again [iPhone]
- Clipboard sync (opt-in): what you copy goes to your devices when you come back to Orbithread and while it is open; what
  they copy lands on the iPhone's clipboard while it is open (no tap, never sent back, password managers' secrets
  skipped). "Allow Paste" each time unless Settings → Orbithread → Paste from Other Apps is Allow ([PROTOCOL 15](PROTOCOL.md)) [iPhone]
- A PC's screen: a PC's page → Control the screen, in portrait and landscape (Rotate also works with the rotation lock on).
  Trackpad: drag moves the pointer (slow is precise, fast crosses the screen), tap clicks, hold then drag selects, hold
  and lift or a two-finger tap right-clicks, a three-finger tap is the middle button, two fingers scroll smoothly and glide,
  pinch zooms. Touch: tap and drag where the finger is. Quality, monitor, one window instead of the whole screen (Fit window
  to this iPhone resizes it) and Admin mode are in More. The picture is hidden in the app switcher and, until you allow
  it, while the iPhone's screen is recorded or mirrored. Leaving Orbithread for less than a minute keeps the session (PCs from 4.1.7).
  The last picture of the whole screen stays on the PC's page for up to a week, on this iPhone only and never of a
  shared window, Admin mode or a locked PC
  ([PROTOCOL 15, 20.6, 48.4](PROTOCOL.md)) [iPhone]
- Remote control: a PC's page → Trackpad and keyboard, a trackpad with mouse buttons and the keyboard without the picture (a 1 fps
  keep-alive stream the iPhone throws away keeps the session). The pointer moves from where it is on the PC [iPhone]
- Keyboard for both: the iPhone's keyboard in any language, with swipe typing and dictation (a Linux PC on the uinput
  fallback types US layout only), the PC's own modifiers, keys
  and shortcuts (Command and Option for a Mac), and a keyboard connected to the iPhone. Control settings: pointer and
  scrolling speed, natural scrolling, mouse buttons, and connection details while the PC sends video [iPhone]
- Commands: a PC's page → Commands when that PC saved some for phones; one tap for those marked safe, a confirm for
  the others, the output and Stop ([PROTOCOL 57](PROTOCOL.md)) [iPhone]
- Live updates: while Orbithread is open each PC sends its changes at once (`GET /api/events`); the Inbox is still checked every
  10 s, because copied text, files and Find my phone have no event [iPhone]
- AI agent sessions, in the Inbox: what each agent does, its replies, steps, changed files and output. Writing to one,
  continuing or stopping it needs *Write to AI agents* allowed on that PC, and Claude Code. A form with several questions is
  answered together, with one Send. The Morning summary shows here too [iPhone]
- Notes offline: a protected copy of the vault on the iPhone, left out of its backup, to read, search and edit without a
  PC. Edits go out when a PC answers while Orbithread is open. Ticks and quick captures are applied again on the newest
  text; when text you typed clashes with a change on the PC, both versions stay. Rename and delete need a PC [iPhone]
- Notes, more: checklists with whole-row ticks, a formatting bar over the keyboard, photos and files, import of files,
  folders and ZIP archives, Share → a note, and databases and Bases as a table, board, cards or a calendar list, to
  read [iPhone]
- Record a meeting (Notes → Meetings): marks, photos, a title and a routine. It goes on with the iPhone locked, through a
  headphone change and after a call; a bar at the top leads back to it. The recording stays on the iPhone until the PC
  you chose has it, and a dropped upload continues where it stopped [iPhone]
- Home: a PC's page → Home, its smart devices by kind with switches, brightness, colour temperature, covers, locks and
  thermostats, its scenes, and its cameras with Arm, live video, pan and zoom (H.264; a camera that sends only H.265
  shows a still picture), and its recorded clips to play and delete. Routines: switch, make, change and delete them and
  see what ran; a part the iPhone can't edit shows as "Set on the PC" and stays as it is
  ([PROTOCOL 54](PROTOCOL.md)) [iPhone]
- Siri, Shortcuts and the Action button: lock, mute, any action a PC offers, volume, wake, screenshot, send text, add to a
  note, run a saved command or a scene, "I'm home" and "I left" for Home's routines, and Report battery. Lock and Mute work
  from a locked iPhone, the others need it unlocked [iPhone]
- Control Center and lock-screen controls; widgets where you choose the PC, what it shows and its buttons, also battery on
  the lock screen; pinned shortcuts on the Devices tab, the first four also on the app icon. A power action from outside
  the app opens it to confirm [iPhone]
- Widgets for StandBy too (an iPhone that charges on its side shows two small widgets): **Now playing** (what a paired PC
  plays, with previous, play or pause and next), **Clock and devices** (the time, and what matters most or each battery),
  **Ticker** (low batteries, music, what charges and PCs that are off, a new one every five minutes; tap for the next),
  **Find** (ring a PC, a phone or an accessory for up to 30 s, and Stop), **Battery rings** and **Battery bars** (this
  iPhone, PCs and accessories), **PC power** (with a running timer and Cancel, or Wake), **PC volume**, **Accessories**
  (every PC, or one), **Devices** (lock, wake or ring each) and **Shortcuts**. Play, skip, ring, volume, Wake and Cancel
  work on a locked iPhone, as Lock and Mute do; the rest need it unlocked. iOS decides when a widget asks a PC again, often every 15 minutes or more, so a song can be
  behind; one with a report older than half an hour says how old it is [iPhone]
- Action lock (off by default): Face ID or the passcode before the power actions, screen control and saved commands you
  pick, wherever they are started from [iPhone]
- Power, on a PC's page: Undo for 5 s after Shut down or Restart, both and Sleep in 30 or 60 minutes, and Coding mode until
  a time. Sound output, seeking in a song, and a PC screenshot to share or save [iPhone]
- Listen to a PC on the iPhone, also with the iPhone locked, and the iPhone as a PC's microphone in the background
  (opt-in). A PC's screen in picture in picture, to watch only (PCs that send video) [iPhone]
- Pictures on the shared clipboard, both ways, while Orbithread is open. *Receive PC screenshots* (off by default) saves a PC's
  new screenshots to Photos, or to the Inbox without Photos access; one waits 15 minutes on the PC for the iPhone
  ([PROTOCOL 31](PROTOCOL.md)) [PC/iPhone]
- With Notifications while closed on: device alerts, left-behind alerts, and agent, job and download alerts, each with its own
  switch, off by default. They say what kind of alert it is and nothing more; the Inbox has the rest
  ([PROTOCOL 44](PROTOCOL.md)) [PC/iPhone]
- Calendar (opt-in, EventKit): the next 24 h of events go to the PCs' island while Orbithread is open (on a change and
  every 15 min); turning it off makes the PCs forget them ([PROTOCOL 25.1](PROTOCOL.md)) [iPhone]
- Battery alerts: a notification when one of your devices drops to 15 % while Orbithread is open; the Shortcuts action
  "Report battery to my PCs" for a Battery Level or Charger automation keeps the PCs up to date while it is closed [iPhone]
- Do Not Disturb sync, one way: a Focus filter (Settings → Focus → Add Filter → Orbithread) sends `dnd_sync` when that
  Focus turns on and off ([SYNC.md 3](SYNC.md)) [iPhone]
- Screenshots to a PC (opt-in, Full Access to Photos): new screenshots go to the chosen PC when you come back to
  Orbithread and while it is open (`POST /api/phone/screenshot`); Share → Orbithread sends any by hand [iPhone]
- Find my iPhone with Orbithread closed: with Notifications while closed on, a PC's ring arrives as a time-sensitive push
  with the ringtone, again 10 and 20 s later; opening Orbithread or Stop ends it. It can't ring through the silent switch
  or a Focus that silences Orbithread (Critical Alerts needs an entitlement from Apple) [iPhone]
- The iPhone's camera in a PC's camera window: when the PC's dashboard asks (`media_link` with a ticket) and Orbithread is
  open, the iPhone asks first (Allow / Don't allow), then streams H.264 (portrait 720×1280, 30 fps) until Stop, the
  PC's stop or leaving Orbithread; Switch flips front and back, the PC's torch works on the back camera. The PC can use
  it as its webcam too, while Orbithread stays open on the iPhone ([PROTOCOL 29.8](PROTOCOL.md)) [iPhone]

Not on the iPhone, because iOS doesn't let an app do it: mirroring other apps' notifications to the PCs, calls and
texts, letting a PC see or control the iPhone's screen (phone screen, shared mouse onto the phone), sending the
clipboard, pictures or screenshots while Orbithread is closed, blocking screenshots of a PC's screen (it is hidden from recordings
only), left-behind alerts for earbuds (iOS doesn't tell apps when a
Bluetooth audio device disconnects, and CoreBluetooth state restoration only covers Bluetooth LE devices an app
connected to itself), switching Do Not Disturb from a PC, and the camera while Orbithread is closed.

## Orbithread Launcher (Android, optional)

A second Android app, installed next to Orbithread: a home screen with Orbithread's controls one swipe away. It has no
network permission and keeps nothing about your PCs; the Orbithread app on the same phone gives it the deck and does
the pressing ([PROTOCOL.md](PROTOCOL.md) 56). Both must come from the same release (the same signing key).

- **Home**: on top a large, light clock and the date; under them the **next meeting** (just one: the one on now,
  "until 10:30", or the next in the coming day and a half, "in 12 min" within the hour; all-day and declined events
  don't count) and one quiet **agents line**: where agents are at work (the PCs in Coding mode), and the one thing to
  look at, in the accent: a question waiting, else a new report; a tap opens it in Orbithread (several questions: the
  deck). Then Orbithread's own line only when it matters: what is playing, or what to do when Orbithread is missing, off,
  unpaired or out of reach. The lower half is for the thumb: **Needs you** (only when something does) in one card:
  the agents' questions with Answer, what Orbithread's own "Needs you" says (a power action about to run, something left
  behind, a low battery) and the apps with a notification from a person waiting (a message, call, mail or reminder;
  with notifications for suggestions on); then the apps you pinned (up to six); the suggested ones are in the app list;
  then the dock: All apps and the search bar, from the thumb's corner. Text and icons follow the wallpaper
  (dark text on a light one). The Home button always returns here; Back never leaves the home screen. A pull down
  opens the notification shade; a long press opens the launcher's settings [Phone]
- **Right or left hand** (launcher settings, right until you choose): the dock reads All apps, search bar from
  the thumb's corner and mirrors for the other hand; the search bar's own button sits at its thumb end, the app
  drawer's buttons and letter strip and the glance page lean to that side. Every target is at least 48 dp, most 56
  [Phone]
- **Search**: the search bar on home opens all apps with the keyboard up; typing looks through the apps on the phone
  first, best match next to the field, and after them one row sends the words on: to **Google** (the Google app's
  search, else google.com), the **phone's assistant** (Android's assistant, the same as a long press on Home; words go
  to Google), or an **assistant app** you pick: Claude, ChatGPT, Gemini, Perplexity, Copilot, DeepSeek, Grok or Le
  Chat once installed (the words open a new chat in it; not installed, its website). The search bar's own button
  opens that target straight away. Launcher settings, Search, picks it; Google until you do [Phone]
- **At a glance** (swipe sideways from home): Orbithread's own "At a glance" numbers as four tiles (devices online, the
  lowest battery, what needs you, unread agent messages), what plays, who is online and where Coding mode is on, in
  the lower half; a tile opens Orbithread. With an older Orbithread it shows what the deck link carries [Phone]
- **All apps**: pull up from anywhere on Home, or tap All apps. As a **list** or a **grid** (4 columns on a phone, 5
  from 400 dp wide, more on a tablet, names under the icons): launcher settings, or the button beside the search
  field. The search field is at the foot, above the keyboard. Search ranks as you type (start of the name, start of a
  word, then letters in order; among equals the app you are more likely to open comes first) and the keyboard's Go
  opens the first result (no app: the search target). Until you type, the apps start with the six suggested apps. A
  letter strip jumps through them. Long press an app: Pin to home, App info, Uninstall. Work-profile
  apps are listed and marked. The list follows installs, updates and removals by itself [Phone]
- **Suggested apps**: six apps, worked out on the phone from what you open in the launcher: how often and how lately
  (a launch counts half after a week), what you usually open at this time of day on a weekday or at the weekend,
  what usually follows the app you just left, and an app installed in the last two days that you haven't opened
  yet. They change only when you come back to the home screen, each icon keeps its place while it still belongs,
  and two apps with nearly the same score don't swap. Long press a suggestion: Pin to home, Don't suggest this app,
  App info. Per app the launcher keeps a few fading counters, and for Routines a count of opens per app and hour of
  the last 60 days (with whether you were walking or had headphones on); no count is
  older than 60 days, and an app you haven't opened for 60 days is forgotten. An uninstalled app is forgotten, and "Clear suggestion history" forgets everything. Suggestions can be
  turned off, and then nothing about what you open is kept [Phone]
- **Routines**: above the six, a quiet row for the moment you are in, with its name and up to five apps: **Study
  time**, **Work**, **Freelance** (each with days and hours you set, which may run past midnight, such as a night
  shift; Study and Freelance also learn hours you often use their apps), **On the move** (while you walk: the motion
  sensor is read for about two seconds when the launcher comes on screen, never in the background) and **Headphones
  on** (audio going to wired, USB or Bluetooth headphones; a Bluetooth speaker can look the same). Walking wins,
  then a scheduled moment, then headphones. On a window too short for the row, its apps lead the six. The apps: the ones you pick, then those you open in that moment and
  Orbithread's own list of study, work, music, maps and similar apps; Study, Work and Freelance never fill up with games,
  social apps or video. Tap the name: Not now (hidden until the moment's stretch ends; three times in the same hour
  and it stays quiet then, which settings can reset), Change apps, Routine settings. Long press an app: Pin to home,
  Not in this moment, Don't suggest this app, App info. Optional: mark the Wi-Fi of your places (Home, Work, Study
  place); once every kind that counts for Work is marked, Work shows only there; the launcher keeps a salted hash of how the
  network is set up, never its name or location. "Keep work out of free time" moves work apps down in the six
  outside Work. "Learn from all app use" (off until you turn it on; Android asks for usage access) also counts apps
  opened elsewhere. Short questions on first start (skippable) set it up. Everything stays on the phone [Phone]
- **Notifications for suggestions** (off until you turn it on; Android asks for notification access): an app with a
  notification waiting moves up among the six and its icon gets a small dot, on home and in the app list; one its app marks as an offer or
  a recommendation doesn't count. The boost halves every hour. The launcher looks only at which app a notification is
  from, when it came, what kind the app or Android marks it as (a message, a call, an offer…) and whether it is
  ongoing or silent (music, downloads and services don't count); it never reads a title, a text or a name, keeps
  this in memory only and, having no internet permission, can't send it anywhere [Phone]
- **Deck** (the second page): **Agents** (open questions with their answers; a question that takes words opens in
  Orbithread), **Shortcuts** (your Quick pins and the PCs' multi-step shortcuts as keys), **Now playing** (previous,
  play or pause, next, progress, volume; the controls take their colour from the cover) and **Home** (lights, plugs,
  switches and fans with a switch and brightness, and scenes). A section with nothing to show is left out [Phone]
- **Keys that can't slip**: a shortcut that can't be undone (hibernate, sign out) runs only after a hold, with a ring
  that fills; a tap says "Hold to run". Shut down and restart run on the tap and show Undo for five seconds. The key
  itself says what came of the press. A shortcut that needs a choice, or that Orbithread's lock covers, opens Orbithread to
  finish [Phone]
- **Use this device as a deck** (launcher settings): for a phone or tablet on a stand. The launcher still
  opens on home, with the deck one swipe away; it fills the screen (no status or navigation bar) and the screen stays on while the device charges. The keys are
  thin lines on plain black, and the whole layout moves a little every minute so nothing stays on the same pixels.
  A phone's sideways deck also gets darker after a minute without a touch; a touch or a new question lights it up.
  "1 Hz when the deck is dark" (launcher settings, off at first) makes it draw once a second then and ask for the
  slowest refresh rate, down to 1 Hz on screens that support it.
  There, a press sends light through the grid lines, a light runs around a key while its command works, and songs and
  words slide to the next; with Android's animations off, nothing moves.
  On a wide screen the sections stand side by side in two or three columns [Phone]
- **Settings**: make it the home app, deck mode, 1 Hz for a dark deck, right or left hand, where search goes, the app
  drawer as a list or a grid, the next meeting (on or off), which deck sections show and in what order, the pinned
  apps and their order, suggestions (on or off, notifications, the apps kept out of them, clear the history), Routines
  (each moment, its days, hours and apps, places, learn from all app use, what Orbithread has learned, set up again), 12 or
  24 hour clock [Phone]
- With Orbithread's app lock on, the deck shows shortcuts, media and volume; agents' questions (counted, not shown) and
  Home open in Orbithread. With Orbithread off, the deck says so and presses nothing
- Animations follow Android's "Remove animations"; every control has a name for the screen reader and is at least
  48 dp to touch
- Permissions: the deck link (granted only to an app signed like Orbithread), pulling down the notification shade,
  asking Android to uninstall an app you chose, network state (to tell a Wi-Fi you marked as a place; no prompt),
  and the calendar (home's next meeting; asked only when you tap the meeting line, read only while home is on screen,
  nothing kept).
  Two special accesses, each only if you turn it on: Android's notification access (notifications for suggestions)
  and usage access ("Learn from all app use"). No internet, no location, no activity recognition, no "all installed
  apps" permission (it lists apps through Android's launcher service), no background service for Routines. Nothing
  about what you open or which apps notify you goes to the Orbithread app, to your PCs or into a backup

## Desktop app

- **Windows**: one `Orbithread.exe` installs per user (no admin except one firewall rule, one UAC prompt); tray icon and
  flyout, Start menu, Jump List, taskbar badge and media buttons, "Send to", `tel:` links, global hotkey
  Win+Alt+O. Doesn't update itself: run the new `Orbithread.exe` from the release page. Everything it changes:
  [TRANSPARENCY.md](TRANSPARENCY.md)
- **Microsoft Store**: the same agent as an MSIX; the Store updates it; no self-installer ([WINDOWS-STORE.md](WINDOWS-STORE.md))
- **macOS**: menu bar app with a popover and window ([MAC.md](MAC.md))
- **Linux**: systemd user service, tray icon, dashboard in a browser app window ([LINUX.md](LINUX.md))
- CLI: `install`, `uninstall [--purge]`, `status`, `devices`, `version`, `send`, `notify`, `done -- <cmd>`, `dial`,
  `mcp`, `hook`; flags `--background --headless --dry-run --demo --port --config --portable --task`

## Connections and security

- **Home network** (on by default, 5.1): phones and PCs reach the PC over the LAN with TLS 1.3 and a key pinned at
  pairing, only on networks you said are home (Windows: the Wi-Fi name or network profile; macOS / Linux: the
  router's MAC and address range, so a café Wi-Fi never counts). "Is this your home network?" is asked once per
  network, in setup, Settings → Connections and above Home's devices; "Not here" is remembered. With or without
  Tailscale; the Home network switch turns it off. Unpaired devices on the network only learn that Orbithread runs there.
  Pairing a phone (QR, or the 16-character code on Android) or another PC (the same code) needs no Tailscale [PC]
- **Away from home** (optional): Tailscale. Orbithread listens on loopback and the PC's Tailscale addresses too and accepts
  only devices on your own Tailscale account (`tailscale whois`; shared-in and tagged devices are refused). Without
  it, three things say "Needs Tailscale" in place: a phone that isn't home ("Not at home", its actions off), the
  left-behind rows ("Tell me when a device leaves home", the "I leave home" trigger) and agent machines [PC]
- Settings → Connections: Home network (switch, home networks, rename, forget), Away from home ("Off · Add Tailscale
  to use Orbithread anywhere" with how, or "On · through Tailscale"), Bluetooth; Full access on the home network below [PC]
- **Bluetooth**: the Android app doesn't use a Bluetooth data link (parked). Bluetooth is used only for accessory
  battery, tags, left-behind and a "within range" check. Screen view and control are refused over Bluetooth
- Pairing per device with a one-time code or QR (5 min, single use); each device has its own token; unpair one
  without touching the others
- Per-device Allow / Ask / Deny for power, media, ring, wake, notifications, clipboard, files, calls & SMS,
  location, scenes, relay, screen view and screen control; Ask shows a consent dialog (default Deny)
- Secrets encrypted with DPAPI (Windows), the Keychain (macOS) or the Secret Service keyring (Linux); no message
  text, numbers or tokens in logs
- No telemetry, no packer or obfuscation, no hidden processes ([TRANSPARENCY.md](TRANSPARENCY.md))

## Linux feature matrix

What the Ubuntu agent does, from `agent/internal/platform/*_linux.go`, `agent/internal/audio/*_linux.go`,
`agent/internal/voice/sherpa_linux.go` and
`linuxSkip` in `agent/internal/server/actions.go`. **Works** · **Partial** (works with a limit) · **No** (not
supported on Linux). Features that live in the dashboard or on the phone (pairing, scenes, Notes, MCP,
SMS and calls through the dashboard, smart triggers) work the same on every PC and aren't repeated here.

| Feature | Linux | How / why |
|---|---|---|
| Shut down, restart, sleep, sign out, cancel timer | Works | systemd-logind (systemctl as fallback); no root, polkit allows the active session |
| Hibernate | Partial | Shown only when logind reports the PC can hibernate (Ubuntu disables it by default) |
| Lock, screen off | Works | logind session lock, the desktop's ScreenSaver as fallback |
| Keep awake | Works | logind inhibitor |
| Orbithread power saver | Works | Orbithread's own mode; Coding mode's system power saver needs power-profiles-daemon ("power-saver" profile) |
| Battery, network, Wake-on-LAN info | Works | UPower and NetworkManager, else `/sys` and `/proc` |
| Volume, mute, playback device switching | Works | `wpctl` (PipeWire) or `pactl` (PulseAudio) |
| Audio devices sheet (default microphone) | Works | `wpctl set-default` on PipeWire, `pactl` on PulseAudio; a sound card's outputs and inputs grouped, a Bluetooth headset by its address |
| Media control and now playing | Works | MPRIS (Spotify, browsers, VLC, Rhythmbox…) |
| Ring this PC | Works | Alert sound through `pw-play` / `paplay` plus a notification |
| Ring headphones / speakers on this PC | Works | The find tone on that device only (`pacat --device`, or `pw-cat --target` with PipeWire 1.2+); the default output and volume stay as they are |
| Bluetooth accessories with battery | Works | BlueZ (battery where BlueZ reports it) |
| Walk-away lock | Works | BlueZ connection state |
| Bluetooth link (RFCOMM) | Works | BlueZ profile (RegisterProfile, RFCOMM channel 23), bonded and encrypted links only; unpaired devices refused |
| Notifications from the phone | Works | org.freedesktop.Notifications, with action buttons where the desktop supports them |
| Reply to phone notifications | Partial | In the dashboard's notification centre; the desktop notification has no reply box |
| Do Not Disturb sync | Partial | GNOME/Ubuntu (gsettings show-banners), Cinnamon, Xfce read and set; KDE Plasma through Notifications Inhibit (a DND set in Plasma itself is read but can't be ended from Orbithread); other desktops no |
| Incoming call popup / island | Partial | A critical notification with buttons; no call popup or island (needs a native window: X11 override-redirect, Wayland layer-shell; not built) |
| Clipboard sync | Partial | Text and PNG images both ways (wl-clipboard on Wayland, xclip/xsel on X11; on GNOME Wayland through XWayland; images and files need xclip or wl-clipboard, not xsel); files copied in a file manager (text/uri-list) go between PCs during a screen session |
| Received files | Works | `~/Downloads/Orbit`, saved without the executable bit, origin in an xattr (no Mark of the Web on Linux) |
| PC screenshots to the phone | Partial | GNOME and KDE Spectacle screenshots in `~/Pictures/Screenshots`; no clipboard screenshots |
| Screen view and control of this PC | Partial | Wayland: xdg-desktop-portal ScreenCast + RemoteDesktop (desktop's consent dialog; on 22.04 every session unless the uinput rule is on), frames via GStreamer/PipeWire. X11: ffmpeg x11grab + xdotool. uinput fallback types US layout only. No H.264 stream or single-window sharing |
| Viewing another PC from Linux | Works | The dashboard's viewer, in the browser app window |
| Remote mic, phone as microphone, Play on this phone, Play on PC speakers | Works | Orbithread makes its own "Orbithread Mic" (a null sink and a remapped source, `pactl load-module`, also on pipewire-pulse) and makes it the default microphone while in use; the PC's sound from the default output's monitor; streams through `pacat`/`parec` (`pulseaudio-utils`) |
| Voice commands | Works | sherpa-onnx's C API and ONNX Runtime ship in the `.deb` (amd64 and arm64, `/usr/lib/orbit/sherpa-onnx`); the speech models download on first use as on Windows and macOS |
| Dictation | Partial | Hold and toggle shortcuts Ctrl+Super and Ctrl+Shift+Super read from the keyboards (evdev; needs the optional keyboard rule or the `input` group), on Wayland and X11. Ctrl+Space is Windows only. Typing: `xdotool` on X11, `wtype` on wlroots desktops, else uinput with US-layout keys only |
| Meetings (listening to the call) | Works | The microphone plus what the PC plays (the default output's monitor) |
| Laptop location | Partial | GeoClue2; follows the desktop's Location Services switch; needs a Wi-Fi geolocation provider without GPS |
| Consent dialogs | Works | zenity or kdialog; else a notification with Allow / Deny; else denied |
| Screen-shared banner | Partial | A persistent notification with Stop |
| Tray icon | Partial | StatusNotifierItem (KDE, Ubuntu GNOME with the AppIndicator extension); plain GNOME has none |
| Dashboard window | Partial | A Chromium-family browser's app window, else the default browser; no compact flyout |
| Island and media island | No | Windows and macOS only |
| Quick search hotkey, global hotkey | Partial | Quick search: X11 key grab; Wayland GlobalShortcuts portal (KDE Plasma 6, GNOME 48+). Opens the Orbithread window's search (no launcher window). Other global hotkeys: no |
| System accent colour | Works | xdg-desktop-portal org.freedesktop.appearance accent-color (GNOME 47+, Plasma 6; none on older desktops) |
| App lock | Works | PIN; or fingerprint (fprintd) with the user's password through polkit as fallback (`.deb` ships the polkit action) |
| Secrets | Works | Secret Service keyring (GNOME Keyring, KWallet); a 0600 file without one |
| Start at login | Works | systemd user service |
| Firewall | Partial | Setup reads whether ufw is on and can add the tailscale0 rule (pkexec); nothing for the home-network port |
| Home network connection | Partial | Trusted networks are matched by interface, not Wi-Fi name |
| `tel:` links | Works | `orbit-dial.desktop` (`.deb` only) |
| Jump List, taskbar badge, "Send to" | No | Windows only |
| Shared mouse and keyboard | Works | Shares its own and takes another PC's; first the input devices must be allowed (the page shows the command). Wayland without input capture: Ctrl+Alt+arrow instead of the screen side |
