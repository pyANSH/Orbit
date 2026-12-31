// SPDX-License-Identifier: GPL-3.0-or-later
// Pure helpers (no DOM): matching and parsing for the palette, timing, media, battery, device order and
// untrusted-data guards. Ported from the v2 dashboard's core.js; covered by test/core.test.ts.
/* eslint-disable @typescript-eslint/no-explicit-any */
import type { NotifAction } from './types';

export const MAX_DELAY = 3600; // the agent accepts delaySec 0..3600 (PROTOCOL 4.1)

const SEP = /[\s·:\-_/,.()]/;

// fuzzy scores how well q (lowercase, one word) matches s (lowercase): 0 = no match. Substrings beat scattered
// letters, word starts beat the middle of a word; one- and two-letter words must match a word start.
export function fuzzy(q: string, s: string): number {
  if (!q) return 1;
  if (!s) return 0;
  let best = 0;
  for (let i = s.indexOf(q); i >= 0; i = s.indexOf(q, i + 1)) {
    const start = i === 0 || SEP.test(s[i - 1]);
    const whole = start && (i + q.length === s.length || SEP.test(s[i + q.length]));
    best = Math.max(best, (start ? 60 : 20) + (whole ? 25 : 0) + q.length * 4 - Math.min(i, 40) * 0.1);
    if (best >= 85) break;
  }
  if (best || q.length < 3) return best;
  let si = 0, prev = -2, score = 0;
  for (const c of q) {
    const j = s.indexOf(c, si);
    if (j < 0) return 0;
    score += j === prev + 1 ? 3 : j === 0 || SEP.test(s[j - 1]) ? 2 : 0.5;
    prev = j;
    si = j + 1;
  }
  return score >= q.length * 1.2 ? score : 0; // too scattered to mean anything
}

const fold = (s: unknown) => String(s ?? '').toLowerCase().normalize('NFD').replace(/[̀-ͯ]/g, '');
export const tokens = (q: unknown): string[] => fold(q).split(/\s+/).filter(Boolean);

// matchScore: every query token must match the item's text (label + aliases); 0 = no match.
export function matchScore(toks: string[], text: unknown): number {
  const s = fold(text);
  let total = 0;
  for (const t of toks) {
    const f = fuzzy(t, s);
    if (!f) return 0;
    total += f;
  }
  return total || 1;
}

// parseCommand splits a trailing delay off a palette query: "shutdown pc in 30" → {text:"shutdown pc", delaySec:1800}.
// A bare number means minutes; s/sec, m/min, h/hour work too. Delays are capped at MAX_DELAY (capped: true).
export function parseCommand(q: unknown): { text: string; delaySec: number | null; capped: boolean } {
  const raw = String(q || '').trim();
  const m = /^(.*?)\s+in\s+(\d{1,4}(?:[.,]\d+)?)\s*(s|sec|secs|seconds?|m|min|mins|minutes?|h|hr|hrs|hours?)?$/i.exec(raw);
  if (!m || !m[1].trim()) return { text: raw, delaySec: null, capped: false };
  const n = Number(m[2].replace(',', '.')), u = (m[3] || 'm').toLowerCase()[0];
  const sec = Math.round(n * (u === 's' ? 1 : u === 'h' ? 3600 : 60));
  if (!Number.isFinite(sec) || sec <= 0) return { text: raw, delaySec: null, capped: false };
  return { text: m[1].trim(), delaySec: Math.min(sec, MAX_DELAY), capped: sec > MAX_DELAY };
}

// humanDelay: 45 → "45 s", 1800 → "30 min", 3600 → "1 h", 5400 → "1 h 30 min".
export function humanDelay(sec: number): string {
  const s = Math.max(0, Math.round(sec));
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60), h = Math.floor(m / 60);
  return h ? `${h} h${m % 60 ? ` ${m % 60} min` : ''}` : `${m} min`;
}

// parseWait reads the agent's back-off text ("… try again in 30 s" / "in 2 min") → seconds (0 if none).
export function parseWait(msg: unknown): number {
  const m = /in (\d+) ?(s|min)\b/.exec(String(msg || ''));
  return m ? Number(m[1]) * (m[2] === 'min' ? 60 : 1) : 0;
}

// countdown: 299 → "4:59".
export const countdown = (sec: number) => {
  const s = Math.max(0, Math.ceil(sec));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
};

// normCode: what the user typed as a pairing code → 8 Crockford characters (O→0, I/L→1), or '' if impossible.
export function normCode(v: unknown): string {
  const c = String(v || '').toUpperCase().replace(/[\s-]/g, '').replace(/O/g, '0').replace(/[IL]/g, '1');
  return /^[0-9A-HJKMNP-TV-Z]{8}$/.test(c) ? c : '';
}

// New PINs are 6–16 digits; older 4–5 digit PINs may still unlock once (PROTOCOL 19.4).
export const validNewPin = (p: unknown) => /^\d{6,16}$/.test(String(p || ''));
export const pinShaped = (p: unknown) => /^\d{4,16}$/.test(String(p || ''));

// ---- notifications (PROTOCOL 10) ----

// One-time codes: a 4–8 digit code near an OTP keyword that isn't part of a longer number, an amount or a word.
const OTP_KW = /\b(otp|one[- ]?time|verification|verify|security code|passcode|pass code|login code|sign[- ]?in code|auth(entication)? code|2fa|code|pin|kod|código|codice|einmal)\b/gi;
const OTP_CUR = /(?:₹|\$|€|£|\b(?:rs|inr|usd|eur|gbp)\.?)\s*$/i;
const alnum = (c: string | undefined) => !!c && /[\p{L}\p{N}]/u.test(c);
const numSep = (sep: string | undefined, d: string | undefined) => !!sep && /[.,]/.test(sep) && /\d/.test(d || '');
export function otpCode(text: unknown): string {
  const s = String(text || '');
  const kw = [...s.matchAll(OTP_KW)].map((m) => [m.index!, m.index! + m[0].length]);
  if (!kw.length) return '';
  let best = '', bestD = Infinity;
  for (const m of s.matchAll(/\d(?:[ -]?\d)*/g)) {
    const a = m.index!, b = a + m[0].length, code = m[0].replace(/\D/g, '');
    if (code.length < 4 || code.length > 8 || alnum(s[a - 1]) || alnum(s[b]) || numSep(s[a - 1], s[a - 2]) || numSep(s[b], s[b + 1])
      || OTP_CUR.test(s.slice(0, a))) continue;
    const d = Math.min(...kw.map(([x, y]) => (b <= x ? x - b : a >= y ? a - y : 0)));
    if (d < bestD) { best = code; bestD = d; }
  }
  return best;
}

// notifButtons: a feed item's phone buttons (PROTOCOL 47) — the one reply box (the first text-taking button, one the
// app calls "reply" first) and the plain buttons. smsThread: the item already offers the SMS conversation's own reply,
// so its text-taking buttons are left out. Malformed entries are dropped.
export function notifButtons(item: { actions?: unknown } | null | undefined, smsThread = false): { reply: NotifAction | null; buttons: NotifAction[] } {
  const all = (Array.isArray(item?.actions) ? item!.actions as unknown[] : []).filter((a): a is NotifAction =>
    !!a && typeof a === 'object' && Number.isInteger((a as NotifAction).index) && typeof (a as NotifAction).title === 'string' && !!(a as NotifAction).title.trim());
  const texts = all.filter((a) => a.reply === true);
  const reply = smsThread ? null : texts.find((a) => a.hint === 'reply') || texts[0] || null;
  return { reply, buttons: all.filter((a) => a.reply !== true) };
}

// notifRow: what stays the same when a phone notification is updated (a new message; its feed id changes): the
// phone and its key. Reply boxes and their notes follow it, so typed text survives the update.
export function notifRow(i: { id?: unknown; from?: unknown; key?: unknown } | null | undefined): string {
  return i?.key ? `${String(i.from || '')}\u0000${String(i.key)}` : `id\u0000${String(i?.id ?? '')}`;
}

export const DAYS = ['Today', 'Yesterday', 'Earlier'] as const;
export function dayOf(iso: unknown, at = Date.now()): (typeof DAYS)[number] {
  const t = Date.parse(String(iso)), d0 = new Date(at);
  d0.setHours(0, 0, 0, 0);
  const y = new Date(d0);
  y.setDate(y.getDate() - 1);
  return !Number.isFinite(t) ? 'Earlier' : t >= +d0 ? 'Today' : t >= +y ? 'Yesterday' : 'Earlier';
}

export interface NotifGroup { k: string; app: string; from: string; fromName: string; items: any[] }
// groupNotifs: feed items → day sections of groups, one group per phone + app, newest first; a group sits in the
// section of its newest item. Empty sections dropped.
export function groupNotifs(items: unknown, at = Date.now()): { day: string; groups: NotifGroup[] }[] {
  const groups = new Map<string, NotifGroup>(), ts = (i: any) => Date.parse(i?.time) || 0;
  for (const it of [...(Array.isArray(items) ? items : [])].filter(Boolean).sort((a, b) => ts(b) - ts(a))) {
    const app = String(it.app || it.pkg || 'Notification'), from = String(it.from || ''), k = `${from}|${app}`;
    let g = groups.get(k);
    if (!g) groups.set(k, (g = { k, app, from, fromName: String(it.fromName || ''), items: [] }));
    g.items.push(it);
  }
  const out = DAYS.map((day) => ({ day, groups: [] as NotifGroup[] }));
  for (const g of groups.values()) out[DAYS.indexOf(dayOf(g.items[0].time, at))].groups.push(g);
  return out.filter((s) => s.groups.length);
}

// Avatar colour slot (0–7) and initial for a name.
export const hueOf = (s: unknown) => { let h = 0; for (const c of String(s || '')) h = (h * 31 + c.codePointAt(0)!) >>> 0; return h % 8; };
export const initialOf = (s: unknown) => ([...String(s || '').trim()][0] || '?').toUpperCase();

// ---- now playing (PROTOCOL 22) ----
const ART_RE = /^data:image\/(?:jpeg|png);base64,[A-Za-z0-9+/]+=*$/;
// safeArt: the art data URI when it is a plain JPEG/PNG one, else ''.
export const safeArt = (s: unknown) => (typeof s === 'string' && s.length <= 32768 && ART_RE.test(s) ? s : '');

// mediaPos: position in ms at time `at` (server clock): extrapolated while playing, clamped to the duration.
export function mediaPos(m: any, at = Date.now()): number {
  if (!m || typeof m !== 'object') return 0;
  const dur = Number(m.durationMs) > 0 ? Number(m.durationMs) : Infinity;
  let p = Math.max(0, Number(m.positionMs) || 0);
  const t = Date.parse(m.at);
  if (m.state === 'playing' && Number.isFinite(t)) p += Math.max(0, at - t);
  return Math.min(p, dur);
}

// fmtMs: 61000 → "1:01", 3725000 → "1:02:05".
export function fmtMs(ms: unknown): string {
  const s = Math.max(0, Math.floor((Number(ms) || 0) / 1000)), h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  const x = String(s % 60).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${x}` : `${m}:${x}`;
}

// playingList: devices with media, playing ones first, otherwise in the given (device list) order.
export function playingList<T = any>(devices: unknown): T[] {
  const ok = (d: any) => d && typeof d === 'object' && d.os !== 'ios' && d.media && typeof d.media === 'object' && !d.parentId && d.source !== 'accessory';
  const list = (Array.isArray(devices) ? devices : []).filter(ok);
  const rank = (d: any) => (d.media.state === 'playing' ? 0 : d.media.state === 'paused' ? 1 : 2);
  return list.map((d, i) => [d, i] as const).sort((a, b) => rank(a[0]) - rank(b[0]) || a[1] - b[1]).map(([d]) => d);
}

// seekTo: the position a click at fraction f (0..1) of the bar asks for, or null when the track can't seek.
export function seekTo(m: any, f: number): number | null {
  const dur = Number(m?.durationMs) || 0;
  if (!m?.canSeek || dur <= 0 || !Number.isFinite(f)) return null;
  return Math.round(Math.min(1, Math.max(0, f)) * dur);
}

// ---- battery and device order ----
// isCharging: actively charging and not stale (offline devices keep their last battery, so they don't count).
export const isCharging = (d: any) => !!d && d.battery?.charging === true && Number.isFinite(d.battery?.level) && d.online !== false;

export interface BatState { lv: number; s: 'charging' | 'full' | 'plugged' | 'low' | 'crit' | 'ok'; tone: 'ok' | 'warn' | 'bad' | '' }
// batteryState: what the battery is doing, for the label and colour; null without a battery.
export function batteryState(b: any): BatState | null {
  if (!b || !Number.isFinite(b.level)) return null;
  const lv = Math.max(0, Math.min(100, Math.round(b.level)));
  if (b.charging) return { lv, s: lv >= 100 ? 'full' : 'charging', tone: 'ok' };
  if (b.plugged && lv >= 99) return { lv, s: 'full', tone: 'ok' };
  if (b.plugged) return { lv, s: 'plugged', tone: '' };
  return lv < 15 ? { lv, s: 'crit', tone: 'bad' } : lv <= 30 ? { lv, s: 'low', tone: 'warn' } : { lv, s: 'ok', tone: '' };
}

const byName = (a: any, b: any) => String(a.name || a.id).localeCompare(String(b.name || b.id)) || String(a.id).localeCompare(String(b.id));
const seenAt = (d: any) => Date.parse(d.lastSeen || d.lastConnected || d.updatedAt) || 0;

// orderDevices splits /api/devices rows into groups. The order depends only on device state (never on the order
// the agent sent), so an update that changes nothing moves nothing:
//   online  — this PC, then PCs (agents, pc/laptop/server), phones, tablets, everything else; then by name,
//   offline — most recently seen first,
//   other   — non-Orbit Tailscale / manual devices without Orbit: online first, then by name.
// kids: host id → its accessories (connected first, then by name). Accessories whose host isn't listed are top level.
export function orderDevices(devices: unknown, selfId = '') {
  const devs = (Array.isArray(devices) ? devices : []).filter((d) => d && typeof d === 'object' && d.id != null);
  const ids = new Set(devs.map((d) => d.id));
  const self = (d: any) => d.source === 'self' || (!!selfId && d.id === selfId);
  const kid = (d: any) => d.parentId != null && d.parentId !== d.id && ids.has(d.parentId);
  const other = (d: any) => !d.agent && !self(d) && d.source === 'tailscale';
  const kids = new Map<string, any[]>(), tops: any[] = [];
  for (const d of devs) {
    if (!kid(d)) { tops.push(d); continue; }
    if (!kids.has(d.parentId)) kids.set(d.parentId, []);
    kids.get(d.parentId)!.push(d);
  }
  // a host that is itself an accessory of someone else would hide its own accessories: lift those up
  const topIds = new Set(tops.map((d) => d.id));
  for (const [pid, k] of [...kids]) if (!topIds.has(pid)) { kids.delete(pid); tops.push(...k); }
  const live = (d: any) => d.connected !== false && d.online !== false;
  for (const k of kids.values()) k.sort((a, b) => Number(live(b)) - Number(live(a)) || byName(a, b));
  const kindRank = (d: any) => (self(d) ? 0 : d.agent || /^(pc|laptop|server)$/.test(d.kind) ? 1 : d.kind === 'phone' ? 2 : d.kind === 'tablet' ? 3 : 4);
  const main = tops.filter((d) => !other(d));
  return {
    online: main.filter((d) => d.online === true).sort((a, b) => kindRank(a) - kindRank(b) || byName(a, b)),
    offline: main.filter((d) => d.online !== true).sort((a, b) => seenAt(b) - seenAt(a) || byName(a, b)),
    other: tops.filter(other).sort((a, b) => Number(b.online === true) - Number(a.online === true) || byName(a, b)),
    kids,
  };
}

// signalBars: Wi-Fi signal 0..100 → 0..4 bars (0 = unknown).
export const signalBars = (s: unknown) => (typeof s === 'number' && Number.isFinite(s) && s > 0 ? Math.max(1, Math.min(4, Math.ceil(s / 25))) : 0);

// ---- untrusted-data helpers (device fields come from other PCs and phones) ----
// own: table lookup that only sees the table's own keys ("constructor", "__proto__", "toString" → undefined).
// Reads before checking, so a Svelte $state proxy tracks the key even while it is missing.
export function own<T>(o: Record<string, T> | null | undefined, k: unknown): T | undefined {
  if (o == null || (typeof k !== 'string' && typeof k !== 'number')) return undefined;
  const v = o[k as string];
  return Object.hasOwn(o, k) ? v : undefined;
}
// strList: the non-empty strings of a list; anything else → [].
export const strList = (v: unknown): string[] => (Array.isArray(v) ? v : []).filter((x) => typeof x === 'string' && x !== '');
// screenMonitors: monitors with whole positive pixel sizes only (they end up in coordinate maths).
const px = (n: unknown) => Number.isSafeInteger(n) && (n as number) > 0 && (n as number) <= 65535;
export const screenMonitors = (v: unknown) => (Array.isArray(v) ? v : [])
  .filter((m) => m && typeof m === 'object' && px(m.width) && px(m.height))
  .map((m) => ({ ...m, primary: m.primary === true })) as { width: number; height: number; primary: boolean }[];
// safeDecode: decodeURIComponent that returns '' for malformed input instead of throwing.
export const safeDecode = (s: unknown) => { try { return decodeURIComponent(String(s ?? '')); } catch { return ''; } };
// dict: a prototype-free copy of a stored map keyed by device id / action, values through fn.
export function dict<T = any>(o: unknown, fn: (v: any) => T = (v) => v): Record<string, T> {
  const d = Object.create(null) as Record<string, T>;
  if (o && typeof o === 'object' && !Array.isArray(o)) for (const [k, v] of Object.entries(o)) d[k] = fn(v);
  return d;
}
// vertStep: index of the box visually below (dir 1) or above (dir -1) box i in a grid: the nearest one in the
// same column, else the nearest row in that direction (closest column first). -1 when there is none.
export function vertStep(boxes: { left: number; top: number }[], i: number, dir: 1 | -1): number {
  const c = boxes[i];
  if (!c) return -1;
  let best = -1, bk: number[] | null = null;
  boxes.forEach((b, j) => {
    if (j === i || !(dir > 0 ? b.top > c.top + 1 : b.top < c.top - 1)) return;
    const k = [Math.abs(b.left - c.left) < 4 ? 0 : 1, Math.abs(b.top - c.top), Math.abs(b.left - c.left)];
    if (!bk || (k[0] - bk[0] || k[1] - bk[1] || k[2] - bk[2]) < 0) { best = j; bk = k; }
  });
  return best;
}
// hexId: random lowercase hex of n characters (message and action ids).
export const hexId = (n: number) => Array.from(crypto.getRandomValues(new Uint8Array(Math.ceil(n / 2))), (b) => b.toString(16).padStart(2, '0')).join('').slice(0, n);
// holdHint: a hold-to-confirm button's hint, "Sign out" → "Hold to sign out". Only the leading verb is lowercased,
// so a name after it keeps its capitals ("unpair Pixel 8" → "Hold to unpair Pixel 8").
export const holdHint = (label: string) => `Hold to ${label.replace(/^\S+/, (w) => w.toLowerCase())}`;
