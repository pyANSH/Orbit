# Store listings: rules for the Microsoft Store, Google Play and the App Store

What to follow when the store pages are created and every time their text, pictures or builds change. The stores
change their forms and rules; check each point against the current console before submitting. Store-specific build
steps: [WINDOWS-STORE.md](WINDOWS-STORE.md) (Microsoft Store), [PLAY_DECLARATION.md](PLAY_DECLARATION.md) (Google
Play permissions), [BUILDING.md](BUILDING.md) (TestFlight upload).

## Every store

- **Licence and source.** Say in every listing that Orbithread is free software under the GNU GPL v3.0 or later and link
  the source: `https://github.com/pyANSH/Orbit`. The store build must be built from a tagged release whose source is
  on that page.
- **Name.** The listing name is the one the maintainer picks; don't put another company's product name into it
  (no "Orbithread for Tailscale", no "Orbithread Phone Link").
- **No "Pomodoro".** It is a registered trademark whose owner asks app makers for a licence. The feature is called
  *focus timer*; say "focus timer" in names, subtitles, descriptions, keywords, screenshots and release notes.
- **No "Dynamic Island".** It is Apple's name. Orbithread's is *the island*. Don't compare Orbithread's island to Apple's in a
  listing either.
- **Other companies' names** only to say what Orbithread works with: "works over Tailscale", "Ask Claude needs Claude
  Code on your own account", "rings your phone". Never present another product's feature as Orbithread's (Phone Link,
  AirDrop, Continuity, Find My, Quick Share), and never use another company's logo. Orbithread is not affiliated with or
  endorsed by any of them ([TRADEMARK.md](../TRADEMARK.md)).
- **Platform names.** "Orbithread for iPhone", "Orbithread for Android", "Orbithread for Windows": the platform comes after "for",
  never in front of Orbithread's name ("iPhone Orbithread") or as part of it.
- **Store badges** (README, site, social posts): only the official badge artwork from Apple, Google or Microsoft,
  unchanged, at the sizes and spacing their guidelines give, with the legal line they ask for, linking to the live
  listing. No badge before the listing is live, and no home-made "Get it on …" buttons.
- **Screenshots and video** show Orbithread's own screens. Use demo data: no real people's names, messages or numbers, no
  album art or app icons that aren't Orbithread's, no other company's logo as the main subject.
- **The natural voice is not open source.** It is an optional download under its own licence (OpenRAIL-M, with use
  restrictions). Never call it open source or free software, never bundle it in a store package, and say "optional
  download" when it is mentioned.
- **Signing.** Downloads on GitHub Releases are not signed today. With the first store release, publish the signing
  certificates' fingerprints (Android SHA-256 for the GitHub APK and for Google Play's app signing key, which differ;
  the Windows publisher; the Apple team) in the README, so anyone can check a build.

## Microsoft Store

- Partner Center → the Store listing's **Additional license terms**: "GNU General Public License v3.0 or later:
  https://github.com/pyANSH/Orbit/blob/main/LICENSE. Source code: https://github.com/pyANSH/Orbit". Without it,
  Microsoft's Standard Application License Terms apply, and they limit copying.
- The description starts by saying that Orbithread needs Tailscale (policy 10.2.4, [WINDOWS-STORE.md](WINDOWS-STORE.md)).
- Privacy policy URL: `https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md`.

## Google Play

- Play has no licence field: end the full description with "Free software under the GNU GPL v3.0 or later. Source:
  https://github.com/pyANSH/Orbit" and set the website to the repository.
- Play App Signing keeps Google's key, so the Play build and the GitHub APK can't update each other. Say so in the
  README's install section when the listing goes live.
- Permission declarations and Data safety: [PLAY_DECLARATION.md](PLAY_DECLARATION.md). Data deletion URL:
  `https://github.com/pyANSH/Orbit/blob/main/docs/DATA-DELETION.md`.

## App Store and TestFlight

- Allowed by the additional permission in [LICENSE-APPSTORE.md](../LICENSE-APPSTORE.md); keep Apple's standard
  licence agreement in App Store Connect.
- App Privacy answers and the privacy manifest: [APP_PRIVACY.md](APP_PRIVACY.md).
- Put the licence sentence and the source link at the end of the description and in TestFlight's beta app
  description; set the support URL to the repository's issues page.
- "iPhone" only as "for iPhone". Don't show Apple hardware frames that suggest Apple made the app, and don't use
  Apple-product symbols for anything but Apple products.
