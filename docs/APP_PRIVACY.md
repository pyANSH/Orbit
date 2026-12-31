# Apple App Privacy answers (draft)

*Last updated: 22 December 2026*

> **DRAFT for the maintainer to review before submitting.** Written from the code on this branch (`ios/`,
> `ios/project.yml`, `agent/cmd/orbit-relay`). Apple changes the questions and their definitions; check every
> answer against App Store Connect's current *App Privacy* help before you fill it in. Nothing here has been
> submitted.

This covers the iPhone app (`dev.orbit.ios`: the app, its widgets, its share extension and its notification service
extension). The Google Play equivalent is [PLAY_DECLARATION.md](PLAY_DECLARATION.md).

## How Apple counts "collected"

Apple counts data as collected when it leaves the device in a way that lets the developer or a third party get at
it for longer than it takes to serve the request in real time. Data handled only on the iPhone isn't collected.

The iPhone app talks only to the user's own paired PCs (over Tailscale or the home Wi-Fi) and, with the push preview
on, to a push relay. It links no third-party SDK: `ios/Package.swift` and `ios/project.yml` have no outside
packages. It has no analytics, ads or crash reporting of its own.

## What the iPhone app handles

| Data | What happens | Collected? |
|---|---|---|
| Camera | Pairing QR code read on the iPhone; with the user's OK, video to one paired PC while Orbithread is open | No: on the iPhone, or to the user's own PC |
| Microphone (audio) | Sent to one paired PC while the user uses the iPhone as its microphone; a meeting the user records stays on the iPhone until the PC they chose has it | No: to the user's own PC |
| Calendar | With Calendar on: the next 24 hours of events go to the user's paired PCs | No: to the user's own PCs |
| Photos (screenshots) | With *Screenshots to your PCs* on: new screenshots go to the PC the user chose | No: to the user's own PC |
| Photos taken for a meeting, photos and files added to notes | To the user's paired PC | No: to the user's own PC |
| Notes | An offline copy on the iPhone, outside its backup; edits go to the user's paired PCs | No: to the user's own PCs |
| Clipboard text and pictures | With clipboard sync on, while Orbithread is open | No: to the user's own PCs |
| Text written to AI agents, home or away (Shortcuts actions) | To the user's paired PCs | No: to the user's own PCs |
| Face ID | iOS does the check and tells the app only whether it passed | No: on the iPhone |
| A photo chosen as a device picture or a phone or tablet wallpaper | The iPhone can remove the background of a device picture. A wallpaper keeps the whole image. The paired PC receives it and shares phone, tablet and accessory looks with the user’s other PCs. | No: to the user's own devices |
| Files and links the user sends | To the PC the user picks | No: to the user's own PC |
| What the PCs sent (Inbox, 30 days), what was opened from Search (30 days), the last picture of a PC's screen (7 days), a small copy of each PC's wallpaper and picture | Kept on the iPhone only | No: on the iPhone |
| Battery level | To the user's paired PCs | No: to the user's own PCs |
| Push tokens (notifications, and calls if turned on), pair addresses | With *Notifications while closed* on: to the push relay the user typed, which passes sealed pushes to Apple | See below |
| Crash reports | Apple passes them on only if the user shares analytics with developers, or in TestFlight | See below |

Not used: location, contacts, health, purchases, browsing history, search history, advertising identifier.

## Suggested answers

- **Do you or your third-party partners collect data from this app?** "No, we do not collect data from this app",
  for the reasons below.
- **Tracking:** no. The app doesn't link its data with other companies' data and has no advertising identifier.
- **Privacy policy URL:** <https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md> ([PRIVACY.md](../PRIVACY.md)).
- **Data deletion:** <https://github.com/pyANSH/Orbit/blob/main/docs/DATA-DELETION.md>
  ([DATA-DELETION.md](DATA-DELETION.md)).

**Push relay: not declared.** The maintainer runs no relay, and the app has no relay address built in: the user types
the address of one they or someone they trust runs. What that relay keeps (the iPhone's push tokens, one pair address
per PC and when it was last used) never reaches the developer, so it isn't the developer's collection. If the
maintainer ever runs a relay, declare *Identifiers → Device ID* (App Functionality, not linked to the user, not used
for tracking), and update the privacy manifest and [PRIVACY.md](../PRIVACY.md).

**Crash reports: not declared.** Orbithread has no crash reporting of its own. Apple gathers the reports, from users who
share analytics and from TestFlight. Apple's [App privacy details](https://developer.apple.com/app-store/app-privacy-details/)
say "You are not responsible for disclosing data collected by Apple", but also ask you to indicate data you collect
about your app from Apple's services, and they don't name crash reports. If App Store Connect or App Review asks for
them, declare *Diagnostics → Crash Data*: purpose App Functionality, not linked to the user, not used for tracking.

## Privacy manifest

Apple asks for a `PrivacyInfo.xcprivacy` with a reason for each "required reason" API an app uses. The app has
`ios/Privacy/App/PrivacyInfo.xcprivacy`; the widgets and the share extension share
`ios/Privacy/Extension/PrivacyInfo.xcprivacy`, which has the user defaults row only. The notification service
extension uses none of these APIs, and its `ios/Privacy/Push/PrivacyInfo.xcprivacy` says so. All three say no tracking
and no tracking domains.

| API category | Reason | Where |
|---|---|---|
| User defaults (`UserDefaults`, and the app group's `UserDefaults(suiteName:)`) | `CA92.1` (the app's own settings), `1C8F.1` (shared inside the app group) | `ios/Orbit/Store.swift`, `ios/Orbit/Core/OrbitOff.swift`, `ios/Orbit/Shared/AppGroup.swift` and others |
| Disk space (`volumeAvailableCapacityForImportantUsageKey`) | `E174.1` (is there room to write a file) | `ios/Orbit/TransferCenter.swift`: says so when a file doesn't fit |
| File timestamps (`contentModificationDateKey`, `contentAccessDateKey`) | `C617.1` (files inside the app's container) | `ios/Orbit/TransferCenter.swift` (old partial downloads), `ios/Orbit/NotePictureView.swift` (the picture cache) |

A new use of one of these APIs, or a change to what the app collects, needs a change to the manifest too.

## The Mac App Store build

The sandboxed Mac build (`packaging/mac/store`, [BUILDING.md](BUILDING.md)) needs its own App Privacy answers. The
desktop app's data flows are in [PRIVACY.md](../PRIVACY.md) and [TRANSPARENCY.md](TRANSPARENCY.md).

Suggested answers, for the maintainer to check before the Mac build goes to the Mac App Store:

- **Data collection:** none by us. The optional features below send data only to a service the user set up, with the
  user's own account or key, and we can't get at any of it. Orbithread's code includes no analytics, advertising or other
  vendor's SDK, which is what Apple means by "third-party partners".
- **Tracking:** no.

| Optional feature | Where the data goes | Counted as collected by us? |
|---|---|---|
| Claude features (Ask Claude, dictation cleanup, meetings) | Claude Code on the user's Mac, or on another of their paired computers if they chose one, then Anthropic, under the user's account | No |
| Home: Tuya | Tuya's cloud, with the user's own cloud project | No |
| Home: Google Drive | The user's Drive, with the user's own OAuth client | No |
| Home: Home Assistant | The address the user typed | No |
| Home: Hue discovery | Signify, one request with nothing of the user's in it | No |
| Speech models | A download from GitHub; nothing of the user's is sent | No |

Apple's page doesn't say how it treats a service the user connects, so this is our reading of its definition of
"collect". Some of these may not work in the sandboxed build ([BUILDING.md](BUILDING.md)); leave those out of the
listing.
