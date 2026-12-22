// SPDX-License-Identifier: GPL-3.0-or-later
// Settings categories and the search index (Settings.svelte). One category shows at a time: a sidebar on a wide
// window, a list you open on a narrow one. Every row of every category has an item here, so search finds it. Deep links (ui.sheetArg, "settings:<anchor>") name a category or a row
// inside one; catOf maps either to the category it was made in, placeOf to the page it is on now (a row of a
// feature is on that feature's page: "feature pages" below).

import { FEATURE_UI, featureIds, featuresHere } from './features';
import { ALWAYS_ON, WHOLE, partWords, partsOf, shownHere, shownOf } from './featuregroups';

export interface SettingsHost { mac: boolean; Here: string; login: string; hello: string; osName?: string; os?: string }

export interface SettingsCat { id: string; label: string; icon: string; group: string; words: string }

// A setting the search finds. anchor = the row's element id without "s-"; none opens the category at its top.
// feat: the feature the row belongs to (Settings → Features, lib/features.ts): the row is on that feature's page, and
// while the feature is off the row is hidden and search says it's turned off in Features. always: the row works whatever
// the feature's switch says (the power saver on Coding and power's page), so it shows while the feature is off too.
export interface SettingsItem { cat: string; label: string; anchor?: string; words?: string; feat?: string; always?: boolean }

// The sidebar's groups in order: Features, the devices, this computer ("pc": its label is the host's "This PC" /
// "This Mac"), then "More" for a section that still has rows of its own on some computer (the sections whose rows
// all moved to feature pages aren't listed, sectionGone), and About apart at the end. '' and 'end' have no heading.
export const GROUPS: { id: string; label: string }[] = [
  { id: '', label: '' }, { id: 'devices', label: 'Devices' }, { id: 'pc', label: 'This PC' }, { id: 'more', label: 'More' }, { id: 'end', label: '' },
];

// Ids are deep links too ("settings:modules"), so an old id keeps its meaning when the label or group changes.
export const CATS: SettingsCat[] = [
  { id: 'features', label: 'Features', icon: 'toggle', group: '', words: 'features turn on off enable disable switch use what orbit can do add' }, // lib/features.ts
  { id: 'general', label: 'General', icon: 'settings', group: 'pc', words: 'this pc this mac computer' },
  // the control screen (PROTOCOL 55, ControlScreenSettings.svelte): a page of its own (it was the end of General)
  { id: 'control', label: 'Control screen', icon: 'monitor', group: 'pc', words: 'control screen second monitor display small screen side screen agent monitor agents dashboard panel kiosk macro pad control deck edge light alerts' },
  { id: 'look', label: 'Appearance', icon: 'sun', group: 'pc', words: 'look theme colour color customise customize home blocks order background wallpaper' },
  { id: 'privacy', label: 'Privacy mode & pause', icon: 'hide', group: 'pc', words: 'private screen share sharing presenting meeting pause break' },
  // Orbit power saver (PROTOCOL 18, SaverSettings.svelte): part of Coding and power's page; a section only where this
  // computer has no coding mode (Linux)
  { id: 'saver', label: 'Power saver', icon: 'eco', group: 'pc', words: 'power saver eco save power battery saver energy low power' },
  { id: 'perms', label: 'Permissions', icon: 'shield', group: 'pc', words: 'privacy access allow security app lock' },
  // Do Not Disturb, the one place for it: phones, notifications and AI agents (MiscSettings.svelte)
  { id: 'misc', label: 'Miscellaneous', icon: 'moon', group: 'pc', words: 'other misc do not disturb dnd quiet' },
  { id: 'keys', label: 'Keyboard shortcuts', icon: 'keyboard', group: 'pc', words: 'keys hotkeys shortcut' },
  // everything Orbit can be told, as one JSON file (SettingsFile.svelte)
  { id: 'file', label: 'Settings file', icon: 'file', group: 'pc', words: 'json export import backup advanced every setting' },
  { id: 'pair', label: 'Add a phone or PC', icon: 'qr', group: 'devices', words: 'add a phone pair device new pc computer code qr' },
  { id: 'paired', label: 'Paired devices', icon: 'link', group: 'devices', words: 'trust unpair' },
  { id: 'screen', label: 'Screen sharing', icon: 'monitor', group: 'more', words: 'screen view control remote desktop phone' },
  { id: 'modules', label: 'Calls & notifications', icon: 'bell', group: 'more', words: 'modules features phone' },
  { id: 'island', label: 'Island', icon: 'app_window', group: 'more', words: 'media island notch' },
  { id: 'sync', label: 'Sync & automation', icon: 'swap', group: 'more', words: 'rules triggers' },
  { id: 'clips', label: 'Clipboard & screenshots', icon: 'clipboard', group: 'more', words: 'copy paste' },
  { id: 'notes', label: 'Notes', icon: 'note', group: 'more', words: 'vault obsidian markdown files databases' },
  { id: 'ai', label: 'AI agents', icon: 'sparkles', group: 'more', words: 'mcp claude codex ai' },
  { id: 'conn', label: 'Connections', icon: 'wifi', group: 'devices', words: 'network' },
  { id: 'integrations', label: 'Integrations', icon: 'puzzle', group: 'more', words: 'developer voice speech microphone' },
  { id: 'about', label: 'About', icon: 'help', group: 'end', words: 'version' },
];

// Settings opens on Features unless a deep link names another page.
export const DEFAULT_CAT = 'features';

// groupLabel: a sidebar group's heading on this computer ("This Mac" on a Mac).
export const groupLabel = (id: string, h: { Here: string }) => (id === 'pc' ? h.Here : GROUPS.find((g) => g.id === id)?.label || '');

// Settings only Windows has: their rows are drawn only there (the agent supports them on Windows only, or the markup
// says host.win), so a Mac's and Linux's index leave them out and search doesn't offer them. Nothing else is left out of
// any computer's index (test/settings.test.ts pins this list; test/pagerows.test.ts checks the markup's Windows-only rows).
export const WIN_ONLY = new Set(['control-display', 'control-open', 'control-startup', 'control-window', 'music', 'music-on', 'music-mood', 'music-control', 'deskclock', 'deskclock-on', 'deskclock-place', 'deskclock-size', 'deskclock-display', 'n-gaming-auto', 'i-status', 'screen-admin', 'voice-claude-where', 'voice-claude-distro',
  'voice-claude-wsldir', 'voice-record-shots']);

export function settingsItems(h: SettingsHost): SettingsItem[] {
  const all = allItems(h);
  return (h.os || (h.mac ? 'darwin' : 'windows')) === 'windows' ? all : all.filter((i) => !i.anchor || !WIN_ONLY.has(i.anchor));
}

// partSwitches: on the page of a feature with several parts here, the switch row of each part whose switch isn't one
// of its settings' rows already (FEATURE_UI.master): Settings.svelte draws it ("s-part-<id>") above the part's rows.
// Its index item names the part (feat), so search finds a part by its own name ("shared mouse", "phone screen").
export function partSwitches(os: string): { id: string; name: string; line: string }[] {
  return shownHere(os).filter((f) => f.parts.length > 1 && !WHOLE.has(f.id)).flatMap((f) => f.parts.filter((p) => !FEATURE_UI[p]?.master).map((p) => ({ id: p, ...partWords(p, os) })));
}

function allItems(h: SettingsHost): SettingsItem[] {
  const os = h.osName || (h.mac ? 'macOS' : 'Windows');
  const sys = h.os || (h.mac ? 'darwin' : 'windows');
  const names = new Map(featuresHere(sys).map((f) => [f.id, f.name]));
  return [
    { cat: 'features', label: 'Turn features on or off', words: 'features enable disable switch' },
    // each shown feature's row on the page (FeaturesSettings.svelte, id "s-feature-<id>"): never hidden, it's how a
    // feature comes back. Its parts' names are its words: "clipboard history" and "dictation" find Clipboard and Voice.
    ...shownHere(sys).map((f) => ({ cat: 'features', label: f.name, anchor: `feature-${f.id}`,
      words: `turn on off feature ${f.parts.map((p) => names.get(p) || '').join(' ')}` })),
    ...partSwitches(sys).map((p) => ({ cat: 'features', label: p.name, anchor: `part-${p.id}`, words: `turn on off ${names.get(p.id) || ''}`, feat: p.id })),
    { cat: 'general', label: 'Name', anchor: 'name', words: 'rename' },
    { cat: 'general', label: 'Type', anchor: 'type', words: 'pc laptop kind' },
    { cat: 'general', label: h.login, anchor: 'login', words: 'autostart startup boot login' },
    { cat: 'general', label: 'Quick search', anchor: 'quick', words: 'hotkey shortcut launcher global keyboard', feat: 'quick-search' },
    { cat: 'general', label: 'Run setup again', anchor: 'setup', words: 'onboarding firewall check' },
    // what a phrase does, said or typed (OwnCommands.svelte): only where Orbit has voice, whose agent keeps the list
    ...(names.has('voice') ? [{ cat: 'general', label: 'Your own commands', anchor: 'voice-own', words: 'own commands phrase phrases custom add remember voice say type', feat: 'quick-search' }] : []),
    // the control screen (PROTOCOL 55, ControlScreenSettings.svelte): its own page. Its own window on a display you pick is
    // Windows only (WIN_ONLY); every computer shows it in its Orbit window and as the desk clock (55.5)
    { cat: 'control', label: 'Control screen', anchor: 'control', words: 'control screen second monitor display small screen side screen dashboard panel kiosk macro pad control deck agent monitor' },
    { cat: 'control', label: 'Control screen display', anchor: 'control-display', words: 'control screen monitor display pick second small side' },
    { cat: 'control', label: 'Keep the control screen on top', anchor: 'control-window', words: 'control screen always on top window black see-through transparent behind back desktop look' },
    { cat: 'control', label: 'Open the control screen', anchor: 'control-open', words: 'control screen open now close' },
    { cat: 'control', label: 'Open the control screen when Orbithread starts', anchor: 'control-startup', words: 'control screen startup start boot login always' },
    { cat: 'control', label: 'Show the control screen in this window', anchor: 'control-here', words: 'control screen desk clock this window full screen here mac linux laptop old tablet' },
    { cat: 'control', label: 'Control screen preview', anchor: 'control-preview', words: 'control screen preview look layout picture' },
    { cat: 'control', label: 'Desk clock', anchor: 'control-desk', words: 'desk clock bedside alarm clock small screen display panel big time clock only old tablet phone 3.5 5 7 inch' },
    // the music screen and the desktop clock (PROTOCOL 58, MusicSettings.svelte): Windows only
    { cat: 'control', label: 'Music screen', anchor: 'music', words: 'music screen songs visualizer bars spectrum equalizer now playing cover art mood theme party', feat: 'music' },
    { cat: 'control', label: 'Music screen on or off', anchor: 'music-on', words: 'music screen on off songs visualizer equalizer bars now playing mood colours', feat: 'music' },
    { cat: 'control', label: 'Music mood theme', anchor: 'music-mood', words: 'mood theme calm sad melancholy upbeat pop energetic edm party colours', feat: 'music' },
    { cat: 'control', label: 'Music takes over the control screen', anchor: 'music-control', words: 'music take over control screen roles screens equalizer bars now playing', feat: 'music' },
    { cat: 'control', label: 'Desktop clock', anchor: 'deskclock', words: 'desktop clock widget wallpaper desktop behind windows single screen one monitor control screen' },
    { cat: 'control', label: 'Show the clock on the desktop', anchor: 'deskclock-on', words: 'desktop clock widget wallpaper show on desktop behind windows control screen' },
    { cat: 'control', label: 'Desktop clock place', anchor: 'deskclock-place', words: 'desktop clock corner top left right bottom whole desktop full' },
    { cat: 'control', label: 'Desktop clock size', anchor: 'deskclock-size', words: 'desktop clock size small medium large' },
    { cat: 'control', label: 'Desktop clock display', anchor: 'deskclock-display', words: 'desktop clock display monitor every all main' },
    { cat: 'control', label: 'Control screen clock', anchor: 'control-clock', words: 'control screen clock style seconds 12 24 hour digital thin mono dot matrix flip time' },
    { cat: 'control', label: 'Control screen blocks and their order', anchor: 'control-blocks', words: 'control screen blocks order columns arrange move show hide agents media shortcuts home phones notifications landscape' },
    { cat: 'control', label: 'Control screen on a display taller than wide', anchor: 'control-portrait', words: 'control screen portrait vertical tall rotated order blocks' },
    { cat: 'control', label: 'Control screen clock only when not used', anchor: 'control-idle', words: 'control screen clock idle rest sleep screensaver only clock time untouched' },
    { cat: 'control', label: 'What takes the whole control screen', anchor: 'control-takeover', words: 'control screen takeover full screen calls questions notifications' },
    { cat: 'control', label: 'Agent alerts on the control screen', anchor: 'control-alerts', words: 'control screen agent alerts edge light glow flash sound done your turn caution urgent level' },
    { cat: 'control', label: 'Control screen film mode', anchor: 'control-film', words: 'control screen film mode movie video full screen quiet dim' },
    { cat: 'control', label: 'Control screen layout file', anchor: 'control-layout', words: 'control screen layout file import export reset json columns blocks customise customize edit' },
    { cat: 'look', label: 'Theme', anchor: 'theme', words: 'dark light system mode' },
    { cat: 'look', label: 'Colour', anchor: 'colour', words: 'color accent palette' },
    { cat: 'look', label: 'Home page', anchor: 'home-look', words: 'customise customize home background wallpaper blocks order cards bubble tiles size' },
    { cat: 'privacy', label: 'Privacy mode', anchor: 'privacy-mode', words: 'private hide notifications texts sms codes clipboard previews island presenting' },
    { cat: 'privacy', label: 'Turn on while I share my screen', anchor: 'privacy-auto', words: 'automatic auto screen share sharing zoom teams meet presenting' },
    { cat: 'privacy', label: 'Pause Orbithread', anchor: 'pause', words: 'pause break off stop resume hours' },
    ...(names.has('island') ? [{ cat: 'privacy', label: 'Show the island in screen shares', anchor: 'i-share', words: 'hide island screen share sharing screenshots' }] : []),
    { cat: 'saver', label: 'Orbithread power saver', anchor: 'saver', words: 'power saver eco save power battery saver energy low power quiet voice', feat: 'coding', always: true },
    { cat: 'saver', label: 'Turn on by itself on battery', anchor: 'saver-auto', words: 'power saver automatic auto battery low charger percent', feat: 'coding', always: true },
    { cat: 'perms', label: 'Lock Orbithread', anchor: 'lock', words: `pin password ${h.hello}` },
    { cat: 'perms', label: 'Permissions', words: 'allow ask deny accessibility screen recording microphone notifications' },
    { cat: 'perms', label: `${os} permissions`, anchor: 'perms-os', words: 'system os' },
    { cat: 'perms', label: 'What each device may do', anchor: 'perms-devices', words: 'device phone trust level' },
    { cat: 'pair', label: 'Pairing code', anchor: 'pair', words: 'qr code phone tablet scan' },
    { cat: 'pair', label: 'Other PCs you can reach from anywhere', anchor: 'agents', words: 'pc mac computer tailscale tailnet away' },
    { cat: 'pair', label: 'Pair with a PC on your home network', anchor: 'agents-lan', words: 'pc mac computer lan wifi local code' },
    { cat: 'paired', label: 'Paired devices', anchor: 'paired', words: 'unpair remove rename label' },
    { cat: 'paired', label: 'Trust level', anchor: 'paired', words: 'trust full control ask' },
    { cat: 'paired', label: 'Hidden devices', anchor: 'hidden', words: 'hidden unhide show' },
    { cat: 'screen', label: 'Admin mode', anchor: 'screen-admin', words: 'administrator admin uac elevated prompts', feat: 'screen' },
    // how this PC controls each phone (components/PhoneControlSettings.svelte, CTRL-CONTRACT): the Orbit app or Wireless debugging
    { cat: 'screen', label: 'Phone apps open', anchor: 'phone-apps', words: 'phone screen android app apps window own separate mirror shortcut quick search', feat: 'phone-screen' },
    // Shared mouse and keyboard (components/ShareMouse.svelte, SHARE-CONTRACT): where the devices are around this PC's screens
    // what to allow first (SHAREX-CONTRACT 3 "needs"): its words are this system's
    { cat: 'screen', label: 'Allow Orbithread to share the mouse', anchor: 'share-needs', feat: 'sharemouse',
      words: `shared mouse keyboard permission permissions allow ${h.mac ? 'accessibility input monitoring privacy security system settings' : h.os === 'linux' ? 'input devices udev rule terminal command wayland x11 desktop' : ''}` },
    { cat: 'screen', label: 'How the mouse goes to a device', anchor: 'share-how', words: 'shared mouse cursor pointer move side edge arrow keys ctrl alt jump wayland', feat: 'sharemouse' },
    { cat: 'screen', label: 'Bring the mouse back', anchor: 'share-back', words: `shared mouse cursor pointer keyboard back return ctrl alt esc escape stuck shortcut${h.mac ? ' control option' : ''}`, feat: 'sharemouse' },
    { cat: 'screen', label: 'Where your devices are', anchor: 'share-arrange', words: 'control phone wireless debugging without adb orbit app accessibility how way copy paste brightness sound shared mouse cursor pointer keyboard arrange arrangement place position side drag screen monitor display phone pc move layout desk', feat: 'sharemouse' },
    { cat: 'screen', label: 'Pointer size', anchor: 'share-pointer', words: 'mouse cursor pointer size big bigger large small accessibility every device all devices reset', feat: 'sharemouse' },
    { cat: 'modules', label: 'Calls', anchor: 'm-calls', words: 'phone call answer sms text reply', feat: 'calls' },
    { cat: 'modules', label: 'Notifications', anchor: 'm-notifs', words: 'mirror sms', feat: 'notifications' },
    { cat: 'misc', label: 'Do Not Disturb on every device', anchor: 'dnd', words: 'dnd quiet focus silence mute sync follow phone agents' },
    { cat: 'misc', label: 'Quiet hours', anchor: 'popups-quiet', words: 'do not disturb dnd night sleep schedule silence notifications agents mcp claude' },
    { cat: 'misc', label: 'Pause', anchor: 'popups-pause', words: 'do not disturb dnd focus snooze quiet mute silence hour tomorrow notifications agents' },
    { cat: 'keys', label: 'Keyboard shortcuts', anchor: 'keys', words: 'keys hotkeys shortcut shortcuts change global dictation dictate hold hands-free meeting recording claude chat conversation terminal language quick search launcher opens voice conflict' },
    { cat: 'keys', label: 'The shortcut opens', anchor: 'quick-opens', words: 'quick search shortcut opens listens voice search box push to talk' },
    { cat: 'file', label: 'Export settings', anchor: 'file-export', words: 'settings file json save copy backup download' },
    { cat: 'file', label: 'Import settings', anchor: 'file-import', words: 'settings file json load restore apply' },
    { cat: 'file', label: 'Let an AI agent change settings', anchor: 'file-prompt', words: 'settings file json prompt claude codex copy instructions customise customize' },
    { cat: 'island', label: 'Show the island', anchor: 'i-media', words: 'media island now playing music song off include this pc pop up new songs', feat: 'island' },
    { cat: 'island', label: 'Hide it at rest', anchor: 'i-rest', words: 'hidden hide line notch tucked away', feat: 'island' },
    { cat: 'island', label: 'Status, listen and record', anchor: 'i-status', words: 'dots bar icons beside dictate dictation record meeting mic', feat: 'island' },
    { cat: 'sync', label: 'Your triggers', anchor: 'triggers', words: 'smart triggers rules automation automate bedtime leave home battery', feat: 'automation' },
    // the built-in ones (BuiltIns.svelte), listed like triggers
    ...(names.has('calendar') ? [{ cat: 'sync', label: 'Meeting reminder', anchor: 'i-meet', words: 'calendar meeting reminders join island built in', feat: 'calendar' },
      { cat: 'sync', label: 'Meeting wake-up', anchor: 'i-wake', words: 'calendar meeting call ready idle work wake me before built in', feat: 'calendar' }] : []),
    { cat: 'sync', label: 'Phone left home', anchor: 'c-left', words: 'left behind wifi away notice device leaves home tell me built in', feat: 'automation' },
    { cat: 'sync', label: 'Left behind and low battery', anchor: 'b-left', words: 'left behind battery alerts low alert forget phone built in', feat: 'automation' },
    { cat: 'clips', label: 'Clipboard history', anchor: 'clip-history', words: 'clips copy paste', feat: 'clip-history' },
    { cat: 'modules', label: 'Sync codes', anchor: 'clip-codes', words: 'otp one-time code sms 2fa island copy', feat: 'notifications' },
    { cat: 'clips', label: 'Save files to', anchor: 'files-folder', words: 'folder downloads save where received photos screenshots taildrop drive change', feat: 'files' },
    { cat: 'notes', label: 'Vault folder', anchor: 'n-dir', words: 'notes folder location obsidian documents google drive backup cloud', feat: 'notes' },
    { cat: 'notes', label: 'Notes on my PCs', anchor: 'n-sync', words: 'notes vault sync files share', feat: 'notes' },
    { cat: 'ai', label: 'Connect an agent', anchor: 'n-ai', words: 'mcp claude codex agents notes databases setup', feat: 'agents' },
    { cat: 'ai', label: 'Orbithread MCP connection', anchor: 'n-link', words: 'mcp agents allow revoke token connect claude codex', feat: 'agents' },
    { cat: 'ai', label: 'Agents on other machines', anchor: 'n-remote', words: 'remote server vm cloud laptop raspberry pi ssh tailscale agent-pair mcp claude codex agents', feat: 'agents' },
    { cat: 'ai', label: 'Let AI agents read phone notifications', anchor: 'n-read-notifs', words: 'phone notifications read whatsapp messages missed codes numbers privacy mcp claude codex agents', feat: 'agents' },
    { cat: 'ai', label: 'At my PC or away', anchor: 'n-presence', words: 'presence desk benchmark wifi bluetooth idle here', feat: 'agents' },
    { cat: 'ai', label: 'Agents can call me', anchor: 'n-calls', words: 'call ring phone agents', feat: 'agents' },
    { cat: 'ai', label: 'How often agents may call', anchor: 'n-pace', words: 'pace often rarely normal limit budget calls per hour day ring phone agents', feat: 'agents' },
    { cat: 'ai', label: 'Daily digest', anchor: 'n-digest', words: 'digest daily summary routines reports morning time off', feat: 'agents' },
    ...(names.has('island') ? [{ cat: 'ai', label: 'Answers stay', anchor: 'i-answers', words: 'claude answer seconds keep close island read', feat: 'agents' }] : []),
    { cat: 'ai', label: 'Write to Claude Code sessions', anchor: 'n-talk', words: 'send message prompt session claude code phone reply continue resume', feat: 'agents' },
    { cat: 'ai', label: 'Show code changes and output', anchor: 'n-content', words: 'diff diffs files changed output tool replies session claude code', feat: 'agents' },
    { cat: 'ai', label: 'Agent hooks', anchor: 'n-hooks', words: 'hooks connect claude code codex cursor gemini opencode permission prompts', feat: 'agents' },
    { cat: 'ai', label: 'Ring through Silent', anchor: 'n-priority', words: 'priority break through silent do not disturb dnd', feat: 'agents' },
    { cat: 'ai', label: 'Alarm mode', anchor: 'n-bypass', words: 'alarm bypass repeat', feat: 'agents' },
    { cat: 'ai', label: 'Gaming mode', anchor: 'n-gaming', words: 'game gaming play steam full screen silent quiet agents calls mcp meetings voice memory ram', feat: 'agents' },
    { cat: 'ai', label: 'Gaming mode during full-screen games', anchor: 'n-gaming-auto', words: 'game gaming automatic full screen agents', feat: 'agents' },
    { cat: 'ai', label: 'Morning card', anchor: 'n-morning', words: 'morning overnight night summary finished failed waiting agents', feat: 'agents' },
    { cat: 'ai', label: 'Muted agents', anchor: 'n-muted', words: 'mute silence block quiet agents mcp claude codex', feat: 'agents' },
    { cat: 'ai', label: 'Usage and limits', anchor: 'n-usage', words: 'usage limit limits left remaining week hours spend spent cost price money dollars tokens claude calls wait counted', feat: 'agents' },
    { cat: 'conn', label: 'Home network', anchor: 'c-lan', words: 'lan wifi local trusted home networks rename label remove forget several' },
    { cat: 'conn', label: 'Away from home', anchor: 'c-ts', words: 'tailscale vpn tailnet anywhere remote outside' },
    { cat: 'conn', label: 'Bluetooth', anchor: 'c-bt', words: 'bluetooth rfcomm nearby offline' },
    { cat: 'conn', label: 'Is this your home network?', anchor: 'c-trust', words: 'lan wifi trusted home trust this network' },
    { cat: 'integrations', label: 'Voice commands', anchor: 'voice', words: 'voice speech orbit say talk microphone mic wake word hey assistant offline listen listening live on demand speech model parakeet whisper download memory', feat: 'voice', always: true },
    { cat: 'integrations', label: 'Microphone for voice commands', anchor: 'voice-mic', words: 'mic microphone headset earbuds voice automatic', feat: 'voice', always: true },
    { cat: 'integrations', label: 'Languages you speak', anchor: 'voice-language', words: 'language languages hindi english hinglish mixed devanagari multilingual speech whisper claude question dictation voice', feat: 'voice', always: true },
    { cat: 'integrations', label: 'Dictation', anchor: 'voice-dictate', words: 'dictation dictate type typing speech to text model', feat: 'dictation', always: true },
    ...(names.has('meetings') ? [{ cat: 'integrations', label: 'Listen to meetings', anchor: 'voice-use-meet', words: 'meeting meetings listen speech model whisper parakeet transcript', feat: 'voice', always: true },
      { cat: 'integrations', label: 'Listen to meetings and record them', anchor: 'voice-record-on', words: 'record recording meeting audio notes notetaker minutes summary action items', feat: 'voice', always: true }] : []),
    { cat: 'integrations', label: 'Heavy work runs on', anchor: 'voice-work', words: 'heavy work another device computer pc server offload remote dictation meetings speech model strongest automatic helper', feat: 'voice', always: true },
    { cat: 'integrations', label: 'Keep Claude out', anchor: 'voice-work-claude', words: 'claude anthropic private privacy local only no ai cleanup answers notes heavy work', feat: 'voice', always: true },
    { cat: 'integrations', label: 'Your words', anchor: 'voice-dictate-words', words: 'dictation dictate words names spelling correction vocabulary', feat: 'dictation' },
    { cat: 'integrations', label: 'Ask Claude', anchor: 'voice-claude', words: 'claude code ai assistant question ask answer voice anthropic quick search resume terminal', feat: 'claude', always: true },
    { cat: 'integrations', label: 'Where Claude Code runs', anchor: 'voice-claude-where', words: 'claude code wsl linux ubuntu windows subsystem runs place', feat: 'claude' },
    { cat: 'integrations', label: 'WSL distribution for Claude Code', anchor: 'voice-claude-distro', words: 'claude code wsl linux ubuntu debian distribution distro', feat: 'claude' },
    { cat: 'integrations', label: 'Folder Claude works in, in WSL', anchor: 'voice-claude-wsldir', words: 'claude code wsl linux folder directory files working home path', feat: 'claude' },
    { cat: 'integrations', label: 'Folder Claude works in', anchor: 'voice-claude-dir', words: 'claude code folder directory files working', feat: 'claude' },
    { cat: 'integrations', label: 'Agent that answers', anchor: 'voice-claude-agent', words: 'claude code codex agent ai answer meeting notes', feat: 'claude' },
    { cat: 'integrations', label: 'Model Claude answers with', anchor: 'voice-claude-model', words: 'claude model opus fable sonnet haiku ai answer meeting notes', feat: 'claude' },
    { cat: 'integrations', label: 'Clean up dictation with Claude', anchor: 'voice-dictate-clean', words: 'dictation dictate model cleanup clean punctuation scratch that correction claude typing', feat: 'dictation' },
    { cat: 'integrations', label: 'Meetings', anchor: 'voice-meeting', words: 'meeting meetings call teams transcript transcription suggest answer reply what should i say claude', feat: 'meetings' },
    { cat: 'integrations', label: 'When a call starts', anchor: 'voice-meeting-auto', words: 'meeting call automatic automatically detect detected teams meet slack discord start listening cancel ask hotkey alt space record', feat: 'meetings' },
    { cat: 'integrations', label: 'Recording', anchor: 'voice-record', words: 'record recording meeting saved folder', feat: 'meetings' },
    { cat: 'integrations', label: 'Ask before recording', anchor: 'voice-record-ask', words: 'record recording ask before consent permission start skip', feat: 'meetings' },
    { cat: 'integrations', label: 'Consent message', anchor: 'voice-record-consent', words: 'consent message recording notetaker copy chat permission', feat: 'meetings' },
    { cat: 'integrations', label: 'Delete recordings after', anchor: 'voice-record-keep', words: 'delete recordings retention keep days audio images storage', feat: 'meetings' },
    { cat: 'integrations', label: 'Meeting screenshots', anchor: 'voice-record-shots', words: 'meeting recording screenshots screen window capture images shots whole screen off', feat: 'meetings' },
    { cat: 'integrations', label: 'What you can say', anchor: 'voice-cmds', words: 'voice commands list phrases say', feat: 'voice' },
    // Coding mode (PROTOCOL 53, components/CodingSettings.svelte): every setting on its page
    { cat: 'integrations', label: 'Coding mode now', anchor: 'cm-now', words: 'coding mode status on off test try 5 minutes preview changes dry run', feat: 'coding' },
    { cat: 'integrations', label: 'How hard it saves', anchor: 'cm-preset', words: 'coding mode preset light balanced aggressive strength how hard gentle strong tuning', feat: 'coding' },
    { cat: 'integrations', label: 'When it turns on', anchor: 'cm-schedule', words: 'coding mode schedule automatic auto manual by hand off', feat: 'coding' },
    { cat: 'integrations', label: 'Cheap power hours', anchor: 'cm-windows', words: 'coding mode cheap hours windows tariff discount electricity time of day night rate', feat: 'coding' },
    { cat: 'integrations', label: 'System power saver', anchor: 'cm-saver', words: 'coding mode power saver power plan low power mode energy saver', feat: 'coding' },
    { cat: 'integrations', label: 'Keep the PC awake', anchor: 'cm-awake', words: 'coding mode keep awake sleep agents running', feat: 'coding' },
    { cat: 'integrations', label: 'Ask for elevation when needed', anchor: 'cm-elevate', words: 'coding mode uac elevation permission cpu limit', feat: 'coding' },
    { cat: 'integrations', label: 'Power hog watchdog', anchor: 'cm-watchdog', words: 'coding mode watchdog hog hogs cpu gpu runaway process busy', feat: 'coding' },
    { cat: 'integrations', label: 'Auto-kill', anchor: 'cm-autokill', words: 'coding mode auto kill close end stop process automatic', feat: 'coding' },
    { cat: 'integrations', label: 'Power meter', anchor: 'cm-meter', words: 'coding mode meter tuya plug smart watts rate price unit kwh cost rupees currency', feat: 'coding' },
    { cat: 'integrations', label: 'What Coding mode did', anchor: 'cm-log', words: 'coding mode log history activity kills what happened', feat: 'coding' },
    // Home (smart devices and cameras, components/HomeSettings.svelte): every section on its page
    { cat: 'integrations', label: 'Smart devices', anchor: 'hm-devices', words: 'home smart devices lights bulbs plugs switches fans sensors on off brightness colour tuya smart life inverter ups power cut battery microtek', feat: 'home' },
    { cat: 'integrations', label: 'Tuya cloud account', anchor: 'hm-tuya', words: 'home tuya smart life cloud access id secret region sync devices iot', feat: 'home' },
    { cat: 'integrations', label: 'Philips Hue', anchor: 'hm-hue', words: 'home philips hue bridge lights link button find discover rooms zones scenes', feat: 'home' },
    { cat: 'integrations', label: 'Home Assistant', anchor: 'hm-ha', words: 'home assistant hass token matter zigbee z-wave thermostat blinds cover lock websocket', feat: 'home' },
    { cat: 'integrations', label: 'Add a device by hand', anchor: 'hm-add-device', words: 'home add device by hand local key ip version tuya', feat: 'home' },
    { cat: 'integrations', label: 'Home scenes', anchor: 'hm-scenes', words: 'home scenes several devices at once lights movie night run', feat: 'home' },
    { cat: 'integrations', label: 'Cameras', anchor: 'hm-cameras', words: 'home cameras cctv ip camera onvif rtsp live view motion armed ptz snapshot', feat: 'home' },
    { cat: 'integrations', label: 'Add a camera', anchor: 'hm-add-camera', words: 'home add camera find discover onvif host password', feat: 'home' },
    { cat: 'integrations', label: 'Recorded clips', anchor: 'hm-clips', words: 'home clips recordings motion video play download delete', feat: 'home' },
    { cat: 'integrations', label: 'Recording', anchor: 'hm-recording', words: 'home recording seconds before after longest keep days storage gb space', feat: 'home' },
    { cat: 'integrations', label: 'Clips folder', anchor: 'hm-folder', words: 'home clips folder google drive desktop save where recordings camera', feat: 'home' },
    { cat: 'integrations', label: 'Google Drive backup', anchor: 'hm-drive', words: 'home google drive backup upload clips cloud oauth client sign in', feat: 'home' },
    // Commands (PROTOCOL 57, components/CommandsSettings.svelte): saved commands a phone can run; every row on its page
    { cat: 'integrations', label: 'Commands', anchor: 'cmd-on', words: 'commands command run saved script scripts terminal shell remote execute phone', feat: 'commands' },
    { cat: 'integrations', label: 'New command', anchor: 'cmd-new', words: 'commands command paste add new save script terminal shell wsl powershell command prompt cmd bash linux run', feat: 'commands' },
    { cat: 'integrations', label: 'Your commands', anchor: 'cmd-list', words: 'commands command saved list run test try output script terminal wsl powershell cmd folder time limit timeout edit delete duplicate order', feat: 'commands' },
    { cat: 'integrations', label: 'Who can run commands', anchor: 'cmd-phones', words: 'commands command run phones phone allow permission who script terminal agents jobs computers', feat: 'commands' },
    { cat: 'about', label: 'Version', anchor: 'version', words: 'update updates version which' },
    { cat: 'about', label: 'Website and tour', anchor: 'guide', words: 'tour quick start help website source code github' },
    { cat: 'about', label: 'Open-source licences', anchor: 'licences', words: 'license licence gpl source code notices third party' },
    { cat: 'about', label: 'Privacy', anchor: 'privacy-page', words: 'privacy policy data what leaves tracking analytics' },
  ];
}

// ---- features turned off (lib/features.ts): the rows they hide, by the index ----

// offAnchors: the anchors of the rows whose feature is off.
export const offAnchors = (items: SettingsItem[], off: Set<string>) =>
  new Set(items.filter((i) => i.anchor && itemOff(i, off)).map((i) => i.anchor!));
// itemOff: a search result whose feature is off ("Turned off in Features").
export const itemOff = (i: SettingsItem, off: Set<string>) => !!i.feat && !i.always && off.has(i.feat);
// catOff: every row of the section belongs to a feature that is off, so the section isn't listed.
export function catOff(cat: string, items: SettingsItem[], off: Set<string>): boolean {
  const its = items.filter((i) => i.cat === cat);
  return its.length > 0 && its.every((i) => itemOff(i, off));
}

// Deep-link anchors that name no category and no search item (the old one-page sections). Rows that moved keep
// their anchors in the items above (s-i-share was in Privacy, the n-* agent rows in AI agents), so catOf follows;
// placeOf opens them where they are now.
export const ANCHOR_CAT: Record<string, string> = { pc: 'general' };

// catOf: the category a deep link opens; '' when it names nothing.
export function catOf(anchor: string, items: SettingsItem[] = []): string {
  if (!anchor) return '';
  if (CATS.some((c) => c.id === anchor)) return anchor;
  return ANCHOR_CAT[anchor] || items.find((i) => i.anchor === anchor)?.cat || '';
}

// ---- feature pages (Settings → Features → a feature) ----
// Every setting whose index item names a feature (feat, one of the agent's switches: a part) lives on the page of the
// feature shown for it (lib/featuregroups.ts shownOf: Clipboard history's rows are on Clipboard's page), and nowhere
// else; the rest stay in their sections. A section left with nothing isn't listed, and its id still opens where its
// rows went. Pages are ids too: a section's id, or "feature:<id>" for a shown feature's page; an old part's page id
// opens its feature's page at that part. A part this computer doesn't have (featuresHere: Linux has no island,
// voice…) has no page here, so its rows stay where they were.

export const FEATURE_PAGE = 'feature:';
export const featurePage = (id: string) => `${FEATURE_PAGE}${id}`;
// pageFeature: the (shown) feature a page id is the page of ('' for a section).
export const pageFeature = (page: string) => (page.startsWith(FEATURE_PAGE) ? page.slice(FEATURE_PAGE.length) : '');
// hereOf: the parts this computer has (lib/features.ts), for the host the index was made for.
export const hereOf = (h: SettingsHost) => featureIds(h.os || (h.mac ? 'darwin' : 'windows'));
// pagePartsHere: the parts of a feature's page this computer has, in the shown feature's order.
export const pagePartsHere = (feat: string, here: Set<string>) => partsOf(shownOf(feat)).filter((p) => here.has(p));
// shownIn: a shown feature (or a part) has a page here.
export const shownIn = (feat: string, here: Set<string>) => pagePartsHere(feat, here).length > 0;
// partAnchor: where a part is on its feature's page: its switch row there (its master row, or "part-<id>"), or the
// page's top when it is the page's only part here.
export function partAnchor(part: string, here: Set<string>): string {
  return !WHOLE.has(shownOf(part)) && pagePartsHere(part, here).length > 1 ? FEATURE_UI[part]?.master || `part-${part}` : '';
}
// switchAnchors: on a page of several parts, each part's own switch row ("part-<id>", Settings.svelte partSwitch). A
// part with a master row shows that row while it's on, and this one only while it's off: the master row's switch is
// a setting of the part (on its own page it's the top switch only while the feature is on), so while the part is off
// it hides with the part's other rows.
export const switchAnchors = (feat: string, here: Set<string>) => {
  const ps = pagePartsHere(feat, here);
  return ps.length > 1 && !WHOLE.has(shownOf(feat)) ? ps.map((p) => `part-${p}`) : [];
};

// homeOf: the page a setting is on.
export const homeOf = (i: SettingsItem, here: Set<string>) => (i.feat && here.has(i.feat) ? featurePage(shownOf(i.feat)) : i.cat);
// featureAnchors: the anchors on a feature's page (its parts' rows). movedAnchors: the anchors that left their
// section for a page.
export const featureAnchors = (items: SettingsItem[], feat: string) => {
  const ps = partsOf(shownOf(feat));
  return new Set(items.filter((i) => i.anchor && i.feat && ps.includes(i.feat)).map((i) => i.anchor!));
};
export const movedAnchors = (items: SettingsItem[], here: Set<string>) =>
  new Set(items.filter((i) => i.anchor && i.feat && here.has(i.feat)).map((i) => i.anchor!));
// sectionGone: every setting of the section moved to a feature page, so it isn't listed (Features never goes).
export function sectionGone(cat: string, items: SettingsItem[], here: Set<string>): boolean {
  const its = items.filter((i) => i.cat === cat);
  if (ROWS_ONLY.has(cat) && !its.length) return true;
  return cat !== 'features' && its.length > 0 && its.every((i) => homeOf(i, here) !== cat);
}
// ROWS_ONLY: sections that are there only through their rows: a computer without any doesn't list them.
export const ROWS_ONLY = new Set(['control']);
// heirs: the feature pages a section's settings went to (shown features' ids), in index order.
export const heirs = (cat: string, items: SettingsItem[], here: Set<string>) =>
  [...new Set(items.filter((i) => i.cat === cat && i.feat && here.has(i.feat)).map((i) => shownOf(i.feat!)))];
// sectionPage: where an old section id opens. A section that keeps rows opens itself. One that's gone opens the
// feature page that took its rows: the feature the section is named after ("island", "sync" → Media…)
// when it is one of them, else the only one; when its rows went to several features, the Features list.
export function sectionPage(cat: string, items: SettingsItem[], here: Set<string>): string {
  if (!sectionGone(cat, items, here)) return cat;
  const hs = heirs(cat, items, here), own = shownOf(cat);
  return hs.includes(own) ? featurePage(own) : hs.length === 1 ? featurePage(hs[0]) : 'features';
}

// RENAMED: rows and pages that are gone or moved, and where their links open now: another row, a section, or the page
// of the feature they belonged to. Their config keys and API stay (the settings file still changes them).
export const RENAMED: Record<string, string> = {
  focus: 'dnd', 'f-calls': 'dnd', 'f-apps': 'dnd', 'dnd-phone': 'dnd', 'dnd-calls': 'dnd', 'dnd-apps': 'dnd', 'y-dnd': 'dnd',
  'n-quiet': 'popups-quiet', 'n-quiet-priority': 'popups-quiet', 'n-pause': 'popups-pause',
  'y-media': 'feature:media', 'm-remote': 'feature:screen', 'screen-view': 'feature:screen', 'phone-control': 'share-arrange',
  'share-clip': 'feature:screen', 'share-bright': 'feature:screen', 'share-accept': 'feature:screen',
  'popups-inorbit': 'feature:notifications', popups: 'feature:notifications', 'popups-apps': 'feature:notifications', 'i-calls': 'feature:calls',
  'i-hide': 'feature:island', 'i-snooze': 'feature:island', 'i-look': 'feature:island', 'i-player': 'feature:island', 'i-width': 'feature:island',
  'i-shortcuts': 'feature:island', 'i-batt': 'feature:island', 'i-colour': 'feature:island', 'i-place': 'feature:island', 'i-listen': 'feature:island',
  'clip-images': 'feature:clipboard', pcshots: 'feature:files', shots: 'feature:files',
  'control-theme': 'control', 'control-accent': 'control', 'control-night': 'control-desk', 'control-density': 'control', 'control-sound': 'control-alerts', 'control-edge': 'control-alerts',
  'c-full': 'c-lan', 'hm-screenoff': 'feature:home', 'labs-iospush': 'feature:agents', labs: 'feature:agents',
  'part-alerts': 'b-left', 'part-find': 'feature:find', 'part-automation': 'feature:automation', 'part-calendar': 'feature:automation',
  'voice-listen': 'voice', 'voice-model': 'voice', 'voice-mid': 'voice', 'voice-train': 'voice', 'voice-fallback': 'feature:voice', 'voice-fallback-model': 'feature:voice', 'voice-fallback-on': 'feature:voice',
  'voice-dictate-speech': 'voice-dictate', 'voice-dictate-copy': 'voice-dictate', 'voice-dictate-pointer': 'voice-dictate', 'voice-dictate-language': 'voice-language', 'voice-dictate-clean-model': 'voice-dictate-clean',
  'voice-claude-follow': 'voice-claude', 'voice-claude-speak': 'voice-claude', 'voice-claude-engine': 'voice-claude', 'voice-claude-natural': 'voice-claude', 'voice-claude-voice': 'voice-claude', 'voice-claude-rate': 'voice-claude',
  'voice-claude-chat': 'voice-claude', 'voice-claude-mcp': 'voice-claude',
  'voice-dictate-hold': 'keys', 'voice-dictate-toggle': 'keys', 'voice-claude-key-claude': 'keys', 'voice-claude-key-claudeChat': 'keys', 'voice-claude-key-claudeNew': 'keys', 'voice-claude-key-claudeTerminal': 'keys',
  'voice-claude-key-claudeLang': 'keys', 'voice-meeting-key-meeting': 'keys', 'voice-meeting-key-record': 'keys', 'voice-meeting-hotkey': 'keys',
  'voice-meeting-listen': 'feature:meetings', 'voice-meeting-instructions': 'feature:meetings', 'voice-meeting-mcp': 'feature:meetings', 'voice-meeting-model': 'voice-claude-model', 'voice-meeting-speech': 'voice-use-meet',
  'voice-record-catch': 'voice-record', 'voice-record-readers': 'voice-record',
  'n-ladder': 'feature:agents', 'n-presence-push': 'n-presence', 'n-fullpage': 'feature:agents',
  'n-checklists': 'feature:notes', 'n-drive': 'n-dir', 'saver-list': 'saver', 'saver-waiting': 'saver',
  'cm-autoon': 'cm-schedule', 'cm-idle': 'cm-schedule', 'cm-exit': 'cm-schedule', 'cm-screen': 'feature:coding', 'cm-boost': 'cm-preset', 'cm-cpumax': 'cm-preset', 'cm-eff': 'cm-preset', 'cm-eff-apps': 'cm-preset',
  'cm-protect': 'cm-preset', 'cm-agents': 'feature:coding', 'cm-heavy': 'feature:coding', 'cm-limits': 'cm-watchdog', 'cm-wd-away': 'cm-watchdog', 'cm-notify': 'cm-watchdog', 'cm-watts': 'cm-watchdog', 'cm-ignore': 'cm-watchdog',
  'cm-ak-when': 'cm-autokill', 'cm-ak-times': 'cm-autokill', 'cm-ak-max': 'cm-autokill', 'cm-ak-orphans': 'cm-autokill', 'cm-neverkill': 'cm-autokill', 'cm-sleep': 'feature:coding', 'cm-reset': 'feature:coding',
  advanced: 'file', log: 'about', dev: 'features', 'dev-downloads': 'features', downloads: 'features',
};

// placeOf: where a deep link (ui.sheetArg, "settings:<x>") opens: { page, anchor } (anchor '' = the page's top).
// It may name a page (a shown feature's, or an old part's: "feature:clip-history"), an old section, a row's anchor,
// a Features row of an old part ("feature-dictation") or an alias; page '' when it names nothing.
export function placeOf(to: string, items: SettingsItem[], here: Set<string>): { page: string; anchor: string } {
  const none = { page: '', anchor: '' };
  if (!to) return none;
  if (pageFeature(to) && ALWAYS_ON.includes(pageFeature(to))) return { page: 'features', anchor: '' };
  to = RENAMED[to] || to;
  const part = pageFeature(to) || (to.startsWith('feature-') && !items.some((i) => i.anchor === to) ? to.slice(8) : '');
  if (part) {
    if (!shownIn(part, here)) return { page: 'features', anchor: `feature-${shownOf(part)}` };
    const own = shownOf(part);
    return { page: featurePage(own), anchor: part === own ? '' : partAnchor(part, here) };
  }
  if (CATS.some((c) => c.id === to)) return { page: sectionPage(to, items, here), anchor: '' };
  const it = items.find((i) => i.anchor === to);
  if (it) return { page: homeOf(it, here), anchor: to };
  if (ANCHOR_CAT[to]) return { page: sectionPage(ANCHOR_CAT[to], items, here), anchor: to };
  return none;
}
// offPlace: where a row of a part that is off opens: its feature's page, at the part's switch (switchAnchors; a page
// of one part: the page's top, which is that switch).
export const offPlace = (feat: string, here: Set<string>) =>
  (shownIn(feat, here) ? { page: featurePage(shownOf(feat)), anchor: switchAnchors(feat, here).length ? `part-${feat}` : '' } : { page: 'features', anchor: `feature-${shownOf(feat)}` });

// pageMarks: what Settings.svelte hands lib/pagerows.ts markRows for the page open, and so the only thing that hides a
// row: off = the anchors that hide (the rows of a part that is off; on a section, the rows that moved to a feature's
// page; on a feature's page, the other features' rows of the parts it shares), keep = a feature's page's own anchors
// (its rows, its parts' switches), title = a feature's page's name (a heading that only
// repeats it hides). test/pagerows.test.ts runs it over every page's rows on every computer.
export function pageMarks(page: string, items: SettingsItem[], here: Set<string>, off: Set<string>, os: string): { off: Set<string>; keep: Set<string> | null; title: string } {
  const f = pageFeature(page);
  const feature = f ? shownHere(os).find((x) => x.id === f) : undefined;
  const hide = offAnchors(items, off);
  const keep = f ? new Set([...featureAnchors(items, f), ...switchAnchors(f, here)]) : null;
  for (const a of movedAnchors(items, here)) if (!keep?.has(a)) hide.add(a); // other features' rows (and headings)
  if (f) for (const a of switchAnchors(f, here)) hide.delete(a); // a part's switch shows while it's off
  return { off: hide, keep, title: feature?.name || '' };
}

// What each section renders, in order: Settings.svelte's snippets (lower case) and components (capitalised), with
// the features of the rows each one holds ('' = rows of no feature). A section page renders the parts holding rows
// that stay; a feature's page renders the parts holding its rows, and the page hides the other rows by the index
// (lib/pagerows.ts markRows, keep). always: its rows work whatever the feature's switch says. test/pagerows.test.ts reads the sources to hold this table to them.
export interface SettingsPart { cat: string; key: string; feats: string[]; always?: boolean }
export const PARTS: SettingsPart[] = [
  { cat: 'general', key: 'general', feats: [''] },
  { cat: 'general', key: 'quickSearch', feats: ['quick-search'] },
  { cat: 'general', key: 'OwnCommands', feats: ['quick-search'] },
  { cat: 'control', key: 'ControlScreenSettings', feats: ['', 'music'] }, // the music screen's rows are MusicSettings', in it
  { cat: 'look', key: 'look', feats: [''] },
  { cat: 'privacy', key: 'privacy', feats: [''] },
  { cat: 'saver', key: 'SaverSettings', feats: ['coding'], always: true },
  { cat: 'perms', key: 'PermsSettings', feats: [''] },
  { cat: 'perms', key: 'lock', feats: [''] },
  { cat: 'misc', key: 'MiscSettings', feats: [''] },
  { cat: 'keys', key: 'KeySettings', feats: [''] },
  { cat: 'file', key: 'SettingsFile', feats: [''] },
  { cat: 'pair', key: 'pair', feats: [''] },
  { cat: 'paired', key: 'paired', feats: [''] },
  { cat: 'screen', key: 'screenSharing', feats: ['screen'] },
  { cat: 'screen', key: 'PhoneAppSettings', feats: ['phone-screen'] },
  { cat: 'screen', key: 'ShareMouse', feats: ['sharemouse'] },
  { cat: 'modules', key: 'modules', feats: ['calls', 'notifications'] },
  { cat: 'island', key: 'island', feats: ['island'] },
  { cat: 'sync', key: 'Automations', feats: ['automation', 'calendar'] },
  { cat: 'clips', key: 'clipboard', feats: ['clip-history'] },
  { cat: 'clips', key: 'FilesSettings', feats: ['files'] },
  { cat: 'notes', key: 'NotesSettings', feats: ['notes'] },
  { cat: 'ai', key: 'AgentSettings', feats: ['agents'] },
  { cat: 'conn', key: 'connections', feats: [''] },
  { cat: 'integrations', key: 'VoiceSettings', feats: ['voice', 'claude', 'dictation'], always: true }, // its table turns each use on
  { cat: 'integrations', key: 'MeetingSettings', feats: ['meetings'] },
  { cat: 'integrations', key: 'CodingSettings', feats: ['coding'] },
  { cat: 'integrations', key: 'HomeSettings', feats: ['home'] },
  { cat: 'integrations', key: 'CommandsSettings', feats: ['commands'] },
  { cat: 'about', key: 'about', feats: [''] },
];

// pagePlan: what a page renders, in order: PARTS keys, and on the page of a feature with several parts here each
// part's switch row ("sw:<part>", switchAnchors; one with a master row draws it only while it's off) before its rows. A section: its keys with rows that stay. A
// feature's page of one part: the keys with its rows, the section that holds most of them first (Island before the
// one row from Privacy), then by section. Several parts: part by part in the shown feature's order, each part's keys
// so ordered, a key once (where its first part is).
export function pagePlan(page: string, items: SettingsItem[], here: Set<string>): string[] {
  const f = pageFeature(page);
  if (!f) return PARTS.filter((p) => p.cat === page && p.feats.some((x) => !x || !here.has(x))).map((p) => p.key);
  const order = (cat: string) => CATS.findIndex((c) => c.id === cat);
  const keysOf = (part: string) => {
    const n = (cat: string) => items.filter((i) => i.cat === cat && i.feat === part).length;
    return PARTS.map((p, i) => ({ p, i })).filter(({ p }) => p.feats.includes(part))
      .sort((a, b) => n(b.p.cat) - n(a.p.cat) || order(a.p.cat) - order(b.p.cat) || a.i - b.i).map(({ p }) => p.key);
  };
  const ps = pagePartsHere(f, here);
  if (ps.length <= 1) return ps.length ? keysOf(ps[0]) : [];
  const out: string[] = [];
  for (const p of ps) {
    if (!WHOLE.has(f)) out.push(`sw:${p}`);
    for (const k of keysOf(p)) if (!out.includes(k)) out.push(k);
  }
  return out;
}
// pageParts: the PARTS keys a page renders, in order (pagePlan without the part switches).
export const pageParts = (page: string, items: SettingsItem[], here: Set<string>) => pagePlan(page, items, here).filter((k) => !k.startsWith('sw:'));
// keyShown: on a feature's page, whether a key renders: one holding only parts that are off isn't, since its rows
// would all hide (a page of several parts draws their switches apart, sw:; a page of one part draws none while off).
export function keyShown(key: string, page: string, here: Set<string>, off: Set<string>): boolean {
  const f = pageFeature(page), part = PARTS.find((p) => p.key === key);
  if (!f || !part || part.always) return true;
  const ps = pagePartsHere(f, here);
  return part.feats.filter((x) => ps.includes(x)).some((x) => !off.has(x));
}

// searchPages: search (searchSettings) by the page each result is on now. A section whose name matched with no
// setting opens where its id leads (sectionPage). Each page once, in the order its first result comes.
export interface PageHit { page: string; items: SettingsItem[] }
export function searchPages(query: string, items: SettingsItem[], here: Set<string>): PageHit[] {
  const out = new Map<string, PageHit>();
  const at = (page: string) => out.get(page) || out.set(page, { page, items: [] }).get(page)!;
  for (const h of searchSettings(query, items)) {
    if (!h.items.length) at(sectionPage(h.cat.id, items, here));
    for (const i of h.items) at(homeOf(i, here)).items.push(i);
  }
  // a page whose own name is what was typed ("control screen") before one that only holds a setting like it
  const q = words(query), named = (p: string) => { const c = CATS.find((x) => x.id === p); return !!c && hits(q, c.label) ? 0 : 1; };
  return [...out.values()].sort((a, b) => named(a.page) - named(b.page));
}

const words = (s: string) => s.toLowerCase().replace(/[’']/g, '').split(/[^a-z0-9]+/).filter(Boolean);

// Every query word must start a word of the setting, its category, or their keywords: "dark" finds Theme,
// "pin" finds Lock Orbit, "scr rec" finds Permissions.
const hits = (q: string[], hay: string) => { const w = words(hay); return q.every((x) => w.some((y) => y.startsWith(x))); };

export interface SettingsHit { cat: SettingsCat; items: SettingsItem[] }

export function searchSettings(query: string, items: SettingsItem[]): SettingsHit[] {
  const q = words(query);
  if (!q.length) return [];
  const out: SettingsHit[] = [];
  for (const cat of CATS) {
    const found = items.filter((i) => i.cat === cat.id && hits(q, `${i.label} ${i.words || ''} ${cat.label}`));
    if (found.length || hits(q, `${cat.label} ${cat.words}`)) out.push({ cat, items: found });
  }
  return out;
}

// trustedWith is the trusted network list after "Trust this network" (PROTOCOL 20.1): net added once, and the
// entries macOS / Linux versions before 4.9 stored (adapter names such as en0, wlan0: GET /api/connections
// lan.legacy) dropped, since they name no network and match none.
export function trustedWith(networks: string[] | undefined, net: string, legacy: string[] | undefined): string[] {
  const old = new Set(legacy || []);
  return [...(networks || []).filter((x) => x !== net && !old.has(x)), net];
}

// reflowText: hard-wrapped text (About's third-party notices and the GPL) as whole paragraphs, so the box wraps it
// where it fits instead of at the file's line ends. A line continues the one before unless it starts a heading, a
// list item or a new paragraph; centred titles lose their indent and Markdown's ``` fences drop out. The words stay.
const BLOCK = /^\s*(#|[-*+]\s|\(?(\d{1,3}|[a-zA-Z])[.)]\s|\|)/;
export function reflowText(s: string): string {
  const out: string[] = [];
  let join = false; // the line before is prose the next line may continue
  for (const raw of s.replace(/\r\n?/g, '\n').split('\n')) {
    let line = raw.trimEnd();
    if (/^\s*```/.test(line)) { join = false; continue; }
    if (!line.trim()) { if (out.length && out[out.length - 1] !== '') out.push(''); join = false; continue; }
    if (/^\s{8}/.test(line)) line = line.trim(); // a centred title
    if (join && !BLOCK.test(line)) out[out.length - 1] += ' ' + line.trim();
    else out.push(line);
    join = !/^\s*#/.test(line);
  }
  return out.join('\n').trim();
}

// withoutNetwork is the trusted list and labels after "Remove" on a home network (PROTOCOL 20.1): the network and
// its label go together. The label map is undefined once empty, so the config keeps no empty object.
export function withoutNetwork(networks: string[] | undefined, labels: Record<string, string> | undefined, net: string) {
  const l = { ...(labels || {}) };
  delete l[net];
  return { networks: (networks || []).filter((x) => x !== net), labels: Object.keys(l).length ? l : undefined };
}

// labelled is the label map after renaming one trusted network ("" clears its label).
export function labelled(labels: Record<string, string> | undefined, net: string, label: string): Record<string, string> | undefined {
  const l = { ...(labels || {}) };
  const t = label.trim().slice(0, 40);
  if (t) l[net] = t;
  else delete l[net];
  return Object.keys(l).length ? l : undefined;
}

// lanPCCode: the 16-character code another PC shows for pairing over the home network (PROTOCOL 20.1b), as typed
// (dashes, spaces, O for 0, I or L for 1) → 16 Crockford characters, or '' if it can't be one.
export function lanPCCode(v: unknown): string {
  const c = String(v || '').toUpperCase().replace(/[\s-]/g, '').replace(/O/g, '0').replace(/[IL]/g, '1');
  return /^[0-9A-HJKMNP-TV-Z]{16}$/.test(c) ? c : '';
}
