<!-- SPDX-License-Identifier: GPL-3.0-or-later -->

# Site extensions for the Mac Island

A site extension adds one website to the Island's Shortcuts. Use the shortcut at any time or choose
when the Island should remind you. A reminder never opens a page by itself. Orbithread ships with
no installed websites.

## Add a site

1. Save a plain JSON file on your Mac. Use a website you trust. The sample below uses a reserved
   example domain, so change the URL to a real HTTPS page before trying it.
2. In **Settings → Island → Extensions**, choose **Add extension…** and select the file.
3. Look at the full destination and every extra sign-in host. Anyone can write a name and action
   label into a file. Only add it if you recognize the addresses.
4. Click **Add**. The action appears in the Island's **Shortcuts** and in Settings. You can use
   the Settings button even if you normally hide Shortcuts. The Island itself must be on.
5. Choose the action to open the website. Sign in there if needed. The address above the page
   shows its current host. Each extension has its own website data on this Mac.

```json
{
  "version": 1,
  "id": "example.board",
  "name": "Board",
  "title": "Open board",
  "url": "https://board.example.org/projects"
}
```

The file describes the action. It cannot install scripts, start another program, choose a schedule
or grant access to Orbithread features. Changing the file on disk has no effect after import.

| Field | What to put in it |
| --- | --- |
| `version` | The number `1`. |
| `id` | A unique ID of 1 to 64 lowercase ASCII letters and digits, starting with a letter. Single dots or dashes can separate groups. |
| `name` | A display name of up to 40 characters. |
| `title` | A short action label, up to 32 characters. Put the verb first so the button stays clear on a small display. |
| `url` | An HTTPS page on a public hostname. Leave out usernames, passwords, ports, queries and fragments. IP addresses and local hostnames are unsupported. |
| `loginHosts` | Optional. Specify up to four additional exact hostnames as an array, for example `["accounts.example.org"]`. Leave this out when sign-in uses the same host. Each listed host is allowed to display a page in the window. |
| `window` | Optional. Set the preferred page size in points, for example `{"width": 640, "height": 520}`. Width can range from 320 to 1200 and height from 280 to 960. The panel fits the available screen. |

Use at most 16 KiB. Omit unused optional fields. Do not put credentials or private tokens
in a manifest. Orbithread rejects unknown fields and duplicate installations. To replace a
destination or change the allowed hosts, remove the old installation and approve the new file.

## Use the window

Use the back arrow for the previous page and the home button for the approved start page. Expand
for a larger page. The window also grows when you leave the start path. The up arrow or **⌘W**
folds the page and lets you return to it from the same action. Priority alerts fold the page so you can respond.
The Island keeps one live page.
Opening a different extension, disabling the current one or quitting Orbithread can discard
unfinished work. Save it on the website first.

If a site requires another sign-in host, a pop-up or a file upload, use **Open start page in browser**.
That opens the original address in your default browser. Its login is separate. The Island never
passes a sign-in redirect to the browser. A site can use its own JavaScript, cookies and external
resources while open. The allowed hostnames restrict top-level pages only.

## Set a schedule

Turn on **Scheduled reminders** under the extension. Set local start and end times, a daily limit
from 1 to 6 and a minimum gap of 15 to 360 minutes. Save the schedule. The settings belong to
this Mac and can span midnight. The day is the date the window starts on.

With the defaults, a 09:00 to 18:00 window has slots starting at 09:00, 12:00 and 15:00 and a
90-minute minimum gap. If the Mac wakes at 13:15, only the noon slot is eligible. The Island
waits during quiet periods, calls, meetings, screen sharing, inactivity and other interruptions.
A missed slot expires. Manual opens restart the gap without using an invitation.

- **In 20 min** asks for one follow-up inside the same window. The follow-up does not use an
  extra slot in the daily limit. The option disappears near the end of the window.
- **Skip today** stops reminders until the next scheduled day. You can still open the site yourself.
- Dismissing an invitation leaves later slots available.

The scheduler uses local time and availability. It does not check the site's contents, sign
in automatically or know whether you completed anything there.

## Turn it off or remove it

Turn off reminders to keep only the shortcut. Disable the extension to withdraw both and keep
its login. **Remove** clears the local installation, schedule and WebKit profile. If clearing
the profile fails, the action stays disabled so you can retry removal. The original JSON file,
other extensions, external browser sessions and data held by the website are separate.

For the local API and test commands, see [Protocol 68](PROTOCOL.md#68-mac-island-site-extensions).
