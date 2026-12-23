// SPDX-License-Identifier: GPL-3.0-or-later
// Small things remembered on this PC (localStorage): shortcut order, last choices, seen markers. Keyed maps are
// prototype-free (device ids come from other machines).
import { dict } from './core';

export const K = {
  shortcuts: 'orbit.shortcuts', prefs: 'orbit.prefs', nSeen: 'orbit.nSeen', onboarded: 'orbit.onboarded',
  home: 'orbit.home', // Home's look and sections (lib/homelook.ts)
};

// Guide (Tour / Quick start / What's new, lib/guide.ts): the corner launcher dismissed, the last version whose
// notes were seen, quick-start steps tried (palette opened, phone rung, a screen opened), when Home first showed the
// introduction (ms; it leaves Home a week later, lib/guide.ts introShown).
export const KG = { pillOff: 'orbit.guide.pillOff', seenVersion: 'orbit.guide.seenVersion', marks: 'orbit.guide.marks', introSince: 'orbit.guide.introSince' };

export function load<T>(k: string, def: T): T {
  try { const v = JSON.parse(localStorage.getItem(k) || 'null'); return (v ?? def) as T; } catch { return def; }
}
export function save(k: string, v: unknown) {
  try { if (v == null) localStorage.removeItem(k); else localStorage.setItem(k, JSON.stringify(v)); } catch { /* storage off */ }
}

let prefs: Record<string, unknown> | null = null;
// settingsView was an earlier build's Simple / Advanced choice: nothing reads it, so it's dropped (and gone at the next save).
const loadPrefs = () => { const p = dict(load(K.prefs, null)); delete p.settingsView; return p; };
export function pref<T>(k: string, def: T): T {
  prefs ??= loadPrefs();
  return (prefs[k] ?? def) as T;
}
export function setPref(k: string, v: unknown) {
  prefs ??= loadPrefs();
  if (prefs[k] === v) return;
  prefs[k] = v;
  save(K.prefs, prefs);
}

// Shortcuts (V3-API 7): built-ins, scenes ("scene:<id>") and device shortcuts, in the user's order. normShortcuts
// keeps known, well-formed ids only (the list lives in localStorage and outlives devices).
//   act:<device>:<action>  one device action (PIN_ACTS or custom:<id>)
//   screen:<device>        open that PC's screen viewer on its whole desktop
//   app:<device>:<app>     open that PC's screen viewer sharing one app's window
//   mirror:<device>        open a phone's screen over adb (PROTOCOL 24)
//   phoneapp:<device>:<pkg> open a phone's screen over adb and start one of its apps there (PROTOCOL 24)
//   code:<device>:<app>    wake that PC if needed, start <app> there by its saved command, open its window (PROTOCOL 28.4)
//   send:<device>          send this PC's clipboard to that device (PROTOCOL 27.3; the island runs it on the agent)
// <device> and <action> are URI-component encoded (ids like acc:bt:… and custom:… hold colons); <app> is the
// base64url of the app's UTF-8 name, <pkg> of the Android package name. Every id has one canonical spelling, so the same pin can't appear twice.
// 'focus' turns Do Not Disturb on for an hour or ends that pause (lib/dnd.svelte.ts; the island runs it by the same id).
// The id is Focus's, which Do Not Disturb replaced in 5.1. 'leave' and 'leave:30' (the Leaving checklist, gone in 5.1)
// are unknown now, so stored lists drop them.
// 'privacy' turns Privacy mode on or off on this PC (lib/privacy.svelte.ts; the island runs it by the same id).
// 'gaming' turns gaming mode on (3 hours) or off on this PC (PROTOCOL 18.1; the island runs it by the same id).
// 'coding' turns Coding mode on (until turned off) or off on this PC (PROTOCOL 53; shown only while the feature is on).
// 'saver' turns Orbit power saver on or off on this PC (PROTOCOL 18; the island runs it by the same id).
export const BUILTIN = ['find', 'lockall', 'clip', 'focus', 'privacy', 'gaming', 'coding', 'saver'] as const;
export const SHORTCUTS_DEFAULT = ['find', 'lockall', 'coding'];
export const MAX_SHORTCUTS = 12;
// One-tap device actions a shortcut can hold. keep_awake and ring toggle with the device's state.
export const PIN_ACTS = ['wake', 'lock', 'sleep', 'screen_off', 'shutdown', 'restart', 'logoff', 'hibernate', 'play_pause', 'previous', 'next',
  'mute', 'volume_down', 'volume_up', 'keep_awake', 'ring', 'send_clip', 'find'] as const;
const MAX_ID = 400, MAX_APP = 100;

export type ShortcutRef =
  | { t: 'builtin'; id: string } | { t: 'scene'; id: string }
  | { t: 'act'; dev: string; act: string } | { t: 'screen'; dev: string } | { t: 'app'; dev: string; app: string } | { t: 'mirror'; dev: string }
  | { t: 'phoneapp'; dev: string; pkg: string }
  | { t: 'code'; dev: string; app: string } // PROTOCOL 28.4
  | { t: 'send'; dev: string }; // PROTOCOL 27.3
export type DevRef = Extract<ShortcutRef, { t: 'act' | 'screen' | 'app' | 'mirror' | 'phoneapp' | 'code' | 'send' }>;

export const pinnableAct = (a: string) => (PIN_ACTS as readonly string[]).includes(a) || /^custom:[\w.-]{1,64}$/.test(a);

export function encApp(name: string): string {
  let bin = '';
  for (const b of new TextEncoder().encode(name)) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}
export function decApp(s: string): string | null {
  if (!/^[A-Za-z0-9_-]+$/.test(s) || s.length % 4 === 1) return null;
  try {
    const bin = atob(s.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (s.length % 4)) % 4));
    const v = new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(bin, (c) => c.charCodeAt(0)));
    return encApp(v) === s ? v : null;
  } catch { return null; }
}
const decSeg = (s: string) => {
  try { const v = decodeURIComponent(s); return v && encodeURIComponent(v) === s ? v : null; } catch { return null; }
};
const cleanApp = (app: string) => String(app || '').replace(/[\u0000-\u001f\u007f]/g, '').trim().slice(0, MAX_APP);

export const actShortcut = (dev: string, act: string) => `act:${encodeURIComponent(dev)}:${encodeURIComponent(act)}`;
export const screenShortcut = (dev: string) => `screen:${encodeURIComponent(dev)}`;
export const mirrorShortcut = (dev: string) => `mirror:${encodeURIComponent(dev)}`;
export const sendShortcut = (dev: string) => `send:${encodeURIComponent(dev)}`; // PROTOCOL 27.3
export const appShortcut = (dev: string, app: string) => `app:${encodeURIComponent(dev)}:${encApp(cleanApp(app))}`;
export const codeShortcut = (dev: string, app: string) => `code:${encodeURIComponent(dev)}:${encApp(cleanApp(app))}`; // PROTOCOL 28.4
// validPkg: an Android package name (the agent's adb.ValidPackage), short enough for the island (base64url ≤ 128).
export const validPkg = (p: unknown): p is string => typeof p === 'string' && p.length <= 96 && /^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$/.test(p);
export const phoneAppShortcut = (dev: string, pkg: string) => `phoneapp:${encodeURIComponent(dev)}:${encApp(pkg)}`;

// parseShortcut: what a stored id means, or null for anything unknown or malformed.
export function parseShortcut(v: unknown): ShortcutRef | null {
  const s = typeof v === 'string' ? v : '';
  if (!s || s.length > MAX_ID) return null;
  if ((BUILTIN as readonly string[]).includes(s)) return { t: 'builtin', id: s };
  if (/^scene:.+/.test(s)) return { t: 'scene', id: s.slice(6) };
  const p = s.split(':'), dev = p[1] ? decSeg(p[1]) : null;
  if (!dev) return null;
  if (p[0] === 'screen' && p.length === 2) return { t: 'screen', dev };
  if (p[0] === 'mirror' && p.length === 2) return { t: 'mirror', dev };
  if (p[0] === 'send' && p.length === 2) return { t: 'send', dev }; // PROTOCOL 27.3
  if (p[0] === 'act' && p.length === 3) { const act = decSeg(p[2]); return act && pinnableAct(act) ? { t: 'act', dev, act } : null; }
  if (p[0] === 'app' && p.length === 3) { const app = decApp(p[2]); return app && app === cleanApp(app) ? { t: 'app', dev, app } : null; }
  if (p[0] === 'code' && p.length === 3) { const app = decApp(p[2]); return app && app === cleanApp(app) ? { t: 'code', dev, app } : null; } // PROTOCOL 28.4
  if (p[0] === 'phoneapp' && p.length === 3) { const pkg = decApp(p[2]); return pkg && validPkg(pkg) ? { t: 'phoneapp', dev, pkg } : null; }
  return null;
}

export function normShortcuts(v: unknown): string[] {
  const out: string[] = [];
  for (const x of Array.isArray(v) ? v : []) {
    const s = typeof x === 'string' ? x : '';
    if (parseShortcut(s) && !out.includes(s)) out.push(s);
  }
  return out.slice(0, MAX_SHORTCUTS);
}
