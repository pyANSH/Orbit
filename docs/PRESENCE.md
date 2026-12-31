# Presence: at a computer or away

Agents (MCP `reach_me`) put things on the screen of the computer the user is at and ring their phone when they're
away. This file describes how Orbithread decides. "The PC" in 1 and 2 is the computer the agent runs on, a laptop as well
as a PC; section 5 adds the user's other computers, and comes first.

## 1. Signals

- **Input.** This PC's last keyboard or mouse input (`UserIdle`).
- **Benchmark.** The user records it once with Settings → AI agents → *At my PC or away* → *Put phone next to PC*, or
  an agent records it with MCP `calibrate_presence`. The island shows "Put your phone next to your PC". The PC
  sends `presence_probe {id, pc, pcName, samples: 20}` to every paired phone. Each phone measures its Wi-Fi RSSI
  (dBm) once a second, notes its access point (BSSID, which needs location), and checks Bluetooth reach. It answers
  with `POST /api/presence/report {id, dbm[], ap, bt, btWhy, screen}`. The benchmark stored for each phone is the mean, the
  SD, the min and max, the AP and `bt`. It is saved in `presence.json` next to the config.
- **Bluetooth reach.** The phone tries an RFCOMM connect to the PC's Orbithread service (bonded PC, stored address) and
  closes it at once. A successful connect means the phone is in Bluetooth range. Windows doesn't expose RSSI for a
  classic link, so this is only a yes/no (the BLE signal below adds distance). It tries the authenticated socket, then the insecure one. `bt` is null
  when it can't be checked (no address, not paired, no Nearby devices permission, radio off); `btWhy` then says why,
  or carries the connect errors when `bt` is false. The PC logs `presence: probe <id>: Bluetooth …` for every report
  that isn't reachable, and the calibration card says "not checked (why)" or "out of reach (why)".
- **Bluetooth LE signal (Windows).** While a probe runs, the PC itself listens to BLE advertisements for the probe's
  length (`platform.BLERSSI`: WinRT `BluetoothLEAdvertisementWatcher`, passive, payloads not read) and keeps the
  median RSSI of the ones sent from the phone's Bluetooth address (`btAddr`, learnt from its RFCOMM requests). It is
  stored in the benchmark as `ble` and shown as `phone.ble` / `phone.deskBle`. Nothing is heard (and the rule below
  is skipped) when the phone doesn't advertise from its paired address: the Android app doesn't advertise yet, so
  this only works when the phone's own adverts carry its identity address, which Windows reports for LE-bonded
  devices. A phone-side beacon (advertise Orbithread's service UUID during a probe) needs Android's
  `BLUETOOTH_ADVERTISE` runtime permission and is left for a later Android change. macOS and Linux: not yet.
- **Probe.** When the PC is idle, a presence query sends `presence_probe {samples: 3}` and waits up to 10 s.
- **Inbox poll.** Every inbox long poll (≤ 25 s apart) carries `?wifi=<dBm>&ap=<bssid>&screen=0|1`. It is the
  fallback when a probe goes unanswered, and it still shows "off Wi-Fi" when there's no benchmark.

## 2. Rule (`decidePresence`)

1. Input in the last 2 min means **at the PC**.
2. Phone off Wi-Fi means **away**.
3. If there's no benchmark or no phone data, Orbithread goes by input alone: idle under 10 min means at the PC.
4. Phone on a different AP than the benchmark means **away**.
5. Bluetooth reachable at the desk but not now means **away**.
5b. The phone's BLE advertisements heard more than 12 dB weaker than at the desk mean **away** (only when both the
    benchmark and this probe heard them).
6. A signal outside mean ± max(5 dB, 3·SD) means **away**. This applies in both directions: a much stronger signal
   also means the phone isn't where it was benchmarked.
7. A signal that matches, with idle over 30 min, means **away**: the phone was probably left on the desk.
8. Otherwise the user is **at the PC**.

## 3. API

- `GET /api/x/v1/presence` (Orbithread's MCP server, docs/PROTOCOL.md 40; 12 a minute, then 429) returns `{atPC, confident, reason, idleSec, calibrated, phone?, activeComputer?}`.
  `activeComputer` is `{id, name, kind: pc|laptop|server, idleSec, here}` (section 5); `idleSec` beside it is this computer's own.
- `POST /api/x/v1/presence/calibrate` (Orbithread's MCP server, 3 a minute) and `POST /api/presence/calibrate` (local) return `{saved}`
  after up to 45 s.
- `GET /api/presence` (local) returns `{presence, desk}`.
- `POST /api/presence/report` (paired phone) answers a probe. An unknown or expired id gets 404.

## 4. MCP

- `presence` reports whether the user is at a computer, and at which one.
- `calibrate_presence` records the benchmark.
- `reach_me {message?, question?, options?, details?, reason?}` acts on presence:
  - At a computer: a question goes through `ask`; news goes to the island and a notification (section 5 says on which
    computer; the island only when it is this one).
  - Away: `call_me` rings the phone with the question, as a priority call (through Silent and Do Not Disturb). News
    is sent as a call with an OK button.
  - With Forge installed (and "Questions from AI agents" on auto), questions go through Forge's `ask`: `reach_me`
    takes no `question` and answers a tool error pointing to Forge; news works as above (docs/PROTOCOL.md 40).
- `call_me` always rings as a priority call unless the agent sends `priority: false` or the user switched "Calls
  break through" off (docs/NOTES.md 6).

## 5. The user's other computers (`server/computers.go`)

A PC, a laptop and a server count alike. The one with the most recent keyboard or mouse input is the **computer in use**.

- Each paired computer that is online is asked `GET /api/x/v1/idle` (docs/PROTOCOL.md 40), side by side, at its own address on the home
  network or in the tailnet (the guard of 61.1). They are waited for at most 1.5 s; one that doesn't answer is left out. The answers serve 5 s (30 s for the notes that agents' hooks get).
- The smallest idle time wins, this computer's included, when it is under 10 min. Otherwise no computer is in use.
- A computer that can't tell (a Linux server without a desktop, a desktop that never sets logind's IdleHint and has no
  other idle source, or one with an older Orbithread) never counts as in use; for its own agents it counts only while no
  other one is in use. While no computer is known to be in use, agents' messages for all devices also go to the ones that
  answered and can't tell.
- Another computer in use means **at a computer** (`atPC: true`, `activeComputer.here: false`), and the phone isn't asked.
  Else the rule of section 2 decides for this one.

What it changes:

| | In use: this computer | In use: another one | None |
|---|---|---|---|
| Agents' messages for all devices (`notify`, `alert`, `ask`, `report`, `reach_me`) | shown here, and the phones | shown there, and the phones; nothing here | the phones only |
| Agents' hooks: a permission question | here, 90 s | there and the phones, 10 min | the phones, 10 min |
| Agents' hooks: finished or needs you | island card here | there and the phones | the phones |

- When the computer in use doesn't take the message (gone meanwhile, unpaired there), it shows here after all. With no
  computer in use it shows here too when no phone, or no other computer, is paired: with one computer nothing changed.
- `devices: "here"` always shows here. A question shown on another computer comes as an island card with its answers, and a
  press sends the answer back (docs/PROTOCOL.md 40). A question that needs a typed answer, a tool's permission request
  and a watchdog's question are answered on a phone or on the computer that asked; so is any question on a computer
  with an older Orbithread, which shows a plain notification.
- After 10 minutes without input anywhere, a phone that section 2 finds at this desk still means this computer: for a
  minute after `presence` or `reach_me` found that, messages show here too, and `activeComputer` is this one.
- Coding mode and the away rule (docs/PROTOCOL.md 5) look at this computer only: work at another one leaves this one free
  to save power.
