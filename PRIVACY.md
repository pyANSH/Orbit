# Orbithread privacy

*Last updated: 2 January 2027*

Orbithread is free, open-source software. It connects your own PCs and phones to each other. We, its maintainer and
contributors, run no Orbithread server and have no account system, so your data never reaches us and we store none of
it. What Orbithread keeps stays on your own devices. The one thing that can reach us is a crash report, and only if you
let your phone send them (see below).

We run no push relay for the iPhone app either. Its *Notifications while closed* preview works only with a relay
that you, or someone you trust, runs ([docs/spikes/IOS-PUSH.md](docs/spikes/IOS-PUSH.md)), at the address you type.
What the two in the middle see:

- **The relay** keeps, for each iPhone, a made-up pair address per PC, the push tokens Apple gave the app (one for
  notifications and, if you turned on calls, one for calls), and when each address was last used. As messages pass, it
  also sees your PCs' and your iPhone's internet addresses, and each message's time, rough size and whether it is a
  call. So it can tell when and how often your PCs reach you. It can't read what a message says, or the names of your
  PCs or agents.
- **Apple** sees that Orbithread on your iPhone got a notification or a call, when, and its size. It can't read it
  either. Apple knows whose iPhone it is, as with every app's notifications.

## Who we are

Orbithread is published at [github.com/pyANSH/Orbit](https://github.com/pyANSH/Orbit). To reach us, open an issue there.
For anything private, use the repository's **Security** tab → **Report a vulnerability**: only you and the
maintainers can see it ([SECURITY.md](SECURITY.md)).

## The short version

- No account, no sign-up, no Orbithread server.
- No analytics, no tracking, no ads. We don't sell or share anything about you.
- Your devices talk to each other directly: over your own Tailscale network, your home Wi-Fi, or Bluetooth.
- Orbithread doesn't check for updates and never updates itself.
- A few things leave your devices, each one named below, and almost all of them only when you turn them on.

## What stays on your devices

Settings, pairings, logs, clipboard history, Orbithread Notes, meeting recordings and files you receive are kept on the
device they belong to. Logs leave out message text, phone numbers and tokens; on a PC with voice on, they do note
the commands and questions you say to Orbithread.

The Board saves your widget choices, device selections and arrangement for each window size in the desktop window's
local storage. Orbithread doesn't send this layout to other devices.

With *Show code changes and output* on (off by default), a PC keeps what Claude Code changed, what its commands printed
and its replies in memory only, for the devices you let see agent messages. Orbithread hides the secrets it recognizes; it can miss some.

A live call with an AI agent, what you say and what it says, is kept in memory only, on the PC that runs the agent and on the
devices that show it. The PC forgets it at most 30 minutes after the call, except the agent's opening line, which stays in
the Agent inbox until you delete it or Orbithread restarts. Nothing of it is saved or logged by Orbithread.

A PC also keeps, in Orbithread's data folder: AI agents' questions and your answers, what agents did in your last quiet
hours for the Morning card (titles and a session's last line, until the next quiet hours; nothing of it goes to an AI), your *Ask Claude*
chats, the words Dictation learned from you, daily numbers on meetings, speech models, dictations and Claude Code calls (numbers only,
never a word or a name), your presence benchmark, and, with
*Home* on, your Home settings, camera clips and the keys for your devices (sealed with your user's key: DPAPI on
Windows, the Keychain on a Mac, the Secret Service keyring on Linux). An Android phone keeps an offline copy of your
Orbithread Notes in the app's own storage. So does the iPhone, in protected files that are left out of its backup, with a
size-limited cache of the pictures in notes you opened. Edits that aren't on a PC yet stay on the iPhone after you remove
that PC, so you can copy them. A meeting you record on the iPhone, with its marks and photos, stays there, also outside
the backup, until the PC you chose has saved it or you delete it.

The music screen (Windows, off until you turn it on) listens to what your PC plays, to put moving bars and a mood on
your screens. It keeps nothing: the sound is looked at a fraction of a second at a time, nothing is written to disk
or the log, and nothing leaves the PC. The desktop clock (Windows, off until you turn it on) shows the same control
screen page on your desktop, in a WebView2 window per display. That page comes from Orbithread on the same PC, and the
clock sends nothing anywhere.

On iPhone, the app shares your paired PCs, the last device list and a copy of each PC's pairing token with its own
widgets and share extension, on that iPhone only, so they can reach your PCs while the app is closed. Files your PCs
send to it are saved in Files › On My iPhone › Orbithread. For its Inbox the app keeps a list of what your PCs sent it
in the last 30 days (text, links, file names, agents' questions and your answers), and for Search up to 30 actions,
devices and notes (their ids and paths) you opened from it in that time. For a PC whose screen you opened it keeps the
last picture for up to 7 days, to show on that PC's page. To draw your devices it keeps a small copy of each PC's
wallpaper and of the picture you or an agent set for it. The iPhone can cut out a device picture before sending
it to the PC. A picture or wallpaper for a phone or tablet, or an accessory picture, goes to one PC. Your PCs keep it and share
it with each other and with the devices paired with them. The iPhone sends none of the rest anywhere. The Inbox and
the pictures are left out of its backup; the short list for Search is in it. Removing a PC deletes its pictures and
what it sent from the Inbox; files you saved stay in Files. A PC shows its wallpaper only to devices you paired with
it, and you can turn that off on the PC. Answers and messages to AI agents you haven't sent yet, a Morning summary you
haven't closed and references to PC screenshots still to fetch are kept in the same protected way. Your pinned shortcuts,
which actions you locked and the iPhone's name are shared with its widgets. The name goes to your PCs. iOS checks Face ID
itself: the app learns only whether it passed.

What one of your devices shares with another goes only to the devices you paired yourself, and only for the
features you turned on: notifications, texts, calls, contacts' names, files, clipboard, notes, photos and videos,
battery, location, the Wi-Fi name, your accessories' names and batteries, calendar, what's playing, the phone's
microphone and camera, screen and sound. If you choose another of your computers as *Processing device* (below), that
also means the sound of dictations and meetings, and the text of questions for Claude. It travels:

- **over Tailscale**, encrypted end to end (WireGuard). Orbithread accepts only devices on your own Tailscale account;
- **over your home Wi-Fi**, if you turn that on, encrypted (TLS 1.3, with keys checked at pairing). On it, Orbithread
  announces itself so your devices find each other; an unpaired device learns only that Orbithread is there;
- **over Bluetooth**, between devices next to each other.

**The glass shell** (Windows, off until you choose a style) shows your PC's own apps, notifications, networks, devices and
other programs' icons. All of that stays on the PC and is never written down. With *Use the Win key and Alt+Tab* on, as it is until you turn it off, it
reads your key presses to notice its few shortcuts, and keeps and sends none. Windows may ask for location access before it
lists the Wi-Fi networks around you; Orbithread works out no location from them. It never sees a Wi-Fi password.

**How a PC looks.** A PC sends the devices paired with it its form, maker and model, never a serial number, and a smaller
copy of its main screen's wallpaper, so they can show it as it is. The wallpaper goes only to devices paired with that PC;
your other PCs pass the form, maker and model on in their list of devices.
This is on by default; turn it off on the PC in Settings → General → *Show this PC's wallpaper on your other devices*. If you
choose a picture for the PC, it goes to the same devices, and the PC keeps its own copy in Orbithread's data folder until
you remove it. An AI agent on that PC can see the form, maker and model, and can change the picture.

**How your iPhone looks.** If your iPhone or iPad trusts a computer with Orbithread (the *Trust This Computer* question), that
computer reads the picture of its Home Screen now and then, icons, widgets and badges included, and shows it on the drawing of the phone.
It stays on your paired devices. *Remove wallpaper* on the phone's page stops it.

The same computer can show that phone's photos. It reads them straight from the phone while you look at them, never deletes any, and keeps
only the ones you save.

A paired PC keeps a copy of the picture and wallpaper it shows for another PC, even while that PC sleeps.
Only its own dashboard can read this copy. It clears the old copy when the other PC reports a change or you
unpair it. Pause stops these requests. For a phone or tablet you can choose a photo for the drawing’s screen.
iPhone apps can’t read your wallpaper. Orbithread sends the chosen image to your paired PC, which shares it
with your other PCs like a device picture. Privacy mode leaves these drawings and chosen pictures visible.

**Heavy work on another of your PCs** is off until you choose it (Settings → *Processing device*) and allow it on
the PC that does the work. The sound of a dictation or meeting, or the text for Claude, then goes to that paired PC, over
your home network or Tailscale only, never Bluetooth. When Tailscale can't go straight there, it uses one of its relays,
which can't read it. That PC keeps
the sound in memory and deletes it, and any text and pictures, when the job ends or fails. The recording itself stays on
the PC that made it. If the other PC can't be reached, your own PC does the work. Text for Claude still goes to Anthropic,
from that PC's Claude Code and under the account signed in there. *Keep Claude out* stops that for dictation, meetings and
questions.

**Commands for your AI agents** are off until you mark a command on one PC and allow the other PC there. An agent then
gets what that command prints, over the same two ways, and passes it to its own provider like anything else it reads.

## When something leaves your devices

Each of these is listed with what is sent and to whom. Everything not listed here stays between your own devices.

| What | When | What is sent, and to whom |
|---|---|---|
| **[Island site extensions](docs/ISLAND-EXTENSIONS.md)** (Mac) | Only after you import a local manifest and open its action | The website and the services it uses receive normal browser requests and anything you submit. A folded page can stay connected. Each extension keeps its own WebKit data on this Mac. Reminders use local settings and send nothing to the site. |
| **Tailscale** | Whenever you use Tailscale | Tailscale's service knows your devices' names and addresses, and relays traffic it can't send directly. That traffic stays end-to-end encrypted: Tailscale can't read it. [Tailscale's privacy policy](https://tailscale.com/privacy-policy) covers your Tailscale account. |
| **Speech models** (PCs) | Only when you turn on voice commands or Dictation, or install another speech model or the natural voice | Orbithread downloads the files once from the sherpa-onnx project's releases on GitHub and checks each against a fingerprint built into Orbithread. On Windows and Mac this includes the speech runtime; the Linux package carries its own. GitHub sees the download, like any download. Your voice is never sent: speech is turned into text on your PC. |
| **Ask Claude** (PCs) | Only with *Ask Claude* on, when you ask a question | The words you said after “Orbit, ask Claude” go, as text, to Claude Code on your PC (or on the PC you chose for *Claude’s answers and notes*, above), which sends them to Anthropic under your own Claude account. Claude Code may read the folder you chose and your Orbithread Notes, and search the web. Audio is never sent to Anthropic. |
| **Claude for what Orbithread doesn't know** (PCs) | Only with *Let Claude take what Orbithread doesn't know* on, when Orbithread isn't sure what you said | That sentence, as text, and the names of the commands Orbithread offers go to your Claude Code, as above. Claude Code gets no tools and keeps no conversation. Audio is never sent to Anthropic. |
| **Dictation cleanup** (PCs) | Only with *Clean up with Claude* on, after each dictation | The dictated text, with up to 150 of the words Dictation learned from you, goes to your Claude Code, as above. Audio is never sent to Anthropic. |
| **Meeting answers** (PCs) | Only when you ask for an answer during a meeting | The last few minutes of the meeting's transcript (at most about 8,000 characters) and your *Instructions for Claude in meetings* go to your Claude Code, as above. Until you ask, the transcript stays in memory on your PC. |
| **Meeting notes** (PCs) | Only with *Record meetings* and *Ask Claude* on, after a recorded meeting | The whole transcript goes to your Claude Code, which may look at the meeting's screenshots and your notes to write the notes. The audio is never sent to Anthropic. |
| **AI agents you connect** | When an agent on your PC uses Orbithread (Orbithread MCP or hooks), or you answer an agent from your phone | What Orbithread gives that agent (your answers, what you say in a live call, notes it reads) goes wherever that agent sends it. Orbithread's hooks work with Claude Code, Codex, Gemini CLI, Cursor, GitHub Copilot CLI and opencode; each sends to its own provider (for Claude Code, Anthropic). A message you write to a Claude Code session goes there too. Orbithread itself calls no AI service. |
| **Home: Tuya's cloud** (PCs) | Only with *Home* on and a Tuya cloud project you set up | Requests signed with your project's key go to Tuya's cloud in the region you picked: your device list, device states and the commands you send. Tuya sees which devices are read or switched, and when. |
| **Home: Hue discovery** (PCs) | Only when you press *Find bridges* with *Also ask Signify* ticked | One request with nothing of yours in it goes to Signify's `discovery.meethue.com`, which sees your network's public address. |
| **Home: Home Assistant** (PCs) | Only with *Home* on and Home Assistant set up | Your access token and your requests go only to the Home Assistant address you typed. If that address is on the internet, your traffic goes there. |
| **Home: Google Drive** (PCs) | Only with *Home* → Google Drive on and signed in with your own Google OAuth client | Camera clips are uploaded to an "Orbit Cameras" folder in your Drive, and old clips there are deleted. Orbithread can see only files it made. Google's privacy policy covers your Drive. |
| **Album art** (Linux) | When a music player gives a web address for its cover (Spotify does) | Orbithread downloads the picture from that address, as the player itself would. That server sees the request. |
| **Album art** (Mac) | When Cider plays a song | Orbithread downloads the small cover from Apple's cover servers (`mzstatic.com`), as Cider itself does. Apple sees the request. |
| **A notes vault in a cloud folder** | Only if you put Orbithread Notes in Google Drive, OneDrive, iCloud or another synced folder | That app uploads the folder, including any meeting recordings saved in it. Orbithread itself sends nothing to it. |
| **Phone location** (Android) | Only with location allowed (Locate, left-behind alerts) | Orbithread asks Android for the location. On phones with Google services, Android's location service is Google's and follows Google's terms. Orbithread sends nothing to Google itself and contains no Google library. While your phone is still on the same Wi-Fi, the left-behind watch asks for no location at all. |
| **Find Hub tags** (Android) | When you tap Find on a Find Hub tag | Orbithread opens Google's Find Hub app or its website. Orbithread can't ring or locate those tags itself. |
| **iPhone push** (preview) | Only with Settings → Labs → *iPhone push* on, and only for an iPhone that registered for it | An AI agent's question or call, and links, text, files and Find my phone a PC sends that iPhone, go through the push relay the iPhone registered to Apple's push service, sealed so the relay and Apple can't read them; what they do see is at the top of this page. On the iPhone it is off until you turn on *Notifications while closed* and type a relay's address. |
| **Links you open** | Only when you click or tap one | A map of a location (Google Maps), Find Hub, the Play Store or Tailscale's download page opens in your browser or that app. |
| **Crash reports** | Only if you let your phone share diagnostics | Orbithread has no crash reporting of its own. If you allowed it, Android (Google) or iOS (Apple, also in TestFlight) can pass a crash report to us: where in the code it crashed, the device model and the system version. Not your data. |
| **App stores** | If you install from Google Play or the Microsoft Store | The store installs and updates Orbithread under its own privacy policy and gives us its usual statistics, such as install counts. Downloads from GitHub show us only a download count. |

## Phone permissions

Every permission is optional. Orbithread explains each one before Android asks, and works without it; only the feature
that needs it stays off. You can take any of them back in Android's settings.

| Permission | What it is for |
|---|---|
| Notifications | Rings, files, messages and alerts from your other devices |
| Notification access | Your phone's notifications and what's playing, on your PCs |
| SMS | Read and reply to your texts on your PCs |
| Phone, call log and contacts | Who's calling, with their name; answer, decline or place calls from your PCs |
| Accessibility service *Control from your PC* | Your PC's mouse and keyboard on your phone, while that PC controls it. It reads only the text field you type in, and only when your PC types, pastes or copies there |
| Display over other apps | Drawing your PC's mouse pointer on the phone while you share the mouse. Your PC grants it over Wireless debugging; the app never asks |
| Companion devices | Bluetooth tags you pick in Android's own dialog, for left-behind alerts and where you last had them |
| Location, and location all the time | The Wi-Fi name, where your phone and accessories were last seen, left-behind alerts |
| Nearby devices (Bluetooth) | Your earbuds' battery, ringing a tag, knowing when your phone is near your PC |
| Calendar | Your next meetings on your PCs, if you turn that on |
| Photos and videos | New screenshots to your PC, and browsing your photos from your PC, if you turn those on |
| Microphone | Your phone as your PC's microphone, while you use it; and your spoken answer to an AI agent, after you tap Speak (on a call it then listens a few seconds more for “yes, send”). In a live call you answered by voice it stays on until you hang up, mute it or go on in text, also with the screen off, and a notification shows that the whole time. Your phone writes down what you say, or your own PC does when the phone can't; the sound goes nowhere else and isn't kept. An agent's question is read aloud by a voice on the phone, never one that needs the internet |
| Camera | Scanning a PC's pairing code, and your phone's camera on your PC, while you use it |
| Do Not Disturb access | Do Not Disturb and focus set from your PC |
| Screen capture (asked each time) | Your phone's screen, or its sound, on your PC |
| Unrestricted battery, full-screen alerts | Rings and calls that arrive while the phone sleeps |

The iPhone app asks for the camera when you open its pairing scanner (the Camera app scans the code too) or when a
PC asks to use the iPhone's camera and you allow it (the video goes only to that PC, while Orbithread is open), for Local
Network only when you turn on Home network or scan a code from a PC without Tailscale, for the microphone only when
you use the iPhone as a PC's microphone (the sound goes only to that PC, and only while that screen is open, unless you
allow it in the background) or record a meeting (it goes only to the PC you chose), for the
calendar only when you turn on Calendar (your next 24 hours of meetings go to your PCs), for photos only when you
turn on *Screenshots to your PCs* (new screenshots go to the PC you chose) or, to add pictures only, when you save a PC's
screenshot or turn on *Receive PC screenshots*, for Face ID only when you lock actions, and for notifications only when you turn
on *Notifications while closed*. With clipboard sync on, text you copy goes to your PCs while Orbithread is open; iOS asks
before Orbithread reads it, unless you allowed pasting in Settings. On a PC, what Orbithread asks
for (microphone for voice, Accessibility and Screen Recording on a Mac, one firewall rule on Windows) and why is in
[docs/TRANSPARENCY.md](docs/TRANSPARENCY.md).

## Meeting recordings

Recording is off until you turn on *Record meetings* on a PC. Before anything is saved, Orbithread offers a message you
can paste into the meeting chat to tell the others, and waits for **Start recording**; **Skip** deletes that
meeting's recording. Recording other people usually needs their consent, and asking for it is up to you. Recordings
are saved in your Orbithread Notes folder on your PC; the audio and screenshots are deleted after 30 days unless you
change that.

## Deleting everything

- **Unpair a device** in Orbithread to cut it off at once: its token stops working.
- **Windows:** `Orbit.exe uninstall --purge` removes Orbithread and its data folders. From the Microsoft Store, uninstall
  Orbithread in *Settings → Apps*; Windows deletes the package's data with it.
- **Linux:** `orbit uninstall --purge`, then remove the package. Orbithread's key stays in your keyring (Secret Service,
  application `orbit`) until you delete it there.
- **Mac** — Remove any site extensions in *Settings → Island → Extensions* first. This clears
  their local WebKit profiles. Accounts at those websites and other browsers' data are separate.
  Then delete Orbithread and `~/Library/Application Support/Orbit`. Orbithread's key stays in your
  login Keychain (`dev.orbit.mac`) until you delete it in Keychain Access.
- **Android and iPhone:** uninstall the app; the system deletes its data. On iPhone, remove each PC in Settings
  first: that also deletes the copy of its token in the iPhone's Keychain.
- Files sent to you (`Downloads/Orbit`), screenshots saved on a phone (`Pictures/Orbit`) and your Orbithread Notes
  folder (with any meeting recordings) are ordinary folders. They stay until you delete them.

We hold none of your data, so there is nothing to ask us to delete. Step by step, per device:
[docs/DATA-DELETION.md](docs/DATA-DELETION.md).

## Terms

Using Orbithread is covered by the [terms of use](TERMS.md).

## Children

Orbithread isn't made for children. It sends us nothing about anyone, children included.

## Changes to this page

When Orbithread changes what it sends or keeps, we update this page and the date at the top. Every earlier version is in
the repository's history.
