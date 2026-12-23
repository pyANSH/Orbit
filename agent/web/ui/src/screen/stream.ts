// SPDX-License-Identifier: GPL-3.0-or-later
// Screen viewer protocol helpers (PROTOCOL 19.6, 20.5, 20.6): the H.264 record and changed-tiles stream parsers,
// the MJPEG fallback, quality presets, Ctrl+Alt shortcuts, the input queue, keyboard mapping and sizing maths.
// Pure; covered by test/screen.test.ts. Loaded only with the viewer (labs.screen).

// ---- quality presets: one choice, mapped to both formats (video: fps/kbps/auto/scale; tiles: [fps, stream pixels
// per window pixel, JPEG quality]) ----
export interface Preset { label: string; fps: number; kbps: number; auto: boolean; scale: number; tiles: [number, number, number] }
export const PRESETS: Record<string, Preset> = {
  auto: { label: 'Auto · up to 60 fps', fps: 60, kbps: 12000, auto: true, scale: 1, tiles: [20, 1.6, 85] },
  smooth: { label: 'Smooth · 60 fps', fps: 60, kbps: 12000, auto: false, scale: 1, tiles: [20, 1, 65] },
  sharp: { label: 'Sharp text · 30 fps', fps: 30, kbps: 20000, auto: false, scale: 1, tiles: [15, 1.6, 90] },
  balanced: { label: 'Balanced · 30 fps', fps: 30, kbps: 6000, auto: false, scale: 1, tiles: [15, 1, 65] },
  saver: { label: 'Data saver · 15 fps', fps: 15, kbps: 1500, auto: false, scale: 0.75, tiles: [10, 0.6, 45] },
};
export const PRESET_ORDER = Object.keys(PRESETS);
const LEGACY_Q: Record<string, string> = { low: 'saver', med: 'balanced', high: 'auto' }; // scrQ before v3.4
export const presetOf = (v: unknown): string => {
  const s = String(v ?? '');
  return Object.hasOwn(PRESETS, s) ? s : Object.hasOwn(LEGACY_Q, s) ? LEGACY_Q[s] : 'auto';
};
export const nextPreset = (k: string) => PRESET_ORDER[(PRESET_ORDER.indexOf(presetOf(k)) + 1) % PRESET_ORDER.length];

export const BTN: Record<number, string> = { 0: 'left', 1: 'middle', 2: 'right' };
// Shortcuts this PC keeps for itself, sent from the Keys menu.
export const SCR_KEYS: [string, string][] = [['win', 'Start menu'], ['alt+tab', 'Switch app'], ['win+tab', 'Task view'], ['win+d', 'Show desktop'],
  ['win+e', 'File Explorer'], ['win+r', 'Run'], ['win+shift+s', 'Snip'], ['ctrl+shift+esc', 'Task Manager'], ['alt+f4', 'Close window'], ['f11', 'Full screen app']];
const NAMED: Record<string, string> = { Enter: 'enter', Backspace: 'backspace', Tab: 'tab', Escape: 'esc', Delete: 'delete', Insert: 'insert', Home: 'home',
  End: 'end', PageUp: 'pageup', PageDown: 'pagedown', ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right' };
// Punctuation by physical key (US layout) for editor shortcuts: Ctrl+/, Ctrl+`, Ctrl+[ …
const CODE: Record<string, string> = { Backquote: 'backquote', Slash: 'slash', Backslash: 'backslash', BracketLeft: 'bracketleft', BracketRight: 'bracketright',
  Semicolon: 'semicolon', Quote: 'quote', Comma: 'comma', Period: 'period', Minus: 'minus', Equal: 'equal' };

export type Area = 'full' | 'work';
export type InputEv = { t: 'text'; s: string } | { t: 'key'; k: string } | { t: 'move'; x: number; y: number } | { t: 'down' | 'up'; b: string }
  | { t: 'scroll'; dx: number; dy: number } | { t: 'paste'; s: string }
  // control plane (20.6): sent in view-only sessions too
  | { t: 'ack'; ms: number } | { t: 'idr' } | { t: 'rate'; fps: number; kbps: number; auto: boolean; scale: number }
  | { t: 'target'; monitor: number; window: string; area: Area } | { t: 'fit'; w: number; h: number };
const CTL = new Set(['ack', 'idr', 'rate', 'target', 'fit']);
export const isCtl = (e: InputEv) => CTL.has(e.t);

type KeyLike = Pick<KeyboardEvent, 'key' | 'code' | 'ctrlKey' | 'altKey' | 'shiftKey' | 'metaKey' | 'isComposing'> & { getModifierState?: (k: string) => boolean };

// keyEvent maps a keydown to an input event: printable text, named keys and Ctrl/Alt/Win combos (layout-independent letters).
export function keyEvent(ev: KeyLike): InputEv | null {
  if (['Control', 'Shift', 'Alt', 'Meta', 'AltGraph', 'CapsLock'].includes(ev.key) || ev.isComposing) return null;
  const altGr = ev.getModifierState?.('AltGraph') && [...String(ev.key)].length === 1; // "@" on a German keyboard is text
  const combo = !altGr && (ev.ctrlKey || ev.altKey || ev.metaKey);
  if (!combo && [...String(ev.key)].length === 1) return { t: 'text', s: ev.key };
  const mods = [ev.ctrlKey && 'ctrl', ev.altKey && 'alt', ev.shiftKey && 'shift', ev.metaKey && 'win'].filter(Boolean) as string[];
  const m = /^(?:Key([A-Z])|Digit(\d))$/.exec(ev.code || '');
  const k = NAMED[ev.key] || (/^F([1-9]|1[0-2])$/.test(ev.key) ? ev.key.toLowerCase() : '') || (combo && m ? (m[1] || m[2]).toLowerCase() : '')
    || (combo && Object.hasOwn(CODE, ev.code) ? CODE[ev.code] : '') || (combo && ev.key === ' ' ? 'space' : '');
  return k ? { t: 'key', k: [...mods, k].join('+') } : null;
}

// ---- viewer shortcuts: Ctrl+Alt+<key>, from keydown or from the native keyboard hook (window.orbitScreenKey) ----
export type ScrAct = 'full' | 'bar' | 'windows' | 'desktop' | 'monitor' | 'pointer' | 'quality' | 'stats' | 'control' | 'keys' | 'taskbar' | 'match' | 'orbit' | 'bye' | 'help';
// key name → [action, label]; "PC" in a label is replaced by the other PC's name. 1–9 = monitor N.
export const SHORTCUTS: Record<string, [ScrAct, string]> = {
  enter: ['full', 'Full screen on / off'],
  home: ['bar', 'Show the toolbar (keys stay here until you click the screen)'],
  w: ['windows', 'Share one window or app'],
  d: ['desktop', 'Whole desktop'],
  p: ['pointer', 'Show / hide PC’s pointer'],
  q: ['quality', 'Next quality preset'],
  s: ['stats', 'Stats overlay'],
  c: ['control', 'Control on / off (view only)'],
  k: ['keys', 'Send Windows keys to PC on / off'],
  t: ['taskbar', 'Hide / show PC’s taskbar'],
  m: ['match', 'Match the window to my screen'],
  o: ['orbit', 'Back to Orbithread (the screen moves to a window of its own)'],
  x: ['bye', 'Disconnect'],
  slash: ['help', 'Keyboard shortcuts'],
};
export const SHORTCUT_KEYS = ['enter', 'home', 'w', 'd', '1', 'p', 'q', 's', 'c', 'k', 't', 'm', 'o', 'x', 'slash'];
export const shortcutCap = (k: string) => (k === 'enter' ? 'Enter' : k === 'home' ? 'Home' : k === 'slash' ? '/' : k === '1' ? '1–9' : k.toUpperCase());
export const shortcutLabel = (k: string, pc: string) => (k === '1' ? 'Monitor 1–9' : (SHORTCUTS[k]?.[1] || '').replace('PC', pc));

export interface Shortcut { act: ScrAct; n?: number }
// shortcutAction: a key name ('enter' | 'home' | 'end' | 'slash' | letter | digit) → action, or null.
export function shortcutAction(name: string): Shortcut | null {
  const k = String(name || '').toLowerCase();
  if (/^[1-9]$/.test(k)) return { act: 'monitor', n: Number(k) - 1 };
  return Object.hasOwn(SHORTCUTS, k) ? { act: SHORTCUTS[k][0] } : null;
}
// shortcutName: the key name of Ctrl+Alt+<key> (no Shift/Win; never AltGr, which types characters), else ''.
export function shortcutName(ev: Pick<KeyLike, 'code' | 'ctrlKey' | 'altKey' | 'shiftKey' | 'metaKey' | 'getModifierState'>): string {
  if (!ev.ctrlKey || !ev.altKey || ev.shiftKey || ev.metaKey || ev.getModifierState?.('AltGraph')) return '';
  const c = ev.code || '', m = /^(?:Key([A-Z])|Digit(\d)|Numpad(\d))$/.exec(c);
  if (m) return (m[1] || m[2] || m[3]).toLowerCase();
  return c === 'Enter' || c === 'NumpadEnter' ? 'enter' : c === 'Home' ? 'home' : c === 'End' ? 'end' : c === 'Slash' || c === 'NumpadDivide' ? 'slash' : '';
}
export const shortcutFor = (ev: Parameters<typeof shortcutName>[0]) => { const n = shortcutName(ev); return n ? shortcutAction(n) : null; };

// ---- input queue: in order; moves coalesce, typed text merges, only the latest ack waits (sent last, after input) ----
export function inputQueue() {
  let q: InputEv[] = [], ack: InputEv | null = null;
  return {
    get size() { return q.length + (ack ? 1 : 0); },
    push(e: InputEv) {
      if (e.t === 'ack') { ack = { ...e }; return; }
      const last = q[q.length - 1];
      if (e.t === 'move' && last?.t === 'move') q[q.length - 1] = { ...e };
      else if (e.t === 'text' && last?.t === 'text' && last.s.length + e.s.length < 1000) last.s += e.s;
      else if ((e.t === 'idr' || e.t === 'rate' || e.t === 'fit') && last?.t === e.t) q[q.length - 1] = { ...e };
      else q.push({ ...e });
    },
    take(max = 200): InputEv[] {
      const out = q.splice(0, max);
      if (ack && !q.length) { out.push(ack); ack = null; }
      return out;
    },
    clear() { q = []; ack = null; },
  };
}

// takePart splits one multipart/x-mixed-replace part off buf (parts carry Content-Length) → {part, rest} or null.
export function takePart(buf: Uint8Array): { part: Uint8Array; rest: Uint8Array } | null {
  let sep = -1;
  for (let i = 0; i + 3 < buf.length; i++) if (buf[i] === 13 && buf[i + 1] === 10 && buf[i + 2] === 13 && buf[i + 3] === 10) { sep = i; break; }
  if (sep < 0) return null;
  const m = /content-length:\s*(\d+)/i.exec(new TextDecoder().decode(buf.subarray(0, sep)));
  if (!m) throw new Error('Unexpected screen stream');
  const end = sep + 4 + Number(m[1]);
  return buf.length < end ? null : { part: buf.subarray(sep + 4, end), rest: buf.subarray(end) };
}

// byteQueue: received chunks; take(n) returns a view into one chunk, and copies only when n spans two.
function byteQueue() {
  const chunks: Uint8Array[] = [];
  let len = 0;
  return {
    get len() { return len; },
    push(c: Uint8Array) { if (c.length) { chunks.push(c); len += c.length; } },
    take(n: number): Uint8Array {
      len -= n;
      if (!n) return new Uint8Array(0);
      const c = chunks[0];
      if (c.length >= n) { if (c.length === n) chunks.shift(); else chunks[0] = c.subarray(n); return c.subarray(0, n); }
      const out = new Uint8Array(n);
      for (let o = 0; o < n;) {
        const h = chunks[0], k = Math.min(n - o, h.length);
        out.set(h.subarray(0, k), o);
        o += k;
        if (k === h.length) chunks.shift(); else chunks[0] = h.subarray(k);
      }
      return out;
    },
  };
}
const dv = (b: Uint8Array) => new DataView(b.buffer, b.byteOffset, b.length);

export interface Tile { x: number; y: number; w: number; h: number; n: number; b?: Uint8Array }
export interface Frame { full: boolean; w: number; h: number; n: number; ms: number; size: number; tiles: Tile[] }

// tileParser parses the changed-tiles stream chunk by chunk: bytes are only copied when a field spans two chunks.
export function tileParser(onFrame: (f: Frame) => void) {
  const bq = byteQueue();
  let fr: Frame | null = null, tile: Tile | null = null;
  return (chunk: Uint8Array) => {
    bq.push(chunk);
    for (;;) {
      if (!fr) {
        if (bq.len < 14) return;
        const b = bq.take(14), v = dv(b);
        if (b[0] !== 79 || b[1] !== 84 || b[2] !== 1) throw new Error('Unexpected screen stream');
        fr = { full: !!(b[3] & 1), w: v.getUint16(4), h: v.getUint16(6), n: v.getUint16(8), ms: v.getUint32(10), size: 14, tiles: [] };
      }
      while (fr.tiles.length < fr.n) {
        if (!tile) {
          if (bq.len < 12) return;
          const v = dv(bq.take(12));
          tile = { x: v.getUint16(0), y: v.getUint16(2), w: v.getUint16(4), h: v.getUint16(6), n: v.getUint32(8) };
          // as video records: never buffer GBs — one tile, and the frame's tiles together (65535 × 64 MB otherwise)
          if (tile.n > MAX_REC || fr.size + 12 + tile.n > MAX_REC) throw new Error('Unexpected screen stream');
        }
        if (bq.len < tile.n) return;
        tile.b = bq.take(tile.n);
        fr.size += 12 + tile.n;
        fr.tiles.push(tile);
        tile = null;
      }
      const done = fr;
      fr = null;
      onFrame(done);
    }
  };
}

// ---- video stream records (20.6): "OV" · u8 type · u8 flags · u32 length · payload ----
export interface VTarget { monitor: number; window: string; title: string; area: Area }
export interface VConfig { codec: string; w: number; h: number; fps?: number; kbps?: number; encoder?: string; hw?: boolean; target?: VTarget; color?: string }
export interface VCursor { x: number; y: number; on: boolean; shape: string; png?: string; hx?: number; hy?: number }
export interface VInfo { fps?: number; kbps?: number; lat?: number; q?: string; title?: string; closed?: boolean; blocked?: boolean; held?: boolean; locked?: boolean }
export type VRec = { type: 0; size: number } | { type: 1; size: number; config: VConfig } | { type: 2; size: number; key: boolean; ms: number; data: Uint8Array }
  | { type: 3; size: number; cursor: VCursor } | { type: 4; size: number; info: VInfo };
const MAX_REC = 64 << 20;

// videoParser parses the video stream chunk by chunk; frame data is a view into the received chunk when it fits in
// one (EncodedVideoChunk copies it anyway). Unknown record types and unreadable JSON are skipped.
export function videoParser(onRecord: (r: VRec) => void) {
  const bq = byteQueue(), td = new TextDecoder();
  let head: { type: number; flags: number; n: number } | null = null;
  const json = (b: Uint8Array) => { try { const v = JSON.parse(td.decode(b)); return v && typeof v === 'object' && !Array.isArray(v) ? v : null; } catch { return null; } };
  return (chunk: Uint8Array) => {
    bq.push(chunk);
    for (;;) {
      if (!head) {
        if (bq.len < 8) return;
        const b = bq.take(8), n = dv(b).getUint32(4);
        if (b[0] !== 79 || b[1] !== 86 || n > MAX_REC) throw new Error('Unexpected screen stream');
        head = { type: b[2], flags: b[3], n };
      }
      if (bq.len < head.n) return;
      const { type, flags, n } = head, p = bq.take(n), size = 8 + n;
      head = null;
      if (type === 0) onRecord({ type, size });
      else if (type === 2) { if (n >= 4) onRecord({ type, size, key: !!(flags & 1), ms: dv(p).getUint32(0), data: p.subarray(4) }); }
      else if (type === 1 || type === 3 || type === 4) {
        const j = json(p);
        if (!j) continue;
        if (type === 1) { if (j.w > 0 && j.h > 0) onRecord({ type, size, config: { ...j, codec: typeof j.codec === 'string' && j.codec ? j.codec : 'avc1.640028' } }); }
        else if (type === 3) onRecord({ type, size, cursor: j as VCursor });
        else onRecord({ type, size, info: j as VInfo });
      }
    }
  };
}

// ---- cursor: the page's own pointer takes the PC's shape (one cursor) ----
const SHAPES = new Set(['default', 'text', 'pointer', 'wait', 'progress', 'crosshair', 'move', 'not-allowed', 'help', 'ns-resize', 'ew-resize', 'nwse-resize', 'nesw-resize']);
const PNG = /^data:image\/png;base64,[A-Za-z0-9+/]+={0,2}$/;
export const cursorPng = (c: VCursor | null) => (c?.shape === 'image' && typeof c.png === 'string' && c.png.length < 262144 && PNG.test(c.png) ? c.png : '');
const hot = (v: unknown) => Math.min(255, Math.max(0, Math.round(Number(v) || 0)));
// cursorCss: a CSS cursor value for a cursor record (keywords from a fixed list; images only as PNG data URLs).
export function cursorCss(c: VCursor | null): string {
  if (!c || !c.on) return 'default';
  if (c.shape === 'image') { const p = cursorPng(c); return p ? `url("${p}") ${hot(c.hx)} ${hot(c.hy)}, default` : 'default'; }
  return SHAPES.has(c.shape) ? c.shape : 'default';
}

// ---- windows and targets ----
export interface RWin { id: string; title: string; app: string; icon: string; w: number; h: number; min: boolean }
// winList: the windows reply, checked (it comes from another machine).
export function winList(v: unknown): RWin[] {
  const a = v && typeof v === 'object' && Array.isArray((v as any).windows) ? (v as any).windows : [];
  const seen = new Set<string>(); // ids key the picker's {#each}: once each
  return a.filter((w: any) => w && typeof w.id === 'string' && /^[0-9a-f]{1,16}$/i.test(w.id) && !seen.has(w.id.toLowerCase()) && !!seen.add(w.id.toLowerCase())).slice(0, 64).map((w: any) => ({
    id: w.id, title: typeof w.title === 'string' ? w.title.slice(0, 300) : '', app: typeof w.app === 'string' ? w.app.slice(0, 100) : '',
    icon: typeof w.icon === 'string' && PNG.test(w.icon) ? w.icon : '', w: Number(w.w) > 0 ? Math.round(w.w) : 0, h: Number(w.h) > 0 ? Math.round(w.h) : 0, min: w.min === true,
  }));
}
export const filterWins = (list: RWin[], q: string) => {
  const s = q.trim().toLowerCase();
  return s ? list.filter((w) => `${w.app} ${w.title}`.toLowerCase().includes(s)) : list;
};
// Remembered per device: the last window (app + title) or monitor and area.
export interface TargetMem { app?: string; title?: string; monitor?: number; area?: Area }
// rememberedWindow: the same window again (app + title), else the app's front window. An app name typed for a Home
// shortcut matches loosely: any case, then a part of the name ("chrome" → "Google Chrome").
export function rememberedWindow(list: RWin[], m: TargetMem | null | undefined): RWin | null {
  if (!m?.app) return null;
  const q = m.app.trim().toLowerCase();
  return list.find((w) => w.app === m.app && w.title === m.title) || list.find((w) => w.app === m.app)
    || list.find((w) => w.app.toLowerCase() === q) || (q ? list.find((w) => w.app.toLowerCase().includes(q)) : undefined) || null;
}

// ---- sizing ----
// appBox: the app window's page size (CSS px) for a shared window of w×h physical px: 1:1 when it fits in 85 % of
// the screen, else scaled down keeping its shape.
export function appBox(w: number, h: number, dpr: number, availW: number, availH: number): { w: number; h: number } {
  const cw = (w || 1280) / (dpr || 1), ch = (h || 800) / (dpr || 1), s = Math.min(1, (availW * 0.85) / cw, (availH * 0.85) / ch);
  return { w: Math.max(320, Math.round(cw * s)), h: Math.max(200, Math.round(ch * s)) };
}
// canvasBox: the canvas's CSS size for a picture pw×ph in a view vw×vh. fit = contained (1:1 device pixels when that
// is within 2 %: crisp); else actual size (src = the source's width in physical px, so a scaled stream stays 1:1).
export function canvasBox(pw: number, ph: number, vw: number, vh: number, dpr: number, fit: boolean, src = pw): { w: number; h: number; crisp: boolean } | null {
  if (pw < 2 || ph < 2 || vw < 2 || vh < 2) return null;
  dpr ||= 1;
  if (fit) {
    const s = Math.min(vw / pw, vh / ph);
    if (Math.abs(s * dpr - 1) <= 0.02) return { w: pw / dpr, h: ph / dpr, crisp: true };
    return { w: Math.floor(pw * s), h: Math.floor(ph * s), crisp: false };
  }
  const k = (src || pw) / pw / dpr;
  return { w: Math.round(pw * k), h: Math.round(ph * k), crisp: Math.abs(k * dpr - 1) < 0.001 };
}
// streamScale: stream pixels for the view (up to the monitor's own); 1 = every pixel. The agent clamps to 0.2–1.
export function streamScale(fit: boolean, viewPx: number, f: number, monWidth: number): number {
  if (!fit) return 1;
  return Math.min(1, Math.max(0.2, Math.round(((Math.max(960, viewPx) * f) / (monWidth || 1920)) * 100) / 100));
}
// videoScale: H.264 scale (0.25–1): the preset's, lowered when the view has fewer pixels than the source.
export function videoScale(preset: number, fit: boolean, viewPx: number, srcPx: number): number {
  const v = fit && srcPx > 0 ? Math.min(1, Math.max(960, viewPx) / srcPx) : 1;
  return Math.min(1, Math.max(0.25, Math.round(preset * v * 100) / 100));
}
// fitSize: the shared window's frame in physical px so it maps 1:1 onto a view of cssW×cssH.
export const fitSize = (cssW: number, cssH: number, dpr: number) => ({ w: Math.round(cssW * (dpr || 1)), h: Math.round(cssH * (dpr || 1)) });

// videoQuery: the stream URL's query for fmt=h264.
export function videoQuery(session: string, p: Preset, o: { scale: number; window?: string; monitor?: number; area?: Area; fitw?: number; fith?: number }): string {
  const q = new URLSearchParams({ session, fmt: 'h264', fps: String(p.fps), kbps: String(p.kbps), auto: p.auto ? '1' : '0', scale: String(o.scale) });
  if (o.window) { q.set('window', o.window); if (o.fitw && o.fith) { q.set('fitw', String(o.fitw)); q.set('fith', String(o.fith)); } }
  else {
    if (o.monitor != null) q.set('monitor', String(o.monitor)); // the session's monitor unless the agent takes this
    if (o.area === 'work') q.set('area', 'work');
  }
  return q.toString();
}

// Keyboard capture per viewer mode (PROTOCOL 20.6 /api/app/keys): every key, just the Windows key, or none. Older
// prefs were booleans.
export type Grab = 'off' | 'win' | 'all';
export function grabOf(v: unknown, def: Grab): Grab {
  if (v === 'off' || v === 'win' || v === 'all') return v;
  return v === true ? 'all' : v === false ? 'off' : def;
}

// streamFormat: what a screen stream is, by its Content-Type, else by its first bytes ("OV" video, "OT" tiles).
export function streamFormat(ct: string, head?: Uint8Array): 'h264' | 'tiles' | 'mjpeg' {
  if (/x-orbit-video/.test(ct)) return 'h264';
  if (/x-orbit-tiles/.test(ct)) return 'tiles';
  if (/multipart\//.test(ct) || !head || head.length < 3) return 'mjpeg';
  if (head[0] === 79 && head[1] === 86) return 'h264';
  return head[0] === 79 && head[1] === 84 && head[2] === 1 ? 'tiles' : 'mjpeg';
}
