# Coding mode: manual test on Windows

Coding mode changes the power plan and other programs' priorities, and can end processes, so it is tested by hand on
a real PC (PROTOCOL 53). Run it on a PC you can leave alone for a while, with Orbithread 5.2 installed and a phone paired.
Each step says what to do, then what you should see. Note any difference with the step's number.

Commands go in a normal (not admin) Windows Terminal unless a step says otherwise. Recent activity is Settings →
Coding mode → Recent activity; the raw log is `%LOCALAPPDATA%\Orbit\coding-log.jsonl`, the saved state
`%APPDATA%\Orbit\coding-state.json`.

## Before you start

1. Write down the current values:
   ```
   powercfg /getactivescheme
   powercfg /qh SCHEME_CURRENT SUB_VIDEO VIDEOIDLE
   powercfg /qh SCHEME_CURRENT SUB_PROCESSOR PERFBOOSTMODE
   powercfg /qh SCHEME_CURRENT SUB_PROCESSOR PROCTHROTTLEMAX
   powercfg /requests
   ```
   Keep the "Current AC Power Setting Index" and "Current DC Power Setting Index" of the three settings. Expected:
   `powercfg /requests` lists nothing under SYSTEM for Orbit.exe.
2. Open Task Manager → Details. Right-click a column header → Select columns → tick **Base priority** and
   **Efficiency mode** (Windows 11 22H2 and later). Start Edge or Chrome and Spotify or Discord. Expected: they show
   Normal and no efficiency mode.
3. Make sure Power saver and Keep awake are off on Home.

## Turning it on

4. Settings → Features → For developers → **Coding mode** on. Expected: Settings → Coding mode appears with 32
   settings; Home shows a "Coding mode" chip; the tray has "Coding mode" and "Coding mode for 2 hours"; the phone's PC
   page has a Coding mode chip. Nothing has changed yet (step 1's commands give the same values).
5. Settings → Coding mode → **Preview changes**. Expected: Save the current settings, Power saver "Turn on", Keep
   awake, Screen turns off after 2 min, CPU boost off, CPU at most 70 %, Efficiency mode "For msedge.exe ×n, …",
   all *planned*. Run `Orbit.exe coding dry-run` in the terminal. Expected: the same list, "nothing was changed",
   exit code 0. Step 1's values are unchanged.

## Test for 5 minutes and the restore

6. Settings → Coding mode → **Test for 5 minutes**. Expected: every step ok (or skipped with a reason), the chip
   says "Coding mode · test" (or on, until the time), `coding-state.json` exists.
7. While it runs, repeat step 1's commands. Expected: the active scheme is Power saver (or the same plan with
   the best power efficiency mode); VIDEOIDLE 0x78 (120 s); PERFBOOSTMODE 0x0; PROCTHROTTLEMAX 0x46 (70), AC and DC;
   `powercfg /requests` lists Orbit.exe under SYSTEM (not DISPLAY).
8. Task Manager → Details. Expected: the browsers, Spotify, Discord show Base priority **Low** (idle) and
   Efficiency mode **Enabled**; WindowsTerminal.exe, node.exe, Code.exe and Orbit.exe are unchanged.
9. Start another listed app (for example Slack or OneDrive) while it runs. Expected: within 30 s it is in
   efficiency mode too.
10. Leave the PC alone for 2 minutes. Expected: the screen turns off; the PC does not sleep.
11. Wait for the 5 minutes to end. Expected: Recent activity shows "The 5-minute test ended" and "Off: …" with each
    step restored. Step 1's commands give exactly the values you wrote down, `powercfg /requests` lists nothing
    for Orbithread, the apps are back to Normal and efficiency mode off, `coding-state.json` is gone.
12. Turn Power saver on on Home first, then Test for 5 minutes again and let it end. Expected: the step says
    "Already on: left on" and Power saver is still on afterwards. Same with Keep awake.

## By hand and from the command line

13. `Orbit.exe coding on --for 2m`. Expected: "Coding mode: on (manual, until …)", the steps. After 2 minutes it is
    off and restored. `Orbit.exe coding on --until 25:00` → "--until is a time like 09:00", exit code 2.
14. Tray → "Coding mode". Expected: on with no end, the item checked. Tray → "Coding mode" again: off, restored.
15. From the phone: the PC page's Coding mode chip → 30 min. Expected: the PC's chip says until when. The Quick
    Settings tile turns it off.

## Auto schedule

16. Settings → Coding mode: When it turns on **Automatic**; Cheap power hours: one window that ends 2 minutes from
    now (for example now 14:00 → 13:00–14:02); Turn on when "outside cheap hours and idle"; Idle time 1 min.
    Expected: Coding mode now says "Power is cheap now", off.
17. Don't touch the PC. Expected: about a minute after the window ends, it turns on ("On: nobody at the PC and power
    isn't cheap now"), source auto.
18. Move the mouse. Expected: within 5 s it turns off ("You're back") and restores. It comes back only after another
    minute without input.
19. Make a window that crosses midnight, starting a few minutes before now on today's day only (for example 13:58 to
    06:00 at 14:00). Expected: "Power is cheap now", and Coding mode stays off past midnight until 06:00. (A window
    belongs to the day it starts on; the unit tests cover the other days.)
20. With it on by the schedule, tap off on the chip (no time). Expected: off until the next window's start; the
    schedule doesn't turn it on again before then.

## Crash recovery

21. Turn it on with no end (tray). In Task Manager, end Orbit.exe (End task). Expected: the PC stays in power saver,
    `coding-state.json` stays, `powercfg /requests` no longer lists Orbithread.
22. Start Orbithread again. Expected: Recent activity "Still on after a restart", keep awake on again
    (`powercfg /requests`), new listed apps throttled.
23. Run Test for 5 minutes, end Orbit.exe in Task Manager, wait 6 minutes, start Orbithread. Expected: "Restored after a
    restart"; step 1's values exactly, apps back to normal.
24. Turn it on, quit Orbithread from the tray. Expected: everything restored at once. Start Orbithread: it is on again (no end
    was set), applied again.

## Watchdog

For these steps set, in Settings → Coding mode: CPU limit 5 % (one busy core on a PC with 16 threads is about 6 %),
"When a program is a hog" 1 minute, Watch only when I'm away **off**, Tell me on island and phones. Put them back
after.

25. In Windows Terminal: `node -e "for(;;){}"`. Expected: within about 2 minutes Home's power hogs list shows
    node.exe with its CPU, about how many watts (CPU % × 65), parent WindowsTerminal or the shell, orphaned no,
    protected. The island shows "node.exe is using a lot of power" with Throttle · Kill · Ignore, and the phone a
    question from "Orbithread watchdog".
26. Tap **Throttle**. Expected: node.exe shows Efficiency mode Enabled in Task Manager; the log says so.
27. Tap Kill on Home (hold). Expected: node.exe ends; a card "Killed node.exe … Saved about … W" with Restart it;
    a note in Notes → Agents/Reports. On the phone: Kill asks again ("Kill node.exe?"); only the second answer ends
    it.
28. **Restart it**. Expected: node starts again in a new console window, in the same folder.
29. Make an orphan: in PowerShell run
    `Start-Process node -ArgumentList '-e','for(;;){}' -WindowStyle Minimized`, then close that PowerShell window.
    Expected: after the next sample node.exe shows orphaned **yes** and its old parent's pid; Task Manager shows it
    still running.
30. If a program with its own window shows in the hogs list (a game, a video export), bring it to the front.
    Expected: its row says "the app in front"; type into it and switch away: "typed into in the last 30 min". Neither
    is ever auto-killed; Kill by hand still works.

## Auto-kill

Set: When it turns on Automatic, a cheap window that isn't now, Turn on when "Idle only", Idle 1 min, Auto-kill
on, When auto-kill runs: only in automatic mode, Watch only when I'm away **off** and auto-kill's away rule off (so
you can watch from the phone without being at the PC), throttle first 1 min, countdown 60 s, grace 15 s, closes per
hour 3, Close programs left behind on.

31. Make an orphaned node as in step 29 and walk away (don't touch the PC). Expected, in order on the phone and
    island: Coding mode turns on by itself; node.exe put in efficiency mode ("throttle" in the log); after 1 minute a
    countdown "Killing node.exe" with Kill now · Keep · Always keep; at 0 it ends (politely, forced after 15 s if
    needed); the report with Restart it; a note in Agents/Reports.
32. Again, and answer **Keep** on the phone during the countdown. Expected: the countdown ends, node.exe runs on,
    "kept".
33. Again, and move the mouse during the countdown. Expected: Coding mode turns off (you're back), the countdown is
    cancelled and becomes a normal card; nothing is ended.
34. Again, with a node.exe started from a terminal that is still open (not orphaned). Expected: no countdown, only
    the normal card: protected and its parent runs.
35. Kill limits: set closes per hour to 1, make two orphaned node processes. Expected: the first is ended; the second
    gets a card "Not killed by itself: 1 kills in the last hour already" and is not ended. With two due in the same
    minute, the second waits ("less than a minute ago").
36. Turn Auto-kill off. Make an orphan. Expected: only the normal card; nothing is ended without your tap.
37. Never-kill: try Kill on explorer.exe or svchost.exe from the dashboard list if they show. Expected: refused
    ("part of Windows"): their rows have no Kill button, and
    `POST /api/coding/hogs/<pid>/kill` with `{"confirm":true}` answers 409.

## AI agents (Claude Code with Orbithread's MCP server)

38. Ask Claude Code: "use power_hogs". Expected: a list of the busiest processes with CPU, GPU, watts, parent,
    orphaned.
39. "Pause Coding mode for 2 minutes for a full build" (`coding_mode` pause). Expected: Coding mode off; the island
    "Claude Code paused Coding mode for 2 min: full build"; the chip says paused; after 2 minutes the schedule takes
    over again. Turn off Agents can turn it off for builds: the tool answers that agents may not pause it.
40. Have Claude Code start `node -e "for(;;){}"` with its own Bash tool in the background, then call
    `kill_process` on that pid. Expected: ended at once, no question; the log says "it started".
41. Start `node -e "for(;;){}"` yourself in another terminal and ask Claude Code to `kill_process` it. Expected: a
    question "Claude Code wants to end node.exe (pid …)" with Kill · Don't kill on the island and phone; Don't kill
    → the tool says so and node runs on; Kill → ended.
42. Ask it to `kill_process` the pid of explorer.exe. Expected: "Refused: explorer.exe is part of Windows: no agent
    may end it."

## Admin rights (only on a PC where the CPU steps fail with "needs admin")

43. If step 6 showed CPU boost and CPU maximum as failed "Windows needs admin rights", turn Coding mode on. Expected:
    the island asks "Windows needs admin rights to cap the CPU on this PC. Allow once?". **Allow once** → one UAC
    prompt naming Orbithread; after yes, step 7's two values are set; turning it off restores them (another UAC prompt
    only if the restore is refused too).
44. Lock the PC (Win+L) while auto mode turns Coding mode on. Expected: no UAC prompt appears by itself; the card
    waits (up to 30 minutes) and needs your click after unlocking. If it expired, it asks again the next time Coding
    mode turns on.
45. Answer **No** instead. Expected: the two settings are skipped from then on ("No admin rights …" in the log);
    Reset to defaults asks again.
46. `Orbit.exe coding-admin 123 abc 1 1` in a terminal. Expected: exit code 1, nothing written.

## Mac

47. On a Mac with Orbithread 5.2: turn the feature on, Test for 5 minutes. Expected: keep awake ok
    (`pmset -g assertions` lists `caffeinate` PreventSystemSleep), Screen turns off after 2 min without input ok;
    power saver, CPU boost, CPU maximum and efficiency mode "Windows only". After 2 minutes without input the display
    sleeps. When it ends, the assertion is gone. Home has no power hogs list.

## Measuring with the plug

48. With the power meter set up (or a plug with its own app): leave the PC alone with agents running and Coding mode
    **off** for 30 minutes and note the average watts; then **on** (by hand, no end) for 30 minutes, same agents.
    Expected: on is clearly lower; the goal is 60–120 W idle for an agents-only PC (it was 368 W). Note both numbers
    and the kWh for a day with auto mode.
