# First-run setup (v4.2; two pages since 5.1)

A new install sets up the PC and pairs a phone on two pages. Nothing blocks: **Continue** is always on and **Later**
closes setup at any time (it counts as done, as before). Existing installs don't see it again (the "onboarded"
flag); Settings → About → **Run setup again** opens the same two pages. Every platform gets them (Linux and
`--demo` have no OS permissions to ask for, so page 1 is shorter there).

## 1. The two pages (dashboard, `setup/Setup.svelte`)

1. **What do you want to use Orbithread for?** — the features in seven groups (`lib/featuregroups.ts`: Everyday, Your
   phone on your PC, Screens and control, Desk tools, Notes, Voice and meetings, For developers), each a card to
   pick, with three quick picks above them: **Just the basics** (Everyday, the first run's pick), **Everything**
   and **I'm a developer** (Everyday, For developers, Quick search and Clipboard history). A card with only some
   of its features picked says which ("2 of 7"). **Continue** and **Later** apply the pick with the Features
   page's switch (`PUT /api/features`): on the first run the picked features go on and the rest off; run again
   from About, the cards start from what is on now and only what the person changes moves. A feature that sets
   up first (Voice commands, Dictation, Ask Claude, Screenshots to devices) isn't switched on here; page 2 names
   it and points to Settings → Features. When a switch fails the page says which and keeps the pick (**Skip for
   now** goes on without it). Closing the window applies nothing and setup opens again next time.
   Below the cards, **This PC**:
   - **"Is ‘<Wi-Fi name>’ your home network?"** **Yes** / **Not here** (a cable: "Is this network your home
     network?"). The `lan` row's `fix` and `no` (PROTOCOL 20.9). Answered: a quiet tick "Home network · <name>".
   - Only the OS permissions still missing, each with its button (`FirstPerms` with `missingOnly`).
   - What Orbithread fixes by itself (firewall, start with the computer, the listener) shows a line only when it failed,
     with **Fix**. Nothing else is listed; with nothing to do the card reads "This PC is ready".
   - One closed line, **Away from home (optional)**: opens the short Tailscale explanation (install it on this
     device and the others, same account) and its buttons in place. With Tailscale connected: "Away from home: on".
   - The privacy line, then **Later** and **Continue**, which stay in view at the bottom; while something under
     This PC still waits, the bar says "This PC: N to check" and scrolls to it.
   - Rows are filtered by the picked features (`ROW_FEATURES`); today every row also serves Orbithread itself, so all
     of them show.
2. **Add your phone** — the QR ("Scan it with Orbithread on your phone", where to get Orbithread) and, on a confirmed home
   network, the 16-character code grouped in fours ("Or type this code in Orbithread on your Android phone, or on another
   PC"; the iPhone scans only). When a phone pairs the QR turns into "✓ <phone> is connected", the connection check
   (`POST /api/setup/test`) runs by itself and says something only about a device that failed, with its fix. Then
   **Open Orbithread** (primary). **Back**, **Later**.

Page 1 checks again every 3 s while it waits on something and when the window comes back (from System Settings).
Without a way in yet (no confirmed home network, no Tailscale), the pairing code answers "Connect this PC to your
home Wi-Fi first." with the button that marks the current network as home, and half a line about Tailscale.

People updating answer the home question once per network from Settings → Connections (a quiet card) or the line
above Home's devices.

## 2. Setup API (local dashboard session)

| Method | Path | Body → Result |
|---|---|---|
| GET | `/api/setup` | → `{"platform":"windows"\|"darwin"\|"linux", "checks":[Check…], "away":bool, "ready":bool}` (≤ 4 s; slow parts cached 5 s) |
| POST | `/api/setup/fix/{fix}` | → `{"ok":true, "checks":[Check…]}` or `{"ok":false,"error":"…"}` |
| POST | `/api/setup/test` | `{}` → `{"results":[{id?, name, ip, kind:"pc"\|"phone", paired, ok, ms?, via?:"direct"\|"relay"\|"lan", error?}]}` (≤ 8 s, in parallel) |

`Check` = `{id, group:"tailscale"|"network"|"permissions"|"phone", title, detail, state:"ok"|"warn"|"bad"|"unknown",
optional?:bool, fix?:{id, label}, no?:{id, label}, network?, wired?}`. 5.1: the `tailscale.*` rows and
`listen.tailscale` are always optional ("Away from home"); a PC with no Tailscale and a confirmed home network is
`ready` (every required row ok but the phone).

| id | ok when | Fixes |
|---|---|---|
| `tailscale.installed` | the CLI is found (`platform.TailscaleCLI`) | `tailscale.install` → opens https://tailscale.com/download |
| `tailscale.running` | `status --json` answers, `BackendState` = `Running` | `tailscale.open` → starts the Tailscale app (Windows `tailscale-ipn.exe`, macOS `open -a Tailscale`) |
| `tailscale.login` | logged in; detail “you@example.com · tailnet name” | `tailscale.open` (`NeedsLogin`: `tailscale.login` → `tailscale login` without a console, opens the browser) |
| `tailscale.address` | this PC has a 100.x address; detail “100.101.102.103 · desk.tailnet.ts.net” | — |
| `firewall` | Windows: Orbithread's inbound rule exists and is enabled (allow TCP <port> for Orbit.exe; private + Tailscale's profile); macOS: application firewall off, or on and Orbithread not blocked | Windows `firewall.allow` → adds the rule (one UAC prompt, the same helper the home-network transport uses); macOS `firewall.open` → System Settings → Network → Firewall |
| `listen.tailscale` | Orbithread answers `GET http://<100.x>:<port>/health` from itself | `listen.restart` → re-binds the listeners |
| `lan` (required only without Tailscale) | home network transport on and listening; on a current network neither confirmed nor answered it asks “Is “<network>” your home network?”, with or without Tailscale (5.1) | `lan.on` → turns it on (`lanAuto`, `lan.enabled`); `lan.trust.<tag>` → “Yes”: trusts that network, only while the PC is still on it, and turns it on; `lan.nothome.<tag>` → “Not here”: never asked again for that network, nothing served |
| `os.<id>` | that OS permission granted | `os.<id>` → its System Settings page (existing `OpenOSPerm`) |
| `autostart` | Orbithread starts with the computer | `autostart.on` |
| `phone.paired` | at least one phone paired | — (page 2 pairs) |

## 3. Pairing a phone from the PC over Tailscale (removed in 5.0.0)

Removed in 5.0.0: the PC no longer offers pairing to a phone. **Send to my phone** on the dashboard's *Your phone*
slide, `GET`/`POST /api/pair/tailnet`, the phone's listener on TCP 17801 of its Tailscale address, its “Pair with
<PC>?” dialog and notification, and Settings → Connections → *Pairing requests from PCs* are gone. A phone pairs by
scanning the PC's QR code, or by typing the PC's address and code in Orbithread on the phone (PROTOCOL 19.2). Mixed
versions: PROTOCOL 37.

## 4. Android onboarding (two pages, HOMEFIRST)

No welcome page, no Tailscale page, no test page, no done page. Settings → About → **Run setup again** opens the same
two pages.

1. **Connect to your PC** — one helper line (“On your PC: open Orbithread, then Add a phone.”), **Scan the code on your PC**
   (the camera is asked for then) and **Type a code instead** (the 16-character code the PC shows,
   `ABCD-EFGH-JKMN-PQRS`, PROTOCOL 20.1b: the phone finds the PC on the Wi-Fi by the existing discovery broadcast and
   pairs only with the PC whose key gives the typed check; a Tailscale address with the 8-character code is still
   there under **Use a Tailscale address instead**). No Tailscale is needed: a QR or code pairs over the home network.
   Once a PC is paired the page shows **✓ Connected to <PC>** while the connection test runs by itself (two
   authenticated pings over whatever transport answers); it speaks only when that fails (“Can't reach it: …”, a hint,
   **Try again**) and otherwise moves on to page 2 by itself after about a second. **Skip for now** goes on without a
   PC; **Add another PC** scans again.
2. **Allow the basics** — only what Orbithread needs for its basics: staying connected to the PC and showing its alerts,
   and questions and calls from AI agents (`ui/Onboarding.kt`, `BasicsRows` in `ui/Permissions.kt`; the list is
   `PermFeatures.firstRun` in `:shared`):
   - **Notifications** (Android 13+ only; before that they are on unless turned off in Android's settings), one line
     saying what for;
   - **Stay connected in the background** (the battery-optimisation exemption, Android's own dialog, “Unrestricted”),
     marked **Recommended**, one line saying what for. Its Allow first shows a “Before you allow” screen (Disclosure
     `BATTERY`: nothing is read, why calls and notifications need it, where to turn it off). On Android 13+ it follows
     the Notifications prompt by itself, so both are one guided flow; “Not now” skips it;
   - each with its own **Allow** and a tick once allowed; both can be skipped. There is no **Allow all**;
   - under them one quiet line, “Orbithread asks for anything else only when you turn on a feature that needs it.”, then
     the privacy line, the same words on Android, iPhone and Mac: “Your data stays on your own devices: on your home
     Wi-Fi, over Tailscale if you add it for away from home, or over Bluetooth between them. Nothing is sent to us or
     shared with anyone else.” and one sentence naming the exceptions (the phone's location comes from Android's
     location service, Google's on phones with Google services; Android's crash reports if the user allowed them; what
     the user sends to an AI agent on their PC), with **What leaves this device** (the short list of
     docs/TRANSPARENCY.md *Android app*);
   - at the bottom, always enabled whatever was allowed: **Open Orbithread** (setup is marked done).

   The camera for the QR scan on page 1 is asked when **Scan** is tapped. Nothing else is asked during first run.

**Ask when it's turned on.** Every other permission is asked when the user turns on the feature that needs it, and
nowhere earlier (`PermFeatures.OWNERS` is the one table of which feature needs which permission; a unit test fails
when AndroidManifest.xml declares a permission no feature owns). Sensitive ones show Orbithread's prominent disclosure
first (Disclosure.kt). Where a feature can be on while its permission is missing (refused, turned on from another
device, or taken away later in Android's settings), its page says so in one line with **Allow**:

| Feature (where it's turned on) | Asks for, when turned on | Asked later, or on its page |
|---|---|---|
| Calls and texts (Features) | Phone, Answer calls, Call log, SMS in one step, after the calls and SMS disclosures; Notifications if missing | **Show names instead of numbers**, a switch on its page, asks for Contacts (without it calls and texts show numbers) |
| Phone notifications (Features) | Notifications if missing, then the notification-access page after its disclosure | — |
| Sync media (Media) | The notification-access page after its disclosure | — |
| Sync Do Not Disturb (Sync and automation) | Android's Do Not Disturb access page | — |
| Calendar (Features) | Calendar | — |
| Send new screenshots / Share photos with (Screenshots and photos) | Photos (and videos on 13+) when the first PC is picked | — |
| Left-behind alerts (Battery and left-behind) | Nearby devices and location (location's disclosure first) | Location all the time, its own later step; full-screen alerts (14+) |
| Earbuds, watch and tags (Pair a device → Add a device) | Nearby devices; a Bluetooth tag also goes through Android's companion-device chooser | Home shows a Nearby devices notice only when one is set up and the permission was taken away |
| Wi-Fi name (General) | Location, after its disclosure | — |
| Share location with my phones (Paired devices) | Location, after its disclosure | — |
| AI agents (on by default) | — | The microphone at the first **Speak**; full-screen calls (14+) and Do Not Disturb access for priority calls on its page |
| Phone mic and camera (on by default) | — | The microphone when **Use as PC microphone** starts; the camera when a PC asks and the user says yes |
| Control from your PC (Connections → Use this phone from your PC) | Android's Accessibility page, after its disclosure | — |

Turning a feature off keeps every permission it was given, and nothing already given is asked again: a phone that had
Calls and texts on keeps its contacts and Nearby devices permissions, so names keep showing.

**Settings → Permissions** lists them by what you get: **Basics** (notifications, staying connected), then a group
for each feature that is on and uses a permission (each row: what it's for, **Allowed** / **Not allowed** / **Not
asked yet**, and **Allow** or **Open Settings**), then a collapsed **Features that are off** naming what each would ask
for, with no buttons: each links to where that feature is turned on. A row opened from elsewhere (Control from your
PC's notification, Home's Nearby devices notice) shows with its button even when its feature is off.

Before → after (a new person with one PC, not counting permission prompts): 5 pages and 6 taps (Continue, Next on
the Tailscale page, Scan QR, Pair, Next on the test, Open Orbithread) → 2 pages and 3 taps (Scan, Pair, then Open Orbithread;
page 1 moves on by itself).

**Set up Orbithread on Home** (`ui/SetupBar.kt`). After first run, the first time Home opens it shows a card under the
greeting (not a dialog): **Set up Orbithread**, one shown feature at a time in the Features page's group order (the same
`Features.groups` table): icon, name, its line, **3 of 14** and a progress line. Its buttons: **Turn on** (the
Features page's switch, `rememberFeatureSetter`); **Set up** instead when turning on asks for something
(`FeatureTable.SETUP`: Calls and texts, Phone notifications, Calendar), which runs that disclosure and Android's prompt
right on Home; **Keep it** when the feature is already on; **I don’t want it** (turns it off if on); **Later** (hides
the card) and a back arrow. Each answer counts as a step and moves to the next undecided feature. After the last one:
**Finishing up Orbithread** (about a second), then **Orbithread is set up** and **Done**, which closes the card for good. At the
bottom, small: “Orbithread has no cloud. Your information stays on your devices and travels only between them — Orbithread
doesn’t send it anywhere or store it anywhere else.” Kept in the `orbit_ui` prefs: `setup_bar_decided` (the shown
features answered), `setup_bar_later`, `setup_bar_done`.

Under it Home always shows this phone's **10 of 14 features on**; a tap reopens the card at the first undecided
feature, or opens Settings → Features when every one is answered. Each PC's line on Home (Main PC, the device list)
ends with that PC's **· 20 of 24 features on**, counted from the `onFeatures` / `offFeatures` of its live `config`
event (`Features.pcCount`: a shown feature counts when the PC has any of its parts, and is on while any of them is).
A PC that hasn't sent both lists shows no count. GET /api/features answers only on the PC itself (`localOnly`), so
the phone doesn't call it.

### iPhone

Still two screens, same order as before (the permissions page first, then Home's welcome card with **Connect to your
PC**). The permissions page no longer lists Tailscale as something Orbithread needs: “What Orbithread can use” (push and the
microphone rows), “Asked when needed” (Camera; Local Network, now “to reach your PCs over your home Wi-Fi”) and
“Optional”: **Away from home** (On / Off, how to add Tailscale, **Get Tailscale**).

Then, once a PC is paired, the first time Home opens it shows **Set up Orbithread**: a card at the top of Home, not a
sheet (ios/Orbit/SetupBar.swift, the steps in ios/Orbit/Core/SetupTour.swift). It steps through every feature this
iPhone has, one at a time: the shared file's shown features with an iPhone part, in the groups' order (Files and
photos, Find my devices, Media, Notifications, Phone microphone, Screens, Orbithread Notes, Meetings, AI agents), each
with its symbol, name, line and “3 of 9”. **Turn on** flips its switch (Phone microphone also asks for the microphone
then); Notifications says **Set up** and opens its page in Settings (relay address and the notifications permission),
and counts as on when you come back with it on. **I don’t want it** turns it off; one that is already on offers
**Keep it**. **Later** hides the card; back goes to the previous feature. After the last one, “Finishing up Orbithread”,
then **Done** closes it for good (`setupTour.done` in UserDefaults; the decisions are `setupTour.decided`, Later is
`setupTour.later`). Its footer: “Orbithread has no cloud. Your information stays on your devices and travels only between
them — Orbithread doesn’t send it anywhere or store it anywhere else.” While it is closed Home shows “N of M features on”
for this iPhone under the greeting; tapping it reopens the card at the first feature not decided yet. Each paired
PC's row adds that PC's own count from the `features` on and off in its device entry (PROTOCOL 48.5); a PC that
doesn't send them shows none (GET /api/features answers only on the PC itself, so the iPhone doesn't call it).

After first run nothing asks for a permission by itself. A feature opened without its permission shows one
dismissible notice whose button opens the Permissions page at that row (Home: “Allow Nearby devices to show earbud
and watch battery.”). Asked in context, because the feature is useless without it or Android requires it then:
turning on a module (Calls & SMS, Notifications), *Show Wi-Fi name*, the calendar, screenshot and photo switches,
starting the microphone link, adding a Bluetooth device, **Scan QR** (the camera, when missing; refused: “Scanning
needs the camera. Or pair with Enter address and code.”), a PC asking for the camera, *Play on PC speakers* (Android's
screen-capture consent, every time) and picking a Bluetooth tag (Android's companion-device chooser).

## 5. Set up Orbithread on Home (dashboard, `homepage/SetupBar.svelte`)

Once setup is finished, Home shows **Set up Orbithread** at its top: a bar in the page, not a dialog. It walks every shown
feature this PC has (`shownHere`, in the groups' order, `lib/setupbar.ts barSteps`), one at a time: its icon, name,
line and "3 of 14", over a progress line. **Turn on** is the Features page's switch (`switchShown`); a feature that
sets up first says **Set up** and opens its page, and that counts as handled. A feature already on shows **On** with
**Keep it**. **I don’t want it** turns it off when it's on and moves on. A back arrow goes one step back; **Later**
puts the bar away. After the last feature, **Finishing up Orbithread** fills the line (at once with reduced motion), then
says how many features are on, and **Done** closes the bar for good. At its bottom, small: “Orbithread has no cloud. Your
information stays on your devices and travels only between them — Orbithread doesn’t send it anywhere or store it anywhere
else.”

While the bar is closed Home shows this PC's **10 of 14 features on**; clicking it opens the bar again at the first
feature not decided yet, or Settings → Features once every one is. Another PC's card (Cards and Groups looks; the
others in its screen-reader label) ends with that PC's count, from the `features` its status sends (below); a phone
doesn't send one, so its card shows none.

The PC keeps the bar's state in config, so it survives restarts and every window follows it:
`"setupBar":{"done"?:bool,"later"?:bool,"seen"?:[shown feature ids]}` (`seen`: the features already decided; at most 64,
ids of lowercase letters, digits and "-"). The page's boot JSON carries it as `"setupBar"` (absent while nothing is set), so the bar shows at Home's first paint; the
dashboard also reads `GET /api/config` and writes the whole object
with `PUT /api/config {"setupBar":{…}}` (this PC's dashboard only), never before the stored state was read. A PC set up before the bar existed shows it once too.

Other devices' counts: `GET /api/status` (and so each PC's entry in the device list and the `devices` event) carries
`"features":{"on":[ids],"off":[ids]}`, the PC's switches in the shared list's order; absent from an older PC. A count is
the shown features that PC has (any of their parts in either list), on while any of their parts is in `on`.
