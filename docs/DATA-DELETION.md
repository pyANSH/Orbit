# Deleting your Orbithread data

*Last updated: 26 December 2026*

Orbithread has **no account**, so there is no account to delete. The Orbithread project runs no server for your data and
holds none of it. Everything Orbithread keeps is on your own devices, and you delete it there. This page says how.
What Orbithread keeps and sends is in [PRIVACY.md](../PRIVACY.md).

The project runs no push relay for the iPhone app. If you use *Notifications while closed*, the relay whose address
you typed keeps your iPhone's push tokens and one pair address per PC ([PRIVACY.md](../PRIVACY.md)). Turning the
switch off deletes them (below); removing a PC on the iPhone deletes that PC's address. An unused registration has no expiry date, so turn the switch off before you delete
the app, or ask whoever runs the relay.

## Delete everything

Do these steps on each device that has Orbithread.

### Windows

- **Direct download:** run `Orbit.exe uninstall --purge`. It removes Orbithread, its firewall rules, its registry entries
  and its data folders (`%APPDATA%\Orbit` and `%LOCALAPPDATA%\Orbit`). Without `--purge`, your settings and pairings
  stay.
- **Microsoft Store:** uninstall Orbithread in *Settings → Apps → Installed apps*. Windows deletes the package's data with
  it. If you used the direct download before, also delete `%LOCALAPPDATA%\Orbit`.

### Mac

Before uninstalling, remove each [Island site extension](ISLAND-EXTENSIONS.md) in
**Settings → Island → Extensions** to clear its WebKit profile. Delete the original manifest
file separately if you no longer want it.

Choose **Uninstall** in Orbithread's settings, or drag Orbithread from Applications to the Trash. Then delete
`~/Library/Application Support/Orbit` if it is still there. Orbithread's key stays in your login Keychain (`dev.orbit.mac`) until you delete
it in Keychain Access.

### Linux

Run `orbit uninstall --purge` as your user, then `sudo apt purge orbit`. The first deletes `~/.config/orbit` and
`~/.local/share/orbit`. Orbithread's key stays in your keyring (Secret Service, application `orbit`) until you delete it
there, for example in GNOME's *Passwords and Keys*. More: [LINUX.md](LINUX.md#uninstall).

### Android

Uninstall Orbithread (and Orbithread Launcher, if you have it). Android deletes the app's data, including its offline copy of
your Orbithread Notes. To keep the app but delete its data, use *Settings → Apps → Orbithread → Storage → Clear storage*.

### iPhone

First remove each PC in Orbithread's Settings: that deletes the copy of its token in the iPhone's Keychain. If
*Notifications while closed* is on, turn it off first: that deletes your registration on the push relay. Then
delete the app. Removing a PC also deletes what it sent to the Inbox and the last picture of its screen, its wallpaper and its picture. iOS deletes the app's data, its widgets' data and the files in *Files › On My iPhone › Orbithread*.

## Files Orbithread saved in your own folders

These are ordinary folders. Uninstalling Orbithread leaves them, so delete them yourself if you want to:

- files you received: `Downloads/Orbit` on a PC or an Android phone;
- screenshots saved on an Android phone: `Pictures/Orbit`;
- your Orbithread Notes folder (`Documents/Orbit Vault` unless you moved it), with any meeting recordings and their
  screenshots in it.

## Delete only some data

You don't have to uninstall to delete one kind of data:

| What | How |
|---|---|
| Island site extension (Mac) | *Settings → Island → Extensions → Remove* clears the local profile, installation and reminder history. An external browser keeps its own cookies. Contact the site to delete an account there. |
| Board layout (PC) | Choose *Customise → Layouts → Hub* to replace your saved arrangement and device selections. Quit Orbithread to clear its undo history. |
| A paired device | Unpair it in Orbithread, on the PC or the phone. Its token stops working at once. |
| Clipboard history (PC) | *Settings → Clipboard → Clear history*, or turn *Clipboard history* off: that deletes the file. |
| A phone or tablet wallpaper or a device picture | On a PC, open the device → *More → Change its picture → Remove wallpaper* or *Remove picture*. For this iPhone, use *Settings → This iPhone → Picture*. Paired PCs take the removal when they next connect. The original photo stays in your library. |
| Cached images of another PC | Unpair it, or remove the picture or stop sharing the wallpaper there. Other PCs clear the old copy when they next hear from it. |
| The picture you chose for a PC | *Settings → General → How this PC looks → Remove picture* on that PC. |
| Words Dictation learned (PC) | *Settings → Voice → Dictation → Your words → Delete all*. |
| Meeting recordings (PC) | Delete them in your notes folder. Orbithread deletes their audio and screenshots after 30 days unless you changed that. |
| Google Drive for camera clips (PC) | *Sign out* in Home's Google Drive settings forgets Orbithread's access. Clips already in your Drive's "Orbit Cameras" folder stay until you delete them there. |
| iPhone push | Turn off *Notifications while closed* on the iPhone. That deletes the registration on the relay and the keys on each PC. |

## Data that went to other services

Some features you turned on send data to other services ([PRIVACY.md](../PRIVACY.md#when-something-leaves-your-devices)):
Claude Code and Anthropic, other AI agents you connect, Tuya, Google Drive, Home Assistant, Tailscale, and a cloud
folder that holds your notes. Orbithread can't delete data there. Use that service's own settings, or ask that company.

## Contact

Questions: open an issue at [github.com/pyANSH/Orbit](https://github.com/pyANSH/Orbit). For anything private, use
the repository's **Security** tab → **Report a vulnerability** ([SECURITY.md](../SECURITY.md)).
