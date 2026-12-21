// SPDX-License-Identifier: GPL-3.0-or-later
// A phone's screen on this PC over adb (PROTOCOL 24): setup state, mouse/keyboard → touch/key events, Ctrl+Alt
// shortcuts, sizing. Pure; covered by test/mirror.test.ts. The stream itself is 20.6 records (stream.ts videoParser).
import { shortcutName } from './stream';

// ---- setup (GET /api/devices/{id}/adb) ----
export interface AdbStatus { adb: string; version: string; serial: string; connected: boolean; state: string; host: string; mirroring: boolean; error?: string }
export type SetupStep = 'adb' | 'pair' | 'connect' | 'ready';

// adbStatus: the agent's reply, checked.
export function adbStatus(v: unknown): AdbStatus {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>;
  const str = (x: unknown, n = 300) => (typeof x === 'string' ? x.slice(0, n) : '');
  return {
    adb: str(o.adb, 1024), version: str(o.version, 80), serial: str(o.serial, 80), connected: o.connected === true, state: str(o.state, 40),
    host: str(o.host, 64), mirroring: o.mirroring === true, ...(typeof o.error === 'string' && o.error ? { error: o.error.slice(0, 300) } : {}),
  };
}

// setupStep: what the setup card asks for next. paired = this PC paired with the phone before (or the user says so):
// pairing is once per phone, connecting each time Wireless debugging was turned off and on.
export function setupStep(s: AdbStatus | null, paired: boolean): SetupStep {
  if (!s || !s.adb) return 'adb';
  if (s.connected) return 'ready';
  if (s.state === 'unauthorized') return 'pair';
  return s.serial || paired ? 'connect' : 'pair';
}

// parsePort: a port as typed — "41237", or "192.168.1.5:41237" copied from the phone's screen. null if not a port.
export function parsePort(v: unknown): number | null {
  const s = String(v ?? '').trim(), m = /^(?:\[?[0-9a-fA-F.:]+\]?:)?(\d{1,5})$/.exec(s);
  const n = m ? Number(m[1]) : NaN;
  return Number.isInteger(n) && n >= 1 && n <= 65535 ? n : null;
}
// parseCode: the six-digit pairing code (spaces and dashes allowed while typing). null if not six digits.
export function parseCode(v: unknown): string | null {
  const s = String(v ?? '').replace(/[\s-]/g, '');
  return /^[0-9]{6}$/.test(s) ? s : null;
}

// ---- input events (POST …/mirror/input) ----
export type MKey = 'back' | 'home' | 'recents' | 'power' | 'volume_up' | 'volume_down' | 'enter' | 'del' | 'tab' | 'esc' | 'left' | 'right' | 'up' | 'down' | 'menu' | 'notifications';
export type MEv = { t: 'down' | 'move' | 'up'; x: number; y: number } | { t: 'scroll'; x: number; y: number; dx: number; dy: number }
  | { t: 'key'; k: MKey } | { t: 'text'; s: string } | { t: 'rotate' };

const r4 = (v: number) => Math.round(Math.min(1, Math.max(0, v)) * 1e4) / 1e4;
// touchAt: a pointer at (cx, cy) on a picture shown at rect → 0..1 of the phone's screen.
export function touchAt(cx: number, cy: number, rect: { left: number; top: number; width: number; height: number }): { x: number; y: number } {
  return { x: r4((cx - rect.left) / (rect.width || 1)), y: r4((cy - rect.top) / (rect.height || 1)) };
}
// buttonAction: left = a finger, right = Back, middle = Home.
export const buttonAction = (button: number): 'touch' | 'back' | 'home' | null => (button === 0 ? 'touch' : button === 2 ? 'back' : button === 1 ? 'home' : null);

// wheelNotches: wheel deltas → notches (+ = up / right, the injector's signs), with the remainder kept for the next
// event (touchpads send many small deltas).
export function wheelNotches() {
  let ay = 0, ax = 0;
  return (deltaY: number, deltaX: number, mode = 0): { dy: number; dx: number } | null => {
    const px = mode === 1 ? 33 : mode === 2 ? 400 : 1;
    ay += (Number(deltaY) || 0) * px; ax += (Number(deltaX) || 0) * px;
    const y = Math.trunc(ay / 100), x = Math.trunc(ax / 100);
    ay -= y * 100; ax -= x * 100;
    return y || x ? { dy: -y || 0, dx: x } : null;
  };
}

type KeyLike = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'altKey' | 'metaKey' | 'isComposing'> & { getModifierState?: (k: string) => boolean };
const NAMED: Record<string, MKey> = { Enter: 'enter', Backspace: 'del', Tab: 'tab', Escape: 'back', ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up',
  ArrowDown: 'down', ContextMenu: 'menu', AudioVolumeUp: 'volume_up', AudioVolumeDown: 'volume_down' };
// mirrorKey: a keydown → text or a phone key (Esc = Back); null for combos (the caller handles shortcuts and paste).
export function mirrorKey(ev: KeyLike): MEv | null {
  if (ev.isComposing) return null;
  const altGr = !!ev.getModifierState?.('AltGraph') && [...String(ev.key)].length === 1;
  if (!altGr && (ev.ctrlKey || ev.altKey || ev.metaKey)) return null;
  if (Object.hasOwn(NAMED, ev.key)) return { t: 'key', k: NAMED[ev.key] };
  return [...String(ev.key)].length === 1 ? { t: 'text', s: ev.key } : null;
}

// mirrorQueue: input in order; moves coalesce, text merges (≤ 4 KB a request on the agent's side).
export function mirrorQueue() {
  let q: MEv[] = [];
  return {
    get size() { return q.length; },
    push(e: MEv) {
      const last = q[q.length - 1];
      if (e.t === 'move' && last?.t === 'move') q[q.length - 1] = { ...e };
      else if (e.t === 'text' && last?.t === 'text' && new TextEncoder().encode(last.s + e.s).length <= 4000) last.s += e.s;
      else q.push({ ...e } as MEv);
    },
    take(max = 200): MEv[] { return q.splice(0, max); },
    clear() { q = []; },
  };
}

// splitText: pasted text in pieces the agent takes (≤ 4 KB each), never splitting a character.
export function splitText(s: string, maxBytes = 4000): string[] {
  const out: string[] = [], te = new TextEncoder();
  let cur = '', n = 0;
  for (const ch of s) {
    const b = te.encode(ch).length;
    if (n + b > maxBytes && cur) { out.push(cur); cur = ''; n = 0; }
    cur += ch; n += b;
  }
  if (cur) out.push(cur);
  return out;
}

// ---- shortcuts: Ctrl+Alt+<key>, like the PC viewer ----
export type MAct = 'back' | 'home' | 'recents' | 'rotate' | 'volume_up' | 'volume_down' | 'power' | 'notifications' | 'full' | 'orbit' | 'bye' | 'help' | 'apps' | 'sound';
export const MIRROR_SHORTCUTS: Record<string, [MAct, string]> = {
  b: ['back', 'Back'], h: ['home', 'Home'], r: ['recents', 'Recent apps'], t: ['rotate', 'Rotate the phone'], u: ['volume_up', 'Volume up'],
  d: ['volume_down', 'Volume down'], p: ['power', 'Power (screen on / off)'], n: ['notifications', 'Notifications'], enter: ['full', 'Full screen on / off'],
  a: ['apps', 'The phone’s apps'], s: ['sound', 'Play the phone’s sound here (the phone goes quiet)'], o: ['orbit', 'Back to Orbithread (the phone moves to a window of its own)'], x: ['bye', 'Close'], slash: ['help', 'Keyboard shortcuts'],
};
export const MIRROR_SHORTCUT_KEYS = Object.keys(MIRROR_SHORTCUTS);
// mirrorShortcut: Ctrl+Alt+<key> → action, else null.
export function mirrorShortcut(ev: Parameters<typeof shortcutName>[0]): MAct | null {
  const n = shortcutName(ev);
  return n && Object.hasOwn(MIRROR_SHORTCUTS, n) ? MIRROR_SHORTCUTS[n][0] : null;
}
// actEvent: a toolbar / shortcut action that is a phone event.
export function actEvent(a: MAct): MEv | null {
  if (a === 'rotate') return { t: 'rotate' };
  return ['back', 'home', 'recents', 'volume_up', 'volume_down', 'power', 'notifications'].includes(a) ? { t: 'key', k: a as MKey } : null;
}

// ---- a phone app window's input (AppWindow.svelte, appwin.ts) ----
// appButton: left = a finger, right or the mouse's back button = Back (no Home in an app window).
export const appButton = (button: number): 'touch' | 'back' | null => (button === 0 ? 'touch' : button === 2 || button === 3 ? 'back' : null);
export type AppAct = 'back' | 'volume_up' | 'volume_down' | 'sound' | 'phone' | 'bye';
export const APP_SHORTCUTS: Record<string, [AppAct, string]> = {
  b: ['back', 'Back'], u: ['volume_up', 'Volume up'], d: ['volume_down', 'Volume down'], s: ['sound', 'Play the phone’s sound here'],
  o: ['phone', 'Open phone screen'], x: ['bye', 'Close'],
};
// appShortcut: Ctrl+Alt+<key> → an app window's action, else null.
export function appShortcut(ev: Parameters<typeof shortcutName>[0]): AppAct | null {
  const n = shortcutName(ev);
  return n && Object.hasOwn(APP_SHORTCUTS, n) ? APP_SHORTCUTS[n][0] : null;
}

// ---- sizing ----
export const BAR_H = 44; // the slim toolbar above the phone, CSS px
// phoneWindow: the Orbit window's page size (CSS px) for a phone picture w×h: the phone at most 88 % of the screen's
// height (and width), plus the toolbar and a small margin.
export function phoneWindow(w: number, h: number, availW: number, availH: number): { w: number; h: number } {
  const pw = w > 0 ? w : 1080, ph = h > 0 ? h : 2400, pad = 16;
  const s = Math.min((availH * 0.88 - BAR_H - pad) / ph, (availW * 0.88 - pad) / pw);
  return { w: Math.max(280, Math.round(pw * s + pad)), h: Math.max(320, Math.round(ph * s + BAR_H + pad)) };
}
// streamMax: the long side to ask for: the screen's pixels, 960–1920 (the agent clamps 320–4096).
export const streamMax = (screenLong: number, dpr: number) => Math.min(1920, Math.max(960, Math.round((screenLong || 1080) * (dpr || 1) / 16) * 16));
// mirrorQuery: the stream URL's query.
export const mirrorQuery = (kbps: number, max: number) => new URLSearchParams({ kbps: String(Math.round(kbps)), max: String(Math.round(max)) }).toString();

// ---- info records ----
// The capture's own report (Orbit's framed capture, once a second): its encoder and what it costs.
export interface MPhone { enc?: string; hw?: boolean; out?: number; lag?: number; fps?: number; block?: number; drop?: number; ctl?: boolean }
export interface MInfo {
  fps?: number; kbps?: number; input?: boolean; why?: string; error?: string; fatal?: boolean;
  rate?: number; queue?: number; e2e?: number; link?: string; mode?: string; phone?: MPhone; stall?: boolean; screen?: 'on' | 'off';
  // a phone app window (appwin.ts): its window id and display, and once, the app it opened
  win?: string; display?: number; app?: string; launched?: boolean;
}
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? Math.round(v) : undefined);
// mirrorInfo: an info record's fields, checked.
export function mirrorInfo(v: unknown): MInfo {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>, out: MInfo = {};
  for (const k of ['fps', 'kbps', 'rate', 'queue', 'e2e'] as const) { const n = num(o[k]); if (n != null) out[k] = n; }
  if (typeof o.input === 'boolean') out.input = o.input;
  if (typeof o.why === 'string') out.why = o.why.slice(0, 300);
  if (typeof o.error === 'string') out.error = o.error.slice(0, 300);
  if (o.fatal === true) out.fatal = true;
  if (typeof o.stall === 'boolean') out.stall = o.stall;
  if (o.screen === 'on' || o.screen === 'off') out.screen = o.screen;
  if (typeof o.win === 'string' && /^[A-Za-z0-9_-]{4,32}$/.test(o.win)) out.win = o.win;
  const disp = num(o.display);
  if (disp != null && disp >= 0) out.display = disp;
  if (typeof o.app === 'string' && PKG_RE.test(o.app) && o.app.length <= 255) out.app = o.app;
  if (o.launched === true) out.launched = true;
  if (typeof o.link === 'string' && /^(wifi|tailscale|usb|local)$/.test(o.link)) out.link = o.link;
  if (typeof o.mode === 'string' && /^(framed|capture|screenrecord)$/.test(o.mode)) out.mode = o.mode;
  if (o.phone && typeof o.phone === 'object') {
    const p = o.phone as Record<string, unknown>, ph: MPhone = {};
    if (typeof p.enc === 'string') ph.enc = p.enc.slice(0, 80);
    if (typeof p.hw === 'boolean') ph.hw = p.hw;
    if (typeof p.ctl === 'boolean') ph.ctl = p.ctl;
    for (const k of ['out', 'lag', 'fps', 'block', 'drop'] as const) { const n = num(p[k]); if (n != null) ph[k] = n; }
    out.phone = ph;
  }
  return out;
}

export const LINK_NAMES: Record<string, string> = { wifi: 'Wi-Fi', tailscale: 'Tailscale', usb: 'USB', local: 'this PC' };

// statsLines: the readout (double-click the picture, or More → Show stats): what the picture is, how many pictures and
// bits arrive, and where the delay goes — the phone's encoder, what queues on the link, decoding and painting here.
export interface MStats {
  w: number; h: number; codec: string; fps: number; kbps: number; info: MInfo; decodeMs: number; dropped: number; input: boolean;
}
export function statsLines(s: MStats): string[] {
  const i = s.info, p = i.phone || {};
  const enc = p.enc ? ` · ${p.enc}${p.hw === false ? ' (software)' : ''}` : '';
  const lines = [`${s.w}×${s.h} · ${s.codec}${enc}`];
  const made = p.out != null ? ` of ${p.out} made` : i.fps != null ? ` of ${i.fps} sent` : '';
  const rate = i.rate != null ? ` · aiming at ${i.rate}` : '';
  lines.push(`${s.fps} fps shown${made} · ${s.kbps} kbps${rate}`);
  const parts: string[] = [];
  if (p.lag != null) parts.push(`encode ${p.lag}`);
  if (i.queue != null) parts.push(`link queue ${i.queue}`);
  if (i.e2e != null) parts.push(`phone → PC ≈${i.e2e}`);
  parts.push(`decode ${Math.round(s.decodeMs)}`);
  lines.push(`delay ms: ${parts.join(' · ')}`);
  const how = [i.link ? LINK_NAMES[i.link] : '', i.mode === 'screenrecord' ? 'screenrecord' : i.mode ? 'Orbithread capture' : '', p.drop ? `${p.drop} late dropped on the phone` : '', s.dropped ? `${s.dropped} dropped here` : '', `input ${s.input ? 'on' : 'off'}`];
  lines.push(how.filter(Boolean).join(' · '));
  return lines;
}

// ---- the phone's apps (GET …/mirror/apps, POST …/mirror/launch) ----
export interface PhoneApp { pkg: string; label: string }
export const PKG_RE = /^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$/;
// phoneApps: the agent's reply, checked (odd packages dropped, each once, a missing label = the package).
export function phoneApps(v: unknown): PhoneApp[] {
  const list = v && typeof v === 'object' && Array.isArray((v as { apps?: unknown }).apps) ? (v as { apps: unknown[] }).apps : [];
  const out: PhoneApp[] = [], seen = new Set<string>();
  for (const x of list) {
    const o = (x && typeof x === 'object' ? x : {}) as Record<string, unknown>;
    const pkg = typeof o.pkg === 'string' ? o.pkg : '';
    if (pkg.length > 255 || !PKG_RE.test(pkg) || seen.has(pkg)) continue;
    seen.add(pkg);
    out.push({ pkg, label: (typeof o.label === 'string' ? o.label.trim().slice(0, 80) : '') || pkg });
  }
  return out;
}
const fold = (s: string) => s.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();
// appList: what the launcher shows — recently launched first (in that order, if still installed), then the rest by
// name; a search matches the name or the package (accents and case ignored), names starting with it first.
export function appList(apps: PhoneApp[], recent: string[], query = ''): PhoneApp[] {
  const q = fold(query.trim()), by = new Map(apps.map((a) => [a.pkg, a]));
  const rec = recent.flatMap((p) => (by.has(p) ? [by.get(p)!] : []));
  const rest = apps.filter((a) => !recent.includes(a.pkg))
    .sort((a, b) => a.label.localeCompare(b.label, undefined, { sensitivity: 'base' }) || a.pkg.localeCompare(b.pkg));
  const all = [...rec, ...rest];
  if (!q) return all;
  const hit = all.filter((a) => fold(a.label).includes(q) || a.pkg.toLowerCase().includes(q));
  return [...hit.filter((a) => fold(a.label).startsWith(q)), ...hit.filter((a) => !fold(a.label).startsWith(q))];
}
// appLetter: the letter avatar of an app without an icon.
export const appLetter = (label: string) => ([...label.trim()].find((c) => /[\p{L}\p{N}]/u.test(c)) || '?').toUpperCase();

// ---- files dropped on the phone (POST …/mirror/push, ≤ 2 GB each, into the phone's Download folder) ----
export const MAX_PUSH = 2 * 1024 ** 3;
export interface PushFile { name: string; size: number; dir?: boolean }
// pushPlan: which dropped files go (in order) and which are refused, with why (folders, over 2 GB).
export function pushPlan<T extends PushFile>(files: T[]): { go: T[]; skip: { file: T; why: string }[] } {
  const go: T[] = [], skip: { file: T; why: string }[] = [];
  for (const f of files) {
    if (f.dir) skip.push({ file: f, why: 'a folder — zip it first' });
    else if (f.size > MAX_PUSH) skip.push({ file: f, why: 'over 2 GB' });
    else go.push(f);
  }
  return { go, skip };
}
// fmtSize: bytes as people read them (one decimal under 10).
export function fmtSize(n: number): string {
  const u = ['B', 'KB', 'MB', 'GB'];
  let i = 0, v = Math.max(0, Number(n) || 0);
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${i && v < 10 ? v.toFixed(1) : Math.round(v)} ${u[i]}`;
}
// pushLine: one file's progress ("2/3 · photo.jpg · 45% · 12 MB of 26 MB"; "… · Saving on the phone…" once sent).
export function pushLine(name: string, sent: number, total: number, n = 1, of = 1): string {
  const head = of > 1 ? `${n}/${of} · ${name}` : name;
  if (total > 0 && sent >= total) return `${head} · Saving on the phone…`;
  const pct = total > 0 ? Math.floor((sent / total) * 100) : 0;
  return `${head} · ${pct}% · ${fmtSize(sent)} of ${fmtSize(total)}`;
}
