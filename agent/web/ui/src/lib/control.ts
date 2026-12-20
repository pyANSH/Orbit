// SPDX-License-Identifier: GPL-3.0-or-later
// The control screen (PROTOCOL 55): the dashboard's control page full screen on a display the user picks (Settings →
// General → Control screen; the window is the agent's, server/controlscreen.go). GET|PUT /api/app/control are the
// settings and the displays; POST runs what the page can't do through the usual routes: Home's shortcuts as the
// island runs them (so a screen or an app opens in the Orbit window, not here) and Listen (a hands-free dictation
// typed into the app in front: this window never takes the keyboard). Pure helpers here are covered by
// test/control.test.ts.
import { api, post } from './api';
import type { Layout, Level, Part } from './controllayout';

export interface ControlDisplay { id: string; x: number; y: number; w: number; h: number; primary: boolean }
export interface ControlView {
  supported: boolean; open: boolean; enabled: boolean; monitor: string; label: string; present: boolean;
  displays: ControlDisplay[]; dictating: boolean;
  onTop?: boolean; // in front of every window (its look: black) or behind them all (see-through); absent: an older agent
  layout?: unknown; // the screen's layout (PROTOCOL 55.2, lib/controllayout.ts normLayout); absent: the default one
  agents?: unknown; // the agent sessions and what keeps them quiet (PROTOCOL 55.3, lib/controlagents.ts normMonitor)
  film?: boolean; // something is full screen on this PC (a film, a game, a presentation)
  try?: { level?: string; n?: number }; // the last "Try it" from Settings: n counts them
}

export const getControl = () => api<ControlView>('/api/app/control');
// layout: a whole layout (lib/controllayout.ts Layout) to keep, or null for the default one again
export const putControl = (p: { enabled?: boolean; onTop?: boolean; monitor?: string; label?: string; layout?: object | null }) => api<ControlView>('/api/app/control', { method: 'PUT', body: p });
export const openControl = (d?: ControlDisplay) => post('/api/app/control', d ? { op: 'open', monitor: d.id, label: sizeLabel(d) } : { op: 'open' });
// controlOff: GET /api/app/control/window — the PC has had no input for a while, so the screen goes dark (and, with
// the app lock, locks). Raw: it needs no session, so a locked page still goes dark.
export const controlOff = () => api<{ off: boolean }>('/api/app/control/window', { raw: true });
// desk: the desktop clock's page on that display (PROTOCOL 58.6): closing it turns the desktop clock off
export const closeControl = (desk = '') => post('/api/app/control/window', desk ? { op: 'close', desk } : { op: 'close' }, { raw: true });
export const runControlShortcut = (id: string) => post('/api/app/control', { op: 'shortcut', id }, { timeout: 65000 });
// tryControl: Settings' "Try it": the open control screen shows and sounds this level once (it reads it within 2 s).
export const tryControl = (level: Level) => post('/api/app/control', { op: 'try', level });
export const toggleDictation = () => post<{ ok: boolean; dictating: boolean }>('/api/app/control', { op: 'dictate' });

// sizeLabel: a display's size, "1024 × 600".
export const sizeLabel = (d: Pick<ControlDisplay, 'w' | 'h'>) => `${d.w} × ${d.h}`;

// displayName: a display in the picker: "Display 2 · 1024 × 600", the main one says so. i: its place in the list
// (primary first, then left to right, as the agent sends them).
export function displayName(d: ControlDisplay, i: number): string {
  return `${d.primary ? 'Main display' : `Display ${i + 1}`} · ${sizeLabel(d)}`;
}

// pickDefault: the display to offer first: the one picked before when it's connected, else the smallest one that
// isn't the main display (a control screen is usually a small extra monitor), else none.
export function pickDefault(v: Pick<ControlView, 'monitor' | 'displays'>): string {
  if (v.monitor && v.displays.some((d) => d.id === v.monitor)) return v.monitor;
  const others = v.displays.filter((d) => !d.primary).sort((a, b) => a.w * a.h - b.w * b.h);
  return others[0]?.id || '';
}

// elapsed: m:ss (h:mm:ss from an hour) from since to now, frozen at pausedSince while paused; '' without a start.
export function elapsed(since: string | undefined, now: number, pausedSince?: string): string {
  const t0 = Date.parse(since || '');
  if (!Number.isFinite(t0)) return '';
  const end = pausedSince && Number.isFinite(Date.parse(pausedSince)) ? Date.parse(pausedSince) : now;
  const s = Math.max(0, Math.floor((end - t0) / 1000)), h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = s % 60;
  const p2 = (n: number) => String(n).padStart(2, '0');
  return h ? `${h}:${p2(m)}:${p2(x)}` : `${m}:${p2(x)}`;
}

// battLine: a phone's battery for its tile: "82%", "82% · charging", '' when it hasn't said.
export function battLine(b: { level: number; charging?: boolean } | undefined): string {
  if (!b || !Number.isFinite(b.level) || b.level < 0) return '';
  return `${Math.round(Math.min(100, b.level))}%${b.charging ? ' · charging' : ''}`;
}

// deckGrid: how the deck's tiles (the shortcuts, then Home's devices: counts, one per group, each under its own
// heading) share a w × h box, in px; u is the screen's unit (ControlScreen's --u). The grid whose tiles are biggest
// and that fits wins, and its rows grow to fill the height (up to DECK.maxH, never taller than a tile is wide). When
// nothing fits: the most columns, rows at their least, and each group shows as many tiles as its rows hold (caps,
// one per group in counts' order: Infinity is all of them; 0 is none, a group the box has no row for). A group that
// shows fewer than it has pages through them (pageOf): nothing scrolls, nothing is cut. h of 0 is "as tall as it
// likes". tight: rows with little room, so the tiles pack closer.
export const DECK = { gap: 0.7, head: 2.3, minW: 7, flowW: 9, minH: 6.9, maxH: 10.5, freeH: 8.4, tightH: 8.2 };
export interface DeckGrid { cols: number; row: number; tight: boolean; caps: number[] }
export function deckGrid(w: number, h: number, counts: number[], u: number): DeckGrid {
  const groups = counts.filter((n) => n > 0), gap = DECK.gap * u, minH = DECK.minH * u;
  const all = counts.map(() => Infinity);
  const grid = (cols: number, row: number, caps = all): DeckGrid => ({ cols, row: Math.floor(row), tight: row < DECK.tightH * u, caps });
  if (!groups.length || !(w > 0) || !(u > 0)) return grid(1, minH);
  const most = Math.max(1, Math.min(Math.max(...groups), Math.floor((w + gap) / (DECK.minW * u + gap))));
  if (!(h > 0)) return grid(most, DECK.freeH * u);
  let best: DeckGrid | null = null, score = 0;
  for (let c = 1; c <= most; c++) {
    const rows = groups.reduce((a, n) => a + Math.ceil(n / c), 0), tw = (w - (c - 1) * gap) / c;
    const th = (h - groups.length * DECK.head * u - (rows - groups.length) * gap) / rows;
    if (th < minH) continue;
    const row = Math.min(th, DECK.maxH * u, tw * 1.05), sc = row * Math.min(tw, row * 1.5);
    if (sc >= score) { score = sc; best = grid(c, row); } // a tie: the more columns, the less stretched the tiles
  }
  if (best) return best;
  // too many: the rows the box holds, one for each group first (in order), then more to whoever has more to show
  const want = counts.map((n) => Math.ceil(n / most)), rows = counts.map(() => 0);
  let used = 0;
  const cost = (i: number) => (rows[i] ? minH + gap : DECK.head * u + minH + (used ? gap : 0));
  for (;;) {
    let pick = -1;
    for (let i = 0; i < counts.length; i++) if (rows[i] < want[i] && used + cost(i) <= h + 0.5 && (pick < 0 || (rows[i] === 0 && rows[pick] > 0) || (rows[pick] > 0 && want[i] - rows[i] > want[pick] - rows[pick]))) pick = i;
    if (pick < 0) break;
    used += cost(pick);
    rows[pick]++;
  }
  // the rows it holds share what is left of the height (as above: up to DECK.maxH, never taller than a tile is wide)
  const n = rows.reduce((a, r) => a + r, 0), shown = rows.filter((r) => r > 0).length;
  const th = n ? (h - shown * DECK.head * u - (n - 1) * gap) / n : minH;
  return grid(most, Math.max(minH, Math.min(th, DECK.maxH * u, ((w - (most - 1) * gap) / most) * 1.05)), counts.map((c, i) => (rows[i] >= want[i] ? Infinity : rows[i] * most)));
}

// pageOf: which of a group's n tiles show when it holds cap of them, on page p: all of them when they fit; else
// cap - 1 tiles and a last place that turns the page ("2 of 3"). from / to: the tiles' indexes (to not included).
export function pageOf(n: number, cap: number, p: number): { from: number; to: number; page: number; pages: number } {
  if (n <= cap) return { from: 0, to: n, page: 0, pages: 1 };
  if (cap < 2) return { from: 0, to: 0, page: 0, pages: 1 };
  const per = cap - 1, pages = Math.ceil(n / per), page = ((p % pages) + pages) % pages;
  return { from: page * per, to: Math.min(n, (page + 1) * per), page, pages };
}

// deckNeed: the least height (px) the deck needs at width w to show every tile without scrolling: as many across as
// fit, the rows at their least (DECK.minH). The column gives the deck at least this much (or all it has) before what
// shares the column with it (the notifications, what's playing) takes the rest. 0 when it has nothing to show.
// roomy (a display taller than wide, where the deck has the page's width): what it likes to have, not its least:
// tiles wide enough to read (DECK.flowW) at an easy height (DECK.freeH).
export function deckNeed(w: number, counts: number[], u: number, roomy = false): number {
  const groups = counts.filter((n) => n > 0);
  if (!groups.length || !(w > 0) || !(u > 0)) return 0;
  const gap = DECK.gap * u, cols = Math.max(1, Math.min(Math.max(...groups), Math.floor((w + gap) / ((roomy ? DECK.flowW : DECK.minW) * u + gap))));
  const rows = groups.reduce((a, n) => a + Math.ceil(n / cols), 0);
  return Math.ceil(groups.length * DECK.head * u + rows * (roomy ? DECK.freeH : DECK.minH) * u + (rows - groups.length) * gap);
}

// clockParts: the clock's digits and its AM / PM (empty on a 24-hour clock) apart, so the page can set them in
// two sizes. parts: Intl.DateTimeFormat#formatToParts of the time.
export function clockParts(parts: { type: string; value: string }[]): { time: string; period: string } {
  const period = parts.find((p) => p.type === 'dayPeriod')?.value || '';
  const time = parts.filter((p) => p.type !== 'dayPeriod').map((p) => p.value).join('').trim();
  return { time, period };
}

// shift: where the whole page sits at minute n, a few px around its place: a screen that shows the same picture
// all day (a small OLED or LCD) keeps no ghost of it. A slow loop of 8 places, each [x, y] in px.
const SHIFT: [number, number][] = [[0, 0], [2, 0], [2, 2], [0, 2], [-2, 2], [-2, 0], [-2, -2], [0, -2]];
export const shift = (minute: number): [number, number] => SHIFT[((Math.floor(minute / 2) % SHIFT.length) + SHIFT.length) % SHIFT.length];

// LONG_PRESS_MS: how long the corner button is held to close the control screen (no accidental taps).
export const LONG_PRESS_MS = 1000;

// WAKE_MS: after a tap wakes the dark screen it stays on this long even if the PC still reads idle (the tap's input
// may not have reached it yet).
export const WAKE_MS = 30_000;

// darkNow: the screen is dark — the agent says off, unless a tap woke it within WAKE_MS.
export const darkNow = (off: boolean, wokeAt: number, now: number) => off && now - wokeAt >= WAKE_MS;

// ---- the screen from its layout, the resting clock, what takes the screen over (PROTOCOL 55.2) -----------------

// flexible: a part that takes a share of the spare height (what's playing, the deck, the notifications); a column
// with none of them centres what it has.
export const flexible = (p: Part) => p.kind === 'deck' || p.block === 'media' || p.block === 'notifications';
// closeBeside: the close button sits beside Listen and Record when they open the column (else in a row of its own).
export const closeBeside = (parts: Part[]) => parts[0]?.kind === 'block' && parts[0].block === 'voice';

// clockOptions: how the clock is written: seconds or not, a 12- or 24-hour clock (null: as the PC's region has it).
export function clockOptions(c: Pick<Layout['clock'], 'seconds' | 'hour12'>): Intl.DateTimeFormatOptions {
  return { hour: 'numeric', minute: '2-digit', ...(c.seconds ? { second: '2-digit' } : {}), ...(c.hour12 === null ? {} : { hour12: c.hour12 }) };
}

// restShift: where the resting clock sits at minute n, in units (ControlScreen's --u): the same slow loop as shift,
// wider (up to a unit and a half each way), since it is the only thing on the screen.
export const restShift = (minute: number): [number, number] => {
  const [x, y] = shift(minute);
  return [x * 0.75, y * 0.75];
};

// isLight: a "#rrggbb" background light enough to want dark text (the "paper" theme): its relative luminance.
export function isLight(hex: string | undefined): boolean {
  if (!hex || !/^#[0-9a-f]{6}$/i.test(hex)) return false;
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.4;
}

// restLine: the one quiet line under the resting clock: what plays ("Hey Jude · The Beatles"), else the next
// routine ("Bedtime in 12:04"), else nothing.
export function restLine(m: { state?: string; title?: string; artist?: string; app?: string } | undefined,
  next: { name?: string; what?: string; left: string } | undefined): { icon: string; text: string } | null {
  if (m?.state === 'playing' && (m.title || m.app)) return { icon: 'music', text: [m.title || m.app, m.artist].filter(Boolean).join(' · ') };
  if (next && (next.name || next.what)) return { icon: 'timer', text: `${next.name || next.what} in ${next.left}` };
  return null;
}

// Takeover: what has the whole screen. A ringing call first, then an agent's message, then a new notification —
// each only when the layout lets it take the screen.
export type Takeover = '' | 'call' | 'agent' | 'notif';
export function pickTakeover(has: { call: boolean; agent: boolean; notif: boolean }, t: Layout['takeover']): Takeover {
  if (has.call && t.calls) return 'call';
  if (has.agent && t.agents) return 'agent';
  if (has.notif && t.notifications) return 'notif';
  return '';
}

// NOTIF_QUEUE: at most this many new notifications wait their turn; the newest win.
export const NOTIF_QUEUE = 5;
// arrivals: the notifications in items that arrived since the screen opened: not seen before (seen holds the ids
// already known), and not older than since (the first load brings the old ones), oldest first. One without a time
// counts as new.
export function arrivals<T extends { id: string; time?: string }>(items: T[], seen: Set<string>, since: number): T[] {
  const at = (i: T) => Date.parse(i.time || '');
  return items.filter((i) => !seen.has(i.id) && !(at(i) < since)).sort((a, b) => (at(a) || 0) - (at(b) || 0));
}
// queueNotifs: new ones join the end of the queue, each id once; past max the oldest waiting ones go.
export function queueNotifs<T extends { id: string }>(queue: T[], fresh: T[], max = NOTIF_QUEUE): T[] {
  const ids = new Set(fresh.map((f) => f.id));
  return [...queue.filter((q) => !ids.has(q.id)), ...fresh].slice(-max);
}

// optCols: how many answer buttons go across a row: two side by side, three in a row, four as two by two.
export const optCols = (n: number) => (n <= 1 ? 1 : n === 2 || n === 4 ? 2 : 3);
