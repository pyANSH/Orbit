// SPDX-License-Identifier: GPL-3.0-or-later
// The control screen's layout (PROTOCOL 55.2): one JSON object that says how the screen looks and what is on it — its
// theme (a built-in one by name, single colours over it), how large it is drawn, the columns and the blocks in each
// (and their order on a display taller than wide), the clock's style, when it rests on the clock alone, what may
// take the whole screen (calls, agents' questions, new notifications) and how it alerts (the light around the edges
// and the sound, per level; film mode). Settings → Control screen sets it and imports and exports it as a file; the agent keeps it (config.ControlScreen.Layout, the same rules
// as here: internal/config/controllayout.go) and the open screen picks a change up within two seconds. Everything
// here is pure and covered by test/controllayout.test.ts.

export const LAYOUT_VERSION = 2;

export const BLOCKS = ['agents', 'clock', 'status', 'media', 'volume', 'shortcuts', 'home', 'voice', 'phones', 'notifications'] as const;
export type Block = (typeof BLOCKS)[number];
// What each block is, for the file's reader (the exported file carries them under "_blocks").
export const BLOCK_HELP: Record<Block, string> = {
  agents: 'The AI agents that run now: one card each with its state, what it is doing and how long',
  clock: 'The time and the date, large (without it a small clock sits in the top line)',
  status: 'What is switched on now (Do Not Disturb, Coding mode, the next routine); without it the top line shows them',
  media: 'What is playing, its art and Previous / Play / Next',
  volume: "This PC's volume",
  shortcuts: "Home's shortcuts, Do Not Disturb, Coding mode and Lock PC",
  home: "Your home's lights, plugs and switches",
  voice: 'Listen (dictation) and Record',
  phones: "The phones' batteries, Ring and Find",
  notifications: 'The latest notifications',
};
export const BLOCK_NAMES: Record<Block, string> = {
  agents: 'Agents', clock: 'Clock', status: 'On now', media: 'Now playing', volume: 'Volume', shortcuts: 'Shortcuts', home: 'Home',
  voice: 'Listen and Record', phones: 'Phones', notifications: 'Notifications',
};

export const COLOR_KEYS = ['bg', 'surface', 'text', 'muted', 'accent', 'accentText'] as const;
export type ColorKey = (typeof COLOR_KEYS)[number];
export type Colors = Partial<Record<ColorKey, string>>;

// The four alert levels (lib/controlalert.ts), lowest first.
export const LEVELS = ['done', 'turn', 'caution', 'urgent'] as const;
export type Level = (typeof LEVELS)[number];
export const LEVEL_NAMES: Record<Level, string> = { done: 'Done', turn: 'Your turn', caution: 'Caution', urgent: 'Urgent' };
export const LEVEL_HELP: Record<Level, string> = {
  done: 'An agent finished',
  turn: 'An agent waits for your answer or permission',
  caution: 'An agent stopped on an error, or sent an alert',
  urgent: 'A phone rings, or an agent calls you',
};

export const DENSITIES = ['compact', 'comfortable', 'roomy'] as const;
export type Density = (typeof DENSITIES)[number];
// densityScale: how much larger or smaller everything on the screen is drawn.
export const densityScale = (d: Density) => (d === 'compact' ? 0.88 : d === 'roomy' ? 1.14 : 1);

export const CLOCK_STYLES = ['theme', 'digital', 'thin', 'mono', 'dots', 'flip'] as const;
export type ClockStyle = (typeof CLOCK_STYLES)[number];
export type ClockFace = Exclude<ClockStyle, 'theme'>;
export const CLOCK_NAMES: Record<ClockStyle, string> = { theme: 'Standard', digital: 'Digital', thin: 'Thin', mono: 'Mono', dots: 'Dot matrix', flip: 'Flip' };

export const EDGE_SIZES = ['thin', 'medium', 'wide'] as const;
export type EdgeSize = (typeof EDGE_SIZES)[number];
export const SOUND_SETS = ['mallet', 'arcade', 'glass'] as const;
export type SoundSet = (typeof SOUND_SETS)[number];
export const FILM_MODES = ['auto', 'on', 'off'] as const;
export type FilmMode = (typeof FILM_MODES)[number];
export const FILM_NAMES: Record<FilmMode, string> = { auto: 'When something is full screen', on: 'Always', off: 'Never' };

export interface Column { width: number; blocks: Block[] }
export interface Alerts {
  edge: Record<Level, boolean> & { size: EdgeSize }; // the light around the display's edges, per level; size: how wide it is
  sound: Record<Level, boolean> & { set: SoundSet; volume: number }; // the sound, per level; volume 0 to 100
  film: FilmMode; // film mode (only urgent makes a sound, the edges are dimmer): auto = while something is full screen on this PC
}
export interface Layout {
  version: number; // LAYOUT_VERSION; a file without one is version 1 (migrateLayout)
  name: string;
  theme: string; // a THEMES id; "orbit" follows the Orbit window's own colours
  colors: Colors; // single colours over the theme, "#rrggbb"
  glow: boolean; // the page takes the colour of the art that plays
  density: Density; // how large everything is drawn
  columns: Column[]; // 1 to MAX_COLUMNS, left to right; width: its share of the display
  portrait: Block[]; // a display taller than wide: the blocks top to bottom; empty: arranged from the columns (portraitOrder)
  idle: { after: number }; // seconds without a touch or the pointer until only the clock shows; 0 never
  takeover: { calls: boolean; agents: boolean; notifications: boolean; seconds: number }; // what takes the whole screen; seconds: how long a notification stays
  clock: { seconds: boolean; hour12: boolean | null; style: ClockStyle }; // hour12 null: as this PC's region has it
  alerts: Alerts;
  desk: Desk; // the desk clock (lib/controldesk.ts): the clock is the screen, the controls a tap away
}
// Desk: on, the clock fills the screen with a few quiet lines around it (a display under 800 × 480 shows it either
// way); night: the hours it dims to the Night theme's dim red, from (inclusive) to (exclusive), whole hours 0 to 23;
// the same hour twice never dims.
export interface Desk { on: boolean; night: { from: number; to: number } }

export const MAX_COLUMNS = 4, MAX_NAME = 64, MAX_IDLE = 86400, MIN_STAY = 3, MAX_STAY = 60;

// How a theme looks beyond its six colours: its type, its clock, what lies behind the blocks and how they are drawn.
export interface Look {
  font: 'sans' | 'mono';
  clock: ClockFace;
  back: 'plain' | 'glow' | 'mesh' | 'scan' | 'dots'; // glow: a soft light of the accent in a corner; mesh: two lights (mesh); scan: fine lines; dots: a dot grid
  tile: 'soft' | 'line' | 'glass'; // filled; outlined on the page; frosted
  corner: 'round' | 'soft' | 'sharp';
  mesh?: [string, string]; // back "mesh": its two lights
}
export interface Theme { id: string; label: string; light?: boolean; colors: Colors; look: Look; about: string }
const LOOK: Look = { font: 'sans', clock: 'digital', back: 'glow', tile: 'soft', corner: 'round' };
// "orbit" has no colours of its own: the screen follows the Orbit window's theme and accent.
export const THEMES: Theme[] = [
  { id: 'orbit', label: 'Orbithread', about: 'The Orbithread window’s own colours', colors: {}, look: LOOK },
  { id: 'graphite', label: 'Graphite', about: 'Cool grey, one blue accent', look: { ...LOOK, back: 'plain', corner: 'soft' },
    colors: { bg: '#0e1013', surface: '#171a1f', text: '#e8eaed', muted: '#9aa1ac', accent: '#4da3ff', accentText: '#04121f' } },
  { id: 'midnight', label: 'Midnight', about: 'Pure black for OLED, outlined tiles', look: { ...LOOK, clock: 'thin', back: 'plain', tile: 'line' },
    colors: { bg: '#000000', surface: '#0b0b0d', text: '#f4f4f5', muted: '#9a9aa3', accent: '#f4f4f5', accentText: '#09090b' } },
  { id: 'aurora', label: 'Aurora', about: 'Deep teal with a slow northern light', look: { ...LOOK, back: 'mesh', mesh: ['#0f766e', '#4338ca'] },
    colors: { bg: '#061014', surface: '#0d1b21', text: '#e8fbff', muted: '#8cadb8', accent: '#5eead4', accentText: '#042f2e' } },
  { id: 'ember', label: 'Ember', about: 'Warm dark, an orange accent', look: { ...LOOK, back: 'mesh', mesh: ['#9a3412', '#7f1d1d'] },
    colors: { bg: '#120b08', surface: '#1d130f', text: '#fbf1ea', muted: '#b9a498', accent: '#ff8a4c', accentText: '#1f0d04' } },
  { id: 'violet', label: 'Violet', about: 'Dark violet, a lilac accent', look: { ...LOOK, back: 'mesh', mesh: ['#5b21b6', '#9d174d'] },
    colors: { bg: '#0c0a14', surface: '#161220', text: '#f5f3ff', muted: '#a8a1c4', accent: '#a78bfa', accentText: '#1b0f38' } },
  { id: 'forest', label: 'Forest', about: 'Dark green, calm', look: { ...LOOK, back: 'mesh', mesh: ['#166534', '#115e59'] },
    colors: { bg: '#080f0a', surface: '#101a13', text: '#effaf1', muted: '#94ad9a', accent: '#86efac', accentText: '#052e16' } },
  { id: 'glass', label: 'Glass', about: 'Frosted cards over a soft light, text kept sharp', look: { ...LOOK, back: 'mesh', tile: 'glass', mesh: ['#1d4ed8', '#7e22ce'] },
    colors: { bg: '#11151c', surface: '#1b212b', text: '#f1f5fb', muted: '#a3afc2', accent: '#8ab4ff', accentText: '#071631' } },
  { id: 'terminal', label: 'Terminal', about: 'Green on black, monospace, square corners', look: { font: 'mono', clock: 'mono', back: 'scan', tile: 'line', corner: 'sharp' },
    colors: { bg: '#0a0f0a', surface: '#0f170f', text: '#b8f7c0', muted: '#6fa678', accent: '#34d399', accentText: '#02170d' } },
  { id: 'dots', label: 'Dot matrix', about: 'Black and white, a dot-matrix clock, a red accent', look: { font: 'sans', clock: 'dots', back: 'dots', tile: 'line', corner: 'sharp' },
    colors: { bg: '#000000', surface: '#0a0a0a', text: '#ffffff', muted: '#9c9c9c', accent: '#ff4d4d', accentText: '#1a0000' } },
  { id: 'flip', label: 'Flip', about: 'A flip clock, an amber accent', look: { ...LOOK, clock: 'flip', back: 'plain', corner: 'soft' },
    colors: { bg: '#121212', surface: '#1c1c1c', text: '#f3f1ec', muted: '#a09c94', accent: '#ffb020', accentText: '#1f1300' } },
  { id: 'night', label: 'Night', about: 'Dim red only, for a dark room', look: { ...LOOK, clock: 'thin', back: 'plain', tile: 'line' },
    colors: { bg: '#050505', surface: '#0c0707', text: '#e0524a', muted: '#a8413b', accent: '#e0524a', accentText: '#140303' } },
  { id: 'paper', label: 'Paper', about: 'Light, for a bright room', light: true, look: { ...LOOK, back: 'plain' },
    colors: { bg: '#f3efe6', surface: '#fffdf8', text: '#1c1917', muted: '#6b635c', accent: '#1c1917', accentText: '#fffdf8' } },
];
export const themeOf = (id: string) => THEMES.find((t) => t.id === id) || THEMES[0];
// clockFace: the clock's style on the screen: the layout's own, or the theme's.
export const clockFace = (l: Pick<Layout, 'theme' | 'clock'>): ClockFace => (l.clock.style === 'theme' ? themeOf(l.theme).look.clock : l.clock.style);

export const defaultAlerts = (): Alerts => ({
  edge: { done: true, turn: true, caution: true, urgent: true, size: 'medium' },
  sound: { done: true, turn: true, caution: true, urgent: true, set: 'mallet', volume: 40 },
  film: 'auto',
});
export const defaultLayout = (): Layout => ({
  version: LAYOUT_VERSION, name: '', theme: 'orbit', colors: {}, glow: true, density: 'comfortable',
  columns: [
    { width: 46, blocks: ['agents', 'media'] },
    { width: 34, blocks: ['shortcuts', 'home'] },
    { width: 20, blocks: ['voice', 'volume', 'phones', 'notifications'] },
  ],
  portrait: [],
  idle: { after: 60 },
  takeover: { calls: true, agents: true, notifications: true, seconds: 8 },
  clock: { seconds: false, hour12: null, style: 'theme' },
  alerts: defaultAlerts(),
  desk: { on: false, night: { from: 22, to: 7 } },
});
// The columns of the first layout (version 1's default): a stored layout that still has them moves to today's.
export const V1_COLUMNS: Column[] = [
  { width: 20, blocks: ['clock', 'status', 'media', 'volume'] },
  { width: 36, blocks: ['shortcuts', 'home'] },
  { width: 21, blocks: ['voice', 'phones', 'notifications'] },
];

const HEX = /^#[0-9a-f]{6}$/i;
const isObj = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);
const hasCtl = (s: string) => /[\u0000-\u001f\u007f]/.test(s);
const oneOf = (list: readonly string[]) => list.join(', ');

// migrateLayout: a layout written by an older Orbit, as today's. Version 1 (no "version") had no agents: one that
// still has the first layout's columns gets today's arrangement (its theme, colours, clock, rest and takeover
// choices stay as they are); one whose columns were changed by hand keeps them, with the agents on top of its first
// column. Nothing else is touched, so whatever is wrong in the file is still found by checkLayout.
export function migrateLayout(v: Record<string, unknown>): Record<string, unknown> {
  if (v.version !== undefined && v.version !== 1) return v;
  const out: Record<string, unknown> = { ...v, version: LAYOUT_VERSION };
  const cols = v.columns;
  if (!Array.isArray(cols)) return out;
  const same = cols.length === V1_COLUMNS.length && cols.every((c, i) => isObj(c) && c.width === V1_COLUMNS[i].width && Array.isArray(c.blocks)
    && c.blocks.length === V1_COLUMNS[i].blocks.length && c.blocks.every((b, j) => b === V1_COLUMNS[i].blocks[j]));
  if (same) out.columns = defaultLayout().columns;
  else if (!cols.some((c) => isObj(c) && Array.isArray(c.blocks) && c.blocks.includes('agents')) && isObj(cols[0]) && Array.isArray(cols[0].blocks))
    out.columns = [{ ...cols[0], blocks: ['agents', ...cols[0].blocks] }, ...cols.slice(1)];
  return out;
}

// checkLayout: v as a layout, strictly: what a file may say. Fields left out take the default; a field that is there
// and wrong is an error that names it ("columns[1].blocks[2]: …"), so a typo isn't silently dropped. Keys this
// version doesn't know are ignored (a newer file, "_blocks" and other notes). An older file is brought up to date
// first (migrateLayout).
export function checkLayout(raw: unknown): { layout: Layout; error: '' } | { layout: null; error: string } {
  const bad = (error: string) => ({ layout: null, error });
  if (!isObj(raw)) return bad('The file must hold one JSON object');
  if (raw.version !== undefined && (typeof raw.version !== 'number' || !Number.isInteger(raw.version) || raw.version < 1)) return bad('version: a whole number from 1');
  const v = migrateLayout(raw);
  const d = defaultLayout(), out = defaultLayout();
  if (v.name !== undefined) {
    if (typeof v.name !== 'string' || v.name.length > MAX_NAME || hasCtl(v.name)) return bad(`name: text of at most ${MAX_NAME} characters`);
    out.name = v.name.trim();
  }
  if (v.theme !== undefined) {
    if (typeof v.theme !== 'string' || !THEMES.some((t) => t.id === v.theme)) return bad(`theme: one of ${oneOf(THEME_IDS)}`);
    out.theme = v.theme;
  }
  if (v.colors !== undefined) {
    if (!isObj(v.colors)) return bad('colors: an object');
    for (const [k, c] of Object.entries(v.colors)) {
      if (!(COLOR_KEYS as readonly string[]).includes(k)) return bad(`colors.${k}: not a colour of the screen (${COLOR_KEYS.join(', ')})`);
      if (typeof c !== 'string' || !HEX.test(c)) return bad(`colors.${k}: a colour like "#1a2b3c"`);
      out.colors[k as ColorKey] = c.toLowerCase();
    }
  }
  if (v.glow !== undefined) { if (typeof v.glow !== 'boolean') return bad('glow: true or false'); out.glow = v.glow; }
  if (v.density !== undefined) {
    if (typeof v.density !== 'string' || !(DENSITIES as readonly string[]).includes(v.density)) return bad(`density: one of ${oneOf(DENSITIES)}`);
    out.density = v.density as Density;
  }
  if (v.columns !== undefined) {
    if (!Array.isArray(v.columns) || !v.columns.length || v.columns.length > MAX_COLUMNS) return bad(`columns: 1 to ${MAX_COLUMNS} columns`);
    const seen = new Set<string>();
    out.columns = [];
    for (const [i, c] of v.columns.entries()) {
      if (!isObj(c)) return bad(`columns[${i}]: an object with "width" and "blocks"`);
      const width = c.width === undefined ? 20 : c.width;
      if (typeof width !== 'number' || !Number.isFinite(width) || width < 1 || width > 100) return bad(`columns[${i}].width: a number from 1 to 100`);
      if (!Array.isArray(c.blocks) || !c.blocks.length) return bad(`columns[${i}].blocks: at least one block`);
      const blocks: Block[] = [];
      for (const [j, b] of c.blocks.entries()) {
        if (typeof b !== 'string' || !(BLOCKS as readonly string[]).includes(b)) return bad(`columns[${i}].blocks[${j}]: one of ${oneOf(BLOCKS)}`);
        if (seen.has(b)) return bad(`columns[${i}].blocks[${j}]: "${b}" is on the screen twice`);
        seen.add(b);
        blocks.push(b as Block);
      }
      out.columns.push({ width: Math.round(width * 100) / 100, blocks });
    }
  }
  if (v.portrait !== undefined) {
    if (!Array.isArray(v.portrait)) return bad('portrait: a list of blocks (empty: arranged automatically)');
    const seen = new Set<string>();
    out.portrait = [];
    for (const [j, b] of v.portrait.entries()) {
      if (typeof b !== 'string' || !(BLOCKS as readonly string[]).includes(b)) return bad(`portrait[${j}]: one of ${oneOf(BLOCKS)}`);
      if (seen.has(b)) return bad(`portrait[${j}]: "${b}" is on the screen twice`);
      seen.add(b);
      out.portrait.push(b as Block);
    }
  }
  if (v.idle !== undefined) {
    if (!isObj(v.idle)) return bad('idle: an object');
    const a = v.idle.after === undefined ? d.idle.after : v.idle.after;
    if (typeof a !== 'number' || !Number.isInteger(a) || a < 0 || a > MAX_IDLE) return bad(`idle.after: whole seconds from 0 (never) to ${MAX_IDLE}`);
    out.idle = { after: a };
  }
  if (v.takeover !== undefined) {
    if (!isObj(v.takeover)) return bad('takeover: an object');
    for (const k of ['calls', 'agents', 'notifications'] as const) {
      const x = v.takeover[k];
      if (x === undefined) continue;
      if (typeof x !== 'boolean') return bad(`takeover.${k}: true or false`);
      out.takeover[k] = x;
    }
    const s = v.takeover.seconds;
    if (s !== undefined) {
      if (typeof s !== 'number' || !Number.isInteger(s) || s < MIN_STAY || s > MAX_STAY) return bad(`takeover.seconds: whole seconds from ${MIN_STAY} to ${MAX_STAY}`);
      out.takeover.seconds = s;
    }
  }
  if (v.clock !== undefined) {
    if (!isObj(v.clock)) return bad('clock: an object');
    if (v.clock.seconds !== undefined) { if (typeof v.clock.seconds !== 'boolean') return bad('clock.seconds: true or false'); out.clock.seconds = v.clock.seconds; }
    const h = v.clock.hour12;
    if (h !== undefined) { if (h !== null && typeof h !== 'boolean') return bad('clock.hour12: true, false or null'); out.clock.hour12 = h; }
    const st = v.clock.style;
    if (st !== undefined) {
      if (typeof st !== 'string' || !(CLOCK_STYLES as readonly string[]).includes(st)) return bad(`clock.style: one of ${oneOf(CLOCK_STYLES)}`);
      out.clock.style = st as ClockStyle;
    }
  }
  if (v.alerts !== undefined) {
    if (!isObj(v.alerts)) return bad('alerts: an object');
    for (const part of ['edge', 'sound'] as const) {
      const p = v.alerts[part];
      if (p === undefined) continue;
      if (!isObj(p)) return bad(`alerts.${part}: an object`);
      for (const lv of LEVELS) {
        if (p[lv] === undefined) continue;
        if (typeof p[lv] !== 'boolean') return bad(`alerts.${part}.${lv}: true or false`);
        out.alerts[part][lv] = p[lv] as boolean;
      }
    }
    const e = v.alerts.edge, s = v.alerts.sound;
    if (isObj(e) && e.size !== undefined) {
      if (typeof e.size !== 'string' || !(EDGE_SIZES as readonly string[]).includes(e.size)) return bad(`alerts.edge.size: one of ${oneOf(EDGE_SIZES)}`);
      out.alerts.edge.size = e.size as EdgeSize;
    }
    if (isObj(s) && s.set !== undefined) {
      if (typeof s.set !== 'string' || !(SOUND_SETS as readonly string[]).includes(s.set)) return bad(`alerts.sound.set: one of ${oneOf(SOUND_SETS)}`);
      out.alerts.sound.set = s.set as SoundSet;
    }
    if (isObj(s) && s.volume !== undefined) {
      if (typeof s.volume !== 'number' || !Number.isInteger(s.volume) || s.volume < 0 || s.volume > 100) return bad('alerts.sound.volume: a whole number from 0 to 100');
      out.alerts.sound.volume = s.volume;
    }
    const f = v.alerts.film;
    if (f !== undefined) {
      if (typeof f !== 'string' || !(FILM_MODES as readonly string[]).includes(f)) return bad(`alerts.film: one of ${oneOf(FILM_MODES)}`);
      out.alerts.film = f as FilmMode;
    }
  }
  if (v.desk !== undefined) {
    if (!isObj(v.desk)) return bad('desk: an object');
    if (v.desk.on !== undefined) { if (typeof v.desk.on !== 'boolean') return bad('desk.on: true or false'); out.desk.on = v.desk.on; }
    const n = v.desk.night;
    if (n !== undefined) {
      if (!isObj(n)) return bad('desk.night: an object');
      for (const k of ['from', 'to'] as const) {
        const h = n[k];
        if (h === undefined) continue;
        if (typeof h !== 'number' || !Number.isInteger(h) || h < 0 || h > 23) return bad(`desk.night.${k}: a whole hour from 0 to 23`);
        out.desk.night[k] = h;
      }
    }
  }
  return { layout: out, error: '' };
}
export const THEME_IDS = THEMES.map((t) => t.id);

// parseLayout: a layout file's text.
export function parseLayout(text: string): ReturnType<typeof checkLayout> {
  let v: unknown;
  try { v = JSON.parse(text); } catch { return { layout: null, error: 'This isn’t JSON: check the commas, quotes and brackets' }; }
  return checkLayout(v);
}

// normLayout: what the agent sent, as a layout; anything it can't be is the default (an older agent sends none).
export const normLayout = (v: unknown): Layout => checkLayout(v).layout || defaultLayout();

// exportLayout: the layout as a file to edit: every field written out, with notes on what may go where.
export function exportLayout(l: Layout): string {
  return `${JSON.stringify({
    _about: 'An Orbithread control screen layout. Edit it and import it in Settings, Control screen. Keys that start with _ are notes.',
    _themes: THEME_IDS,
    _colors: `Single colours over the theme, like "#1a2b3c": ${COLOR_KEYS.join(', ')}`,
    _density: oneOf(DENSITIES),
    _blocks: BLOCK_HELP,
    _columns: `1 to ${MAX_COLUMNS} columns, left to right. width is a column's share of the display. Each block goes on the screen once at most.`,
    _portrait: 'A display taller than wide: the blocks top to bottom. Empty: arranged from the columns, agents first.',
    _idle: 'after: seconds without a touch or the pointer until only the clock shows. 0: never.',
    _takeover: `What takes the whole screen. seconds: how long a new notification stays (${MIN_STAY} to ${MAX_STAY}).`,
    _clock: `style: ${oneOf(CLOCK_STYLES)}`,
    _desk: 'on: the clock fills the screen, with the date, the next event, what plays and the agents around it; a tap shows the controls. A display under 800 × 480 shows it either way. night: the hours (0 to 23, from up to to) it dims to a dim red; the same hour twice: never.',
    _alerts: `The light around the edges and the sound, per level (${oneOf(LEVELS)}). edge.size: ${oneOf(EDGE_SIZES)}. sound.set: ${oneOf(SOUND_SETS)}; sound.volume: 0 to 100. film (only urgent makes a sound, dimmer edges): ${oneOf(FILM_MODES)}.`,
    ...l,
  }, null, 2)}\n`;
}

// ---- colours ---------------------------------------------------------------------------------------------------

const rgb = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
// mix: a of the way from x to y (0 is x, 1 is y), "#rrggbb".
export function mix(x: string, y: string, a: number): string {
  const p = rgb(x), q = rgb(y);
  return `#${p.map((c, i) => Math.round(c + (q[i] - c) * a).toString(16).padStart(2, '0')).join('')}`;
}

// themeVars: the CSS custom properties the layout's theme sets on the screen (ControlScreen sets them one by one).
// Nothing for "orbit" without colours of its own: the screen then has the Orbit window's theme. A theme gives all
// six colours; "orbit" with a few of the user's fills the rest from Orbit's dark theme, so they always belong
// together. The shades between them (a raised tile, a hairline, faint text) are mixed from the six.
const ORBIT_DARK: Required<Colors> = { bg: '#09090b', surface: '#131316', text: '#fafafa', muted: '#a1a1aa', accent: '#fafafa', accentText: '#09090b' };
export function themeVars(l: Pick<Layout, 'theme' | 'colors'>): Record<string, string> {
  const t = themeOf(l.theme);
  if (!Object.keys(t.colors).length && !Object.keys(l.colors).length) return {};
  const c = { ...ORBIT_DARK, ...t.colors, ...l.colors };
  return {
    '--bg': c.bg, '--surface': c.surface, '--raised': mix(c.surface, c.text, 0.05), '--raised-hover': mix(c.surface, c.text, 0.09),
    '--line': mix(c.surface, c.text, 0.1), '--text': c.text, '--muted': c.muted, '--faint': mix(c.muted, c.bg, 0.22),
    '--accent': c.accent, '--accent-text': c.accentText,
  };
}

// inkOn: the ink that reads on a colour (an accent picked in Settings): near black on a light one, white on a dark one.
export function inkOn(hex: string): string {
  const [r, g, b] = rgb(hex).map((c) => c / 255).map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.32 ? '#0b0b0d' : '#ffffff';
}

// ---- what shows --------------------------------------------------------------------------------------------------

// A column as the screen draws it: its blocks in order, with the shortcuts and the home's devices (wherever they
// are in it) as one deck where the first of them stands, so their tiles share one grid.
export type Part = { kind: 'block'; block: Exclude<Block, 'shortcuts' | 'home'> } | { kind: 'deck'; groups: ('shortcuts' | 'home')[] };
export function columnParts(c: Column): Part[] {
  const groups = c.blocks.filter((b): b is 'shortcuts' | 'home' => b === 'shortcuts' || b === 'home');
  const out: Part[] = [];
  let placed = false;
  for (const b of c.blocks) {
    if (b === 'shortcuts' || b === 'home') { if (!placed) { out.push({ kind: 'deck', groups }); placed = true; } }
    else out.push({ kind: 'block', block: b });
  }
  return out;
}

// gridColumns: the columns' widths as a CSS grid-template-columns value.
export const gridColumns = (l: Pick<Layout, 'columns'>) => l.columns.map((c) => `minmax(0, ${c.width}fr)`).join(' ');

// resting: only the clock shows — the layout says so (idle.after), nobody touched the screen or moved the pointer
// over it for that long, and nothing has taken the screen over.
export const resting = (after: number, lastTouch: number, now: number, taken: boolean) => after > 0 && !taken && now - lastTouch >= after * 1000;

// PORTRAIT_ORDER: a display taller than wide, arranged automatically: the agents first as full-width rows, then what
// is glanced at or tapped most, the lists last (they give way first when the display is short: lib/controlfit.ts).
export const PORTRAIT_ORDER: Block[] = ['clock', 'agents', 'status', 'media', 'voice', 'shortcuts', 'home', 'volume', 'phones', 'notifications'];
// portraitOrder: the blocks top to bottom in portrait: the layout's own list, else the columns' blocks in PORTRAIT_ORDER.
export function portraitOrder(l: Pick<Layout, 'columns' | 'portrait'>): Block[] {
  if (l.portrait.length) return l.portrait;
  const has = new Set(l.columns.flatMap((c) => c.blocks));
  return PORTRAIT_ORDER.filter((b) => has.has(b));
}
// hasBlock: the block is on the screen in this orientation.
export const hasBlock = (l: Pick<Layout, 'columns' | 'portrait'>, b: Block, portrait: boolean) =>
  (portrait ? portraitOrder(l) : l.columns.flatMap((c) => c.blocks)).includes(b);

// The choices Settings offers for idle.after (the file may hold any number of seconds).
export const IDLE_CHOICES: [number, string][] = [[0, 'Never'], [30, 'After 30 seconds'], [60, 'After a minute'], [300, 'After 5 minutes'], [900, 'After 15 minutes']];

// ---- arranging the blocks (Settings → Control screen) -----------------------------------------------------------

// blockOn: the block shows in landscape (in one of the columns).
export const blockOn = (l: Pick<Layout, 'columns'>, b: Block) => l.columns.some((c) => c.blocks.includes(b));
// tidy: no column left empty (a layout needs at least one block: the caller keeps one).
const tidy = (cols: Column[]) => cols.filter((c) => c.blocks.length);

// toggleBlock: a block shown or hidden. Shown: the agents on top of the first column, anything else at the foot of
// the last one; hidden: out of its column (an empty column goes) and out of the portrait list. The last block on the
// screen can't be hidden (the layout is returned unchanged).
export function toggleBlock(l: Layout, b: Block, on: boolean): Layout {
  if (on === blockOn(l, b)) return l;
  if (on) {
    const cols = l.columns.map((c) => ({ ...c, blocks: [...c.blocks] }));
    if (b === 'agents') cols[0].blocks.unshift(b); else cols[cols.length - 1].blocks.push(b);
    return { ...l, columns: cols, portrait: l.portrait.length ? [...l.portrait, b] : [] };
  }
  const cols = tidy(l.columns.map((c) => ({ ...c, blocks: c.blocks.filter((x) => x !== b) })));
  if (!cols.length) return l;
  return { ...l, columns: cols, portrait: l.portrait.filter((x) => x !== b) };
}

// moveBlock: a block one place up (-1) or down (1) in landscape: within its column, and from a column's top or foot
// into the column before or after it (where there is one). An empty column goes.
export function moveBlock(l: Layout, b: Block, dir: -1 | 1): Layout {
  const ci = l.columns.findIndex((c) => c.blocks.includes(b));
  if (ci < 0) return l;
  const cols = l.columns.map((c) => ({ ...c, blocks: [...c.blocks] }));
  const col = cols[ci].blocks, i = col.indexOf(b), j = i + dir;
  if (j >= 0 && j < col.length) [col[i], col[j]] = [col[j], col[i]];
  else {
    const to = cols[ci + dir];
    if (!to) return l;
    col.splice(i, 1);
    if (dir < 0) to.blocks.push(b); else to.blocks.unshift(b);
  }
  return { ...l, columns: tidy(cols) };
}

// movePortrait: a block one place up or down in the portrait order (the automatic one becomes the layout's own).
export function movePortrait(l: Layout, b: Block, dir: -1 | 1): Layout {
  const list = [...portraitOrder(l)], i = list.indexOf(b), j = i + dir;
  if (i < 0 || j < 0 || j >= list.length) return l;
  [list[i], list[j]] = [list[j], list[i]];
  return { ...l, portrait: list };
}

// windowLook: the look goes with the control screen's window: always on top, black; behind the others, see-through
// (ControlScreen.svelte "ondesk") in the layout's own colours. An agent without the choice: the layout as it is.
export const windowLook = (l: Layout, onTop?: boolean): Layout => (onTop ? { ...l, theme: 'midnight', colors: {} } : l);
