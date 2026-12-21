# Android app feature inventory (Orbithread 4.1.x)

Row list for the iOS verdict table (ticket 01). One row per user-facing capability of the current Android app,
including phone-side behaviour that only serves the PCs. Built from the code and the post-2.0 docs, not from
`docs/FEATURES.md`.

Path shorthands used in the evidence column:

- `app/` = `android/app/src/main/java/dev/orbit/app/`
- `shared/` = `android/shared/src/main/java/dev/orbit/shared/`
- `manifest` = `android/app/src/main/AndroidManifest.xml`
- `P n` = `docs/PROTOCOL.md` section n, `PL n` = `docs/PHONE-LINK.md` section n, `SYNC n` = `docs/SYNC.md` section n,
  `V3 n` = `docs/V3-API.md` section n, `releases` = `agent/web/ui/src/lib/shared/releases.json`

Optional modules: Calls & SMS and Notifications are off on a fresh install and ask for their permissions only when
turned on. Remote is on by default (`shared/Modules.kt`).

## 1. App shell and screens (APP)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| APP-01 | First-run onboarding: welcome, scan the PC's QR or enter address and code, done (re-runnable from Settings) | Compose UI; Orbithread's QR scanner (CameraX + ZXing) | `app/ui/Onboarding.kt`, `app/ui/SettingsScreen.kt` "Run setup again" |
| APP-02 | Home: header with live "N of M online" count, Shortcuts row, 2-column device tile grid, floating mini player | Compose; live SSE stream while visible | `app/ui/HomeScreen.kt`, V3 1 |
| APP-03 | Home "Can't reach your PCs" / "Tailscale is off" card with Open Tailscale, Retry and Connections | ConnectivityManager; `<queries>` for `com.tailscale.ipn` | `app/ui/HomeScreen.kt` Problem, `manifest` queries |
| APP-04 | Empty state "Pair a PC to get started" with Scan QR / Enter code | Compose | `app/ui/HomeScreen.kt` |
| APP-05 | Pull down on Home to open the command palette | Compose nested scroll | `app/ui/HomeScreen.kt` |
| APP-06 | Command palette: fuzzy search over devices, actions with delays ("shutdown pc in 30"), all-PC actions ("lock all"), scenes, contacts ("call mom", "text mom"), settings entries | Pure Kotlin matcher; READ_CONTACTS for contacts | `shared/Commands.kt`, `app/ui/Palette.kt`, `app/ui/MainActivity.kt` onCommand |
| APP-07 | Device tile: ring with battery, name, meta line, one primary action button; tap opens the device screen | Compose shared-element transition | `app/ui/DeviceTile.kt` |
| APP-08 | Long-press a tile for a radial menu; drag to an action and release (TalkBack custom actions) | Compose gestures, haptics | `app/ui/RadialMenu.kt`, `app/ui/DeviceTile.kt` |
| APP-09 | Device screen: hero ring, status line, context sections per device kind (power, volume, media, PC media, phone deck, tools, accessories, find, slide to shut down) | Compose | `app/ui/DeviceScreen.kt` |
| APP-10 | Device "More" sheet: restart, sign out / hibernate (hold), delayed shutdown 30/60 min, sleep in 30 min, rename, hide from Home, trust level shown, remove | Compose | `app/ui/DeviceScreen.kt` MoreSheet |
| APP-11 | Add sheet: Scan QR from PC, Enter address and code, Bluetooth device, Other device, Tag | Compose bottom sheet | `app/ui/AddSheet.kt` |
| APP-12 | Settings screen with sections: This phone, Paired PCs, Paired phones, Sync, Calendar, PC media, Modules, Labs, Appearance, About | Compose | `app/ui/SettingsScreen.kt`, `app/ui/SettingsSections.kt` |
| APP-13 | Theme: System / Dark / Light | Compose theming | `app/ui/SettingsScreen.kt` Appearance, `app/ui/Theme.kt` |
| APP-14 | Reduce motion switch, also follows Android "Remove animations" | Settings.Global animator scale | `app/ui/SettingsScreen.kt` |
| APP-15 | "What Orbithread can do" full-screen story-style tour | Bundled `tour.json` asset | `app/ui/Tour.kt` |
| APP-16 | "What's new": release notes up to the running version | Bundled `releases.json` asset | `app/ui/WhatsNew.kt`, releases |
| APP-17 | Inline feedback on buttons (spinner then check or cross), toast host, Undo snackbar | Compose | `app/ui/Actionables.kt` |
| APP-18 | Hold-to-confirm (600 ms) and slide-to-confirm controls for destructive actions | Compose gestures, haptics | `app/ui/Actionables.kt`, `shared/Actions.kt` HOLD_MS |
| APP-19 | Hide devices from Home and show them again (Settings, Hidden devices) | DataStore | `app/ui/SettingsScreen.kt`, `app/data/OrbitSettings.kt` hiddenIds |
| APP-20 | Usage-ranked actions and smart defaults (last share target, last phone to call from, main PC) | DataStore | `app/data/OrbitSettings.kt` usage, lastShareTarget, lastCallFrom |
| APP-21 | Home pins live events on top: this phone ringing (Stop), pending consent (Review), calls | In-memory flows | `app/data/LiveEvents.kt`, `app/ui/CallIsland.kt` |

## 2. Pairing, trust and app security (SEC)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| SEC-01 | Pair a PC by scanning its QR | Orbithread's QR scanner, CameraX + ZXing (CAMERA permission) | `app/ui/AddSheet.kt`, P 19.2 |
| SEC-02 | Pair a PC by Tailscale address + port + 8-character code | HTTPS / HTTP to agent | `app/ui/AddSheet.kt`, P 19.2 |
| SEC-03 | `orbit://pair` deep link opens the pair confirm (not browsable) | Intent filter VIEW, scheme `orbit` | `manifest` MainActivity, `app/ui/MainActivity.kt` |
| SEC-04 | Paired PCs list with online state, trust label, Unpair | DataStore | `app/ui/SettingsScreen.kt` Paired PCs |
| SEC-05 | Per-device tokens sealed at rest | Android Keystore AES-256-GCM | `app/data/SecretBox.kt`, P 19 |
| SEC-06 | "Lock Orbithread": fingerprint, face or PIN on open and after 1 min in background | BiometricPrompt, device credential | `app/lock/AppLock.kt`, `app/ui/LockGate.kt` |
| SEC-07 | "Also for power actions & screen control": auth before destructive actions, also from widgets, tiles, shortcuts, notifications | BiometricPrompt in a translucent activity | `app/lock/AuthActivity.kt`, `app/quick/QuickActivity.kt` |
| SEC-08 | Telephony consent: full-screen "Desk PC wants to send an SMS / call" with Allow / Deny, unless the request came from the PC's own dashboard | USE_FULL_SCREEN_INTENT, show-when-locked activity | `app/tel/Consent.kt`, P 19.6 |
| SEC-09 | Received files above 25 MB need a tap on Save; links never open automatically | Notification actions | `app/msg/FileSaver.kt`, `app/msg/MessageHandler.kt` |
| SEC-10 | Screen viewer kept out of screenshots and recents | FLAG_SECURE | `app/ui/ScreenActivity.kt` |
| SEC-11 | Messages deduped by id; only paired senders trusted for sensitive types; relayed senders named "X via PC" | App logic | `app/msg/MessageHandler.kt` |

## 3. Connections and background running (NET)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| NET-01 | Reach PCs over Tailscale, requests bound to the Tailscale VPN network only | ConnectivityManager VPN network binding; INTERNET, ACCESS_NETWORK_STATE | `app/link/Links.kt`, `app/sync/Collectors.kt`, P 20.4 |
| NET-02 | "Home network" fallback: TLS 1.3 to the PC with its key pinned at pairing, UDP rediscovery when stored IPs fail | Sockets, pinned TLS; ACCESS_WIFI_STATE | `app/link/Links.kt`, `app/ui/SettingsSections.kt` ConnectionsPanel, P 20.1 |
| NET-03 | "Run in background": foreground service holding one long-poll to the home PC's inbox (25 s waits, back-off), refresh and report every 5 min | Foreground service type specialUse; FOREGROUND_SERVICE_SPECIAL_USE | `app/service/OrbitService.kt`, `manifest`, P 11 |
| NET-04 | Reconnect at once when Wi-Fi, mobile or the Tailscale VPN changes | NetworkCallback (all networks, VPN included) | `app/service/OrbitService.kt` |
| NET-05 | Restart the background connection after reboot or app update | RECEIVE_BOOT_COMPLETED, MY_PACKAGE_REPLACED receiver | `manifest` BootReceiver, `app/service/OrbitService.kt` |
| NET-06 | Periodic refresh every 15 min plus one-shot refreshes (widget taps) | WorkManager | `app/sync/SyncWorker.kt` |
| NET-07 | Live event stream (SSE) from PCs while the app is visible | HTTP SSE client in Activity onStart/onStop | `app/ui/MainActivity.kt`, `shared/Sse.kt`, V3 1 |
| NET-08 | "Unrestricted battery" request and OEM Autostart hint | REQUEST_IGNORE_BATTERY_OPTIMIZATIONS | `app/ui/SettingsSections.kt` BackgroundPanel |
| NET-09 | Messages sent through a sticky "home agent" that fans out to other PCs and phones | HTTP `POST /api/msg` | `app/msg/Messenger.kt`, P 10 |
| NET-10 | Ongoing service notification "Orbithread · 3 of 6 online" that lists what Orbithread is doing, with a Send clipboard button | Notification channel `orbit_service` | `app/service/OrbitService.kt`, `app/notify/Notifier.kt` |

## 4. Devices and status (DEV)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| DEV-01 | One list of PCs, phones, tablets, other devices and Bluetooth accessories, each after its host | Agent `GET /api/devices` + SSE | `app/ui/HomeScreen.kt`, V3 3, V3 8 |
| DEV-02 | Battery ring and text per device (level, charging, full) | Agent data | `app/ui/OrbitRing.kt`, `shared/Format.kt` |
| DEV-03 | Network line per device (Wi-Fi name and signal, Ethernet, cellular, transport, latency) | Agent data; latency measured by phone | `shared/Model.kt` NetInfo |
| DEV-04 | PC's own Bluetooth accessories shown under the PC ("With Desk PC", "Last connected 10:42"), ring when the PC can | Agent data | `app/ui/HomeScreen.kt`, V3 8 |
| DEV-05 | Add an "Other device" (name, address, kind) shown online when it answers on 17800/445/3389/22/80 | TCP connect probe | `app/sync/Collectors.kt`, `app/ui/AddSheet.kt` |
| DEV-06 | Pending power action on a device ("Shutting down at 01:30") with Cancel | Agent `pending` field | `app/ui/DeviceScreen.kt` PendingRow |
| DEV-07 | Rename or remove user-added devices and tags | DataStore | `app/ui/DeviceScreen.kt` MoreSheet |
| DEV-08 | Problem notes under devices (key mismatch, unpaired) | Agent `note` | `app/ui/DeviceScreen.kt` |

## 5. Controlling PCs (PC)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| PC-01 | Shut down, restart, sleep, hibernate, lock, sign out, screen off | HTTP `POST /api/devices/{id}/action` | `shared/Actions.kt`, `app/ui/DeviceScreen.kt` |
| PC-02 | Undo window after shutdown / restart (10 s delay, 5 s Undo) | Agent `undoUntil` | `app/ui/Actionables.kt` UndoSnackbar, V3 2 |
| PC-03 | Delayed actions: shutdown in 30 / 60 min, sleep in 30 min, palette "in 30" | Agent `delaySec` | `app/ui/DeviceScreen.kt`, P 16 |
| PC-04 | Keep awake on / off | Agent action | `app/ui/DeviceScreen.kt` PowerChips |
| PC-05 | Wake a PC (Wake-on-LAN) from the phone, sent around the VPN on Wi-Fi, or through an online PC | UDP magic packet bound to the Wi-Fi network | `shared/Wol.kt`, `app/data/OrbitRepository.kt` |
| PC-06 | PC volume slider, mute / unmute, volume up / down | Agent action `volume_set`, `mute_on/off` | `app/ui/DeviceScreen.kt` VolumeRow |
| PC-07 | Ring a PC (it plays a sound) | Agent action `ring` | `shared/Actions.kt`, `android/app/src/main/res/xml/shortcuts.xml` ring_pc |
| PC-08 | Run a PC's custom commands (`custom:<id>`) | Agent action | `shared/Actions.kt` CUSTOM_PREFIX |
| PC-09 | Run scenes defined on the PCs (multi-step, destructive ones held to confirm) | `GET /api/scenes`, `POST /api/scenes/{id}/run` | `shared/Scenes.kt`, `app/ui/Shortcuts.kt` |
| PC-10 | All-PC actions ("Lock all PCs") | Client fan-out | `shared/Quick.kt` AllPcs |
| PC-11 | Shortcuts row: pin device actions / scenes / Send clipboard (up to 9), reorder, remove, "+" picker | DataStore | `app/ui/Shortcuts.kt`, `shared/Quick.kt` |
| PC-12 | Pin actions to a device's card | DataStore `cardPins` | `app/data/OrbitSettings.kt` |
| PC-13 | Take a screenshot of a PC, saved to Pictures/Orbit (device screen chip, tile) | `POST /api/screen/shot`; MediaStore | `app/medialink/PcShotSaver.kt`, P 31.2 |
| PC-14 | Send to a PC: clipboard, file, link or text (device screen Send menu) | HTTP upload + `share` Msg | `app/ui/DeviceScreen.kt` ToolChips |

## 6. Remote and screen viewer (SCR)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| SCR-01 | Remote: trackpad mode (pointer ring, tap click, hold-drag select, two-finger scroll / right click, pinch zoom) | Compose gestures; `POST /api/screen/input` | `app/ui/ScreenActivity.kt`, P 15 |
| SCR-02 | Touch mode (tap where you touch) | Same | `app/ui/ScreenActivity.kt` |
| SCR-03 | Video off: plain touchpad with a low-quality keep-alive | Same | `app/ui/ScreenActivity.kt` |
| SCR-04 | Keyboard panel with sticky Ctrl / Alt / Shift / Win, special keys, editor shortcuts | Soft keyboard input | `app/ui/ScreenActivity.kt` |
| SCR-05 | Paste the phone's clipboard into the PC (up to 1 MB) | ClipboardManager (foreground) | `app/ui/ScreenActivity.kt` onPaste |
| SCR-06 | Screen view (Labs, enabled from the PC): H.264 video up to 60 fps with MJPEG fallback, PC pointer drawn from cursor records | MediaCodec into SurfaceView | `app/ui/ScreenActivity.kt`, `app/ui/ScreenVideo.kt`, P 20.6 |
| SCR-07 | Share one window or switch monitor; "Fit to phone" resizes the shared window | `rate` / `target` / `fit` input records | `app/ui/ScreenActivity.kt`, P 20.6 |
| SCR-08 | Stream stats and a gestures help overlay | Compose | `app/ui/ScreenActivity.kt` |
| SCR-09 | PC may ask its user before each session; phone shows "Waiting for approval" | Agent session API | `app/ui/ScreenActivity.kt`, P 19.6 |
| SCR-10 | Reconnect across transport change without losing the session; survives rotation | configChanges on ScreenActivity | `app/ui/ScreenActivity.kt`, `manifest` |

## 7. Send, receive and clipboard (SEND)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| SEND-01 | Share sheet target "Orbithread": text, links, one or many files to one device or All | ACTION_SEND / SEND_MULTIPLE activity | `app/share/ShareActivity.kt`, `manifest` |
| SEND-02 | Send clipboard to devices (tile, service notification button, shortcut, Shortcuts chip) | Transparent focused activity to read the clipboard | `app/share/Clipboard.kt`, `app/share/ClipSync.kt` |
| SEND-03 | Automatic clipboard sync: outgoing while an Orbithread window is in front; incoming set silently from paired PCs | Primary-clip listener (foreground only) | `app/share/ClipSync.kt`, P 15 |
| SEND-04 | Receive clipboard from a PC: set on clipboard + silent "Clipboard from X" notification | ClipboardManager; Android 13 sensitive flag for codes | `app/msg/MessageHandler.kt` |
| SEND-05 | Receive a link: notification naming the host, tap opens browser | Notification channel `received` | `app/msg/MessageHandler.kt` |
| SEND-06 | Receive text: copied to clipboard + notification | Same | `app/msg/MessageHandler.kt` |
| SEND-07 | Receive files: downloaded to Downloads/Orbit, notification opens it; > 25 MB asks first; up to 512 MB | MediaStore Downloads (10+), FileProvider (8-9); `transfer` progress channel | `app/msg/FileSaver.kt`, P 10 |
| SEND-08 | Receive PC screenshots to Pictures/Orbit with Copy / Open / Share; "Receive screenshots" switch | MediaStore Pictures; redacted lock-screen version | `app/medialink/PcShotSaver.kt`, P 31.1, P 31.4 |
| SEND-09 | Receive `alert` messages from PCs (job finished, failures) as notifications | Channel `alerts` | `app/msg/MessageHandler.kt` |
| SEND-10 | Received items kept in a local inbox store | Private files | `app/msg/Inbox.kt` (see unclassified list) |

## 8. Media and sync (MED)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| MED-01 | Control any device's media from the phone: play / pause, next, previous, seek, progress | Agent media API, phone link, or relay | `app/ui/MediaPlayer.kt`, P 22.2 |
| MED-02 | Floating mini player that expands to a full player; one entry per device with a session | Compose shared bounds | `app/ui/MediaPlayer.kt`, P 22.4 |
| MED-03 | Pick a PC's audio output from the phone | `GET /api/audio/outputs` | `app/ui/MediaPlayer.kt`, P 22.3 |
| MED-04 | Open this phone's system output switcher; PC can ask the phone to show it (`output_picker` notification) | `android.settings.panel.action.MEDIA_OUTPUT` | `app/media/PhoneMedia.kt`, P 22.3 |
| MED-05 | This phone's now playing read from the active media session and controlled remotely (`media_control`) | MediaSessionManager via NotificationListenerService | `app/media/PhoneMedia.kt`, P 22 |
| MED-06 | "Show other devices' media": ongoing MediaStyle notification with art, prev / play-pause / next, Snooze 1 h (no MediaSession) | Notification channel `other_media` | `app/media/OtherMedia.kt`, SYNC 1 |
| MED-07 | "Sync media": a local play-start pauses all other devices; their play-starts pause this phone | MediaController + `media_sync` Msg | `app/sync/DeviceSync.kt`, SYNC 3 |
| MED-08 | "Sync Do Not Disturb": DND on/off anywhere and the others follow | NotificationManager.setInterruptionFilter; ACCESS_NOTIFICATION_POLICY; INTERRUPTION_FILTER_CHANGED listener | `app/sync/DeviceSync.kt`, SYNC 3, SYNC 4 |
| MED-09 | PC dashboard switches this phone's DND (`dnd_set`) | Same as MED-08 | `app/sync/DeviceSync.kt` onDndSet |
| MED-10 | Pause PC media on an incoming call | NotificationListenerService (CATEGORY_CALL) | `app/notify/OrbitNotificationListener.kt` |
| MED-11 | "Play here": one tap moves a PC's audio to this phone (listen link) | See LINK-02 | `app/ui/MediaPlayer.kt` PlayHereButton |

## 9. Phone and PC media links (LINK)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| LINK-01 | "Use as PC microphone": phone mic streams to the PC's virtual cable | AudioRecord; RECORD_AUDIO; FGS type microphone | `app/medialink/LinkService.kt`, `app/ui/PcMediaUi.kt`, P 29 |
| LINK-02 | "Listen to <PC>": PC audio plays on the phone, Low data mode, mute PC speakers while listening | AudioTrack low latency; FGS type mediaPlayback | `app/medialink/LinkService.kt`, P 29.5 |
| LINK-03 | Listen straight from the PC when the same earbuds are on both (PC switches its output, no stream) | BluetoothA2dp current output address | P 29.7, releases 4.1 |
| LINK-04 | "Play on <PC> speakers": phone playback captured and played on the PC, optional mute of the phone | AudioPlaybackCapture + MediaProjection consent (Android 10+); FGS type mediaProjection | `app/medialink/LinkService.kt`, P 29.5 |
| LINK-05 | Phone camera in a window on the PC, with switch camera and torch from the notification | Camera2 + MediaCodec H.264; CAMERA; FGS type camera | `app/medialink/CameraLink.kt`, P 29.2 |
| LINK-06 | PC-started link consent: "<PC> wants to use your microphone / camera" with Allow / Deny / Always allow; listen starts at once or via a "Listen" notification | Full-screen activity; foreground-only mic/camera start | `app/medialink/MediaConsentActivity.kt`, `app/medialink/PcMedia.kt` |
| LINK-07 | "Always allow" list per PC and kind, revocable in Settings, PC media | DataStore `mediaAllow` | `app/ui/PcMediaUi.kt` |
| LINK-08 | Echo guard: mutes the right side and restores after a crash; detects silenced capture | AudioManager stream volume | `app/medialink/EchoGuard.kt` |
| LINK-09 | Each running link shows a notification with Stop (and mute toggle) | Channel `media_links` | `app/medialink/LinkService.kt` |
| LINK-10 | "Send new screenshots to": any number of paired PCs and linked phones, each new screenshot once | ContentObserver on MediaStore images; READ_MEDIA_IMAGES (13+) / READ_EXTERNAL_STORAGE | `app/medialink/ScreenshotWatcher.kt`, P 29.5, P 31.4 |

## 10. Find, accessories, tags and left-behind (FIND)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| FIND-01 | Find my phone: PC or other phone rings this phone at full alarm volume with vibration, 30 s max, Stop notification | Alarm stream, VIBRATE, WAKE_LOCK, high-priority notification | `app/find/Ringer.kt`, P 12 |
| FIND-02 | Show this phone's Bluetooth accessories (bonded, chosen or every connected one with battery) with battery level | BLUETOOTH_CONNECT; hidden BluetoothDevice battery via reflection; profile proxies | `app/sync/Collectors.kt`, `app/ui/AddSheet.kt` |
| FIND-03 | Ring earbuds / headphones: loud chirp routed to the earbuds, volume restored after, 30 s max | AudioTrack pinned to A2DP / LE audio output | `app/find/AccessoryRinger.kt`, `app/find/ToneTrack.kt` |
| FIND-04 | Open the earbuds' companion app (realme Link, HeyTap, OPPO Melody, else Play Store) | `<queries>` package visibility | `app/find/CompanionApp.kt` |
| FIND-05 | Last seen: position, time and Wi-Fi access point stored when an accessory disconnects; map card | Framework LocationManager (balanced power); ACCESS_FINE/COARSE_LOCATION; ACL_DISCONNECTED receiver | `app/find/LastSeen.kt`, `app/find/Locator.kt` |
| FIND-06 | Left-behind alert per accessory: exit 200 m around the drop spot; fallback polling worker without background location | Framework location updates to a PendingIntent (LeftBehindWatch); ACCESS_BACKGROUND_LOCATION; WorkManager | `app/find/LastSeen.kt`, `app/find/LeftBehindWatchReceiver` in `manifest` |
| FIND-07 | "They're with me": mute an alert until the accessory reconnects | DataStore memo | `app/ui/DeviceScreen.kt` FindSection |
| FIND-08 | Left-behind master switch (PCs' smart triggers can switch it) | DataStore | `app/ui/SmartTriggersSettings.kt`, P 26.3 |
| FIND-09 | Full-screen left-behind alert on every device, beeps and vibrates until answered anywhere; "It's with me" and "Snooze all 1 h" | USE_FULL_SCREEN_INTENT, show-when-locked activity, alarm stream | `app/find/LeftBehindAlert.kt`, `app/find/LeftBehindActivity.kt`, P 32 |
| FIND-10 | Add a Find Hub tag (name + icon) shown as a tile; Find opens Google Find Hub | `<queries>` `com.google.android.apps.adm`, Play Store link | `app/tags/FindHub.kt`, `app/ui/AddSheet.kt`, PL 5 |
| FIND-11 | Add a plain Bluetooth tag through the system device picker; checked for Immediate Alert before saving | CompanionDeviceManager association (no BLUETOOTH_SCAN) | `app/tags/TagPairing.kt`, `app/tags/TagSetup.kt`, PL 5 |
| FIND-12 | Ring a plain tag (Immediate Alert level 2, Stop notification), read its battery | GATT; BLUETOOTH_CONNECT | `app/tags/TagLink.kt`, `app/tags/TagGattClient.kt` |
| FIND-13 | Keep a background link to each tag; presence events when it comes or goes; last seen + left-behind for tags | GATT autoConnect; CompanionDeviceService (12+); REQUEST_COMPANION_RUN_IN_BACKGROUND, REQUEST_OBSERVE_COMPANION_DEVICE_PRESENCE | `app/tags/TagPresenceService.kt`, `app/tags/TagLink.kt` |
| FIND-14 | "Tag beeps when out of range" option | GATT Link Loss service | `app/ui/AddSheet.kt`, PL 5 |
| FIND-15 | Low battery (15 %) and fully charged alerts for any device | Two consecutive refreshes; channel `alerts` | `app/notify/BatteryAlerts.kt`, P 12 |
| FIND-16 | Ring a PC's or phone's accessory from the phone | Agent action relayed to host | V3 8 |

## 11. Calls and SMS module (TEL)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| TEL-01 | Report this phone's call state (ringing, in call, ended) with caller number to PCs and phones | TelephonyCallback / PhoneStateListener; READ_PHONE_STATE, READ_CALL_LOG | `app/tel/Calls.kt`, P 14 |
| TEL-02 | Answer, decline, hang up from a PC or another phone | TelecomManager; ANSWER_PHONE_CALLS | `app/tel/Calls.kt` |
| TEL-03 | Dial from a PC or another phone (consent unless local at a paired PC) | TelecomManager.placeCall; CALL_PHONE | `app/tel/Consent.kt`, P 19.6 |
| TEL-04 | Forward incoming SMS to PCs | SMS_RECEIVED receiver; RECEIVE_SMS | `app/tel/Sms.kt`, P 14 |
| TEL-05 | SMS threads for the PC (40 threads x 30 messages) on request | Telephony SMS provider; READ_SMS | `app/tel/Sms.kt` |
| TEL-06 | Send an SMS typed on a PC (with consent rules), per-part sent results | SmsManager; SEND_SMS; SmsSentReceiver | `app/tel/Sms.kt`, `app/tel/Consent.kt` |
| TEL-07 | Contacts for PC dialing ("call mom" on the PC) | ContactsContract; READ_CONTACTS | `app/tel/PhoneContacts.kt`, P 17 |
| TEL-08 | "Forward one-time codes" off by default: codes in SMS and notifications redacted | App logic | `app/ui/SettingsSections.kt`, P 27.2 |
| TEL-09 | Phone reports its Bluetooth name so a PC can tell whether the phone is connected to it over Bluetooth | BluetoothAdapter name; BLUETOOTH_CONNECT | `shared/Model.kt` Report.btName, `app/tel/Tel.kt` |
| TEL-10 | Call island on Home: answer, decline, end, call back, text | SSE `call` events | `app/ui/CallIsland.kt`, V3 4 |
| TEL-11 | Calls ringing on another of the user's phones as a CallStyle notification with Answer / Decline / Hang up | Notification.CallStyle; USE_FULL_SCREEN_INTENT; channel `calls` | `app/tel/CallSurface.kt` |
| TEL-12 | Call a contact from the palette here or on another phone (remembers last phone used) | ACTION_CALL / `call_action dial` to other phone | `app/ui/MainActivity.kt` callNumber |
| TEL-13 | Text a contact from the palette (opens the SMS app) | ACTION_SENDTO `smsto:` | `app/ui/Components.kt` textHere |
| TEL-14 | Calls & SMS settings: permission checklist, restricted-settings hint, "No phone service" | Runtime permissions | `app/ui/SettingsSections.kt` |

## 12. Notifications module (NOT)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| NOT-01 | Mirror this phone's notifications to PCs and phones (app, title, text, category) | NotificationListenerService; BIND_NOTIFICATION_LISTENER_SERVICE | `app/notify/OrbitNotificationListener.kt`, P 12 |
| NOT-02 | Removal sync: dismissed on phone disappears on PCs | onNotificationRemoved | same |
| NOT-03 | Dismiss on the PC dismisses it on the phone (`notification_dismiss`) | cancelNotification | same, `app/msg/MessageHandler.kt` |
| NOT-04 | Excluded apps picker | `<queries>` launcher intent | `app/ui/SettingsSections.kt`, `manifest` |
| NOT-05 | Android `category` sent so PCs pop up only important ones | Notification.category | `shared/Msg.kt` NotificationBody, P 33 |
| NOT-06 | Show other devices' notifications on this phone, grouped per sender | Channel `other_devices` | `app/msg/MessageHandler.kt` mirror |
| NOT-07 | Restricted-settings help for sideloaded installs | Opens App info | `app/ui/SettingsSections.kt` |

## 13. Phone link: phone to phone (PL)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| PL-01 | HTTPS server on port 17802 (Tailscale IP, and Wi-Fi IP on the home network or while pairing), only while the service runs | SSLServerSocket TLS 1.3, Keystore ECDSA key; inside the specialUse FGS | `app/phonelink/PhoneHost.kt`, `app/phonelink/PhoneTls.kt`, PL 1 |
| PL-02 | LAN discovery as `_orbit._tcp` | NsdManager | `app/phonelink/PhoneHost.kt`, PL 1 |
| PL-03 | Pair a phone: show a QR with a 5-minute code, or scan the other phone's code | QR rendering, Orbithread's QR scanner | `app/ui/PhoneLinkSettings.kt`, PL 2 |
| PL-04 | Trust levels per paired phone: full / control / ask; ask = Allow / Deny notification, 30 s default Deny | Notification actions | `app/phonelink/PhoneConsent.kt`, PL 2 |
| PL-05 | Phone deck for another phone: sound mode ring / vibrate / silent | AudioManager.ringerMode; ACCESS_NOTIFICATION_POLICY for silent | `app/ui/PhoneDeck.kt`, `app/phonelink/PhoneControls.kt`, PL 3 |
| PL-06 | Do Not Disturb on another phone | NotificationManager interruption filter | same |
| PL-07 | Flashlight on another phone | CameraManager.setTorchMode (no CAMERA permission) | same |
| PL-08 | Media and volume of another phone | MediaController via listener; AudioManager | same |
| PL-09 | Ring another phone and locate it, last fix as a map card | Framework location; ACCESS_BACKGROUND_LOCATION on the target | `app/ui/PhoneDeck.kt`, PL 3 |
| PL-10 | "Let my other phones control this phone" with a checklist (DND access, notification access, location all the time) | Settings intents | `app/ui/PhoneLinkSettings.kt` |
| PL-11 | "Share location with my phones" (coarse, full trust only) | Location | `app/ui/PhoneLinkSettings.kt` |
| PL-12 | Left-behind between phones, per-phone switch | Free signals then location fixes | `app/phonelink/PhoneLeftBehind.kt`, PL 4 |
| PL-13 | Fallback through a PC relay (signed `phone_action`) when the direct path fails | `to:` Msgs | `app/phonelink/PhoneLink.kt`, `app/msg/MessageHandler.kt` |
| PL-14 | Event stream from paired phones while Orbithread is visible | SSE over pinned TLS | `app/phonelink/PhoneLink.kt` |
| PL-15 | Send links, text, clipboard and screenshots between phones (trust applies) | `share` / `clipboard` / `phone_shot` Msgs | `app/msg/MessageHandler.kt`, P 31.4 |

## 14. Day-to-day automation (DAY)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| DAY-01 | "Show my calendar on my PCs": next 24 h of events to paired PCs for meeting cards with Join | CalendarContract Instances; READ_CALENDAR; ContentObserver; WorkManager refresh | `app/calendar/PhoneCalendar.kt`, P 25.1 |
| DAY-02 | Timers and focus timers from any device as ongoing notifications with countdown, Pause / Resume, +5 min, Stop | Notification chronometer; channel `timers` | `app/timers/PhoneTimers.kt`, P 25.2 |
| DAY-03 | Phase-end alerts "Time's up" / "Break time" / "Back to focus" even with the process gone | AlarmManager inexact alarm; channel `timer_alerts` (alarm category) | `app/timers/PhoneTimers.kt`, `app/timers/TimerReceiver.kt` |
| DAY-04 | Focus chip: start or end focus on every device from the phone | `focus` via a PC | `app/ui/Shortcuts.kt`, `app/ui/MainViewModel.kt` toggleFocus |
| DAY-05 | Focus applied on the phone: DND priority with the call policy, ringer to vibrate, media paused; restored on end or after 4 h | NotificationManager policy; AudioManager; AlarmManager | `app/timers/PhoneFocus.kt`, P 25.3 |
| DAY-06 | Home / away for PCs' smart triggers from home Wi-Fi fingerprints (no location, no SSID) | LinkProperties (prefix, gateway, DHCP) | `app/rules/HomeAway.kt`, P 26.2 |
| DAY-07 | Home Wi-Fi list: learnt automatically, "This Wi-Fi is home", remove (max 8) | DataStore | `app/ui/SmartTriggersSettings.kt` |
| DAY-08 | Accessory connect / disconnect events for PC rules (`accessory_state`) | ACL_CONNECTED / ACL_DISCONNECTED manifest receiver | `app/rules/AccessoryEvents.kt`, `manifest` BluetoothReceiver |

## 15. This phone on a PC over ADB (ADB)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| ADB-01 | "Use this phone from your PC" help: shows the address, opens Developer options for Wireless debugging | Settings intents; Android 11+ | `app/ui/SettingsSections.kt` AdbHelpPanel, P 24 |
| ADB-02 | Injector run by the PC's adb as the shell user: touches, scroll, keys (back, home, recents, power, volume...), text, rotate | `app_process` + hidden InputManager APIs | `app/mirror/Injector.kt`, `shared/MirrorCommands.kt` |
| ADB-03 | List launchable apps with icons and launch one from the PC | PackageManager from shell process | `shared/MirrorCommands.kt` Apps / Launch / Icon |
| ADB-04 | Files dropped on the PC viewer land in Download and get media-scanned | adb push + scanner command | `shared/MirrorCommands.kt` Exists / Scan, P 24 |

## 16. Updates (UPD)

Removed in 4.7, with NTF-09 and PERM-12: Orbithread doesn't update itself. Each device installs new versions by hand
from the release page, the Microsoft Store or Google Play.

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| UPD-01 | Updates from the user's own PCs: Ed25519-signed manifest, SHA-256 and signing-cert check, never a downgrade | HTTP download (not Bluetooth) | `app/update/PhoneUpdater.kt`, P 21.3 |
| UPD-02 | "Orbithread X is ready, tap to install" notification and Settings Updates row (Check / Install) | Channel `updates` | `app/update/PhoneUpdater.kt`, `app/ui/SettingsScreen.kt` |
| UPD-03 | Install through the system installer | PackageInstaller session; REQUEST_INSTALL_PACKAGES | `app/update/UpdateInstallActivity.kt` |

## 17. Widgets (WID)

All widgets read cached state only; Glance (`androidx.glance`) AppWidgets.

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| WID-01 | Orbithread widget (resizable): one device's ring + primary action, or every chosen device as rows | AppWidgetProvider (Glance) | `app/widget/OrbitWidget.kt`, `manifest` StatusWidgetReceiver |
| WID-02 | Widget devices picker (choose and order) | DataStore | `app/ui/SettingsScreen.kt` WidgetDevices |
| WID-03 | Battery orbit: nested battery rings, lowest in the middle | Glance | `app/widget/PackWidgets.kt` |
| WID-04 | Battery bars: one column per device | Glance | same |
| WID-05 | Now playing: equalizer, live elapsed time, progress, controls | Glance | same |
| WID-06 | Ticker: one sliding line of the most urgent status | Glance | same |
| WID-07 | Clock & devices: live time, status line, ring row | Glance | same |
| WID-08 | Power pad: main PC, live countdown + cancel, four power buttons or Wake | Glance; auth via AuthActivity | same |
| WID-09 | Quick pins: the first Shortcuts on the home screen | Glance; QuickActivity | same, `shared/Quick.kt` WIDGET_PINS |
| WID-10 | Accessories: every Bluetooth thing with battery and last seen | Glance | same |
| WID-11 | Find: radar + ring buttons | Glance | same |
| WID-12 | PC volume: main PC's volume gauge, minus / mute / plus | Glance | same |
| WID-13 | Widget tap opens the device in the app | PendingIntent with `deviceId` extra | `app/ui/MainActivity.kt` handle |

## 18. Quick Settings tiles and launcher shortcuts (QS)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| QS-01 | Tile "Send clipboard" | TileService; BIND_QUICK_SETTINGS_TILE | `app/share/Clipboard.kt`, `manifest` ClipboardTileService |
| QS-02 | Tile "Screenshot PC": grabs the last-used PC; long-press opens a PC picker | TileService + QS_TILE_PREFERENCES activity | `app/quick/PcShotTile.kt`, P 31.2 |
| QS-03 | Static launcher shortcuts: Lock PC, Goodnight, Send clipboard, Ring PC | `res/xml/shortcuts.xml` | `android/app/src/main/res/xml/shortcuts.xml` |
| QS-04 | Dynamic launcher shortcuts from the first 4 Shortcuts | ShortcutManager | `app/ui/ShortcutSync.kt` |
| QS-05 | Quick action runner outside the app: auth, hold, Undo, result card | Translucent activity | `app/quick/QuickActivity.kt` |
| QS-06 | Tiles unlock the phone first when locked | TileService.unlockAndRun | `app/quick/QuickTiles.kt` |

## 19. Notification surfaces (NTF)

Channels from `app/notify/Notifier.kt`; each row is a notification the user sees. Features above reference them.

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| NTF-01 | Ongoing service notification with Send clipboard | `orbit_service`, low | `app/notify/Notifier.kt` |
| NTF-02 | Mirrored notifications from other devices | `other_devices` | same |
| NTF-03 | Received links, texts, files, screenshots | `received`, `transfer` (progress) | same |
| NTF-04 | Clipboard received (silent) | `clipboard` | same |
| NTF-05 | Alerts: low battery, full, PC `alert` messages | `alerts` | same |
| NTF-06 | Find my phone ringing with Stop; accessory / tag ring with Stop | `ring` | same, `app/find/Ringer.kt` |
| NTF-07 | Calls on another phone (CallStyle) | `calls` | `app/tel/CallSurface.kt` |
| NTF-08 | Consent prompts (SMS / call / phone-link ask), full screen | `confirm`, USE_FULL_SCREEN_INTENT | `app/tel/Consent.kt`, `app/phonelink/PhoneConsent.kt` |
| NTF-09 | Update ready | `updates` | `app/update/PhoneUpdater.kt` |
| NTF-10 | Other devices' media with controls and Snooze | `other_media` | `app/media/OtherMedia.kt` |
| NTF-11 | Running timers; timer phase-end alerts | `timers`, `timer_alerts` | `app/timers/PhoneTimers.kt` |
| NTF-12 | Full-screen left-behind alert | `left_behind` | `app/find/LeftBehindAlert.kt` |
| NTF-13 | Running media links with Stop | `media_links` | `app/medialink/LinkService.kt` |
| NTF-14 | Notification buttons handled in the background (Stop ringing, They're with me, call actions, media controls, Snooze, Save file, Copy image) | Non-exported BroadcastReceiver | `app/notify/ActionReceiver.kt` |

## 20. What the phone reports and sends to PCs (RPT)

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| RPT-01 | Report: name, kind, OS, app version | `POST /api/report` every 5 min and on change | `shared/Model.kt` Report |
| RPT-02 | Battery level and charging | ACTION_BATTERY_CHANGED sticky broadcast | `app/sync/Collectors.kt` |
| RPT-03 | Network: type, signal, LAN IP, Tailscale IP, Wi-Fi name (optional "Show Wi-Fi name") | ConnectivityManager, WifiManager; location for SSID | `app/sync/Collectors.kt`, `app/ui/SettingsScreen.kt` |
| RPT-04 | Accessories: Bluetooth devices and tags with battery, connected, last connected, drop location, ringable flag, Find Hub source | See FIND rows | `shared/Model.kt` Accessory |
| RPT-05 | Last known location (when permitted) | Framework location | `shared/Model.kt` Report.location |
| RPT-06 | Bluetooth name and telephony capability | BluetoothAdapter; TelephonyManager | `shared/Model.kt` Report |
| RPT-07 | Now playing with art (when notification access is on) | MediaSession via listener | `app/media/PhoneMedia.kt`, P 22.1 |
| RPT-08 | DND state and whether a PC may switch it | NotificationManager | `shared/Model.kt` Report.dnd, SYNC 4 |
| RPT-09 | "Share battery and network" switch turns reporting off | DataStore `reportEnabled` | `app/ui/SettingsScreen.kt` |
| RPT-10 | Event Msgs: `notification`, `notification_removed`, `sms`, `sms_sync`, `call`, `contacts_sync`, `calendar_sync`, `home_state`, `accessory_state`, `media_sync`, `dnd_sync`, `sync_settings`, `timer`, left-behind alert, `clipboard`, `share`, `alert` (telephony failures) | `POST /api/msg` through the home agent | `shared/Msg.kt` Msgs, `app/msg/Messenger.kt` |
| RPT-11 | Phone screenshots pushed to PCs | `POST /api/phone/screenshot` | `app/medialink/ScreenshotWatcher.kt` |
| RPT-12 | Messages the phone accepts from PCs: `ring`, `ring_stop`, `media_control`, `media_link`, `pc_shot`, `dnd_set`, `left_behind_alerts`, `sms_request`, `sms_send`, `call_action`, `contacts_request`, `timer`, `focus`, `notification_dismiss`, `clipboard`, `share`, `alert` | Inbox long poll / SSE | `app/msg/MessageHandler.kt` |

## 21. Permissions and system grants (PERM)

One row per grant; the features column lists what depends on it.

| # | feature | Android API / permission / background mechanism | evidence |
|---|---|---|---|
| PERM-01 | Network access for all PC traffic | INTERNET, ACCESS_NETWORK_STATE, ACCESS_WIFI_STATE | `manifest` |
| PERM-02 | Nearby devices for accessories, tags, Bluetooth name | BLUETOOTH_CONNECT (BLUETOOTH on 11 and older) | `manifest` |
| PERM-03 | Location for Wi-Fi name, last seen, Locate | ACCESS_COARSE_LOCATION, ACCESS_FINE_LOCATION | `manifest`, `app/ui/SettingsSections.kt` |
| PERM-04 | Background location for left-behind with Orbithread closed | ACCESS_BACKGROUND_LOCATION | same |
| PERM-05 | Foreground services: specialUse, microphone, mediaPlayback, mediaProjection, camera | FOREGROUND_SERVICE_* | `manifest` |
| PERM-06 | Post notifications | POST_NOTIFICATIONS | `manifest` |
| PERM-07 | Battery optimisation exemption | REQUEST_IGNORE_BATTERY_OPTIMIZATIONS | `manifest` |
| PERM-08 | Ring: vibration and wake lock | VIBRATE, WAKE_LOCK | `manifest` |
| PERM-09 | Full-screen intents (consent, calls, left-behind) | USE_FULL_SCREEN_INTENT | `manifest` |
| PERM-10 | Calls & SMS module | RECEIVE_SMS, READ_SMS, SEND_SMS, READ_PHONE_STATE, READ_CALL_LOG, CALL_PHONE, ANSWER_PHONE_CALLS, READ_CONTACTS | `manifest`, `app/ui/SettingsSections.kt` |
| PERM-11 | Calendar | READ_CALENDAR | `manifest` |
| PERM-12 | Install updates | REQUEST_INSTALL_PACKAGES | `manifest` |
| PERM-13 | Tag presence | REQUEST_COMPANION_RUN_IN_BACKGROUND, REQUEST_OBSERVE_COMPANION_DEVICE_PRESENCE | `manifest` |
| PERM-14 | Do Not Disturb access (DND sync, focus, phone-link silent / DND) | ACCESS_NOTIFICATION_POLICY + user grant in Settings | `manifest`, SYNC 4 |
| PERM-15 | Notification access (mirror, media read / control, pause on call) | NotificationListenerService user grant; restricted settings for sideloads | `manifest`, `app/ui/SettingsSections.kt` |
| PERM-16 | Mic and camera for media links | RECORD_AUDIO, CAMERA | `manifest` |
| PERM-17 | Photo access for screenshot sending | READ_MEDIA_IMAGES, READ_EXTERNAL_STORAGE (32 and older) | `manifest` |
| PERM-18 | Screen-capture consent for "Play on PC speakers" | MediaProjection system dialog | `app/medialink/MediaConsentActivity.kt` |
| PERM-19 | Package visibility without QUERY_ALL_PACKAGES | `<queries>`: launcher apps, companion apps, Tailscale, Find Hub, media output panel | `manifest` |

## Rows by area

APP 21, SEC 11, NET 10, DEV 8, PC 14, SCR 10, SEND 10, MED 11, LINK 10, FIND 16, TEL 14, NOT 7, PL 15, DAY 8,
ADB 4, UPD 3, WID 13, QS 6, NTF 14, RPT 12, PERM 19. Total 236.

## Could not classify or unclear

- Inbox (`app/msg/Inbox.kt`): received links, texts, files, alerts and notifications are still stored "for the
  Messages tab and Home's unread strip", but no current UI reads them (only `Inbox.load` in `MainViewModel`). Listed
  as SEND-10; it may be dead since the v3 redesign dropped the bottom bar.
- Parked features that compile but never run (`shared/Modules.kt` `Parked`): Bluetooth RFCOMM data transport
  (`app/link/BtProxy.kt`, `app/link/WarmLinks.kt`, P 20.2), charge-limit "Unplug at N %" reminders, Windows power
  saver switching, call-log push after each call. P 29 still says Bluetooth carries the mic and Low data listening;
  that path is parked on the phone. Not counted as rows.
- Pinning a PC's single app window to Home (releases 3.4 / 3.5): the phone's Quick actions can pin a device's screen
  action, but no app-window pin type exists in `shared/Quick.kt`. Probably dashboard-only.
- Labs screen view (SCR-06/07) is switched on from the PC, not the phone; whether it counts as a shipped feature
  for parity is a judgement call.
- `Orbithread 2.0` tiles "Ring PC" and "Favourite scene" and the separate control / quick widgets are gone from the
  manifest; the `@scene` alias still exists in `shared/Quick.kt` with no tile or static shortcut using it.
- PROTOCOL 26.4 (calls and notifications "here") and 33 (pop-up filtering) are PC-side; the phone's only part is
  sending `category` (NOT-05).
