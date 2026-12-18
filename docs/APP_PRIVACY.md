# Apple App Privacy answers (draft)

*Last updated: 18 December 2026*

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
| Camera | Pairing QR code read on the iPhone; with the user's OK, video to one paired PC while Orbit is open | No: on the iPhone, or to the user's own PC |
| Microphone (audio) | Sent to one paired PC while the user uses the iPhone as its microphone | No: to the user's own PC |
| Calendar | With Calendar on: the next 24 hours of events go to the user's paired PCs | No: to the user's own PCs |
| Photos (screenshots) | With *Screenshots to your PCs* on: new screenshots go to the PC the user chose | No: to the user's own PC |
| Clipboard text | With clipboard sync on, while Orbit is open | No: to the user's own PCs |
| Files and links the user sends | To the PC the user picks | No: to the user's own PC |
| Battery level | To the user's paired PCs | No: to the user's own PCs |
| Push token, pair addresses | With *Notifications while closed* on: to the push relay the user typed, which passes sealed pushes to Apple | See below |
| Crash reports | Apple passes them on only if the user shares analytics with developers, or in TestFlight | See below |

Not used: location, contacts, health, purchases, browsing history, search history, advertising identifier.

## Suggested answers

- **Do you or your third-party partners collect data from this app?** "No, we do not collect data from this app",
  if both open points below are settled that way.
- **Tracking:** no. The app doesn't link its data with other companies' data and has no advertising identifier.
- **Privacy policy URL:** <https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md> ([PRIVACY.md](../PRIVACY.md)).
- **Data deletion:** <https://github.com/pyANSH/Orbit/blob/main/docs/DATA-DELETION.md>
  ([DATA-DELETION.md](DATA-DELETION.md)).

> TODO(owner): the push relay. If the maintainer runs a relay for the official app, it keeps each iPhone's APNs token
> and one pair address per PC, with when each was last used, until the user turns push off or Apple says the token
> is no longer valid. Decide with Apple's current definitions whether that is *Identifiers → Device ID* (purpose:
> App Functionality; not linked to the user's identity; not used for tracking) or falls outside "collected". If the
> user may only type their own relay, it is not the developer's collection.

> TODO(owner): crash reports. Confirm with Apple's current App Privacy help whether the crash reports that Apple
> itself gathers (from users who share analytics, and from TestFlight) must be declared as *Diagnostics → Crash Data*.
> Orbit adds no crash reporting of its own.

## Privacy manifest

There is no `PrivacyInfo.xcprivacy` in `ios/` yet. Apple asks for one, with a reason for each "required reason" API
the app uses. The app uses:

| API category | Where |
|---|---|
| User defaults (`UserDefaults`, and the app group's `UserDefaults(suiteName:)`) | `ios/Orbit/Store.swift`, `ios/Orbit/Shared/AppGroup.swift` |
| Disk space (`volumeAvailableCapacityForImportantUsageKey`) | `ios/Orbit/TransferCenter.swift`: room for a file before it is saved |
| File timestamps (`contentModificationDateKey`, `contentAccessDateKey`) | `ios/Orbit/TransferCenter.swift` (old partial downloads), `ios/Orbit/NotePictureView.swift` (the picture cache) |

> TODO(owner): add `PrivacyInfo.xcprivacy` to the app and each extension that uses these APIs, with reason codes
> picked from Apple's current list, and `NSPrivacyTracking` false with no tracking domains.

## The Mac App Store build

The sandboxed Mac build (`packaging/mac/store`, [BUILDING.md](BUILDING.md)) needs its own App Privacy answers. The
desktop app's data flows are in [PRIVACY.md](../PRIVACY.md) and [TRANSPARENCY.md](TRANSPARENCY.md).

> TODO(owner): write the Mac build's answers before it goes to the Mac App Store. Its optional features send data to
> services the user sets up (Claude Code, Tuya, Google Drive, Home Assistant, GitHub for speech models); decide
> with Apple's definitions which of those count.
