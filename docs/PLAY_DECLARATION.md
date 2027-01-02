# Google Play permissions declaration (draft)

*Last updated: 18 December 2026*

> **DRAFT for the maintainer to review before submitting.** Written from the code on this branch
> (`android/app/src/main/AndroidManifest.xml`, `android/app/src/play/AndroidManifest.xml`,
> `android/app/src/main/java/dev/orbit/app/ui/Disclosure.kt`). Check every answer against the current Play Console
> forms and policies before pasting it in; Google changes the wording and the exception lists. Nothing here has been
> submitted or approved.

This covers the `play` flavor (`./build.sh android-play`, `:app:bundlePlayRelease`), application id `dev.orbit`.
The app never installs other APKs or updates itself: it doesn't declare `REQUEST_INSTALL_PACKAGES`, and the Play
build's `android/app/src/play/AndroidManifest.xml` removes it in case a library ever adds it. It never declares
`READ_LOGS`, `QUERY_ALL_PACKAGES` or `BLUETOOTH_SCAN`. It declares one Accessibility service, "Control from your PC"
(below), which is not an accessibility tool. It declares `SYSTEM_ALERT_WINDOW` only to draw a mouse pointer while the
user's own PC shares its mouse with the phone over adb (below); the app never asks for it.

## App description for reviewers

Orbithread is a companion app for the user's own computers. The user installs the Orbithread desktop app on their Windows,
macOS or Linux PCs and pairs this phone with each PC (QR code or one-time code). The phone and the PCs then talk
directly to each other over the user's own Tailscale network or home Wi-Fi; there is no Orbithread server, and no data is
sent to the developer or any third party. On the PC the user sees the phone's battery, notifications, texts and
calls, and can reply to texts, answer or decline calls, send files and links, and ring the phone. From the phone the
user can lock, sleep, wake and control their PCs.

Every permission is optional (pairing and the device list need none). First run asks only for the basics:
notifications (Android 13+) and the battery-optimisation exemption, each with its own **Allow**, both skippable; the
camera for the pairing QR code is asked when the user taps Scan. Every other permission is asked only when the user
turns on the feature that needs it (turning on Calls & SMS asks for phone, answer, call log and SMS together; contact
names are a separate switch on that page that asks for contacts), and Settings → Permissions lists them by feature,
with no buttons for features that are off. A sensitive one (SMS, call log, phone, contacts, location, background
location, notification access, Control from your PC) is asked for only after an in-app prominent disclosure ("Before
you allow": what Orbithread accesses, where it goes, why, and how to turn it off), followed by Android's own prompt or
settings page; "Not now" there skips it.

Test instructions for review: the features need a paired PC. Provide a review build of the desktop agent and a test
Tailscale account, or a demo video (see "Open items").

## SMS and Call Log permissions

**Permissions:** `READ_SMS`, `RECEIVE_SMS`, `SEND_SMS`, `READ_CALL_LOG`.
(Related, not restricted by this policy: `READ_PHONE_STATE`, `CALL_PHONE`, `ANSWER_PHONE_CALLS`, `READ_CONTACTS`.)

**Core functionality / permitted exception (select):**
- *Cross-device synchronization or transfer of SMS or calls*: the user reads, is notified about and replies to their
  texts, and sees, answers, declines and places their phone calls, on their own paired computers.
- *Connected device companion app*: Orbithread is the phone-side companion of the Orbithread desktop app on the user's own
  PCs; pairing is per device and confirmed on both sides.

**Declaration text (draft):**

> Orbithread syncs the user's SMS and calls with the user's own computers, which run the Orbithread desktop app and are paired
> with this phone. With the optional "Calls & SMS" feature on:
>
> - READ_SMS: shows the user's SMS conversations on their paired PCs so they can read and reply there. One-time
>   codes are hidden unless the user allows them.
> - RECEIVE_SMS: shows a new text on the user's PCs when it arrives.
> - SEND_SMS: sends the reply the user typed on their own PC. Every text is confirmed on the phone first, unless
>   the user chose "Always allow" for that PC on the phone (one setting per PC, off by default).
> - READ_CALL_LOG: Android provides the ringing caller's number only with this permission; Orbithread uses it to show who
>   is calling on the user's PCs, and lists recent calls there when the user opens Calls on a PC.
>
> Each paired PC reads the SMS conversations, contacts and call log only if the user allows it for that PC on the
> phone (asked while pairing, off by default).
>
> The data goes only to the user's own paired devices, directly over the user's Tailscale network or home network
> (encrypted). Orbithread has no servers; nothing is sent to the developer or third parties, and nothing is used for ads.
> The feature is off by default; it is turned on in Settings → Calls & SMS after an in-app disclosure, and turned
> off there ("Share calls & SMS with my devices") or in Android's settings.

In-app disclosure shown before the prompt (`Disclosure.kt`, SMS and CALLS):

- SMS: "Your text messages: Orbithread reads your SMS conversations, is told when a new SMS arrives, and sends the texts
  you write on your PCs (a text asked for from anywhere but that PC's own screen is confirmed here first)." Why:
  "Lets you read, get notified about and reply to your texts from your PCs: cross-device SMS sync."
- Calls: "Your phone's call state (ringing, in a call), the caller's number from the call log, recent calls, your
  contacts' names and numbers, and the ability to answer, decline, end and place calls." Why: "Shows who's calling on
  your PCs with the caller's name, lets you answer, decline or hang up from a PC, place a call from a PC ("call
  mom"), and lists recent calls there."
- Both: "Where it goes: Only to your own paired devices (your PCs and phones), directly over Tailscale or your home
  network. Orbithread has no servers: nothing is sent to the developer or to any third party, and it isn't used for ads."

**Video:** record pairing a PC, turning on Calls & SMS (disclosure → Android prompt), an incoming text and call
showing on the PC, a reply sent from the PC, and the off switch.

## Location (including background location)

**Permissions:** `ACCESS_COARSE_LOCATION`, `ACCESS_FINE_LOCATION`, `ACCESS_BACKGROUND_LOCATION` (asked separately,
after foreground location).

**Declaration text (draft):**

> Foreground location: shows the name of the Wi-Fi network the phone is on (Android treats it as location) on the
> user's own PCs, and puts the phone's last known position on the Find page of the user's PCs (and, only if the
> user turns on sharing, on their other phones). While the user has Find my devices open, it compares the phone's
> position with where their other devices were last seen, to show how far away each is and which way; that
> position stays on the phone.
>
> Background location: left-behind alerts and Find. When the user's earbuds, watch or Bluetooth tag disconnect while
> Orbithread is closed, Orbithread records where, so the user can see where they last had it, and warns them if they walk
> away without it. This happens when the accessory disconnects, with the app in the background, so it needs "Allow
> all the time". The position is shown only on the user's own paired devices; there is no server.

In-app disclosure (`BACKGROUND_LOCATION`): "Orbithread collects location data to enable left-behind alerts and Find
(where this phone and your accessories were last seen) even when the app is closed or not in use: when an accessory
disconnects, Orbithread notes where, and warns you if you walk away without it."

**Video:** the disclosure, the foreground prompt, the separate "Allow all the time" step, then a left-behind alert
after an accessory disconnects.

## Foreground service types

| Service | Type | Permission | Declaration text (draft) |
|---|---|---|---|
| `service.OrbitService` | `specialUse` | `FOREGROUND_SERVICE_SPECIAL_USE` | Keeps one connection to the user's own PC (over Tailscale or the home network) while "Run in background" is on, so find-my-phone rings, and links, files and clipboard the user sends from their other devices, arrive while the app is closed; with the Calls module on, reports call state to the user's PCs. No other type fits a persistent connection to the user's own computer. The ongoing notification says what it does; the user can turn it off in Settings. |
| `medialink.MicLinkService` | `microphone` | `FOREGROUND_SERVICE_MICROPHONE`, `RECORD_AUDIO` | "Use as PC microphone": streams the phone's microphone to one paired PC while the user has started it; a notification with Stop shows the whole time. |
| `agent.LiveCallService` | `microphone` | `FOREGROUND_SERVICE_MICROPHONE`, `RECORD_AUDIO` | "Live call": a voice call between the user and an AI agent on their own paired PC. Started only from the visible call screen after the user taps Answer or Talk, so the conversation can go on with the screen off; an ongoing call notification with Hang up and Mute shows the whole time. It stops when the call ends or goes on as text, and always when the phone is set to Silent, Vibrate or Do Not Disturb. What the user says is written down on the phone, or by that PC when the phone can't; no sound is stored. |
| `medialink.ListenLinkService` | `mediaPlayback` | `FOREGROUND_SERVICE_MEDIA_PLAYBACK` | "Play on this phone": plays a paired PC's audio on the phone (and its earphones) until the user stops it. |
| `medialink.SpeakersLinkService` | `mediaProjection` | `FOREGROUND_SERVICE_MEDIA_PROJECTION` | "Play on <PC> speakers": with Android's screen-capture consent, captures the audio this phone plays (AudioPlaybackCapture) and plays it on a paired PC. Only audio; the screen is not shared. |
| `control.ControlCaptureService` | `mediaProjection` | `FOREGROUND_SERVICE_MEDIA_PROJECTION` | Phone screen without adb: when the user opens this phone's screen in Orbithread on their own paired PC and chose "Orbithread app" there, Android's screen-capture prompt asks on the phone (every time on Android 14+); after Start, the screen is encoded as H.264 and sent only to that PC until the viewer closes, the user taps Stop in the ongoing "<PC> is controlling this phone" notification, or stops the casting. Nothing is stored. |
| `medialink.CameraLinkService` | `camera` | `FOREGROUND_SERVICE_CAMERA`, `CAMERA` | Shows the phone's camera in a paired PC's dashboard, only after the user allows that PC's request on the phone; notification with Stop. |

**Video:** one per type: start the feature, show the notification, stop it.

The manifest's `PROPERTY_SPECIAL_USE_FGS_SUBTYPE` text for `OrbitService` already says that one phone never controls
another; paste it as it is.

## Notification access (NotificationListenerService)

No separate Play declaration form, but it falls under the User Data policy and needs the prominent disclosure.

> Shows this phone's notifications on the user's own PCs and lets the user dismiss them there; shows and controls
> what's playing in media apps; pauses media during calls. Only apps the user hasn't excluded are sent; ongoing,
> system and Tailscale notifications are skipped. Turned on by the user in Android's Notification access page after
> the in-app disclosure; off in Settings → Modules → Notifications.

In-app disclosure: "The notifications that appear on this phone (app name, title and text) and what's playing in
media apps."

### Orbithread Launcher's notification and usage access (a separate app, `dev.orbit.launcher`)

Orbithread Launcher is a second app with its own listing, if it goes to Play. Its declaration for these special accesses:

| Access | Why | Notes |
|---|---|---|
| Notification access (`NotificationListenerService`, `.apps.NotesListener`) | "Use notifications for suggestions": an app with a notification waiting moves up among the launcher's six suggested apps and its icon gets a dot | Off by default. The user turns the switch on in Launcher settings, which opens Android's notification access page. The launcher reads the posting package, the post time, and whether a notification is ongoing or silent; never a title, text, person, picture or action. Kept in memory only, one count and time per app; nothing is stored. The app has no `INTERNET` permission, so nothing can leave the device. On Android 12 and later it declares `disabled_filter_types` "ongoing\|silent", so those are not delivered to it at all. With the switch off the service unbinds itself. `LauncherManifestTest` fails if the listener's code starts to read content or write to storage |
| Usage access (`PACKAGE_USAGE_STATS`) | Routines, "Learn from all app use": apps opened outside the launcher (from a notification, another app) also count towards the apps home suggests for a moment (study, work, on the move…) | Off by default. The user turns the switch on in Routines settings (or the last setup page), which opens Android's usage access page; the launcher never asks at runtime. Read only while the launcher comes on screen, off the main thread, with `UsageStatsManager.queryEvents` since the last read: which app came to the front, and when. Folded into counts per app and hour on the device, 60 days at most, in the app's own storage, excluded from backup. Switch off or access taken back: nothing is read. The app has no `INTERNET` permission, so nothing can leave the device. Usage access is a core part of the suggestion feature and is not used for anything else |
| `ACCESS_NETWORK_STATE` | Routines: "Use this Wi-Fi as Home / Work / Study place" | Normal permission, no prompt. Read only while the launcher is on screen: how the Wi-Fi network is set up (gateway, address range, DHCP server, search domains, DNS servers), kept only as a salted SHA-256 hash. No Wi-Fi name, no location permission, nothing sent anywhere |

## Accessibility service ("Control from your PC", `control.ControlService`)

Play's Accessibility API policy: an app that isn't an accessibility tool (`isAccessibilityTool="false"`) may use the
API only for a core feature, must say so in the store listing, must show the prominent disclosure and get consent
before the user turns it on, and must fill in the Accessibility declaration in the Play Console with a short video.

> Lets the user's own PC, paired with Orbithread, use this phone with its mouse and keyboard without adb (Wireless
> debugging): Orbithread draws the PC's mouse pointer, performs taps, drags, scrolls and Back / Home / Recents where the
> user clicks on the PC (dispatchGesture, performGlobalAction), and types, copies and pastes in the focused text field
> (Android 13+ through the service's input method, older versions by editing that field). It acts only on input from
> a control stream the phone itself opened to a PC it is paired with, shows an ongoing "<PC> is controlling this
> phone" notification with Stop while it does, and does nothing while Orbithread is turned off. The only screen content it
> reads is the focused editable field and its selection, when the user types, pastes or copies there; no event is
> read, nothing is logged or stored, and nothing goes anywhere but that PC. Turned on by the user in Android's
> Accessibility settings after the in-app disclosure; Orbithread never turns it on itself.

In-app disclosure (`Disclosure.CONTROL`, shown before Android's Accessibility settings open): "Only the text field
you're typing in, and only when your PC types, pastes or copies there: its text and what's selected. Nothing else on
the screen is read, and nothing is recorded or logged." with the why: "Orbithread uses Android's Accessibility service so a
PC you paired can use this phone with its mouse and keyboard …".

**Video:** turn the service on through Orbithread's disclosure, move the PC's mouse onto the phone, click, scroll, type,
copy and paste, show the notification and its Stop, turn the service off.

## Full-screen intent (`USE_FULL_SCREEN_INTENT`)

Android 14+ grants it by default only to calling and alarm apps; Play asks for a declaration.

> Used for (1) a call ringing on the user's other phone, shown with Notification.CallStyle so it can be answered or
> declined; (2) find-my-phone ringing; (3) a full-screen confirmation when one of the user's PCs asks this phone to
> place a call or send an SMS. All are time-sensitive and started by the user from their own devices.

Maintainer: confirm Orbithread qualifies; otherwise the app must fall back to heads-up notifications when the
permission is denied (check `NotificationManager.canUseFullScreenIntent()` handling).

## Other permissions worth a note

| Permission | Use | Note |
|---|---|---|
| `READ_CONTACTS` | Caller names on the PC, and "call mom" from the PC's search | Part of Calls & SMS, asked only when its "Show names instead of numbers" switch is turned on (without it calls and texts show numbers); same disclosure |
| `READ_PHONE_STATE`, `CALL_PHONE`, `ANSWER_PHONE_CALLS` | Show, answer, decline, hang up and place calls from the user's PCs; a call placed from anywhere but that PC's own screen asks on the phone first | Same disclosure |
| `READ_CALENDAR` | Opt-in "Show my calendar on my PCs": the next 24 h of events | Asked when that switch is turned on or on the Permissions page; declare in Data safety |
| `READ_MEDIA_IMAGES` | Opt-in "Send new screenshots to <PC>" and "Share photos with <PC>" (both off by default) | Data safety: photos (screenshots; with "Share photos with", the photos the user browses from their own paired PC) |
| `READ_MEDIA_VIDEO` (Android 13+) | Opt-in "Share photos with <PC>" (off by default): the user's own paired PC shows the phone's videos next to its photos, plays or saves one when the user asks there. Core to the feature (a gallery of the phone on the user's PC); the photo picker can't serve it, since the user browses from the PC, not the phone | Data safety: videos (sent only to the user's own paired PCs over their Tailscale network, never to a server) |
| `RECORD_AUDIO`, `CAMERA` | Microphone and camera links above. The microphone also records a spoken answer to an AI agent's question: only while Orbithread is on screen and after the user taps Speak (asked for at that first tap, after Orbithread says what it is for), at most 60 s (on an agent's call, plus up to 6 s in which a spoken "yes, send" sends that answer; the screen shows that it listens), kept in memory and sent only to the user's own PC that asked, which writes it down and sends back the text; when that PC can't, Android's on-device recognizer (`SpeechRecognizer.createOnDeviceSpeechRecognizer`, never a cloud recognizer) writes it down on the phone. The user sees the text before anything is sent. In a live call with an agent that the user answered by voice, the microphone stays on until they hang up, mute it or go on in text (`agent.LiveCallService` above; the screen says so before Android asks for the permission). There each sentence is sent at a pause, without a tap, as text to that PC; the sound goes only to that PC, and only when the phone has no on-device recognizer. Nothing said approves an agent's permission request | Data safety: audio, camera, not stored |
| `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` | Settings → "Unrestricted battery", so find-my-phone and sends arrive while the phone sleeps | Restricted by Play policy: confirm the use case is acceptable or open the system battery settings page instead of the direct request |
| `ACCESS_NOTIFICATION_POLICY` | Do Not Disturb set from the user's own PC (PC-only since phone-to-phone control was removed) | Normal permission; the user allows it in Android's Do Not Disturb access page |
| `REQUEST_COMPANION_RUN_IN_BACKGROUND`, `REQUEST_OBSERVE_COMPANION_DEVICE_PRESENCE` | Bluetooth tags picked in the system's Companion Device dialog (left-behind, last seen); Orbithread never scans | |
| `BLUETOOTH_CONNECT` | Battery of connected earbuds, ringing a tag, a "within Bluetooth range" check for a paired PC, and the Bluetooth link to a paired PC (RFCOMM: calls, texts, notifications and clipboard when there is no network) | Asked when the user adds a Bluetooth device or tag, or turns on left-behind alerts; not part of Calls & SMS. The Bluetooth link carries the same data as the Wi-Fi link, only to bonded, paired devices |
| `SYSTEM_ALERT_WINDOW` | Shared mouse and keyboard: while the user's own PC's mouse is on the phone, a small mouse pointer is drawn where it is (Android draws none for it); never focusable or touchable, gone when the mouse leaves | Never requested in the app: the user's PC grants it over adb (Wireless debugging, which the user turned on and paired) with `appops set`. Nothing is read through it |
| `dev.orbit.permission.DECK` (Orbithread's own, `signature`) | Guards the provider Orbithread Launcher reads its deck from (shortcuts, what is playing, Home, agents' questions). Android grants it only to an app signed with Orbithread's key, and the provider checks the caller's signature again | Not a platform permission and never asked for; no other app can hold it. Orbithread Launcher is a separate app with its own listing, if it goes to Play |
| `MODIFY_AUDIO_SETTINGS` | An agent's call read aloud, and the voice of a live call, on the earpiece, a headset or the speaker after the user answered it | Normal, never asked for |
| `RECEIVE_BOOT_COMPLETED`, `WAKE_LOCK`, `VIBRATE`, `POST_NOTIFICATIONS` | Restart the background connection; ring with the screen off (≤ 30 s); notifications | Normal |

## Data safety form (notes for the maintainer)

- Data types handled: SMS, call log, contacts, approximate and precise location, notification content (app
  activity / messages), audio, camera, photos and videos (screenshots, and "Share photos with <PC>"; both opt-in),
  calendar (opt-in), device identifiers needed for pairing. Also: files and documents (files the user sends),
  clipboard text and Orbithread Notes (other user-generated content; the phone keeps an offline copy of the notes), the
  screen as video and the focused text field (Control from your PC), what's playing in media apps, the Wi-Fi name,
  the phone's addresses, battery and the names and batteries of its Bluetooth accessories (device or other IDs), and,
  only for a PC that controls the phone over Wireless debugging, the names of installed apps that have a launcher
  icon (installed apps).
- All of it is sent only to the user's own paired devices, end-to-end over Tailscale (WireGuard) or the home network
  (TLS 1.3, key pinned at pairing). There is no server, analytics, ads SDK or crash reporting service.
- Play counts data "collected" when it leaves the device, even to the user's own devices; decide with Google's
  current guidance whether a direct device-to-device transfer counts. Mark: encrypted in transit; not shared with
  third parties; user can request deletion (unpair / uninstall removes it).
- Privacy policy URL: <https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md> ([PRIVACY.md](../PRIVACY.md)).
- Data deletion: Play asks for a page on how users delete their data and account. Orbithread has no account; use
  <https://github.com/pyANSH/Orbit/blob/main/docs/DATA-DELETION.md> ([DATA-DELETION.md](DATA-DELETION.md)).
- Nothing goes to the developer or to a third party: no Orbithread server, no analytics, ads or crash reporting SDK. The
  app links only open-source libraries that run on the phone (AndroidX, Jetpack Compose, CameraX, ZXing core,
  kotlinx); the build refuses Play services, ML Kit and Firebase (`android/build.gradle.kts`).

## Open items for the maintainer

1. Reviewers need a way to test without a PC: a demo video for each declaration, or a review build of the
   desktop agent plus a test Tailscale account.
2. Privacy policy URL: enter <https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md> in the Play Console.
3. Decide `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` and `USE_FULL_SCREEN_INTENT` against current policy.
4. Accessibility API policy for "Control from your PC" (`control.ControlService`, kept in the `play` flavour): fill in
   the Accessibility declaration (core feature: controlling the phone from the user's own PC; not an accessibility
   tool), record the video above, and add one line to the store listing that the app uses the Accessibility API for
   that. Play reviews these by hand and has rejected remote-control uses before; if it refuses, the `play` flavour can
   drop the service from its manifest (`tools:node="remove"`) and keep the adb way only, which the GitHub build still
   has both of.
5. Photo and video permissions policy (`READ_MEDIA_IMAGES` / `READ_MEDIA_VIDEO`): Play allows them only for apps whose
   core use needs broad access, and asks for a declaration form. "Share photos with <PC>" (browse the phone's
   gallery from the user's own PC, PROTOCOL 45) is the argument; if Play refuses, the Play build can leave the
   feature (and `READ_MEDIA_VIDEO`) out and keep screenshots only, which the GitHub build still has.
