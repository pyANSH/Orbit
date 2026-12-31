// SPDX-License-Identifier: GPL-3.0-or-later
// What a device is and what it can do: names, capabilities, the tile's primary action, the meta line, trust levels.
// Pure functions of the device row (docs/PROTOCOL.md 3, docs/V3-API.md 3, 6); covered by test/devices.test.ts.
import { batteryState, humanDelay, orderDevices, own, signalBars } from './core';
import { PIN_ACTS, actShortcut, mirrorShortcut, screenShortcut, type DevRef } from './prefs';
import type { Device, Paired, Trust } from './types';

export const KIND_ICON: Record<string, string> = {
  pc: 'pc', laptop: 'laptop', server: 'server', phone: 'phone', tablet: 'tablet', watch: 'watch', earbuds: 'headphones',
  headphones: 'headphones', mouse: 'mouse', keyboard: 'keyboard', controller: 'gamepad', speaker: 'speaker', tag: 'tag',
};
export const KIND_LABEL: Record<string, string> = {
  pc: 'PC', laptop: 'Laptop', server: 'Server', phone: 'Phone', tablet: 'Tablet', watch: 'Watch', earbuds: 'Earbuds',
  headphones: 'Headphones', mouse: 'Mouse', keyboard: 'Keyboard', controller: 'Controller', speaker: 'Speaker', tag: 'Tracker tag',
};
const NET: Record<string, string> = { wifi: 'Wi-Fi', ethernet: 'Ethernet', cellular: 'Cellular', vpn: 'VPN' };
const VIA: Record<string, string> = { lan: 'home network', bt: 'Bluetooth' };

// Action id → [label, icon]. Parked actions (walk-away, charge limit…) are not here on purpose. power_saver_on/off are
// Orbit power saver's old ids (PROTOCOL 18): a step or trigger made with them shows under the new name.
export const ACT: Record<string, [string, string]> = {
  wake: ['Wake', 'wake'], shutdown: ['Shut down', 'power'], restart: ['Restart', 'restart'], sleep: ['Sleep', 'sleep'],
  lock: ['Lock', 'lock'], hibernate: ['Hibernate', 'hibernate'], logoff: ['Sign out', 'logout'], screen_off: ['Screen off', 'screen_off'],
  cancel: ['Cancel', 'close'], mute: ['Mute', 'mute'], volume_down: ['Volume down', 'volume_down'], volume_up: ['Volume up', 'volume_up'],
  play_pause: ['Play/Pause', 'play'], previous: ['Previous', 'previous'], next: ['Next', 'next'], ring: ['Ring', 'bell'],
  ring_stop: ['Stop ringing', 'stop'], keep_awake_on: ['Keep awake', 'coffee'], keep_awake_off: ['Allow sleep', 'coffee'],
  volume_set: ['Set volume', 'volume_up'], mute_on: ['Mute', 'mute'], mute_off: ['Unmute', 'volume_up'], pause_media: ['Pause media', 'pause'],
  send_clip: ['Send clipboard', 'clipboard'], send_file: ['Send file', 'upload'], screen: ['Remote', 'monitor'], mirror: ['Phone screen', 'phone'],
  find: ['Find', 'radar'], screenshot: ['Screenshot', 'camera'], // PROTOCOL 31.2
  gaming_on: ['Gaming mode on', 'gamepad'], gaming_off: ['Gaming mode off', 'gamepad'], // PROTOCOL 18.1
  coding_on: ['Coding mode on', 'leaf'], coding_off: ['Coding mode off', 'leaf'], // PROTOCOL 53
  orbit_saver_on: ['Orbithread power saver on', 'eco'], orbit_saver_off: ['Orbithread power saver off', 'eco'], // PROTOCOL 18
  power_saver_on: ['Orbithread power saver on', 'eco'], power_saver_off: ['Orbithread power saver off', 'eco'],
};
// Extra words the palette matches for an action.
export const ALIAS: Record<string, string> = {
  shutdown: 'shutdown turn off power off', restart: 'reboot reset', sleep: 'suspend standby', wake: 'wol turn on power on start',
  ring: 'find locate beep where', ring_stop: 'stop ringing', screen_off: 'display off monitor off', logoff: 'log off logout sign out',
  play_pause: 'pause play music media', mute: 'silence quiet', volume_down: 'quieter', volume_up: 'louder',
  screen: 'remote desktop view control share screen', send_clip: 'clipboard paste copy link to', send_file: 'upload share transfer',
  keep_awake_on: 'caffeine awake', coding_on: 'coding mode agents low power', coding_off: 'coding mode', orbit_saver_on: 'orbit power saver eco save power battery saver energy low power', orbit_saver_off: 'orbit power saver eco save power battery saver energy', lock: 'lock', screenshot: 'screenshot screen shot capture grab snap picture print screen', mirror: 'mirror phone screen android adb scrcpy view control cast',
};
const PEND: Record<string, string> = { shutdown: 'shuts down', restart: 'restarts', sleep: 'sleeps', hibernate: 'hibernates', lock: 'locks', logoff: 'signs out' };

export const UNDOABLE = new Set(['shutdown', 'restart']); // sent with a 10 s delay; Undo = cancel
export const HOLD = new Set(['logoff', 'hibernate']); // no undo possible: hold to confirm
export const DELAYABLE = new Set(['shutdown', 'restart', 'sleep', 'hibernate', 'lock', 'logoff']);
export const UNDO_DELAY = 10;

export const nameOf = (d: Partial<Device> | null | undefined) => String(d?.name || d?.dns || d?.host || d?.id || '');
export const kindIcon = (d: Partial<Device> | null | undefined) => own(KIND_ICON, d?.kind) || 'other';
export const isSelf = (d: Partial<Device> | null | undefined, selfId: string) => d?.source === 'self' || (!!selfId && d?.id === selfId);
export const isAcc = (d: Partial<Device> | null | undefined) => d?.source === 'accessory' || !!d?.parentId;
export const isPC = (d: Partial<Device> | null | undefined, selfId: string) => !!d && !isAcc(d) && (isSelf(d, selfId) || !!d.agent);
export const isPhone = (d: Partial<Device> | null | undefined) => !!d && !isAcc(d) && (d.kind === 'phone' || d.kind === 'tablet');
// canMirror: a phone whose screen this PC can show over adb (PROTOCOL 24: phones only, Wireless debugging).
export const canMirror = (d: Partial<Device> | null | undefined) => !!d && !isAcc(d) && d.kind === 'phone' && d.os !== 'ios' && d.source !== 'self' && !unpaired(d);
// Keep a child beside its host only while viewing it, so arrows and the
// strip agree on the next device. Orphaned accessories are already top-level.
export function deviceStrip(ordered: ReturnType<typeof orderDevices>, active: Device): Device[] {
  return [...ordered.online, ...ordered.offline, ...ordered.other].flatMap((x: Device) =>
    x.id !== active.id && x.id === active.parentId && ordered.kids.has(x.id) ? [x, active] : [x]);
}

export const deviceFeature = (d: Device, key: string, local: boolean) =>
  local && !d.features?.off?.includes(key);

// Find Hub tags (docs/PHONE-LINK.md 5): a phone lists them, nobody can ring them; "Find" opens Google's Find Hub.
export const FIND_HUB_URL = 'https://www.google.com/android/find';
export const isFindHub = (d: Partial<Device> | null | undefined) => Array.isArray(d?.caps) && d!.caps!.includes('findhub');
export const acts = (d: Partial<Device> | null | undefined) => (Array.isArray(d?.actions) ? d!.actions! : []).filter((a) => typeof a === 'string');
export const unpaired = (d: Partial<Device> | null | undefined) => d?.note === 'not paired';
// Phones (report devices) take messages through their inbox even when Tailscale shows them offline.
export const canSendFiles = (d: Device, selfId: string) => !isSelf(d, selfId) && !isAcc(d) && !unpaired(d) && (d.source === 'report' || !!d.agent);
export const canSend = (d: Device, selfId: string) => canSendFiles(d, selfId) && (d.source === 'report' || d.online === true);
export const telephony = (d: Partial<Device> | null | undefined) => d?.source === 'report' && d.os !== 'ios' && acts(d).includes('sms');
// ringPhones: the phones Find my phone can ring. pickPhone: the one to use: the chosen default phone (pref "phone"),
// else an online one, else the first; null when there is none.
export const ringPhones = (devs: Device[]) => devs.filter((d) => d.kind === 'phone' && !d.parentId && acts(d).includes('ring'));
export const pickPhone = (list: Device[], pref: string): Device | null => list.find((d) => d.id === pref) || list.find((d) => d.online) || list[0] || null;
export const actLabel = (d: Partial<Device> | null | undefined, a: string) => (a.startsWith('custom:')
  ? (Array.isArray(d?.customActions) ? d!.customActions! : []).find((c) => c && `custom:${c.id}` === a)?.label || a.slice(7)
  : own(ACT, a)?.[0] || a);
// gamingText: a PC's gaming mode (PROTOCOL 18.1) as a shortcut's second line; '' when it has none.
export function gamingText(d: Partial<Device> | null | undefined, now = Date.now()): string {
  if (!acts(d).includes('gaming_on')) return '';
  if (!d?.gaming) return 'Off';
  const c = d.gamingUntil ? clock(d.gamingUntil, now) : '';
  return c ? `On until ${c}` : 'On while a game runs';
}
export const actIcon = (a: string) => (a.startsWith('custom:') ? 'terminal' : own(ACT, a)?.[1] || 'other');

// capsOf: the device's capabilities (V3-API 3). Agents that predate caps get them derived from `actions`.
export function capsOf(d: Device, selfId: string): Set<string> {
  if (Array.isArray(d.caps)) return new Set(d.caps.filter((c) => typeof c === 'string'));
  const a = new Set(acts(d)), c = new Set<string>();
  if (['lock', 'sleep', 'shutdown', 'restart', 'logoff', 'hibernate', 'screen_off'].some((x) => a.has(x))) c.add('power');
  if (a.has('wake')) c.add('wake');
  if (d.media || a.has('play_pause')) c.add('media');
  if (a.has('volume_set')) c.add('volume');
  if (a.has('ring')) c.add('ring');
  if (canSendFiles(d, selfId)) c.add('send');
  if (a.has('screen') && !!d.agent && !isSelf(d, selfId)) { c.add('remote'); c.add('screen'); }
  if (telephony(d)) c.add('calls');
  return c;
}

// can: is action a usable on d right now (online, offered, not this PC for ring/remote)?
export function can(d: Device, a: string, selfId: string): boolean {
  if (unpaired(d)) return false;
  const all = acts(d);
  if (a === 'wake') return all.includes('wake') && !d.online;
  if (a === 'ring' || a === 'ring_stop') return all.includes('ring') && !isSelf(d, selfId) && (!!d.online || d.source === 'report');
  if (a === 'send_file') return canSendFiles(d, selfId);
  if (a === 'send_clip') return canSend(d, selfId);
  if (a === 'screen' || a === 'screenshot') return capsOf(d, selfId).has('screen') && !!d.online;
  if (a === 'mirror') return canMirror(d);
  return !!d.online && all.includes(a);
}

// primaryOf: the tile's one button. The agent picks it (V3-API 3, learned usage may override); older agents get
// the same rule here: offline+wake → wake, media playing → play_pause, PC → lock, phone/accessory → ring.
export function primaryOf(d: Device, selfId: string): string {
  if (isFindHub(d)) return 'find';
  if (d.os === 'ios') return can(d, 'ring', selfId) ? 'ring' : '';
  if (typeof d.primary === 'string' && d.primary && (d.primary === 'play_pause' ? !!d.media : can(d, d.primary, selfId))) return d.primary;
  if (can(d, 'wake', selfId)) return 'wake';
  if (d.online && d.media?.state === 'playing' && (acts(d).includes('play_pause') || d.source === 'report')) return 'play_pause';
  if (isPC(d, selfId) && can(d, 'lock', selfId)) return 'lock';
  if (can(d, 'ring', selfId)) return 'ring';
  return '';
}

export function rel(iso: unknown, at = Date.now()): string {
  const t = Date.parse(String(iso));
  if (!Number.isFinite(t)) return '';
  const s = (at - t) / 1000;
  return s < 60 ? 'just now' : s < 3600 ? `${Math.floor(s / 60)} min ago` : s < 86400 ? `${Math.floor(s / 3600)} h ago` : `${Math.floor(s / 86400)} d ago`;
}

// Short wall-clock time: "10:42" today, "Mon 10:42" this week, else "12 Oct".
export function clock(iso: unknown, at = Date.now()): string {
  const t = Date.parse(String(iso));
  if (!Number.isFinite(t)) return '';
  const d = new Date(t), hm = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  if (d.toDateString() === new Date(at).toDateString()) return hm;
  if (at > t && at - t < 6 * 864e5) return `${d.toLocaleDateString([], { weekday: 'short' })} ${hm}`;
  return d.toLocaleDateString([], { day: 'numeric', month: 'short' });
}
export const ago = (iso: unknown, at = Date.now()) => (at - Date.parse(String(iso)) < 864e5 ? rel(iso, at) : clock(iso, at));

// hostLabel: how an accessory's host is named under it — "this PC" / "this Mac" (host.here) for this computer,
// else its name.
export const hostLabel = (host: Partial<Device> | null | undefined, selfId: string, here = 'this PC') =>
  (host ? (isSelf(host, selfId) ? here : nameOf(host)) : '');

// metaLine: one short line under the name. "Home · 18 ms", "Ethernet", "Charging · 64%", "Seen 2 h ago", "Off"
// (Orbit was turned off there, PROTOCOL 11.1: offline, not an error),
// "With Pixel 8", "Last connected 10:42 · this PC". Untrusted strings only reach text nodes; lookups go through own().
export function metaLine(d: Device, at = Date.now(), hostName = ''): string {
  if (isAcc(d)) {
    if (isFindHub(d)) return 'In Find Hub';
    if (d.connected === false || d.online === false) {
      const t = d.lastConnected || d.location?.time;
      return t ? `Last connected ${clock(t, at)}${hostName ? ` · ${hostName}` : ''}` : 'Not connected';
    }
    return hostName ? `With ${hostName}` : 'Connected';
  }
  if (!d.online) {
    if (d.off === true) return 'Off';
    const r = d.lastSeen ? ago(d.lastSeen, at) : '';
    return r ? `Seen ${r}` : unpaired(d) ? 'Not paired' : 'Offline';
  }
  const n = d.network || {}, p: string[] = [];
  if (n.type === 'wifi') p.push(typeof n.ssid === 'string' && n.ssid ? n.ssid : 'Wi-Fi');
  else if (own(NET, n.type)) p.push(own(NET, n.type)!);
  if (typeof n.latencyMs === 'number' && n.latencyMs > 0) p.push(`${Math.round(n.latencyMs)} ms`);
  const via = own(VIA, d.via);
  if (via) p.push(`via ${via}`);
  if (!p.length) p.push(d.source === 'tailscale' ? 'Tailscale' : 'Online');
  return p.join(' · ');
}

// batteryLine: "64% · charging", "Full", "23%" or "" (desktops: "AC" when asked).
export function batteryLine(d: Device): string {
  const st = batteryState(d.battery);
  if (!st) return '';
  if (st.s === 'charging') return `${st.lv}% · charging`;
  if (st.s === 'full') return 'Full';
  return `${st.lv}%`;
}

// wifiBars for the meta line icon (0 = none).
export const wifiBars = (d: Device) => (d.network?.type === 'wifi' ? signalBars(d.network.signal) : 0);

// pendingParts: a delayed action that is scheduled (Device.pending): its verb ("shuts down"), the clock time and how
// long is left ("40 s", "25 min"); null otherwise.
export function pendingParts(d: Partial<Device> | null | undefined, at = Date.now()): { verb: string; clock: string; left: string } | null {
  const p = d && d.pending, t = p && Date.parse(p.at);
  if (!p || !t || !Number.isFinite(t) || t <= at) return null;
  const s = Math.ceil((t - at) / 1000), verb = own(PEND, p.action) || (typeof p.action === 'string' ? p.action : '');
  if (!verb) return null;
  return { verb, clock: clock(p.at, at), left: s < 60 ? `${s} s` : humanDelay(Math.ceil(s / 60) * 60) };
}
// "Shuts down at 23:10 · in 25 min" while a delayed action is scheduled (Device.pending); '' otherwise.
export function pendingText(d: Partial<Device> | null | undefined, at = Date.now()): string {
  const p = pendingParts(d, at);
  return p ? `${p.verb[0].toUpperCase()}${p.verb.slice(1)} at ${p.clock} · in ${p.left}` : '';
}

// spotMap: where a disconnected accessory was when it dropped (its host's position then), as a map link, or ''.
export function spotMap(d: Device): string {
  const l = d.location;
  if (!isAcc(d) || d.connected !== false || !l || !Number.isFinite(l.lat) || !Number.isFinite(l.lon)) return '';
  return `https://maps.google.com/?q=${l.lat},${l.lon}`;
}

// leftBehind: an accessory that dropped away from its phone with a known position (the left-behind alert, kept in
// v3 as part of Find; PCs don't raise it, their accessories just show where they were). → {text, map} or null.
export function leftBehind(d: Device, at = Date.now(), host?: Partial<Device> | null): { text: string; map: string } | null {
  const map = spotMap(d);
  if (!map || (host && (host.agent || host.source === 'self'))) return null;
  const t = d.location?.time || d.lastConnected;
  return { text: `Left behind${t ? ` ${ago(t, at)}` : ''}`, map };
}

export function normMac(s: unknown): string {
  const h = String(s || '').replace(/[^0-9a-f]/gi, '');
  return h.length === 12 ? h.toUpperCase().match(/../g)!.join(':') : '';
}

// ---- trust levels (V3-API 6) ----
const CONTROL_ALLOW = new Set(['power', 'media', 'ring', 'wake', 'scenes', 'relay']);
// asked for at every level but "ask" (always allow keeps the level): the screen, and PROTOCOL 28's commands
const SCREEN = new Set(['screen_view', 'screen_control', 'commands']);

// Heavy work (PROTOCOL 61) and agents’ jobs (64) are given on their own: denied at every level.
const OWN = new Set(['heavy_work', 'agent_jobs', 'agent_prompt']);

// trustPerms: the per-permission table a level stands for (what PATCH /api/paired sends alongside `trust`, so
// agents that predate trust levels get the same result).
export function trustPerms(level: Exclude<Trust, 'custom'>, names: string[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const p of names) {
    out[p] = OWN.has(p) ? 'deny' : level === 'everything' ? 'allow' : p === 'run_saved' && level !== 'ask' ? 'deny' : level === 'ask' || SCREEN.has(p) ? 'ask' : level === 'full' ? 'allow' : CONTROL_ALLOW.has(p) ? 'allow' : 'deny';
  }
  return out;
}

// run_saved (PROTOCOL 57), heavy_work (61), agent_prompt (62) and agent_jobs (64) are given on their own, so they never
// change the level.
// trustOf: the level of a paired device: its `trust` field, else read from its permission table ("custom" when the
// table matches no level).
export function trustOf(p: Pick<Paired, 'trust' | 'perms'>): Trust {
  if ((TRUST_LEVELS as readonly string[]).includes(p.trust || '') || p.trust === 'custom') return p.trust as Trust;
  const perms = p.perms && typeof p.perms === 'object' ? p.perms : {};
  const names = Object.keys(perms);
  if (!names.length) return 'custom';
  if (names.every((n) => perms[n] === 'allow' || n === 'relay') && perms.run_saved === 'allow') return 'everything';
  for (const lv of ['full', 'control', 'ask'] as const) {
    const want = trustPerms(lv, names);
    // relay never applies to phones, screen "allow" means "always allow" was given: both still count as the level
    if (names.every((n) => perms[n] === want[n] || n === 'relay' || OWN.has(n) || (n === 'run_saved' && lv !== 'ask') || (SCREEN.has(n) && perms[n] === 'allow' && lv !== 'ask'))) return lv;
  }
  return 'custom';
}

// TRUST_LEVELS: the levels a device can be set to, most trusted first (auth.TrustLevels).
export const TRUST_LEVELS = ['everything', 'full', 'control', 'ask'] as const;

export const TRUST_TEXT: Record<Trust, [string, string]> = {
  everything: ['Everything', 'Allows everything without asking: the screen, commands, saved commands, AI approvals and Home too. Only for devices you fully trust.'],
  full: ['Full', 'Clipboard, files, calls and notifications too. The screen, commands and AI approvals still ask.'],
  control: ['Control only', 'Power, media, ring, wake and shortcuts. No clipboard, files, calls or notifications.'],
  ask: ['Ask every time', 'A prompt on this PC for anything it asks to do.'],
  custom: ['Custom', 'Set for each permission. Pick a level to replace them all.'],
};
// trustHint: TRUST_TEXT's explanation, worded for this computer (host.here).
// pairedTitle: Settings → Paired devices' heading; the count only once something is paired (there is no limit to show).
export const pairedTitle = (n: number | null, _max: number) => (n ? `${n} paired` : 'Paired devices'); // no device limit to show (MaxDevices is only an abuse bound)
export const trustHint = (l: Trust, here = 'this PC') => (l === 'ask' ? `A prompt on ${here} for anything it asks to do.` : TRUST_TEXT[l][1]);

// homeList: the board’s tiles in order — this PC, PCs, phones, others online, then offline (most recent first) — each
// host followed by its accessories. Plain Tailscale peers without Orbit go to `other` (a collapsed list).
export function homeList(devices: Device[], selfId: string): { main: Device[]; clusters: Device[][]; other: Device[] } {
  const g = orderDevices(devices.filter((d) => !d.hidden), selfId);
  const clusters = [...g.online, ...g.offline].map((d) => [d, ...(g.kids.get(d.id) || []).filter((k) => !k.hidden)]);
  return { main: clusters.flat(), clusters, other: g.other };
}

// ---- device shortcuts (pinned to Home; ids and parsing in prefs.ts) ----
// Pinned actions that can't be undone or interrupt someone at that PC: hold to confirm on the board.
export const HOLD_PIN = new Set(['shutdown', 'restart', 'sleep', 'hibernate', 'logoff']);
const MEDIA_PIN = new Set(['play_pause', 'next', 'previous']);

// pinActs: d's one-tap actions that can be pinned, in the device view's order. Online or not (a pinned shortcut
// still tries; wake is for offline PCs anyway, so never for this PC: it can't wake itself).
export function pinActs(d: Device, selfId: string): string[] {
  if (unpaired(d)) return [];
  const a = new Set(acts(d)), self = isSelf(d, selfId), acc = isAcc(d), media = !acc && capsOf(d, selfId).has('media');
  const out = PIN_ACTS.filter((x) => {
    if (x === 'find') return isFindHub(d);
    if (x === 'wake') return a.has('wake') && !self;
    if (x === 'ring') return a.has('ring') && !self;
    if (x === 'send_clip') return !self && !acc && (d.source === 'report' || !!d.agent);
    if (x === 'keep_awake') return a.has('keep_awake_on') || a.has('keep_awake_off');
    if (MEDIA_PIN.has(x)) return d.os !== 'ios' && (a.has(x) || media);
    return a.has(x);
  }) as string[];
  return [...out, ...acts(d).filter((x) => /^custom:[\w.-]{1,64}$/.test(x))];
}
// pinActLabel / pinActIcon: a pinned action's words and glyph ("Ring" ↔ "Stop ringing", "Keep awake" ↔ "Allow sleep").
export function pinActLabel(d: Partial<Device> | null | undefined, a: string, ringing = false): string {
  if (a === 'ring') return ringing ? 'Stop ringing' : 'Ring';
  if (a === 'keep_awake') return d?.keepAwake ? 'Allow sleep' : 'Keep awake';
  return actLabel(d, a);
}
export const pinActIcon = (a: string, ringing = false) => (a === 'keep_awake' ? 'coffee' : a === 'ring' && ringing ? 'stop' : actIcon(a));

// pinOptions: everything of d that can go on the board: its actions, then "Open screen" for a PC that shares it.
export function pinOptions(d: Device, selfId: string): { id: string; label: string; icon: string }[] {
  const out = pinActs(d, selfId).map((a) => ({ id: actShortcut(d.id, a), label: pinActLabel(d, a), icon: pinActIcon(a) }));
  if (!unpaired(d) && capsOf(d, selfId).has('screen')) out.push({ id: screenShortcut(d.id), label: 'Open screen', icon: 'monitor' });
  if (canMirror(d)) out.push({ id: mirrorShortcut(d.id), label: 'Phone screen', icon: 'phone' });
  return out;
}

export interface PinView {
  label: string; short: string; sub: string; icon: string; hold: boolean;
  dev?: Device; offline: boolean; disabled: string; // disabled: why it can't run ('' = it can)
}
// describePin: how a device shortcut shows on the board. A device that's gone or unpaired leaves a disabled tile with a
// hint (never an error); an offline one is dimmed but still runs (wake, phones' inboxes…).
export function describePin(r: DevRef, devs: Device[], selfId: string,
  o: { screen: boolean; loaded: boolean; ringing?: Record<string, number>; appLabel?: (dev: string, pkg: string) => string }): PinView {
  const d = devs.find((x) => x.id === r.dev), name = d ? nameOf(d) : '';
  const ringing = !!(d && r.t === 'act' && r.act === 'ring' && o.ringing && Object.hasOwn(o.ringing, d.id));
  const short = r.t === 'act' ? pinActLabel(d, r.act, ringing) : r.t === 'screen' ? 'Screen' : r.t === 'mirror' ? 'Phone screen'
    : r.t === 'phoneapp' ? o.appLabel?.(r.dev, r.pkg) || pkgLabel(r.pkg) : r.t === 'send' ? 'Send clipboard' : r.app;
  const who = name || 'removed device';
  const label = r.t === 'code' ? `Wake ${who} and open ${short}` : r.t === 'app' || r.t === 'phoneapp' ? `${short} on ${who}` : `${short} · ${who}`;
  const icon = r.t === 'act' ? pinActIcon(r.act, ringing) : r.t === 'screen' ? 'monitor' : r.t === 'mirror' ? 'phone' : r.t === 'code' ? 'wake' : r.t === 'send' ? 'clipboard' : 'app_window';
  const offline = !!d && d.online !== true && !isSelf(d, selfId);
  let disabled = '';
  if (!d) disabled = o.loaded ? 'That device is gone. Remove this shortcut in Edit shortcuts.' : 'Loading your devices…';
  else if (unpaired(d)) disabled = `${name} isn’t paired any more`;
  else if (r.t === 'send') { if (!canSend(d, selfId)) disabled = `Can’t send to ${name}`; } // PROTOCOL 27.3
  else if (r.t === 'act' && r.act === 'send_clip' && !canSend(d, selfId)) disabled = `Can’t send to ${name}`;
  else if (r.t === 'act' && !pinActs(d, selfId).includes(r.act)) disabled = `${name} can’t do “${short}” any more`;
  else if (r.t === 'mirror' || r.t === 'phoneapp') { if (!canMirror(d)) disabled = `${name} isn’t an Android phone`; }
  else if (r.t === 'code' && !isPC(d, selfId)) disabled = `${name} isn’t a PC with Orbithread`; // PROTOCOL 28.4: offline is fine, it wakes it
  else if (r.t !== 'act' && !(r.t === 'code' && offline) && !capsOf(d, selfId).has('screen')) disabled = `${name} can’t share its screen`;
  else if (r.t !== 'act' && !o.screen) disabled = 'Turn on Screen view in Settings → Screen sharing first';
  const sub = d ? [name, unpaired(d) ? 'not paired' : offline ? (r.t === 'code' ? 'wakes it first' : 'offline') : ''].filter(Boolean).join(' · ') : o.loaded ? 'Device removed' : 'Loading…';
  return { label, short, sub, icon, hold: r.t === 'act' && HOLD_PIN.has(r.act), dev: d, offline, disabled };
}

// pkgLabel: a readable stand-in for an Android package's name ("com.android.chrome" → "Chrome").
export function pkgLabel(pkg: string): string {
  const parts = pkg.split('.').filter((x) => x && !/^(com|org|net|android|app|apps|google|www)$/i.test(x));
  const w = parts[parts.length - 1] || pkg.split('.').pop() || pkg;
  return w.charAt(0).toUpperCase() + w.slice(1);
}

// pinSuggestions: one-tap ideas for an empty Home, from the paired devices: open a PC's screen, find the phone,
// lock all, wake an offline PC, send the clipboard. Already pinned ones are left out.
export function pinSuggestions(devs: Device[], selfId: string, pinned: string[], screen: boolean, max = 5): { id: string; label: string; icon: string }[] {
  const out: { id: string; label: string; icon: string }[] = [];
  const add = (id: string, label: string, icon: string) => { if (!pinned.includes(id) && !out.some((x) => x.id === id)) out.push({ id, label, icon }); };
  const live = devs.filter((d) => !d.hidden && !unpaired(d) && !isAcc(d));
  const pcs = orderDevices(live, selfId);
  const all = [...pcs.online, ...pcs.offline] as Device[];
  if (screen) for (const d of all.filter((x) => capsOf(x, selfId).has('screen')).slice(0, 2)) add(screenShortcut(d.id), `Open ${nameOf(d)}’s screen`, 'monitor');
  if (all.some((d) => d.kind === 'phone' && acts(d).includes('ring'))) add('find', 'Find my phone', 'bell');
  if (all.filter((d) => isPC(d, selfId) && acts(d).includes('lock')).length) add('lockall', 'Lock all', 'lock');
  const sleepy = all.find((d) => !isSelf(d, selfId) && acts(d).includes('wake') && d.online !== true);
  if (sleepy) add(actShortcut(sleepy.id, 'wake'), `Wake ${nameOf(sleepy)}`, 'wake');
  if (all.some((d) => canSend(d, selfId))) add('clip', 'Send clipboard', 'clipboard');
  return out.slice(0, max);
}
