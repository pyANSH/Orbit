# Orbithread name and official releases

Orbithread's source code is free software under the **GNU General Public License v3.0 or later** ([LICENSE](LICENSE)). You
may use, study, change and share it under that license. The iPhone and Mac apps may also be published through Apple's App
Store and TestFlight under the additional permission in [LICENSE-APPSTORE.md](LICENSE-APPSTORE.md).

The license covers the code. It does **not** cover:

- **The name "Orbithread"** as the name of this app, together with its logo and icons in `design/` and `agent/assets/`
  when they identify the official app. "Orbithread" is an unregistered mark of the maintainer; it is not a registered
  trademark. The app was called "Orbit" up to version 5.1.7.
- **Official signed releases**: the builds published on this repository's GitHub Releases page and in the official
  store listings (Microsoft Store, Google Play, Apple's App Store and TestFlight), signed with the maintainer's keys:
  the Android app signing key and the Apple / Microsoft signing identities.

These belong to the maintainer of the official Orbithread repository. The name, and the logo as the mark of the official app,
may not be used to sell or advertise a product or service, other than referring to Orbithread itself as described below.

**Official** means built from this repository and published by the maintainer: on this repository's Releases page
or in a store listing the maintainer runs, signed with the maintainer's keys. Anything else, including an unchanged
build from someone else, is not the official app.

The logo (a ring with Orbithread's island, the pill, riding it; `design/logo*.svg`, made by `design/gen-logo.py`) is
Orbithread's own drawing, made for it, and belongs to the maintainer like the name. Its files are part of Orbithread's source
under the GPL, so a fork may keep them in its source tree; what is reserved is using the logo, with or without the
name, to present a build as the official Orbithread app. A fork that distributes its builds uses its own logo (below).

## Other companies' names

Orbithread names other products only to say what it works with or compares itself to: Tailscale, Claude and Claude Code,
Windows, macOS, Android, iPhone, Apple's App Store and TestFlight, Microsoft Store, Google Play, Google's Find Hub,
VB-CABLE and others. They are trademarks of their owners. Orbithread
is an independent project, not affiliated with or endorsed by any of them.

## What this means for forks

You're welcome to fork Orbithread. If you **distribute** a modified version (a download, a store listing, a package in a
repository):

1. **Use a different name** and your own logo, so nobody mistakes your build for the official Orbithread. "Based on
   Orbithread" or "a fork of Orbithread" in your description is fine and appreciated.
2. **Sign it with your own keys.** Generate your own keystore and signing identities
   ([CONTRIBUTING.md → Signing your own builds](CONTRIBUTING.md#signing-your-own-builds)), so your builds are never
   mistaken for official ones. Android only installs an APK over an app signed with the same key, so a fork can't
   replace the official Android app, and the official app can't replace yours. That separation is intentional.
3. **Change the identifiers** that would collide with the official app: the Android `applicationId` (`dev.orbit`),
   the Windows package identity and AppUserModelID, the macOS/iOS bundle identifiers, and the project URL
   (`ORBIT_URL`).
4. Keep the GPL obligations: ship the license, give your users the source of your version, and keep the existing
   copyright and license notices.
5. **Apple's App Store and TestFlight** are open to forks of the iPhone and Mac apps under
   [LICENSE-APPSTORE.md](LICENSE-APPSTORE.md), with your own name, logo, bundle identifier and Apple developer
   account.

## What you can do without asking

- Build Orbithread from source for yourself, your family or your organisation, with or without changes, and call it
  Orbithread while it isn't redistributed.
- Write about Orbithread, link to it, review it, make videos and tutorials, and use the name to refer to the official
  project ("works with Orbithread", "made for Orbithread").
- Package the **unmodified** official source for a Linux distribution under the Orbithread name, as long as the package
  says it's a community build (not signed by the maintainer) and the name isn't used for a modified version.

If you're unsure, open an issue and ask.
