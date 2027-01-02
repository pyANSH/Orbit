# iPhone and Android: what is missing and the order to add it

Status: all seven stages are implemented on `feat/ios-parity-integration` (28 December 2026). The core tests and builds
passed. It is installed on an iPhone, a Mac and a Windows PC, but what "Still to check on an iPhone" lists below hasn't been tried there. The tables keep
the plan as it was written, from the code at `6ca0de8d` (version 5.1.7, PR 80).

Two reviews compared the apps separately, one from the Android source and one from the PC's API and Apple's
documentation. They split features differently, so their totals differ: 95 gaps and 88 gaps. Both found that most gaps
can work the same way on iOS, and that the PC already supports most of them. 

Sizes compare the work, they are not dates: S is one screen or less, M is a few files with new states, L is a new
subsystem.

## Stage 1: fixes and small additions

No PC change.

| Item | Today on the iPhone | Size |
|---|---|---|
| Power saver as one labelled switch | `Core/Actions.swift` doesn't know `orbit_saver_on` and `orbit_saver_off`, which the PC lists (`server/actions.go:39`). It falls back to showing the raw id. | S |
| Question forms with several questions | `AgentMsg` has no `questions`. An answer covers question 1 and closes the form (`server/agentform.go`). | S to M |
| Song position and seeking | `positionMs` and `canSeek` are read in `Core/Wire.swift` and never used. | S |
| Choose the PC's sound output | Absent. `GET /api/audio/outputs`, `PUT /api/audio/output`. | S |
| Shut down or sleep after a delay, with Undo | A waiting action can be cancelled but not started. The PC takes `delaySec`. | S |
| Coding mode for a set time | On and off only. The PC takes `until`. | S |
| Screenshot a PC and save it to Photos | Absent. `POST /api/screen/shot`. Needs the add-only Photos permission. | S to M |
| Shared text arrives as text | `Inbox.outgoingText` sends it as `clipboard`, so it replaces what was copied on the PC. Android sends `share`. | S |
| Name this iPhone | Read only in Settings. iOS calls every phone "iPhone", so two look the same. | S |

## Stage 2: agents and live updates

No PC change.

| Item | Notes | Size |
|---|---|---|
| Live updates while the app is open | The app refreshes every 10 s and never opens `GET /api/events`. Build this first: sessions, media and actions all use it. | M |
| Agent sessions: list, replies, steps, changed files, output | `GET /api/agent/sessions` and one session. | M |
| Write to a session, continue it, stop it | `POST` and `DELETE /api/agent/prompts`. `agent_prompt` is denied until the person allows it on the PC, so the screen has to say that. Claude Code sessions only. | M |
| Live calls: talk or write with an agent while it works | PROTOCOL 71, on Android since 5.3.2. Today the iPhone gets the opening as an ordinary question; the answer is the first line, and the agent is told the iPhone shows no more. Text first: the routes and the `livecall` event are there, and the report has to say `liveCalls`. Voice with the iPhone locked needs background audio (stage 7). | M, voice L |
| Open the note or the PC session a message is about | Fields exist on the message. | S |
| Morning summary | The iPhone must say it can show one when it asks for its inbox. | S to M |

## Stage 3: Orbithread outside its app

No PC change. This is where the iPhone is weakest, because iOS suspends the app.

| Item | Notes | Size |
|---|---|---|
| More Siri and Shortcuts actions | Today: Lock, Mute, Run a scene, Report battery. Add sleep, wake, ring, volume, coding mode, screenshot, send text, add to a note. Do these first, the next rows reuse them. | S |
| Control Center, lock screen and Action button controls | The iPhone's version of Quick Settings tiles. Send clipboard has to open the app, because iOS asks before an app reads the clipboard. | M |
| Widgets where you choose the PC and the actions | Today's PC widget takes the first PCs in the list. | M |
| Power, battery, accessory battery and volume widgets | Battery on the lock screen too. Shut down opens the app to confirm. | M |
| Pinned shortcuts, also in the app icon's menu | Today's list is fixed. | M |
| Face ID before power actions and screen control | iOS can already lock the whole app, so only single actions need this. | S to M |

## Stage 4: Notes

No PC change.

| Item | Notes | Size |
|---|---|---|
| Checklists | Own section, whole-row ticks, add a step, all done. | M |
| Editor bar: heading, list, to-do, bold, link, tag | Plain text editor today. | S |
| Share to Notes from any app | The share sheet sends to a PC only. | S to M |
| Add photos and files to notes | `POST /api/vault/upload`. | M |
| Offline copy: read, search and edit without a PC | Today notes need a PC that answers; only drafts are kept. Conflicts between several PCs need the most care and tests. | L |
| Databases, then Bases | For people who use them. | M, then L |

## Stage 5: Home

No PC change.

| Item | Notes | Size |
|---|---|---|
| Live camera with pan, tilt and zoom | A still picture today. The screen viewer's H.264 drawing can be reused. The app has no H.265 decoder, so cameras that only send H.265 need more work. | M to L |
| Camera clips | List, play, delete. | M |
| Routines: list, switch on or off, log | Editing comes later (L). | M |
| Colour temperature and cover position | On, off and brightness today. | S |
| Home and away for routines | An action the person puts in an Arrive or Leave automation in Shortcuts. Avoids asking for location all the time. | S |

## Stage 6: needs a PC change

| Item | PC change | Size |
|---|---|---|
| Pictures on the shared clipboard, and PC screenshots arriving on the iPhone | `Clipboard{Text: true}` in the three `compat/pair_*_ios_profile.go` leaves out images. Turning it on also needs the app to receive them, while it is open. | M |
| More kinds of push while the app is closed: device alerts, left-behind, PC notifications | `server/iospush_msgs.go` sends questions, calls, shares and rings. | L |

## Stage 7: needs background audio

The normal build has no background mode; only `ios/project-push.yml` has `audio`. App Review asks why an app wants it.

| Item | Notes | Size |
|---|---|---|
| Record a meeting on the iPhone, send it, get the notes | The PC side is finished (`server/meet_phone.go`) and takes 16-bit WAV. Files are large, so sending must survive leaving the app. | L |
| Listen to a PC on the iPhone | Works for AirPods. | M to L |
| PC screen in picture in picture | View only: iOS has no input in that window. | M |

## Still to check on an iPhone

- Meeting recording with the iPhone locked, through a headphone change and a phone call; a long upload that is interrupted.
- Listening to a PC and the background microphone with AirPods; picture in picture over other apps, also with the screen
  lock on.
- Widgets, Control Center, the Action button and Siri from a locked and an unlocked iPhone; Face ID started from a widget.
- A live camera, pan and zoom, and playing a long clip.
- Notes edited without a PC and then on two PCs; sharing large files into a note.
- The three new push kinds, with a relay and a build signed for push.

## Known gaps

- Copied pictures and PC screenshots arrive only while Orbithread is open. A PC keeps a screenshot for 15 minutes.
- The PC checks routines for changes only while it saves, and has no conditional request. The iPhone reads them right
  before saving, so a change in that moment can still be overwritten.
- Renaming or deleting a note needs a PC, because it has no conditional rename or delete.
- The PC also puts a shared text on its own clipboard (`server/msg.go`), for Android and the iPhone alike.
- Cameras that send only H.265 show still pictures.

## Later, or only if asked for

Find on a map, control of other devices' players, answering an Android phone's call, the iPhone's photos on a PC,
Live Activities for music, battery thresholds, a Home page with looks and movable sections (tabs replaced it in PR 80).

| Item | Notes | Size |
|---|---|---|
| CRM: follow-ups, deals, people | On the PC and Android ([NOTES.md](NOTES.md) 11). On the iPhone its records are ordinary notes. | L |

Try these before promising them:

- Waking a PC with no other PC on. iOS needs Apple's multicast entitlement for a broadcast. A direct packet may not
  reach a sleeping PC.
- Showing the iPhone's screen on a PC, view only, through a ReplayKit broadcast.
- Bluetooth tags, and Bluetooth as a fallback connection (a new Bluetooth LE service on the PC).

## Not possible on iOS

- Other apps' notifications on a PC, with replies. Apple's accessory forwarding is for the EU and real accessories.
- Text message history, the phone's call history, and answering its calls from a PC.
- A PC controlling the iPhone's screen, the shared mouse on it, or its apps in PC windows.
- Controlling other apps' music on the iPhone from a PC.
- A list of every Bluetooth accessory paired to the iPhone.
- Turning Do Not Disturb on from a PC.
- A launcher.
