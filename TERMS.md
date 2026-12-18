# Orbit terms of use

*Last updated: 18 December 2026*

These terms cover the Orbit apps (the desktop app for Windows, macOS and Linux, the Android app, Orbit Launcher and
the iPhone app) and any service the Orbit project runs. Orbit is free software. The project runs no account system
and no server for your data ([PRIVACY.md](PRIVACY.md)).

## The license comes first

Orbit is licensed under the GNU General Public License, version 3 or later ([LICENSE](LICENSE)), with the additional
terms in [NOTICE.md](NOTICE.md) and, for the iPhone app, the additional permission in
[LICENSE-APPSTORE.md](LICENSE-APPSTORE.md). These terms add no restriction to the software. You may run, study,
change and share Orbit as the license allows, for any purpose. If anything here seems to say otherwise, the license
wins.

The name "Orbit" and its logo are covered by [TRADEMARK.md](TRADEMARK.md). That page is about the name, not the code.

## No warranty

Orbit comes **as is**, without any warranty, to the extent the law allows. We make no promise that it works, that it
fits your purpose, or that it is free of errors or security problems. You use it at your own risk. Sections 15 and
16 of the license say this in full.

Orbit can lock, sleep and shut down your PCs, send texts and place calls from your phone, run commands you saved,
and switch your smart devices. Check what you turn on, and keep backups of what matters to you.

## Limitation of liability

To the extent the law allows, the maintainer and contributors are not liable for any damage that comes from using
Orbit or from being unable to use it. This includes lost data, lost work, a missed call or message, a device that
didn't wake or didn't lock, and damage to hardware or software. Section 16 of the license says this in full. Some
places don't allow these limits. There, they apply as far as the law allows.

## Using Orbit

Orbit is made for your own devices. The law where you live applies to how you use it. For example:

- Pair and control only devices that are yours or that you are allowed to use.
- Recording a meeting or a call usually needs the consent of the people in it. Orbit offers a message to tell them
  ([PRIVACY.md](PRIVACY.md#meeting-recordings)), but asking is up to you.
- Texts, calls and notifications from your phone may hold other people's data. Keep them on your own devices.

These are reminders of the law, not extra license terms.

## Other services

Some features work with services that other companies run: Tailscale, Claude Code and Anthropic, other AI agents
you connect, Tuya, Philips Hue, Home Assistant, Google Drive, Apple's push service, and the app stores. Each one has
its own terms and privacy policy, and you agree to those with that company, not with us. We don't control them and
aren't responsible for them. What Orbit sends to each, and when, is in [PRIVACY.md](PRIVACY.md).

## Services the project runs

The project runs no service that your data passes through, with one possible exception: the push relay for the
iPhone app's *Notifications while closed* preview.

> TODO(owner): say whether the maintainer runs a push relay for the official iPhone app, and at which address
> (`agent/cmd/orbit-relay` says it does; docs/spikes/IOS-PUSH.md lists it as an open decision). If no relay runs,
> delete this section's acceptable-use list.

If the maintainer runs a relay, these rules apply to that relay only:

- Use it only through Orbit, to reach your own iPhone.
- Don't try to overload it, get around its limits, read other people's pushes, or attack it. Report a security
  problem as [SECURITY.md](SECURITY.md) says.
- It is free and best effort. It has limits against abuse, and it may be slow, stop, or change at any time.
- We may block a client that breaks these rules.

These rules cover the service, not the software. You can always run your own relay from the source
([docs/spikes/IOS-PUSH.md](docs/spikes/IOS-PUSH.md)).

## App stores and package managers

Where you get Orbit can add that store's own terms for the download. They sit next to the license, and they don't
take away the rights the license gives you.

- **Apple App Store and TestFlight:** Apple's Media Services Terms and its standard Licensed Application End User
  License Agreement apply to the iPhone app you install from Apple. The GPL permits this through the additional
  permission in [LICENSE-APPSTORE.md](LICENSE-APPSTORE.md). Apple is not responsible for Orbit or its support.
- **Google Play:** Google Play's Terms of Service apply to the download and updates from Google Play.
- **Microsoft Store:** Microsoft's Store terms apply to the download. The listing's *Additional license terms* name the
  GPL, so Microsoft's standard license terms don't limit copying ([docs/STORE-LISTINGS.md](docs/STORE-LISTINGS.md)).
- **winget, Homebrew and Snap:** these deliver the same GPL release; their own terms cover their service.
- **GitHub Releases:** GitHub's terms cover the download site.

> TODO(owner): the Mac app also has an App Store / TestFlight build (`packaging/mac/store`, docs/BUILDING.md).
> LICENSE-APPSTORE.md covers only the iPhone app (`ios/`). Decide whether to extend that permission to the Mac app
> before it is published in Apple's stores.

## Support

Orbit is made by volunteers. Nobody owes you support, a fix or a new version. How to get help: [SUPPORT.md](SUPPORT.md).

## Changes to these terms

When these terms change, we update this page and the date at the top. Every earlier version is in the repository's
history. The license of a version you already have doesn't change.

## Contact

Open an issue at [github.com/pyANSH/Orbit](https://github.com/pyANSH/Orbit). For anything private, use the
repository's **Security** tab → **Report a vulnerability**: only you and the maintainers can see it
([SECURITY.md](SECURITY.md)).
