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
export type ShareState = 'ready' | 'offline' | 'linking' | 'setup' | 'update' | 'ask' | 'refused';
export interface Screen { index: number; x: number; y: number; w: number; h: number; primary: boolean }
export interface Size { w: number; h: number }
// on: the other PC whose display `screen` is (missing: one of this PC's own screens); only a PC with `around` has phones
export interface Place { screen: number; edge: Edge; at: number; on?: string }
// via: a phone's way of control (CTRL-CONTRACT 3: the Orbit app or Wireless debugging); why: for a phone in "setup", the
// way that needs it. Both missing from an older agent.
export type Via = 'app' | 'adb';
// free: another PC, which lies on the plane instead of on one side (lib below, "the plane"): displays are its
// displays from the top left of the box round them (this PC's pixels; tile is that box), spot is where that top left
// lies on this PC's desktop (missing: not placed).
// sound: this PC plays that PC's sound (missing: it doesn't): how that goes now. admin: this PC keeps that Windows PC's
// admin password (its key), so the mouse works on UAC prompts there; adminCan: that PC's Orbit takes one.
// around: that PC's displays can be laid out here and phones can sit at them (Windows beside Windows; the agent:
// server/sharemouse_around.go). own: they lie as the person drew them; these are its displays as its own system has them.
// laid: what was changed here and isn't saved yet: 'here' = displays as drawn, 'own' = back to its own.
export type SoundState = 'playing' | 'waiting' | 'offline' | 'refused' | 'cant' | 'update' | 'nooutput';
export interface ShareDevice { id: string; name: string; kind: 'pc' | 'phone'; os: string; tile: Size; state: ShareState; place?: Place; via?: Via; why?: Via; free?: boolean; displays?: Rect[]; spot?: Point; around?: boolean; own?: Rect[]; laid?: 'here' | 'own'; sound?: SoundState; admin?: boolean; adminCan?: boolean }
// how the mouse leaves this PC (SHAREX-CONTRACT 3): pushed off a side ("edge"), or Ctrl+Alt and an arrow key ("keys",
// where the system doesn't let Orbit see the pointer reach a side). A need: something the person must allow first;
// "open" = the agent opens the system page (POST /api/sharemouse/fix), "copy" = a command line to run.
export type How = 'edge' | 'keys';
export interface ShareNeed { id: string; text: string; action: 'open' | 'copy'; command?: string }
export interface Share {
  can: boolean; on: boolean; clipboard: boolean; accept: boolean; back: string; how: How; needs: ShareNeed[];
  screens: Screen[]; devices: ShareDevice[]; now: string;
  arrange?: boolean; // this PC's own screens can be dragged too (PUT "screens")
  bright: boolean; // brightness keys act on the screen the pointer is on: this PC's own keys, and another PC's whose mouse is here
  pointer: number; // the pointer's size on every connected device, 1..POINTER_MAX; 0: each device's own
  scroll: number; // how far this PC's mouse scrolls on the other devices, in percent, SCROLL_MIN..SCROLL_MAX
  wifi?: 'on' | 'off'; // a Mac only: AirDrop's direct link goes off while a mouse is shared (POST /api/sharemouse/wifi)
}
export interface PlaceOf extends Place { id: string }
export interface Rect { x: number; y: number; w: number; h: number }
export interface Point { x: number; y: number }
export type Refusal = 'overlap' | 'inner' | 'unknown' | 'bad' | 'apart';

export const EDGES: Edge[] = ['right', 'left', 'top', 'bottom']; // the order the first free spot tries
const STATES: ShareState[] = ['ready', 'offline', 'linking', 'setup', 'update', 'ask', 'refused'];
const SOUNDS: SoundState[] = ['playing', 'waiting', 'offline', 'refused', 'cant', 'update', 'nooutput'];

// soundLine: what the page says under "Play <PC>'s sound here".
export function soundLine(d: ShareDevice, here: string): string {
  switch (d.sound) {
    case undefined: return `What ${d.name} plays is heard on ${here}, through whatever ${here} plays on. ${d.name} stays silent meanwhile.`;
    case 'playing': return `Playing now. ${d.name}'s own speakers are muted.`;
    case 'offline': return `Starts when ${d.name} is online.`;
    case 'refused': return `${d.name} said no. Allow it there, on the question it shows or under Devices, then turn this off and on.`;
    case 'cant': return `${d.name} can't share what it plays right now.`;
    case 'update': return `${d.name} needs a newer Orbithread for this.`;
    case 'nooutput': return `${here} has nothing to play sound on.`;
    default: return `Connecting to ${d.name}.`;
  }
}
export const POINTER_MAX = 15; // as Windows' own setting counts them; 1 is the normal pointer

// pointerLine: what the page says under "Pointer size".
export const pointerLine = (n: number): string => n > 0
  ? `Size ${n} of ${POINTER_MAX}, on this PC, your other Windows PCs and your phones while they are connected. A device that disconnects goes back to its own size.`
  : 'Each device uses its own size. Move the slider to use one size on this PC, your other Windows PCs and your phones.';

export const SCROLL_MIN = 25, SCROLL_MAX = 400; // percent, as the agent takes them

// scrollLine: what the page says under "Scroll speed" (here: this PC's name).
export const scrollLine = (n: number, here: string): string => `${n}% on your other devices. Scrolling on ${here} stays as it is.`;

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
    const place = p && typeof p === 'object' && isEdge(p.edge) && (typeof p.on === 'string' && p.on ? Number.isInteger(p.screen) : screens.some((s) => s.index === p.screen))
      ? { screen: p.screen, edge: p.edge, at: Math.max(0, num(p.at)), ...(typeof p.on === 'string' && p.on ? { on: p.on } : {}) } : undefined;
    const free = d.free === true && d.kind !== 'phone';
    const tile = { w: Math.max(1, num(d.tile?.w, 1)), h: Math.max(1, num(d.tile?.h, 1)) };
    const rects = (v: unknown): Rect[] => (free && Array.isArray(v) ? v : []).filter((r: any) => r && num(r.w) > 0 && num(r.h) > 0).map((r: any) => ({ x: num(r.x), y: num(r.y), w: num(r.w), h: num(r.h) }));
    const displays = rects(d.displays), own = rects(d.own);
    const spot = free && d.spot && typeof d.spot === 'object' ? { x: num(d.spot.x), y: num(d.spot.y) } : undefined;
    return {
      id: d.id, name: typeof d.name === 'string' && d.name ? d.name : 'Device', kind: d.kind === 'phone' ? 'phone' : 'pc', os: typeof d.os === 'string' ? d.os : '',
      tile, state: STATES.includes(d.state) ? d.state : 'offline', ...(place && !free ? { place } : {}),
      ...(free ? { free, displays: displays.length ? displays : [{ x: 0, y: 0, ...tile }] } : {}), ...(spot ? { spot } : {}),
      ...(free && d.around === true ? { around: true, ...(own.length && own.length === displays.length ? { own } : {}) } : {}),
      ...(d.kind === 'phone' && isVia(d.via) ? { via: d.via } : {}), ...(d.kind === 'phone' && d.state === 'setup' && isVia(d.why) ? { why: d.why } : {}),
      ...(d.kind !== 'phone' && SOUNDS.includes(d.sound) ? { sound: d.sound } : {}),
      ...(d.kind !== 'phone' && d.admin === true ? { admin: true } : {}),
      ...(d.kind !== 'phone' && d.adminCan === true ? { adminCan: true } : {}),
    };
  });
  for (const d of devices) if (d.place?.on && !surfaceOf({ screens, devices }, d.place)) delete d.place; // at a display that isn't there
  // a need without words or a way to act on it is left out (an "open" one the page can't open, a "copy" with no command)
  const needs: ShareNeed[] = (Array.isArray(o.needs) ? o.needs : []).filter((n: any) => n && typeof n.id === 'string' && n.id && typeof n.text === 'string' && n.text)
    .flatMap((n: any): ShareNeed[] => n.action === 'copy' ? (typeof n.command === 'string' && n.command ? [{ id: n.id, text: n.text, action: 'copy', command: n.command }] : [])
      : n.action === 'open' ? [{ id: n.id, text: n.text, action: 'open' }] : []);
  const can = o.can === true;
  return {
    can, on: o.on === true, clipboard: o.clipboard !== false, accept: o.accept !== false, bright: o.bright !== false,
    pointer: Math.min(Math.max(Math.round(num(o.pointer)), 0), POINTER_MAX),
    scroll: Math.min(Math.max(Math.round(num(o.scroll, 100)), SCROLL_MIN), SCROLL_MAX),
    back: typeof o.back === 'string' && o.back ? o.back : BACK_KEY, how: o.how === 'keys' ? 'keys' : 'edge', needs: can ? needs : [],
    screens, devices, now: typeof o.now === 'string' ? o.now : '',
    ...(can && o.arrange === true && screens.length > 1 ? { arrange: true } : {}),
    ...(can && (o.wifi === 'on' || o.wifi === 'off') ? { wifi: o.wifi } : {}),
  };
}

// backKeys: the back key as keys to draw ("Ctrl+Alt+Esc" → Ctrl, Alt, Esc); jumpKeys: the modifiers of it that, with an
// arrow key, move the mouse to a device in "keys" mode (the same Ctrl and Alt: "Control", "Option" on a Mac).
export const backKeys = (back: string) => back.split('+').filter(Boolean);
export const jumpKeys = (back: string) => { const k = backKeys(back); return k.length > 1 ? k.slice(0, -1) : ['Ctrl', 'Alt']; };

// placesOf: the "places" list PUT /api/sharemouse takes: every placed device (one left out is no longer placed).
export const placesOf = (devs: ShareDevice[]): PlaceOf[] => devs.filter((d) => d.place && !d.free).map((d) => ({ id: d.id, ...d.place! }));
// spotsOf: the "spots" list PUT takes: every placed PC (one left out is no longer placed).
// displays: only when they were laid out just now (none = as its own system has them).
export const spotsOf = (devs: ShareDevice[]): { id: string; x: number; y: number; displays?: Point[] }[] => devs.filter((d) => d.free && d.spot).map((d) => ({
  id: d.id, x: d.spot!.x, y: d.spot!.y, ...(d.laid === 'own' ? { displays: [] } : d.laid === 'here' ? { displays: d.displays!.map((r) => ({ x: r.x, y: r.y })) } : {}),
}));
// isPlaced: on the drawing (a phone on a side of a screen, a PC on the plane).
export const isPlaced = (sh: Plane, d: ShareDevice) => (d.free ? !!d.spot : !!d.place && !!surfaceOf(sh, d.place));

// ---- one side of one screen ----

export const vertical = (e: Edge) => e === 'left' || e === 'right';
export const edgeLen = (s: Screen, e: Edge) => (vertical(e) ? s.h : s.w);
export const runOf = (t: Size, e: Edge) => (vertical(e) ? t.h : t.w); // along the edge
export const screenOf = (sh: Pick<Share, 'screens'>, i: number) => sh.screens.find((s) => s.index === i);
type Plane = Pick<Share, 'screens'> & { devices?: ShareDevice[] };
// surfaceOf: what a place is at: one of this PC's screens, or a display of another PC (undefined: gone).
export function surfaceOf(sh: Plane, p: Pick<Place, 'screen' | 'on'>): Screen | undefined {
  if (!p.on) return screenOf(sh, p.screen);
  const d = sh.devices?.find((x) => x.id === p.on);
  const r = d?.around && d.spot ? shapeOf(d)[p.screen] : undefined;
  return r && { index: p.screen, x: d!.spot!.x + r.x, y: d!.spot!.y + r.y, w: r.w, h: r.h, primary: false };
}
// isAround: there is such a PC, so nothing may lie on anything and phones may sit at its displays too. Without one the
// older rules hold.
export const isAround = (sh: Share) => sh.devices.some((d) => d.around);
interface Surface { on?: string; s: Screen }
// surfacesOf: everything a phone can sit at: this PC's screens (the primary first), then the displays of such PCs.
export function surfacesOf(sh: Share): Surface[] {
  return [...screensInOrder(sh).map((s) => ({ s })), ...sh.devices.filter((d) => d.around && d.spot).flatMap((d) => shapeOf(d).map((_, i) => ({ on: d.id, s: surfaceOf(sh, { screen: i, on: d.id })! })))];
}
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
  if (isAround(sh)) { // whatever the tile would lie on, on this side or round the corner
    const t = sh.devices.find((x) => x.id === self)!.tile, strip = tileRect(s, e, 0, t);
    const solid = [...sh.screens, ...sh.devices.filter((d) => d.free).flatMap((d) => rectsOf(sh, d)),
      ...places.filter((p) => p.id !== self).flatMap((p) => { const d = sh.devices.find((x) => x.id === p.id), o = surfaceOf(sh, p); return d && o ? [tileRect(o, p.edge, p.at, d.tile)] : []; })];
    return solid.filter((r) => (vertical(e) ? overlaps(r.x, r.x + r.w, strip.x, strip.x + strip.w) : overlaps(r.y, r.y + r.h, strip.y, strip.y + strip.h)))
      .map((r): [number, number] => (vertical(e) ? [r.y - s.y, r.y + r.h - s.y] : [r.x - s.x, r.x + r.w - s.x]));
  }
  const out = inner(sh.screens, s, e);
  for (const p of places) {
    if (p.id === self || p.screen !== s.index || p.edge !== e) continue;
    const d = sh.devices.find((x) => x.id === p.id);
    if (d) out.push([p.at, p.at + runOf(d.tile, e)]);
  }
  return out;
}

// spots: the "at" values (closed ranges) where a device may sit on a screen's edge, beside what's there already.
export function spots(sh: Share, id: string, screen: number, e: Edge, places = placesOf(sh.devices), on?: string): [number, number][] {
  const s = surfaceOf(sh, { screen, on }), d = sh.devices.find((x) => x.id === id);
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
export function placeAt(sh: Share, id: string, screen: number, e: Edge, want?: number, places = placesOf(sh.devices), on?: string): Place | null {
  const s = surfaceOf(sh, { screen, on }), d = sh.devices.find((x) => x.id === id);
  if (!s || !d) return null;
  const at = nearest(spots(sh, id, screen, e, places, on), want ?? (edgeLen(s, e) - runOf(d.tile, e)) / 2);
  return at === null ? null : { screen, edge: e, at, ...(on ? { on } : {}) };
}

// screensInOrder: the primary screen, then the others in their order.
const screensInOrder = (sh: Share) => [...sh.screens].sort((a, b) => Number(b.primary) - Number(a.primary) || a.index - b.index);

// firstFree: where "Place" puts a device: right of the primary screen, then left, above, below (each time as near the
// middle of that side as there's room), then the same round the other screens. null when nowhere is free.
export function firstFree(sh: Share, id: string): Place | null {
  const places = placesOf(sh.devices);
  for (const { s, on } of surfacesOf(sh)) for (const e of EDGES) {
    const p = placeAt(sh, id, s.index, e, undefined, places, on);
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
  for (const { s, on } of isAround(sh) ? surfacesOf(sh) : sh.screens.map((s): Surface => ({ s }))) for (const e of EDGES) {
    const run = runOf(d.tile, e);
    const want = vertical(e) ? c.y - s.y - run / 2 : c.x - s.x - run / 2;
    const p = placeAt(sh, id, s.index, e, want, places, on);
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
  const d = sh.devices.find((x) => x.id === id), p = d?.place, s = p && surfaceOf(sh, p);
  if (!d || !p || !s) return null;
  const len = edgeLen(s, p.edge), run = runOf(d.tile, p.edge);
  const target = clampAt(p.at + dir * Math.max(8, Math.round(len * (big ? 0.25 : 0.05))), len, run);
  let best: number | null = null;
  for (const [a, c] of spots(sh, id, p.screen, p.edge, undefined, p.on)) {
    const lo = Math.ceil(a), hi = Math.floor(c);
    if (lo > hi) continue;
    const v = Math.min(Math.max(target, lo), hi);
    if (dir * (v - p.at) <= 0) continue;
    if (best === null || Math.abs(v - target) < Math.abs(best - target)) best = v;
  }
  return best === null ? p : { ...p, at: best };
}

// nudgeAround: an arrow key where phones can sit at every PC's screens: along its side as nudge does, else (across the
// side, or at its end) to the nearest free spot of any side that lies that way. The same place when there is none.
export function nudgeAround(sh: Share, id: string, dx: number, dy: number, big = false): Place | null {
  const d = sh.devices.find((x) => x.id === id), p = d?.place;
  const s = p && surfaceOf(sh, p);
  if (!d || !p || !s) return null;
  const along = vertical(p.edge) ? dy : dx;
  if (along) {
    const q = nudge(sh, id, along > 0 ? 1 : -1, big);
    if (q && q.at !== p.at) return q;
  }
  const mid = (o: Screen, q: Place) => { const r = tileRect(o, q.edge, q.at, d.tile); return { x: r.x + r.w / 2, y: r.y + r.h / 2 }; };
  const c = mid(s, p);
  let best: Place | null = null, bestD = Infinity;
  for (const { s: o, on } of surfacesOf(sh)) for (const e of EDGES) {
    const run = runOf(d.tile, e);
    const q = placeAt(sh, id, o.index, e, vertical(e) ? c.y - o.y - run / 2 : c.x - o.x - run / 2, undefined, on);
    if (!q) continue;
    const m = mid(o, q), way = (m.x - c.x) * dx + (m.y - c.y) * dy, off = Math.abs((m.x - c.x) * dy) + Math.abs((m.y - c.y) * dx);
    if (way < 8 || off > way * 3) continue; // not that way
    if (way + off * 2 < bestD) { best = q; bestD = way + off * 2; }
  }
  return best ?? p;
}

// sides: for the "Side" choice, every side of every screen and whether the device fits there now.
export function sides(sh: Share, id: string): { screen: number; edge: Edge; on?: string; free: boolean }[] {
  const places = placesOf(sh.devices);
  return surfacesOf(sh).flatMap(({ s, on }) => EDGES.map((e) => ({ screen: s.index, edge: e, ...(on ? { on } : {}), free: !!placeAt(sh, id, s.index, e, undefined, places, on) })));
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
    const on = isAround(sh) && typeof p.on === 'string' && p.on ? p.on as string : undefined;
    const s = surfaceOf(sh, { screen: p.screen, on });
    if (!s) return { code: 'bad', id: p.id };
    seen.add(p.id);
    const d = sh.devices.find((x) => x.id === p.id)!;
    out.push({ id: p.id, screen: p.screen, edge: p.edge, at: clampAt(p.at, edgeLen(s, p.edge), runOf(d.tile, p.edge)), ...(on ? { on } : {}) });
  }
  if (isAround(sh)) {
    const rs = out.map((p) => tileRect(surfaceOf(sh, p)!, p.edge, p.at, sh.devices.find((x) => x.id === p.id)!.tile));
    for (let i = 0; i < out.length; i++) {
      if (surfacesOf(sh).some(({ s }) => hits(rs[i], s))) return { code: 'inner', id: out[i].id };
      if (rs.slice(0, i).some((r) => hits(rs[i], r))) return { code: 'overlap', id: out[i].id };
    }
    return { places: out };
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

// ---- the plane: another PC beside the screens ----
// Another PC isn't one tile on one side: all its displays, laid out as that PC has them, lie anywhere beside this
// PC's screens. The mouse crosses wherever a side of a screen and a side of one of its displays lie on each other, at
// the same point (the agent: internal/sharemouse/world.go). So a PC is dragged freely; where it's dropped it is moved
// the little it takes to lie on nothing and to touch a screen.

const MIN_RUN = 96; // how much of a side a display and a screen share at least where the PC is put (pixels)
const moved = (rs: Rect[], p: Point): Rect[] => rs.map((r) => ({ x: r.x + p.x, y: r.y + p.y, w: r.w, h: r.h }));
const hits = (a: Rect, b: Rect) => Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) > 0 && Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) > 0;
const shapeOf = (d: ShareDevice): Rect[] => (d.displays?.length ? d.displays : [{ x: 0, y: 0, w: d.tile.w, h: d.tile.h }]);

// rectsOf: where a device is on the virtual desktop: a phone's tile, each display of a PC (at spot, or where it is).
export function rectsOf(sh: Plane, d: ShareDevice, spot = d.spot): Rect[] {
  if (d.free) return spot ? moved(shapeOf(d), spot) : [];
  const s = d.place && surfaceOf(sh, d.place);
  return s ? [tileRect(s, d.place!.edge, d.place!.at, d.tile)] : [];
}

// solidFor: what a PC can't lie on: this PC's screens and the other PCs on the plane.
// (with isAround the phones too, but the ones at that PC's own displays, which go along with it)
const solidFor = (sh: Share, id: string, phones = isAround(sh)): Rect[] => [...sh.screens, ...sh.devices.filter((d) => d.id !== id && (d.free || (phones && d.place?.on !== id))).flatMap((d) => rectsOf(sh, d))];

// touchOf: the side of a screen a PC lies against at spot: the one sharing the longest stretch with one of its
// displays (null: it touches no screen).
export function touchOf(sh: Plane, d: ShareDevice, spot = d.spot): { screen: number; edge: Edge; run: number } | null {
  let best: { screen: number; edge: Edge; run: number } | null = null;
  for (const r of rectsOf(sh, d, spot)) for (const s of sh.screens) {
    const ry = Math.min(r.y + r.h, s.y + s.h) - Math.max(r.y, s.y), rx = Math.min(r.x + r.w, s.x + s.w) - Math.max(r.x, s.x);
    const c: [Edge, boolean, number][] = [['right', Math.abs(r.x - (s.x + s.w)) <= 2, ry], ['left', Math.abs(r.x + r.w - s.x) <= 2, ry], ['bottom', Math.abs(r.y - (s.y + s.h)) <= 2, rx], ['top', Math.abs(r.y + r.h - s.y) <= 2, rx]];
    for (const [edge, on, run] of c) if (on && run > 0 && (!best || run > best.run)) best = { screen: s.index, edge, run };
  }
  return best;
}

// settle: where a PC dropped with the top left of its displays at want comes to lie. snap (pixels, 0 = none): sides
// and middles that nearly line up with a screen's or another PC's do. Then it moves off whatever it lies on, and, if
// it touches no screen, to the nearest place where it does. null: there is no such place.
// phones false: phones don't stand in its way (they are moved aside: tidy).
export function settle(sh: Share, id: string, want: Point, snap = 0, phones = true): Point | null {
  const d = sh.devices.find((x) => x.id === id);
  if (!d || !sh.screens.length) return null;
  if (d.around) {
    const shape = shapeOf(d), at = d.spot, solid = solidFor(sh, id, phones);
    const along = phones && at ? sh.devices.filter((o) => o.place?.on === id).flatMap((o) => moved(rectsOf(sh, o), { x: -at.x, y: -at.y })) : [];
    return (along.length ? settleShape([...shape, ...along], solid, sh.screens, want, snap, shape.length) : null) ?? settleShape(shape, solid, sh.screens, want, snap);
  }
  return settleShape(shapeOf(d), solidFor(sh, id), sh.screens, want, snap);
}

// runOn: the longest stretch a side of one of rs shares with the opposite side of one of anchors (0: none touch).
function runOn(rs: Rect[], anchors: Rect[]): number {
  let best = 0;
  for (const r of rs) for (const s of anchors) {
    const ry = Math.min(r.y + r.h, s.y + s.h) - Math.max(r.y, s.y), rx = Math.min(r.x + r.w, s.x + s.w) - Math.max(r.x, s.x);
    if (Math.abs(r.x - (s.x + s.w)) <= 2 || Math.abs(r.x + r.w - s.x) <= 2) best = Math.max(best, ry);
    if (Math.abs(r.y - (s.y + s.h)) <= 2 || Math.abs(r.y + r.h - s.y) <= 2) best = Math.max(best, rx);
  }
  return best;
}

// settleShape: where shape (rectangles from its own top left) dropped with that top left at want comes to lie: on
// none of solid, and with one of its first `feet` rectangles against a side of one of anchors.
function settleShape(shape: Rect[], solid: Rect[], anchors: Rect[], want: Point, snap = 0, feet = shape.length): Point | null {
  let p = { x: Math.round(want.x), y: Math.round(want.y) };
  if (snap > 0) {
    let sx = 0, sy = 0, bx = snap, by = snap;
    for (const r of moved(shape.slice(0, feet), p)) for (const t of solid) {
      // sides in line, sides against each other, middles in line, and the middle on a side (in the middle under two)
      const cx = r.x + r.w / 2, cy = r.y + r.h / 2;
      for (const dx of [t.x - (r.x + r.w), t.x + t.w - r.x, t.x - r.x, t.x + t.w - (r.x + r.w), t.x + t.w / 2 - cx, t.x - cx, t.x + t.w - cx]) if (Math.abs(dx) <= bx) { bx = Math.abs(dx); sx = dx; }
      for (const dy of [t.y - (r.y + r.h), t.y + t.h - r.y, t.y - r.y, t.y + t.h - (r.y + r.h), t.y + t.h / 2 - cy, t.y - cy, t.y + t.h - cy]) if (Math.abs(dy) <= by) { by = Math.abs(dy); sy = dy; }
    }
    p = { x: Math.round(p.x + sx), y: Math.round(p.y + sy) };
  }
  const clear = (q: Point) => !moved(shape, q).some((r) => solid.some((t) => hits(r, t)));
  for (let i = 0; i < 16 && !clear(p); i++) {
    // off the first thing it lies on, by the shortest way
    out: for (const r of moved(shape, p)) for (const t of solid) {
      if (!hits(r, t)) continue;
      const ways: Point[] = [{ x: t.x - (r.x + r.w), y: 0 }, { x: t.x + t.w - r.x, y: 0 }, { x: 0, y: t.y - (r.y + r.h) }, { x: 0, y: t.y + t.h - r.y }];
      const w = ways.reduce((a, b) => (Math.abs(b.x) + Math.abs(b.y) < Math.abs(a.x) + Math.abs(a.y) ? b : a));
      p = { x: p.x + w.x, y: p.y + w.y };
      break out;
    }
  }
  const foot = shape.slice(0, feet);
  if (clear(p) && runOn(moved(foot, p), anchors) >= Math.min(MIN_RUN, ...foot.map((r) => Math.min(r.w, r.h)))) return p;
  // against a side of an anchor: of every foot on every side, the place nearest to where it was dropped
  let best: Point | null = null, bestD = Infinity;
  const within = (v: number, lo: number, hi: number) => (lo > hi ? (lo + hi) / 2 : Math.min(Math.max(v, lo), hi));
  for (const r of foot) for (const s of anchors) for (const e of EDGES) {
    const need = Math.min(MIN_RUN, vertical(e) ? Math.min(r.h, s.h) : Math.min(r.w, s.w));
    const q = vertical(e)
      ? { x: e === 'right' ? s.x + s.w - r.x : s.x - r.w - r.x, y: Math.round(within(p.y, s.y + need - r.h - r.y, s.y + s.h - need - r.y)) }
      : { x: Math.round(within(p.x, s.x + need - r.w - r.x, s.x + s.w - need - r.x)), y: e === 'bottom' ? s.y + s.h - r.y : s.y - r.h - r.y };
    if (!clear(q)) continue;
    const dist = Math.hypot(q.x - want.x, q.y - want.y);
    if (dist < bestD) { best = q; bestD = dist; }
  }
  return best;
}

// ---- this PC's own screens, where the system lets Orbit move them (a Mac: "arrange") ----
// A screen is dragged like a PC: it lands on nothing and against another of this PC's screens. A PC that lies against
// that screen and no other goes along with it (the agent does the same: sharemouse_plane.go shareMoveScreens).

const ALONG_RUN = 16; // the stretch the agent takes as "against" (sharemouse.MinTouch)

// alongOf: the PCs that go along when screen index moves.
export function alongOf(sh: Share, index: number): string[] {
  return sh.devices.filter((d) => {
    if (!d.free || !d.spot) return false;
    const on = sh.screens.filter((s) => runOn(rectsOf(sh, d), [s]) >= ALONG_RUN);
    return on.length === 1 && on[0].index === index;
  }).map((d) => d.id);
}

// settleScreen: where screen index dropped with its top left at want comes to lie (null: nowhere, or the only screen).
export function settleScreen(sh: Share, index: number, want: Point, snap = 0): Point | null {
  const s = screenOf(sh, index);
  if (!s || sh.screens.length < 2) return null;
  const along = alongOf(sh, index), others = sh.screens.filter((x) => x.index !== index);
  const shape: Rect[] = [{ x: 0, y: 0, w: s.w, h: s.h }, ...sh.devices.filter((d) => along.includes(d.id)).flatMap((d) => moved(rectsOf(sh, d), { x: -s.x, y: -s.y }))];
  const solid: Rect[] = [...others, ...sh.devices.filter((d) => d.free && !along.includes(d.id)).flatMap((d) => rectsOf(sh, d))];
  return settleShape(shape, solid, others, want, snap, 1);
}

// withScreen: the arrangement with screen index moved to p, and the PCs that go along with it.
export function withScreen(sh: Share, index: number, p: Point): Share {
  const s = screenOf(sh, index);
  if (!s) return sh;
  const along = alongOf(sh, index), dx = p.x - s.x, dy = p.y - s.y;
  return {
    ...sh,
    screens: sh.screens.map((x) => (x.index === index ? { ...x, x: p.x, y: p.y } : x)),
    devices: sh.devices.map((d) => (along.includes(d.id) && d.spot ? { ...d, spot: { x: d.spot.x + dx, y: d.spot.y + dy } } : d)),
  };
}

// spotOnSide: a PC against a side of a screen, the tops (or left sides) in line; null when it doesn't fit there.
export function spotOnSide(sh: Share, id: string, screen: number, e: Edge): Point | null {
  const s = screenOf(sh, screen), d = sh.devices.find((x) => x.id === id);
  if (!s || !d) return null;
  const want = e === 'right' ? { x: s.x + s.w, y: s.y } : e === 'left' ? { x: s.x - d.tile.w, y: s.y } : e === 'top' ? { x: s.x, y: s.y - d.tile.h } : { x: s.x, y: s.y + s.h };
  const p = settle(sh, id, want, 0, false);
  const t = p && touchOf(sh, d, p);
  return p && t && t.screen === screen && t.edge === e ? p : null;
}

// firstSpot: where "Place" puts a PC: right of the primary screen, then left, above, below, then the other screens.
export function firstSpot(sh: Share, id: string): Point | null {
  for (const s of screensInOrder(sh)) for (const e of EDGES) {
    const p = spotOnSide(sh, id, s.index, e);
    if (p) return p;
  }
  return null;
}

// nudgeSpot: an arrow key on a focused PC: a step that way (a bigger one with Shift), then settled.
export function nudgeSpot(sh: Share, id: string, dx: number, dy: number, big = false): Point | null {
  const d = sh.devices.find((x) => x.id === id);
  if (!d?.spot) return null;
  const step = big ? 240 : 24;
  return settle(sh, id, { x: d.spot.x + dx * step, y: d.spot.y + dy * step });
}

// withSpot: the devices with one PC put on the plane (spot) or taken off it (null).
export const withSpot = (devs: ShareDevice[], id: string, spot: Point | null): ShareDevice[] =>
  devs.map((d) => (d.id !== id ? d : spot ? { ...d, spot } : (({ spot: _, ...rest }) => rest)(d)));

// ---- a PC's displays laid out here, and what makes room for them (isAround) ----

const same = (a: Rect, b: Rect) => runOn([a], [b]) >= ALONG_RUN;

// joined: which of rs the mouse can get to from screens, over sides that lie on each other.
function joined(screens: Rect[], rs: Rect[]): boolean[] {
  const got = rs.map(() => false), todo = [...screens];
  for (let o = todo.pop(); o; o = todo.pop()) rs.forEach((r, i) => { if (!got[i] && same(r, o!)) { got[i] = true; todo.push(r); } });
  return got;
}

// layOut: PC d with its displays where rs says (this PC's desktop).
function layOut(d: ShareDevice, rs: Rect[], laid: 'here' | 'own'): ShareDevice {
  const x = Math.min(...rs.map((r) => r.x)), y = Math.min(...rs.map((r) => r.y));
  const tile = { w: Math.max(...rs.map((r) => r.x + r.w)) - x, h: Math.max(...rs.map((r) => r.y + r.h)) - y };
  const { own, ...rest } = d;
  return { ...rest, tile, spot: { x, y }, displays: moved(rs, { x: -x, y: -y }), laid, ...(laid === 'here' ? { own: own ?? d.displays } : {}) };
}

// settleDisplay: PC id with its display i dropped with the top left at want: it lands on nothing and against a screen of
// this PC or another display of that one; displays left apart by that come along to the nearest place where the mouse
// gets to them. null: it can't lie there.
export function settleDisplay(sh: Share, id: string, i: number, want: Point, snap = 0): ShareDevice | null {
  const d = sh.devices.find((x) => x.id === id);
  if (!d?.around || !d.spot || !shapeOf(d)[i]) return null;
  const rs = rectsOf(sh, d), others = solidFor(sh, id), rest = rs.filter((_, j) => j !== i);
  const at = settleShape([{ x: 0, y: 0, w: rs[i].w, h: rs[i].h }], [...others, ...rest], [...sh.screens, ...rest], want, snap);
  if (!at) return null;
  rs[i] = { ...rs[i], ...at };
  for (let n = 0; n < rs.length; n++) {
    const got = joined(sh.screens, rs), k = got.indexOf(false);
    if (k < 0) return layOut(d, rs, 'here');
    const group = joined([rs[k]], rs).map((v, j) => v || j === k); // the ones that lie against each other stay together
    const mine = rs.filter((_, j) => group[j]), fixed = rs.filter((_, j) => !group[j]);
    const x = Math.min(...mine.map((r) => r.x)), y = Math.min(...mine.map((r) => r.y));
    const to = settleShape(moved(mine, { x: -x, y: -y }), [...others, ...fixed], [...sh.screens, ...fixed.filter((r) => got[rs.indexOf(r)])], { x, y });
    if (!to) return null;
    rs.forEach((r, j) => { if (group[j]) rs[j] = { ...r, x: r.x + to.x - x, y: r.y + to.y - y }; });
  }
  return joined(sh.screens, rs).every(Boolean) ? layOut(d, rs, 'here') : null;
}

// nudgeDisplay: an arrow key on one display of a PC. A step that leads nowhere (it lies against something) goes past it.
export function nudgeDisplay(sh: Share, id: string, i: number, dx: number, dy: number, big = false): ShareDevice | null {
  const d = sh.devices.find((x) => x.id === id), r = d?.around && d.spot && rectsOf(sh, d)[i];
  if (!d || !r) return null;
  const was = rectsOf(sh, d);
  for (const step of [big ? 240 : 24, (dx ? r.w : r.h) * 0.75, (dx ? r.w : r.h) * 1.5, (dx ? r.w : r.h) * 3]) {
    const n = settleDisplay(sh, id, i, { x: r.x + dx * step, y: r.y + dy * step });
    if (!n) continue;
    const now = rectsOf(sh, n);
    if (Math.abs((now[i].x - was[i].x) * dy) + Math.abs((now[i].y - was[i].y) * dx) > 240) continue; // pushed off to the side
    // it went that way, by itself or past another display
    const by = (o: Rect[], j: number) => (o[i].x - o[j].x) * dx + (o[i].y - o[j].y) * dy;
    if ((now[i].x - was[i].x) * dx + (now[i].y - was[i].y) * dy > 0 || now.some((_, j) => j !== i && by(now, j) > by(was, j))) return n;
  }
  return null;
}

// ownLayout: PC id with its displays as its own system has them, as near as can be to where it is.
export function ownLayout(sh: Share, id: string): ShareDevice | null {
  const d = sh.devices.find((x) => x.id === id);
  if (!d?.own || !d.spot) return null;
  const n = layOut(d, moved(d.own, d.spot), 'own');
  const p = settle({ ...sh, devices: sh.devices.map((x) => (x.id === id ? n : x)) }, id, d.spot, 0, false);
  return p && { ...n, spot: p };
}

// tidy: the devices after a PC moved, was laid out or was taken off (was: before): a phone it now lies on, or that sat at
// a display that is gone, goes to the nearest free side. Nothing to do without isAround.
export function tidy(sh: Share, was: Share = sh): ShareDevice[] {
  if (!isAround(sh) && !isAround(was)) return sh.devices;
  const solid: Rect[] = [...sh.screens, ...sh.devices.filter((d) => d.free).flatMap((d) => rectsOf(sh, d))];
  const move: { id: string; c: Point }[] = [];
  for (const d of sh.devices) {
    if (d.free || !d.place) continue;
    const r = rectsOf(sh, d)[0];
    if (r && !solid.some((o) => hits(r, o))) { solid.push(r); continue; }
    const o = r ?? rectsOf(was, d)[0];
    if (o) move.push({ id: d.id, c: { x: o.x + o.w / 2, y: o.y + o.h / 2 } });
  }
  let devs = move.reduce((l, m) => withPlace(l, m.id, null), sh.devices);
  for (const m of move) devs = withPlace(devs, m.id, landing({ ...sh, devices: devs }, m.id, m.c));
  return devs;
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
  for (const d of sh.devices) for (const r of rectsOf(sh, d)) {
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
// capSpots: where the name of a small device may go where nothing may lie on a neighbour: inside it when it fits, below,
// above, or beside it.
export function capSpots(r: Rect, text: string, here = false): Rect[] {
  const w = Math.max(text.length, here ? 17 : 0) * 6.6 + 2, h = here ? 28 : 14, x = r.x + r.w / 2 - w / 2, y = r.y + r.h / 2 - h / 2;
  return [...(w + 6 <= r.w && r.h >= h * 2 + 26 ? [{ x, y: r.y + r.h / 2 + 10, w, h }] : []),
    ...[x, r.x + r.w - 3 - w, r.x + 3].flatMap((x) => [{ x, y: r.y + r.h + 4, w, h }, { x, y: r.y - 4 - h, w, h }]), // in the middle, or to the side a screen isn't
    { x: r.x + r.w + 4, y, w, h }, { x: r.x - 4 - w, y, w, h }];
}
// placeCaps: for each name the first of its spots inside bounds and on nothing (its own device may hold it).
export function placeCaps(caps: { id: string; own: Rect; rs: Rect[] }[], blockers: Rect[], bounds: Rect): Map<string, Rect> {
  const taken: Rect[] = [], out = new Map<string, Rect>();
  const inside = (r: Rect, o: Rect) => r.x >= o.x && r.y >= o.y && r.x + r.w <= o.x + o.w && r.y + r.h <= o.y + o.h;
  for (const c of caps) {
    const r = c.rs.find((r) => inside(r, bounds) && !taken.some((b) => meets(r, b)) && (inside(r, c.own) || !blockers.some((b) => meets(r, b))));
    if (r) { taken.push(r); out.set(c.id, r); }
  }
  return out;
}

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
export function whereWords(sh: Plane, p?: Place, here = 'this PC'): string {
  if (!p) return 'Not placed';
  const rel = p.edge === 'left' ? 'Left of' : p.edge === 'right' ? 'Right of' : p.edge === 'top' ? 'Above' : 'Below';
  if (p.on) {
    const d = sh.devices?.find((x) => x.id === p.on);
    return d ? `${rel} ${d.name}${(d.displays?.length ?? 0) > 1 ? `’s screen ${p.screen + 1}` : ''}` : 'Not placed';
  }
  return `${rel} ${screenName(sh, p.screen, here)}`;
}

// whereOf: the same for any device: a PC says the side of the screen it lies against.
export function whereOf(sh: Plane, d: ShareDevice, here = 'this PC'): string {
  if (!d.free) return whereWords(sh, d.place, here);
  const t = d.spot ? touchOf(sh, d) : null;
  return t ? whereWords(sh, { screen: t.screen, edge: t.edge, at: 0 }, here) : d.spot ? `Beside ${sh.screens.length > 1 ? 'your screens' : `${here}’s screen`}, not touching` : 'Not placed';
}

// throughWords: a phone at another PC's screen is reached through that PC: said when that PC isn't there for it.
export function throughWords(sh: Plane, d: ShareDevice): string {
  const o = d.place?.on ? sh.devices?.find((x) => x.id === d.place!.on) : undefined;
  if (!o || o.state === 'ready' || o.state === 'ask') return '';
  return o.state === 'offline' ? `You get to it through ${o.name}, which is offline. Until it’s back, put it beside ${sh.screens.length > 1 ? 'one of your screens' : 'your screen'} to use it.`
    : `You get to it through ${o.name}, which can’t be used yet.`;
}

// STATE_WORDS: each state in words: a short one for the drawing, a line for the list (what to do about it).
export const STATE_WORDS: Record<ShareState, { short: string; line: string }> = {
  ready: { short: 'Ready', line: 'Ready' },
  offline: { short: 'Offline', line: 'Offline. It works again once it’s back.' },
  linking: { short: 'Connecting…', line: 'Online, but the mouse can’t reach it yet. Trying again every few seconds.' },
  setup: { short: 'Needs setting up', line: 'Set up Phone screen for this phone' }, // an older agent: no "why" (stateWords)
  update: { short: 'Needs an update', line: 'Update Orbithread on this device' },
  ask: { short: 'Will ask first', line: 'That PC will ask the first time the mouse arrives' },
  refused: { short: 'Not allowed', line: 'That PC doesn’t allow it. On that PC, turn on “Let my other PCs use their mouse and keyboard here” in Shared mouse and keyboard.' },
};

// SETUP_WORDS: a phone in "setup", by the way that needs it (CTRL-CONTRACT 3 "why").
export const SETUP_WORDS: Record<Via, { short: string; line: string }> = {
  app: { short: 'Needs a switch on the phone', line: 'On the phone, turn on Control from your PC' },
  adb: { short: 'Needs Wireless debugging', line: 'Set up Wireless debugging for this phone' },
};

// AROUND_WORDS: the same for another Windows PC of a Windows PC (isAround): by name, with the switch that decides it
// there. Its "no" is that permission, or its own shared mouse taking no other PC.
const AROUND_WORDS: Partial<Record<ShareState, (n: string) => string>> = {
  ask: (n) => `${n} asks when the mouse arrives. To skip that, on ${n} open Settings → Permissions and set “Control the screen” to Allow for this PC.`,
  refused: (n) => `${n} doesn’t allow it. On ${n}, open Settings → Permissions and set “Control the screen” to Allow for this PC. If it is, turn on Shared mouse and keyboard there.`,
};

// stateWords: a device's state in words, a phone's setup by its "why".
export function stateWords(d: Pick<ShareDevice, 'state' | 'why' | 'kind'> & Partial<Pick<ShareDevice, 'name' | 'around'>>): { short: string; line: string } {
  const own = d.around && d.name ? AROUND_WORDS[d.state] : undefined;
  if (own) return { short: STATE_WORDS[d.state].short, line: own(d.name!) };
  if (d.state === 'setup' && d.why) return SETUP_WORDS[d.why];
  if (d.state === 'update' && d.kind === 'phone') return { short: STATE_WORDS.update.short, line: 'Update Orbithread on this phone' };
  return STATE_WORDS[d.state];
}

// deviceLabel: what a screen reader says for a device on the drawing.
export function deviceLabel(sh: Share, d: ShareDevice, here = 'this PC'): string {
  const st = stateWords(d);
  return `${d.name}, ${d.kind === 'phone' ? 'phone' : 'PC'}. ${whereOf(sh, d, here)}. ${st.line}.${throughWords(sh, d) && ` ${throughWords(sh, d)}`}${sh.now === d.id ? ' The mouse is on it now.' : ''}`.replace(/\.\./g, '.');
}
