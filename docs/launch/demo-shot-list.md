# Demo video: shot list (70 s)

One story: an agent needs a decision twice, once while you're at the desk and once after you walk away. Then a short
look at the device side. Screen recordings at 1080p or higher, one handheld phone shot. Captions instead of a voice
over; keep each caption on screen for at least 2 seconds.

Before recording:

- Record the presence benchmark (Settings → AI agents → At my PC or away → Put phone next to PC) with the phone where it
  will sit in shot 2, so the at-desk and away decisions are real.
- Agent calls ring through Silent and DND by default; still turn quiet hours and gaming mode off for the shoot, and
  space the two agent questions out (at most 2 calls in 10 minutes).
- On a PC with Forge installed, set *Questions from AI agents* to *Always Orbithread* so the questions come through
  Orbithread.
- Hide real names: tailnet machine names, phone numbers, notification contents. `Orbithread --demo` serves a fake
  tailnet for the device shots (7 and 8); the agent shots need the real app.
- Use a throwaway repository for the agent session. Keep the question short (one line); context goes in `details`.

| # | Time | Shot | Caption |
|---|---|---|---|
| 1 | 0:00–0:05 | Desktop, Claude Code working in a terminal, the Orbithread island idle at the top of the screen | Your agents know where you are. |
| 2 | 0:05–0:15 | The agent hits a decision and calls `reach_me` (visible in the terminal). The island opens with "Run the migration now or after the deploy?" and two answers. Click "After the deploy". The terminal continues | At your desk: a card on the island. |
| 3 | 0:15–0:21 | Settings → AI agents → At my PC or away: the phone's benchmark (signal, access point, Bluetooth) | Away is measured from your phone's Wi-Fi and Bluetooth, not screen lock. |
| 4 | 0:21–0:25 | Handheld: pick up the phone, walk out of the room | |
| 5 | 0:25–0:38 | Phone in hand in another room: it rings, full-screen call with the agent's question and its answers. Tap one | Away: your phone rings with the question. |
| 6 | 0:38–0:45 | Back on the PC screen: the terminal has the answer and carries on; the Agent inbox shows the question as answered on the phone | Answer from any device. |
| 7 | 0:45–0:53 | Settings → AI agents: Orbithread MCP connected, quiet hours 22:00–07:00, gaming mode, a muted agent, "Priority calls get through quiet time" | You set when they may reach you. |
| 8 | 0:53–1:03 | Dashboard home: PCs, phone, earbuds with batteries. Lock a PC from the phone, wake another with Wake-on-LAN. A left-behind card for the earbuds | Every device you own on one screen. |
| 9 | 1:03–1:07 | Orbithread Notes: the agent's report in `Agents/Reports`, open on the phone | Agents keep notes and reports in your vault. |
| 10 | 1:07–1:10 | End card: `github.com/pyANSH/Orbit` | GPL-3.0-or-later · over your own Tailscale · no account. Android calls; iPhone app experimental. |

Cut list if it runs long: drop shot 9 first, then shorten shot 7 to 4 seconds.
