# Deleting your Orbit data

*Last updated: 22 December 2026*

Orbit has **no account**, so there is no account to delete. The Orbit project runs no server for your data and
holds none of it. Everything Orbit keeps is on your own devices, and you delete it there. This page says how.
What Orbit keeps and sends is in [PRIVACY.md](../PRIVACY.md).

The project runs no push relay for the iPhone app. If you use *Notifications while closed*, the relay whose address
you typed keeps your iPhone's push token and one pair address per PC ([PRIVACY.md](../PRIVACY.md)). Turning the
switch off deletes them (below). An unused registration has no expiry date, so turn the switch off before you delete
the app, or ask whoever runs the relay.

## Delete everything

Do these steps on each device that has Orbit.

### Windows

- **Direct download:** run `Orbit.exe uninstall --purge`. It removes Orbit, its firewall rules, its registry entries
  and its data folders (`%APPDATA%\Orbit` and `%LOCALAPPDATA%\Orbit`). Without `--purge`, your settings and pairings
  stay.
- **Microsoft Store:** uninstall Orbit in *Settings → Apps → Installed apps*. Windows deletes the package's data with
  it. If you used the direct download before, also delete `%LOCALAPPDATA%\Orbit`.

### Mac

Choose **Uninstall** in Orbit's settings, or drag Orbit from Applications to the Trash. Then delete
`~/Library/Application Support/Orbit` if it is still there. Orbit's key stays in your login Keychain (`dev.orbit.mac`) until you delete
it in Keychain Access.

### Linux

Run `orbit uninstall --purge` as your user, then `sudo apt purge orbit`. The first deletes `~/.config/orbit` and
`~/.local/share/orbit`. Orbit's key stays in your keyring (Secret Service, application `orbit`) until you delete it
there, for example in GNOME's *Passwords and Keys*. More: [LINUX.md](LINUX.md#uninstall).

### Android

Uninstall Orbit (and Orbit Launcher, if you have it). Android deletes the app's data, including its offline copy of
your Orbit Notes. To keep the app but delete its data, use *Settings → Apps → Orbit → Storage → Clear storage*.

### iPhone

First remove each PC in Orbit's Settings: that deletes the copy of its token in the iPhone's Keychain. If
*Notifications while closed* is on, turn it off first: that deletes your registration on the push relay. Then
delete the app. iOS deletes its data, its widgets' data and the files in *Files › On My iPhone › Orbit*.

## Files Orbit saved in your own folders

These are ordinary folders. Uninstalling Orbit leaves them, so delete them yourself if you want to:

- files you received: `Downloads/Orbit` on a PC or an Android phone;
- screenshots saved on an Android phone: `Pictures/Orbit`;
- your Orbit Notes folder (`Documents/Orbit Vault` unless you moved it), with any meeting recordings and their
  screenshots in it.

## Delete only some data

You don't have to uninstall to delete one kind of data:

| What | How |
|---|---|
| A paired device | Unpair it in Orbit, on the PC or the phone. Its token stops working at once. |
| Clipboard history (PC) | *Settings → Clipboard → Clear history*, or turn *Clipboard history* off: that deletes the file. |
| Words Dictation learned (PC) | *Settings → Voice → Dictation → Your words → Delete all*. |
| Meeting recordings (PC) | Delete them in your notes folder. Orbit deletes their audio and screenshots after 30 days unless you changed that. |
| Google Drive for camera clips (PC) | *Sign out* in Home's Google Drive settings forgets Orbit's access. Clips already in your Drive's "Orbit Cameras" folder stay until you delete them there. |
| iPhone push | Turn off *Notifications while closed* on the iPhone. That deletes the registration on the relay and the keys on each PC. |

## Data that went to other services

Some features you turned on send data to other services ([PRIVACY.md](../PRIVACY.md#when-something-leaves-your-devices)):
Claude Code and Anthropic, other AI agents you connect, Tuya, Google Drive, Home Assistant, Tailscale, and a cloud
folder that holds your notes. Orbit can't delete data there. Use that service's own settings, or ask that company.

## Contact

Questions: open an issue at [github.com/pyANSH/Orbit](https://github.com/pyANSH/Orbit). For anything private, use
the repository's **Security** tab → **Report a vulnerability** ([SECURITY.md](../SECURITY.md)).
