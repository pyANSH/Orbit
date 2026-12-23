# 2026-12-23: Orbit test session: home page, settings menu and permissions clean-up

Source: Orbithread test session recorded 2026-12-23 07:17 (routine "Fix what testing found").
The session's screenshots captured another window (T3 Code), not Orbit, so on-screen details
come from the transcript only.

## User stories

### S1: Clear home page
As an Orbit user, I want a home page that shows only what I need, so that I can find things without much scrolling.

Acceptance criteria:
- The item about "when a program finishes" is gone.
- Quick start, "what's new" and what Orbit can do disappear after a while.
- The "18 of 18 features on" count is hidden once all features are enabled.
- Other devices without Orbit are not listed.
- The page has one scroll bar and uses its full width.
- The online device count appears once, not at the top.

### S2: Short settings menu
As an Orbit user, I want the settings sidebar to list only sections with their own options, so that the menu stays small and nothing is repeated.

Acceptance criteria:
- Features that are only an on/off choice appear in the Features tab with a toggle, no arrow and no inner page.
- A feature keeps its own page only if it has additional options or information.
- Files and photos stays in the sidebar.
- Clipboard history, the music screen and control screen are removed.

### S3: Predictable permissions
As an Orbit user, I want to grant permissions once and see what each level allows, so that I am not asked again or left guessing.

Acceptance criteria:
- A permission enabled on the phone does not need a second one on the PC.
- One permission level allows everything without asking.
- A button that lacks its permission is disabled, and a tooltip gives the reason and the fix.

### S4: Pause Orbit
As an Orbit user, I want the pause control in a better place with a permanent option, so that I can stop Orbit for as long as I choose.

Acceptance criteria:
- Pause Orbit is moved from its current place.
- Orbit can be paused permanently.

### S5: PC power that follows my situation
As a remote user of my PC, I want it to stay awake while I am away and follow battery saver, so that I can always reach it and power settings agree.

Acceptance criteria:
- The PC never sleeps or shuts down on its own while the user is away.
- Cooling and power mode and the system battery saver turn on together, whichever is enabled first.

### S6: Protected devices
As an owner of connected devices, I want to mark devices as protected, so that nobody turns them off by accident.

Acceptance criteria:
- Every device has a protected mode option.
- Turning off a protected device shows a warning and does not simply go through.
- This applies from both PC and mobile.

### S7: Natural issue marking
As a tester, I want Orbit to recognise more ways of reporting a problem, so that I do not have to say "issue" each time.

Acceptance criteria:
- Several words and phrases mark an issue.
- Orbit can judge from what is said that a problem is being reported.

## Issues

| # | Title | Severity | Story | Expected |
|---|-------|----------|-------|----------|
| 1 | Remove the "when a program finishes" item | minor | S1 | The item is not there. |
| 2 | Move Pause Orbit and add a permanent pause | minor | S4 | The control is in a new place and offers a permanent pause. |
| 3 | Hide the "18 of 18 features on" count when everything is enabled | polish | S1 | The count shows only while some features are off. |
| 4 | Hide other devices without Orbit | minor | S1 | Devices without Orbit are hidden. |
| 5 | Remove clipboard history and the clipboard sidebar entry | minor | S2 | No clipboard history and no sidebar entry; clipboard is a toggle in Features. |
| 6 | Show Find my device only in Features | minor | S2 | One toggle in Features, no arrow or inner page. |
| 7 | Permission needed on both phone and PC; sync code should be on and hidden | major | S3 | The phone's permission is enough. Sync code is on by default and not shown. |
| 8 | The PC must not sleep or shut down while the user is away | major | S5 | The PC stays on until the user puts it to sleep or shuts it down remotely. |
| 9 | "Full" permission level still asks for most things | major | S3 | Full allows everything, or a level above it does. |
| 10 | Two scroll bars on the home page | minor | S1 | One scroll bar. |
| 11 | Home page layout is cluttered on one side and empty on the other | major | S1 | Information is spread across the page, little scrolling. |
| 12 | "3 of 4 online" is shown twice | polish | S1 | The count appears once, not at the top. |
| 13 | Quick start, "what's new" and what Orbit can do stay on screen | minor | S1 | These sections go away after a short introduction. |
| 14 | Settings sidebar is too long and repeats Features | minor | S2 | Simple features appear only in Features, as toggles. |
| 15 | Remove the music screen | minor | S2 | The feature is gone. |
| 16 | Keep cooling and power in sync with battery saver | minor | S5 | Turning on either one turns on the other. |
| 17 | Add a protected mode for devices | major | S6 | Every device can be protected; turning off a protected one warns on PC and mobile. |
| 18 | Only the word "issue" marks a problem | major | S7 | Orbit marks problems described in other words. |
| 19 | Remove control screen and its code | minor | S2 | The option and its code are removed. |
| 20 | Buttons without their permission should be disabled and explained | minor | S3 | Disabled button, tooltip with the reason and how to enable it. |

Each issue's outcome (fixed, skipped or needs a person) is recorded in the pull request.
