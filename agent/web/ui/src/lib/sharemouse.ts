// SPDX-License-Identifier: GPL-3.0-or-later
// Shared mouse and keyboard (Settings → Features → Shared mouse and keyboard; SHARE-CONTRACT 2): this PC's screens
// and the owner's other PCs and Android phones placed beside them, where the mouse carries on when it leaves the
// screen there. The agent serves GET|PUT /api/sharemouse and judges every placement; this file mirrors its rules so a
// drag never ends on a spot it would refuse, and holds the rest of the page's arithmetic (drawing to scale, snapping,
// the first free spot, the keyboard's steps). Pure, so tests can run it; components/ShareMouse.svelte only draws.
//
// Words of the contract kept here: an "edge" is a side of one screen (left | right | top | bottom); "at" is pixels
// from the start of that edge (its top for left / right, its left for top / bottom) to the start of the device's
// "tile" (its size in this PC's pixels). Along a left / right edge the tile's h runs and its w sticks out; along top /
// bottom its w runs and its h sticks out. A tile longer than its edge sits at 0. Refused: a tile on a stretch of the
// edge where another screen touches it ("inner"), two tiles sharing a stretch of one edge ("overlap"). The agent
// clamps "at" into 0 … edge length − run. People read none of these words: the page says "side".

export type Edge = 'left' | 'right' | 'top' | 'bottom';
export type ShareState = 'ready' | 'offline' | 'setup' | 'update' | 'ask' | 'refused';
export interface Screen { index: number; x: number; y: number; w: number; h: number; primary: boolean }
export interface Size { w: number; h: number }
export interface Place { screen: number; edge: Edge; at: number }
// via: a phone's way of control (CTRL-CONTRACT 3: the Orbit app or Wireless debugging); why: for a phone in "setup", the
// way that needs it. Both missing from an older agent.
export type Via = 'app' | 'adb';
export interface ShareDevice { id: string; name: string; kind: 'pc' | 'phone'; os: string; tile: Size; state: ShareState; place?: Place; via?: Via; why?: Via }
// how the mouse leaves this PC (SHAREX-CONTRACT 3): pushed off a side ("edge"), or Ctrl+Alt and an arrow key ("keys",
// where the system doesn't let Orbit see the pointer reach a side). A need: something the person must allow first;
// "open" = the agent opens the system page (POST /api/sharemouse/fix), "copy" = a command line to run.
export type How = 'edge' | 'keys';
export interface ShareNeed { id: string; text: string; action: 'open' | 'copy'; command?: string }
export interface Share {
  can: boolean; on: boolean; clipboard: boolean; accept: boolean; back: string; how: How; needs: ShareNeed[];
  screens: Screen[]; devices: ShareDevice[]; now: string;
}
export interface PlaceOf extends Place { id: string }
export interface Rect { x: number; y: number; w: number; h: number }
export interface Point { x: number; y: number }
export type Refusal = 'overlap' | 'inner' | 'unknown' | 'bad';

export const EDGES: Edge[] = ['right', 'left', 'top', 'bottom']; // the order the first free spot tries
const STATES: ShareState[] = ['ready', 'offline', 'setup', 'update', 'ask', 'refused'];
export const BACK_KEY = 'Ctrl+Alt+Esc'; // fixed in this version (contract 1); GET says it as "back"

// ---- what the agent sends ----

const num = (v: unknown, d = 0) => (typeof v === 'number' && Number.isFinite(v) ? v : d);
const isEdge = (v: unknown): v is Edge => v === 'left' || v === 'right' || v === 'top' || v === 'bottom';
const isVia = (v: unknown): v is Via => v === 'app' || v === 'adb';

// normShare: GET /api/sharemouse as this page uses it, whatever came (an older agent, a half answer).
export function normShare(v: unknown): Share {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>;
  const screens: Screen[] = (Array.isArray(o.screens) ? o.screens : []).filter((s) => s && typeof s === 'object').map((s: any, i) => ({
    index: Number.isInteger(s.index) ? s.index : i, x: num(s.x), y: num(s.y), w: Math.max(1, num(s.w, 1)), h: Math.max(1, num(s.h, 1)), primary: s.primary === true,
  }));
  if (screens.length && !screens.some((s) => s.primary)) screens[0].primary = true;
  const devices: ShareDevice[] = (Array.isArray(o.devices) ? o.devices : []).filter((d: any) => d && typeof d.id === 'string' && d.id).map((d: any) => {
    const p = d.place;
    const place = p && typeof p === 'object' && isEdge(p.edge) && screens.some((s) => s.index === p.screen) ? { screen: p.screen, edge: p.edge, at: Math.max(0, num(p.at)) } : undefined;
    return {
      id: d.id, name: typeof d.name === 'string' && d.name ? d.name : 'Device', kind: d.kind === 'phone' ? 'phone' : 'pc', os: typeof d.os === 'string' ? d.os : '',
      tile: { w: Math.max(1, num(d.tile?.w, 1)), h: Math.max(1, num(d.tile?.h, 1)) },
      state: STATES.includes(d.state) ? d.state : 'offline', ...(place ? { place } : {}),
      ...(d.kind === 'phone' && isVia(d.via) ? { via: d.via } : {}), ...(d.kind === 'phone' && d.state === 'setup' && isVia(d.why) ? { why: d.why } : {}),
    };
  });
  // a need without words or a way to act on it is left out (an "open" one the page can't open, a "copy" with no command)
  const needs: ShareNeed[] = (Array.isArray(o.needs) ? o.needs : []).filter((n: any) => n && typeof n.id === 'string' && n.id && typeof n.text === 'string' && n.text)
    .flatMap((n: any): ShareNeed[] => n.action === 'copy' ? (typeof n.command === 'string' && n.command ? [{ id: n.id, text: n.text, action: 'copy', command: n.command }] : [])
      : n.action === 'open' ? [{ id: n.id, text: n.text, action: 'open' }] : []);
  const can = o.can === true;
  return {
    can, on: o.on === true, clipboard: o.clipboard !== false, accept: o.accept !== false,
    back: typeof o.back === 'string' && o.back ? o.back : BACK_KEY, how: o.how === 'keys' ? 'keys' : 'edge', needs: can ? needs : [],
    screens, devices, now: typeof o.now === 'string' ? o.now : '',
  };
}

// backKeys: the back key as keys to draw ("Ctrl+Alt+Esc" → Ctrl, Alt, Esc); jumpKeys: the modifiers of it that, with an
// arrow key, move the mouse to a device in "keys" mode (the same Ctrl and Alt: "Control", "Option" on a Mac).
export const backKeys = (back: string) => back.split('+').filter(Boolean);
export const jumpKeys = (back: string) => { const k = backKeys(back); return k.length > 1 ? k.slice(0, -1) : ['Ctrl', 'Alt']; };

// placesOf: the "places" list PUT /api/sharemouse takes: every placed device (one left out is no longer placed).
export const placesOf = (devs: ShareDevice[]): PlaceOf[] => devs.filter((d) => d.place).map((d) => ({ id: d.id, ...d.place! }));

// ---- one side of one screen ----

export const vertical = (e: Edge) => e === 'left' || e === 'right';
export const edgeLen = (s: Screen, e: Edge) => (vertical(e) ? s.h : s.w);
export const runOf = (t: Size, e: Edge) => (vertical(e) ? t.h : t.w); // along the edge
export const screenOf = (sh: Pick<Share, 'screens'>, i: number) => sh.screens.find((s) => s.index === i);
const overlaps = (a0: number, a1: number, b0: number, b1: number) => a0 < b1 && b0 < a1; // sharing a stretch, not only a point

// tileRect: where a tile is on the virtual desktop.
export function tileRect(s: Screen, e: Edge, at: number, t: Size): Rect {
  switch (e) {
    case 'left': return { x: s.x - t.w, y: s.y + at, w: t.w, h: t.h };
    case 'right': return { x: s.x + s.w, y: s.y + at, w: t.w, h: t.h };
    case 'top': return { x: s.x + at, y: s.y - t.h, w: t.w, h: t.h };
    case 'bottom': return { x: s.x + at, y: s.y + s.h, w: t.w, h: t.h };
  }
}

// inner: the stretches of a screen's edge another screen touches ([from, to) from the edge's start): the mouse goes
// on to that screen there, so no device may sit on them.
export function inner(screens: Screen[], s: Screen, e: Edge): [number, number][] {
  const out: [number, number][] = [];
  for (const o of screens) {
    if (o === s || o.index === s.index) continue;
    const touch = e === 'left' ? o.x + o.w === s.x : e === 'right' ? o.x === s.x + s.w : e === 'top' ? o.y + o.h === s.y : o.y === s.y + s.h;
    if (!touch) continue;
    const [a, b, base] = vertical(e) ? [Math.max(o.y, s.y), Math.min(o.y + o.h, s.y + s.h), s.y] : [Math.max(o.x, s.x), Math.min(o.x + o.w, s.x + s.w), s.x];
    if (b > a) out.push([a - base, b - base]);
  }
  return out;
}

// clampAt: "at" as the agent stores it: 0 … edge length − run, whole pixels, 0 for a tile longer than the edge.
export const clampAt = (at: number, len: number, run: number) => (run >= len ? 0 : Math.min(Math.max(0, Math.round(num(at))), len - run));

// blockers: what a device can't share a stretch with on this edge: the inner stretches and the other tiles there.
function blockers(sh: Share, s: Screen, e: Edge, self: string, places: PlaceOf[]): [number, number][] {
  const out = inner(sh.screens, s, e);
  for (const p of places) {
    if (p.id === self || p.screen !== s.index || p.edge !== e) continue;
    const d = sh.devices.find((x) => x.id === p.id);
    if (d) out.push([p.at, p.at + runOf(d.tile, e)]);
  }
  return out;
}

// spots: the "at" values (closed ranges) where a device may sit on a screen's edge, beside what's there already.
export function spots(sh: Share, id: string, screen: number, e: Edge, places = placesOf(sh.devices)): [number, number][] {
  const s = screenOf(sh, screen), d = sh.devices.find((x) => x.id === id);
  if (!s || !d) return [];
  const len = edgeLen(s, e), run = runOf(d.tile, e);
  let free: [number, number][] = [[0, Math.max(0, len - run)]];
  for (const [b0, b1] of blockers(sh, s, e, id, places)) {
    // at is refused where [at, at + run) shares a stretch with [b0, b1): b0 − run < at < b1
    const p = b0 - run, q = b1;
    free = free.flatMap(([a, c]) => {
      const keep: [number, number][] = [];
      if (a <= Math.min(c, p)) keep.push([a, Math.min(c, p)]);
      if (Math.max(a, q) <= c) keep.push([Math.max(a, q), c]);
      return keep;
    });
  }
  return free;
}

// nearest: the allowed value nearest to want (whole pixels), or null when there is none.
function nearest(free: [number, number][], want: number): number | null {
  let best: number | null = null;
  for (const [a, c] of free) {
    const lo = Math.ceil(a), hi = Math.floor(c);
    if (lo > hi) continue;
    const v = Math.min(Math.max(Math.round(want), lo), hi);
    if (best === null || Math.abs(v - want) < Math.abs(best - want)) best = v;
  }
  return best;
}

// placeAt: the spot on a screen's edge nearest to want (an "at"); want left out = the middle of the edge.
export function placeAt(sh: Share, id: string, screen: number, e: Edge, want?: number, places = placesOf(sh.devices)): Place | null {
  const s = screenOf(sh, screen), d = sh.devices.find((x) => x.id === id);
  if (!s || !d) return null;
  const at = nearest(spots(sh, id, screen, e, places), want ?? (edgeLen(s, e) - runOf(d.tile, e)) / 2);
  return at === null ? null : { screen, edge: e, at };
}

// screensInOrder: the primary screen, then the others in their order.
const screensInOrder = (sh: Share) => [...sh.screens].sort((a, b) => Number(b.primary) - Number(a.primary) || a.index - b.index);

// firstFree: where "Place" puts a device: right of the primary screen, then left, above, below (each time as near the
// middle of that side as there's room), then the same round the other screens. null when nowhere is free.
export function firstFree(sh: Share, id: string): Place | null {
  const places = placesOf(sh.devices);
  for (const s of screensInOrder(sh)) for (const e of EDGES) {
    const p = placeAt(sh, id, s.index, e, undefined, places);
    if (p) return p;
  }
  return null;
}

// landing: where a dragged device lands with its middle at c (virtual desktop pixels): of every free spot on every
// side of every screen, the one whose middle is nearest to c. So it slides along a side while dragged along it, and
// jumps to another side or screen once that is nearer. null when nowhere is free.
export function landing(sh: Share, id: string, c: Point): Place | null {
  const d = sh.devices.find((x) => x.id === id);
  if (!d) return null;
  const places = placesOf(sh.devices);
  let best: Place | null = null, bestD = Infinity;
  for (const s of sh.screens) for (const e of EDGES) {
    const run = runOf(d.tile, e);
    const want = vertical(e) ? c.y - s.y - run / 2 : c.x - s.x - run / 2;
    const p = placeAt(sh, id, s.index, e, want, places);
    if (!p) continue;
    const r = tileRect(s, e, p.at, d.tile);
    const dist = Math.hypot(r.x + r.w / 2 - c.x, r.y + r.h / 2 - c.y);
    if (dist < bestD) { best = p; bestD = dist; }
  }
  return best;
}

// nudge: an arrow key on a focused device: along its side by a twentieth of the side (a quarter with Shift), to the
// nearest free spot that way (past another device in the way). The same place when it can't go further.
export function nudge(sh: Share, id: string, dir: -1 | 1, big = false): Place | null {
  const d = sh.devices.find((x) => x.id === id), p = d?.place, s = p && screenOf(sh, p.screen);
  if (!d || !p || !s) return null;
  const len = edgeLen(s, p.edge), run = runOf(d.tile, p.edge);
  const target = clampAt(p.at + dir * Math.max(8, Math.round(len * (big ? 0.25 : 0.05))), len, run);
  let best: number | null = null;
  for (const [a, c] of spots(sh, id, p.screen, p.edge)) {
    const lo = Math.ceil(a), hi = Math.floor(c);
    if (lo > hi) continue;
    const v = Math.min(Math.max(target, lo), hi);
    if (dir * (v - p.at) <= 0) continue;
    if (best === null || Math.abs(v - target) < Math.abs(best - target)) best = v;
  }
  return best === null ? p : { ...p, at: best };
}

// sides: for the "Side" choice, every side of every screen and whether the device fits there now.
export function sides(sh: Share, id: string): { screen: number; edge: Edge; free: boolean }[] {
  const places = placesOf(sh.devices);
  return screensInOrder(sh).flatMap((s) => EDGES.map((e) => ({ screen: s.index, edge: e, free: !!placeAt(sh, id, s.index, e, undefined, places) })));
}

// withPlace: the devices with one placed (place) or no longer placed (null).
export const withPlace = (devs: ShareDevice[], id: string, place: Place | null): ShareDevice[] =>
  devs.map((d) => (d.id !== id ? d : place ? { ...d, place } : (({ place: _, ...rest }) => rest)(d)));

// judge: what the agent answers a PUT's "places" (contract 2): null when it accepts them (after clamping "at"), or
// why not. The mock serves this; the page never sends what it refuses.
export function judge(sh: Share, places: unknown): { code: Refusal; id?: string } | { places: PlaceOf[] } {
  if (!Array.isArray(places)) return { code: 'bad' };
  const seen = new Set<string>(), out: PlaceOf[] = [];
  for (const p of places as any[]) {
    if (!p || typeof p.id !== 'string' || !p.id) return { code: 'bad' };
    if (!sh.devices.some((d) => d.id === p.id)) return { code: 'unknown', id: p.id };
    if (seen.has(p.id) || !isEdge(p.edge) || !Number.isInteger(p.screen) || typeof p.at !== 'number' || !Number.isFinite(p.at)) return { code: 'bad', id: p.id };
    const s = screenOf(sh, p.screen);
    if (!s) return { code: 'bad', id: p.id };
    seen.add(p.id);
    const d = sh.devices.find((x) => x.id === p.id)!;
    out.push({ id: p.id, screen: p.screen, edge: p.edge, at: clampAt(p.at, edgeLen(s, p.edge), runOf(d.tile, p.edge)) });
  }
  for (const p of out) {
    const s = screenOf(sh, p.screen)!, d = sh.devices.find((x) => x.id === p.id)!, run = runOf(d.tile, p.edge);
    if (inner(sh.screens, s, p.edge).some(([a, b]) => overlaps(p.at, p.at + run, a, b))) return { code: 'inner', id: p.id };
  }
  for (let i = 0; i < out.length; i++) for (let j = i + 1; j < out.length; j++) {
    const a = out[i], b = out[j];
    if (a.screen !== b.screen || a.edge !== b.edge) continue;
    const ra = runOf(sh.devices.find((x) => x.id === a.id)!.tile, a.edge), rb = runOf(sh.devices.find((x) => x.id === b.id)!.tile, b.edge);
    if (overlaps(a.at, a.at + ra, b.at, b.at + rb)) return { code: 'overlap', id: b.id };
  }
  return { places: out };
}

// ---- drawing to scale ----

export interface View { scale: number; x: number; y: number; w: number; h: number } // x, y: the desktop point at the top left

// view: the whole arrangement fitted into width × at most maxH (px): every screen and every placed device, with a
// margin of a tenth of the screens' size all round. room: a device about to be dragged: the margin grows so it fits on
// any side of any screen, and the page keeps that view until it's dropped (the drawing doesn't move under the pointer).
export function view(sh: Share, width: number, maxH: number, room?: Size): View {
  if (!sh.screens.length || width <= 0) return { scale: 0, x: 0, y: 0, w: 0, h: 0 };
  let x0 = Math.min(...sh.screens.map((s) => s.x)), y0 = Math.min(...sh.screens.map((s) => s.y));
  let x1 = Math.max(...sh.screens.map((s) => s.x + s.w)), y1 = Math.max(...sh.screens.map((s) => s.y + s.h));
  const m = Math.max(x1 - x0, y1 - y0) / 10;
  for (const d of sh.devices) {
    const s = d.place && screenOf(sh, d.place.screen);
    if (!s) continue;
    const r = tileRect(s, d.place!.edge, d.place!.at, d.tile);
    x0 = Math.min(x0, r.x); y0 = Math.min(y0, r.y); x1 = Math.max(x1, r.x + r.w); y1 = Math.max(y1, r.y + r.h);
  }
  const mx = Math.max(m, room ? room.w + m / 2 : 0), my = Math.max(m, room ? room.h + m / 2 : 0);
  x0 -= mx; y0 -= my; x1 += mx; y1 += my;
  const scale = Math.min(width / (x1 - x0), maxH / (y1 - y0));
  return { scale, x: x0, y: y0, w: (x1 - x0) * scale, h: (y1 - y0) * scale };
}

// toPx / fromPx: desktop pixels ↔ the drawing's CSS pixels.
export const toPx = (v: View, r: Rect): Rect => ({ x: (r.x - v.x) * v.scale, y: (r.y - v.y) * v.scale, w: r.w * v.scale, h: r.h * v.scale });
export const fromPx = (v: View, p: Point): Point => ({ x: p.x / v.scale + v.x, y: p.y / v.scale + v.y });

// ---- names beside small devices ----

// capRect: where the name of a device drawn too small to hold it goes (the drawing's pixels): just inside the screen,
// beside the device, about as wide as its text (11px, a little over 6px a letter), two lines with "The mouse is here".
export function capRect(r: Rect, e: Edge, text: string, here = false): Rect {
  const w = Math.max(text.length, here ? 17 : 0) * 6.4 + 2, h = here ? 28 : 14;
  switch (e) {
    case 'left': return { x: r.x + r.w + 4, y: r.y + r.h / 2 - h / 2, w, h };
    case 'right': return { x: r.x - 4 - w, y: r.y + r.h / 2 - h / 2, w, h };
    case 'top': return { x: r.x + r.w / 2 - w / 2, y: r.y + r.h + 4, w, h };
    case 'bottom': return { x: r.x + r.w / 2 - w / 2, y: r.y - 4 - h, w, h };
  }
}
const meets = (a: Rect, b: Rect, pad = 2) => a.x < b.x + b.w + pad && b.x < a.x + a.w + pad && a.y < b.y + b.h + pad && b.y < a.y + a.h + pad;

// fitCaps: the names that fit without running into another, a screen's own label or a device (first come first): with
// many devices close together the rest are left out (the list below says each, and a device says its name on hover).
export function fitCaps(caps: { id: string; r: Rect }[], blockers: Rect[]): Set<string> {
  const taken = [...blockers], out = new Set<string>();
  for (const c of caps) {
    if (taken.some((b) => meets(c.r, b))) continue;
    taken.push(c.r); out.add(c.id);
  }
  return out;
}

// ---- words ----

export const SIDE_WORD: Record<Edge, string> = { left: 'Left', right: 'Right', top: 'Above', bottom: 'Below' };

// screenName: "this PC's screen" ("this Mac's" on a Mac: here is host.here), or "screen 2" when there are several
// (they're numbered on the drawing).
export const screenName = (sh: Pick<Share, 'screens'>, i: number, here = 'this PC') => (sh.screens.length > 1 ? `screen ${i + 1}` : `${here}’s screen`);

// whereWords: "Right of this PC's screen", "Above screen 2", "Not placed".
export function whereWords(sh: Pick<Share, 'screens'>, p?: Place, here = 'this PC'): string {
  if (!p) return 'Not placed';
  const rel = p.edge === 'left' ? 'Left of' : p.edge === 'right' ? 'Right of' : p.edge === 'top' ? 'Above' : 'Below';
  return `${rel} ${screenName(sh, p.screen, here)}`;
}

// STATE_WORDS: each state in words: a short one for the drawing, a line for the list (what to do about it).
export const STATE_WORDS: Record<ShareState, { short: string; line: string }> = {
  ready: { short: 'Ready', line: 'Ready' },
  offline: { short: 'Offline', line: 'Offline. It works again once it’s back.' },
  setup: { short: 'Needs setting up', line: 'Set up Phone screen for this phone' }, // an older agent: no "why" (stateWords)
  update: { short: 'Needs an update', line: 'Update Orbit on this device' },
  ask: { short: 'Will ask first', line: 'That PC will ask the first time the mouse arrives' },
  refused: { short: 'Not allowed', line: 'That PC doesn’t allow it. On that PC, turn on “Let my other PCs use their mouse and keyboard here” in Shared mouse and keyboard.' },
};

// SETUP_WORDS: a phone in "setup", by the way that needs it (CTRL-CONTRACT 3 "why").
export const SETUP_WORDS: Record<Via, { short: string; line: string }> = {
  app: { short: 'Needs a switch on the phone', line: 'On the phone, turn on Control from your PC' },
  adb: { short: 'Needs Wireless debugging', line: 'Set up Wireless debugging for this phone' },
};

// stateWords: a device's state in words, a phone's setup by its "why".
export function stateWords(d: Pick<ShareDevice, 'state' | 'why' | 'kind'>): { short: string; line: string } {
  if (d.state === 'setup' && d.why) return SETUP_WORDS[d.why];
  if (d.state === 'update' && d.kind === 'phone') return { short: STATE_WORDS.update.short, line: 'Update Orbit on this phone' };
  return STATE_WORDS[d.state];
}

// deviceLabel: what a screen reader says for a device on the drawing.
export function deviceLabel(sh: Share, d: ShareDevice, here = 'this PC'): string {
  const st = stateWords(d);
  return `${d.name}, ${d.kind === 'phone' ? 'phone' : 'PC'}. ${whereWords(sh, d.place, here)}. ${st.line}.${sh.now === d.id ? ' The mouse is on it now.' : ''}`.replace(/\.\./g, '.');
}
