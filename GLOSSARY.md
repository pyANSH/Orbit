# Orbithread

Orbithread lets you see and control your own PCs and phones from each other. This glossary covers the words used for its parts.

## Desktop dashboard

**Board**
The dashboard’s main view. Choose Customise to add, move or resize widgets or pick a layout.

**Bar**
The row of buttons above the board. Press a device or area to open it and press the same button to close it. In the tray, the areas sit along the bottom.

**Inbox**
One place for agent messages and notifications from your phone.

**Widget**
A part of the board that shows information or gives you a control, such as a battery level or a light switch.

**Automations**
Rules that run on your PC when a trigger occurs. Home devices have their own routines.

## The Island

**Island**:
The media island: a native pill near the top of the screen that shows what is playing on any of your devices, with its controls.
_Avoid_: Widget, popup

**Call island**:
A second pill, like the Island, that shows a phone call and takes priority over the Island.

**Tucked away**:
The Island's resting state while the card is closed: the notch on a display that has one, else the invisible pill.

**Notch**:
The black camera housing at the top centre of most Mac laptop displays. On a display with one, the tucked-away Island is the notch itself, and the card grows out of it in solid black.
_Avoid_: Notch style (on a display without one, say invisible pill)

**Invisible pill**:
The tucked-away Island on a display without a notch: nothing is drawn, and pointing at a notch-sized area at the top centre opens it into the same black card as the notch. Every display has either a notch or an invisible pill; the card opens on the one you point at.
_Avoid_: Hidden bar, ghost

**Bar**:
The old tucked-away Island, a thin visible strip under the menu bar. Replaced by the notch and the invisible pill.
_Avoid_: Handle, tab

**Card**:
The Island fully open: art, title, controls, progress bar and shortcuts.
_Avoid_: Expanded view, panel

**Peek**:
The card showing on its own, without being pointed at, when a track changes, then tucking away after a few seconds. It appears on the display the pointer is on.
_Avoid_: Pop-up, toast

**Wings**:
The notch widened sideways at its own height, with something on either side of it: the compact pill, a folded call or a waiting card.
_Avoid_: Ears, side indicators

**Compact pill**:
The small Island shown while something plays when the card is set to never hide: wings with the album art and a playing indicator.

**Progress bar**:
The line on the card showing how far into the track playback is.
_Avoid_: Music bar, seek bar, scrubber

**Opening**:
The Island changing from tucked away to the card, after the mouse rests on the notch, the invisible pill or the bar.
_Avoid_: Reveal, expand

**Pending press**:
A press of ⏮, ⏯ or ⏭ that the Island already shows but the device hasn't confirmed yet.
_Avoid_: Optimistic state, in-flight command, busy

## Devices

**PC**:
A computer running the Orbithread agent, Windows or macOS.
_Avoid_: Agent host, desktop, computer (when the agent is meant)

**Phone**:
A handheld device running the Orbithread phone app, Android or iPhone; the two differ only in their caps.
_Avoid_: Mobile, client, iOS device (as a separate kind)

**Accessory**:
A Bluetooth device paired with a phone or a PC, listed under the device it is connected to.
_Avoid_: Peripheral, gadget

**Caps**:
The list of things a device can do, which decides which actions others offer for it.
_Avoid_: Features, capabilities flags

## Notifications

**Do Not Disturb**:
On a PC, the one quiet state: on during quiet hours, a pause, or while a phone's own Do Not Disturb is on with Do Not Disturb sync. Phone notifications wait in Orbithread's Notifications instead of popping up.
_Avoid_: Focus, focus mode, focus session (removed in 5.1), quiet time

**Exceptions**:
What still gets through Do Not Disturb: one-time codes, the calls picked (everyone, starred contacts or no one), repeat callers, and the apps picked.
_Avoid_: Allowed during focus, allowlist

## Glass shell

**Glass shell**:
Orbithread's own glass in place of the Windows taskbar, notification centre and quick actions (Settings → Glass shell, Windows only). Its styles are A Float, B Bar and island, C Rail and sidecar and D Nothing, then the hub.
_Avoid_: Taskbar replacement, desktop mode, dock (the dock is one part)

**Dock**:
The row of pinned and running apps in style A. In B the same apps are in the left tab. *The dock's order* is the one Win+1 to 9 and 0 go by, in every style.
_Avoid_: Taskbar (that is Windows' own)

**Tabs**:
Style B's three parts, which hang from the top edge without a gap: apps at the left, the island in the middle, status at the right. Between them the windows' title bars stay visible.
_Avoid_: Bar (only in the style's name), capsules (those float, in style A)

**Notch**:
The small handle at the middle of their edge (A bottom, B top, C left; bright, in B black and flush with the edge), all that styles A, B and C show at rest unless *When you are not using it* says otherwise. The pointer on it brings the style in over the windows; a moment after the pointer has left, the style goes back to it.
_Avoid_: Bead (that is style D's, and opens the hub), island (that is B's middle tab), handle (in the settings' short texts only)

**Small form**:
Styles A, B and C at about half their size, over the windows all the time (*When you are not using it* → Small). Its buttons work, and it grows to the whole style when the pointer comes.
_Avoid_: Mini mode, compact mode, collapsed dock

**Capsule**:
A rounded piece of glass that a panel grows out of: the search capsule and the status capsule of style A.
_Avoid_: Pill (the island's small form), button

**Rail and sidecar**:
Style C's two parts: apps along the left edge, and the panel on the right with the clock, devices, music, switches and notifications.
_Avoid_: Sidebar, side panel

**Hub**:
Style D's one panel with open windows, pinned apps, switches and notifications. It can take the place of Alt+Tab.
_Avoid_: Start menu, dashboard (that is Orbithread's window)

**Overview**:
All open windows at once, with the pinned apps: the hub, over any style. Win+Tab opens it when *Use the Win key and Alt+Tab* is on.
_Avoid_: Task View (that is Windows' own), window switcher

**Quick actions**:
The panel with the switches (Wi-Fi, Bluetooth, Focus and so on), brightness and volume. Wi-Fi, Bluetooth and sound have a page of their own in it.
_Avoid_: Quick settings, control centre

**Notifications panel**:
The panel with the clock, the calendar's month and the notifications of Windows, phones and AI agents.
_Avoid_: Notification centre (that is Windows' own), action centre

**Other programs' icons**:
The small icons that programs put beside the clock of Windows' taskbar, in a panel of the shell. What only the real one can do, *Windows taskbar* in that panel does: it shows the taskbar while the pointer is on it.
_Avoid_: Tray, system tray, notification area (in what users read)

**Bead**:
The small bright handle at the bottom of the screen, all that style D shows at rest.
_Avoid_: Handle, home indicator

## AI agents

**Orbithread MCP**:
Orbithread's own MCP server (`Orbit mcp`), which AI agents on the PC start. The user allows it once and can revoke it in Settings → AI agents. It is the only program that uses Orbithread's agent API.
_Avoid_: Extension, plugin, AI agents (MCP)

**Forge**:
A separate developer app of the same user. When it is installed, agents ask their questions through Forge's `ask`; Orbithread keeps notifications, reports, notes and calls.
_Avoid_: Forge extension

**Priority call**:
An agent's call with a question that rings the phones through Silent and Do Not Disturb. Every question call is one unless the agent asks for a normal call or the user switches "Ring through Silent" off. News calls never are.
_Avoid_: Emergency call, alarm (alarm mode is the separate re-ring setting)

**News call**:
An agent's call about news, not a question (`reach_me` with only a message while the user is away). Always a normal call, at most one every 30 minutes, nothing to answer.
_Avoid_: Update call, ping

**Call pace**:
How often agents may call, all of them together: Rarely, Normal or Often (Settings → AI agents, "How often agents may call"). Each counts calls in 10 or 15 minutes, an hour and a day.
_Avoid_: Rate limit, call budget (in the UI)

**Checklist**:
A short-lived note of steps, usually made by an AI agent with the `checklist` tool, that the user follows and ticks in a full-page view. It lives in `Checklists/` with `type: checklist` in its front matter and goes to the trash after the days set in "Keep checklists for".
_Avoid_: To-do list, task list, tasks (Tasks is the database)
