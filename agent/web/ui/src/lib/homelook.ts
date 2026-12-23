// SPDX-License-Identifier: GPL-3.0-or-later
// The Orbit window's first page (Home.svelte) is one page of sections ("blocks"). A look is a named starting
// arrangement with its own way of drawing them; the user can then reorder the sections, switch one off and pick each
// one's style (Customise Home). The idea, the ids and the JSON are the phone's (android HomeLayout.kt, ios
// Core/HomeLayout.swift: {v, look, blocks: [{id, on, style}]}), with the computer's own sections, styles and looks:
// a wide window is not a phone. The accent is not in here: on the computer it is the theme's colour (PROTOCOL 34).
// Reading never fails: unknown sections or styles are dropped, missing ones come back at their place in the look, a
// broken value gives the default. Pure; covered by test/homelook.test.ts. The stored value: lib/homelook.svelte.ts.

export type BlockId = 'header' | 'summary' | 'needs' | 'shortcuts' | 'devices' | 'routines';
export interface BlockDef { id: BlockId; label: string; about: string; styles: readonly string[] }

/** The sections of Home. styles: the ways each can be drawn. */
export const BLOCKS: readonly BlockDef[] = [
  { id: 'header', label: 'Right now', about: 'The one thing that matters now', styles: ['greeting', 'title', 'compact'] },
  { id: 'summary', label: 'At a glance', about: 'Online, lowest battery, what needs you, what is next', styles: ['tiles', 'row'] },
  { id: 'needs', label: 'Needs you', about: 'Shows only when something does', styles: ['cards'] },
  { id: 'shortcuts', label: 'Shortcuts', about: 'Your pinned actions', styles: ['grid', 'chips'] },
  { id: 'devices', label: 'Devices', about: 'This computer, phones, computers and their accessories', styles: ['groups', 'cards', 'table', 'rings', 'line'] },
  { id: 'routines', label: 'Routines', about: 'What ran and what runs next', styles: ['card'] },
];
const DEF = new Map(BLOCKS.map((b) => [b.id, b]));
export const blockDef = (id: BlockId) => DEF.get(id)!;
const isBlock = (v: unknown): v is BlockId => typeof v === 'string' && DEF.has(v as BlockId);

/** The words on a style's chip in Customise. */
export const STYLE_LABEL: Record<string, string> = {
  greeting: 'Large', title: 'Panel', compact: 'One line', tiles: 'Tiles', row: 'Row', cards: 'Cards', grid: 'Tiles', chips: 'Chips',
  groups: 'Groups', table: 'Table', rings: 'Rings', line: 'One line', card: 'Card',
};
export const styleLabel = (s: string) => STYLE_LABEL[s] || s;

export interface BlockSetting { id: BlockId; on: boolean; style: string }
const b = (id: BlockId, style: string, on = true): BlockSetting => ({ id, on, style });

/**
 * A look: the order, switches and styles it starts from (every section listed), and how the page is drawn.
 * surface: filled panels, or flat on the page with hairlines. side: the sections that move into a second column
 * beside the others once the page is at least sideMin px wide (Shortcuts go there too, so the page is filled across, not
 * one full column beside an empty one); stage: that column is the big one (Rings: the map), else it is a rail. span: Right now (with At a glance right after it) runs across both columns.
 */
export interface Look {
  id: string; label: string; about: string; surface: 'filled' | 'flat'; side: readonly BlockId[]; stage: boolean; sideMin: number; span: boolean;
  blocks: readonly BlockSetting[];
}

export const LOOKS: readonly Look[] = [
  {
    id: 'overview', label: 'Overview', about: 'Status, actions, every device', surface: 'filled', side: ['needs', 'shortcuts', 'routines'], stage: false, sideMin: 900, span: true,
    blocks: [b('header', 'title'), b('summary', 'tiles'), b('needs', 'cards'), b('shortcuts', 'grid'), b('devices', 'groups'), b('routines', 'card')],
  },
  {
    id: 'focus', label: 'Focus', about: 'Only what needs you', surface: 'filled', side: [], stage: false, sideMin: 0, span: true,
    blocks: [b('header', 'greeting'), b('needs', 'cards'), b('shortcuts', 'chips'), b('devices', 'line'), b('routines', 'card', false), b('summary', 'row', false)],
  },
  {
    id: 'console', label: 'Console', about: 'Dense lists, exact numbers', surface: 'flat', side: ['needs', 'shortcuts', 'routines'], stage: false, sideMin: 1000, span: true,
    blocks: [b('header', 'compact'), b('summary', 'row'), b('needs', 'cards'), b('devices', 'table'), b('shortcuts', 'chips'), b('routines', 'card')],
  },
  {
    id: 'rings', label: 'Rings', about: 'Your devices around this computer', surface: 'filled', side: ['devices'], stage: true, sideMin: 860, span: false,
    blocks: [b('header', 'title'), b('devices', 'rings'), b('needs', 'cards'), b('shortcuts', 'chips'), b('routines', 'card'), b('summary', 'row', false)],
  },
];
export const lookOf = (id: unknown): Look | undefined => LOOKS.find((l) => l.id === id);
const settingIn = (look: Look, id: BlockId) => look.blocks.find((s) => s.id === id)!;

/** What Home shows and how: the look it started from and the sections in order. */
export interface HomeLayout { look: Look; blocks: BlockSetting[] }

export const VERSION = 1;
export const layoutOf = (look: Look): HomeLayout => ({ look, blocks: look.blocks.map((s) => ({ ...s })) });
export const DEFAULT_LAYOUT: HomeLayout = layoutOf(LOOKS[0]);

export const setting = (l: HomeLayout, id: BlockId): BlockSetting => l.blocks.find((s) => s.id === id) || settingIn(l.look, id);
export const styleOf = (l: HomeLayout, id: BlockId) => setting(l, id).style;
export const isOn = (l: HomeLayout, id: BlockId) => setting(l, id).on;

/** The user changed the order, a switch or a style since picking the look. */
export const customised = (l: HomeLayout) => JSON.stringify(l.blocks) !== JSON.stringify(l.look.blocks);

/** Starts over from next's arrangement. */
export const withLook = (_: HomeLayout, next: Look): HomeLayout => layoutOf(next);
export const reset = (l: HomeLayout): HomeLayout => layoutOf(l.look);

/** Turns a section on or off; Right now always stays. */
export const toggle = (l: HomeLayout, id: BlockId, on: boolean): HomeLayout =>
  (id === 'header' ? l : { ...l, blocks: l.blocks.map((s) => (s.id === id ? { ...s, on } : s)) });

/** Draws a section as style; a style it doesn't have changes nothing. */
export const withStyle = (l: HomeLayout, id: BlockId, style: string): HomeLayout =>
  (!blockDef(id).styles.includes(style) ? l : { ...l, blocks: l.blocks.map((s) => (s.id === id ? { ...s, style } : s)) });

/** Moves the section at index from to index to (dragging); index 0 is Right now's and nothing passes it. */
export function moveTo(l: HomeLayout, from: number, to: number): HomeLayout {
  if (!Number.isInteger(from) || from < 1 || from >= l.blocks.length) return l;
  const target = Math.max(1, Math.min(l.blocks.length - 1, Math.round(to)));
  if (target === from || Number.isNaN(target)) return l;
  const list = [...l.blocks];
  list.splice(target, 0, list.splice(from, 1)[0]);
  return { ...l, blocks: list };
}
/** Moves a section by `by` places (Move up = -1). */
export function move(l: HomeLayout, id: BlockId, by: number): HomeLayout {
  const from = l.blocks.findIndex((s) => s.id === id);
  return from < 0 ? l : moveTo(l, from, from + by);
}

/** The value to store. */
export const toStored = (l: HomeLayout) => ({ v: VERSION, look: l.look.id, blocks: l.blocks.map((s) => ({ id: s.id, on: s.on, style: s.style })) });

/**
 * Home's layout from the stored value (the parsed JSON, or its text). Nothing stored or unreadable: the default
 * (Overview). An unknown look: the default. Never throws.
 */
export function readLayout(v: unknown): HomeLayout {
  let o = v;
  if (typeof o === 'string') { try { o = JSON.parse(o); } catch { return layoutOf(LOOKS[0]); } }
  if (!o || typeof o !== 'object' || Array.isArray(o)) return layoutOf(LOOKS[0]);
  const rec = o as Record<string, unknown>;
  const look = lookOf(rec.look);
  if (!look) return layoutOf(LOOKS[0]);
  const stored: BlockSetting[] = [];
  for (const e of Array.isArray(rec.blocks) ? rec.blocks : []) {
    if (!e || typeof e !== 'object') continue;
    const item = e as Record<string, unknown>;
    if (!isBlock(item.id) || stored.some((s) => s.id === item.id)) continue;
    const from = settingIn(look, item.id);
    stored.push({
      id: item.id,
      on: typeof item.on === 'boolean' ? item.on : from.on,
      style: typeof item.style === 'string' && blockDef(item.id).styles.includes(item.style) ? item.style : from.style,
    });
  }
  return { look, blocks: normalise(stored, look) };
}

/**
 * Puts stored in shape: Right now first and on, every section once, a missing one right after the section it
 * follows in the look (or after Right now) with the look's switch and style.
 */
export function normalise(stored: BlockSetting[], look: Look): BlockSetting[] {
  const head = stored.find((s) => s.id === 'header');
  const list: BlockSetting[] = [head ? { ...head, on: true } : { ...settingIn(look, 'header') }, ...stored.filter((s) => s.id !== 'header')];
  look.blocks.forEach((s, i) => {
    if (list.some((x) => x.id === s.id)) return;
    const before = look.blocks.slice(0, i).reverse().find((p) => list.some((x) => x.id === p.id));
    const at = before ? list.findIndex((x) => x.id === before.id) + 1 : 1;
    list.splice(Math.max(1, Math.min(list.length, at)), 0, { ...s });
  });
  return list;
}

/**
 * Where the sections go on a page `width` px wide. top: Right now, with At a glance beside it when that comes right
 * after it as tiles (the look's `span`). main / side: the two columns; side is empty on a narrow page, in a look
 * without one, or when none of its sections has anything to show. A section that is off, or has nothing to show
 * (`has[id] === false`: no routines yet, nothing needs you), is left out.
 */
export interface Arranged { top: BlockId[]; main: BlockId[]; side: BlockId[]; stage: boolean }
export function arrange(l: HomeLayout, width: number, has: Partial<Record<BlockId, boolean>> = {}): Arranged {
  const shown = l.blocks.filter((s) => (s.on || s.id === 'header') && has[s.id] !== false).map((s) => s.id);
  const rest = shown.filter((id) => id !== 'header');
  const top: BlockId[] = [], look = l.look;
  const twoCols = look.side.length > 0 && width >= look.sideMin;
  // in a look whose Right now sits in the first column (Rings), it only spans while there is one column
  if (look.span || !twoCols) {
    top.push('header');
    if (rest[0] === 'summary' && styleOf(l, 'summary') === 'tiles' && styleOf(l, 'header') !== 'compact') top.push(rest.shift()!);
  }
  const body = top.length ? rest : shown;
  const side = twoCols ? body.filter((id) => look.side.includes(id)) : [];
  const main = side.length ? body.filter((id) => !look.side.includes(id)) : body;
  // a side column needs a first column to stand beside
  if (side.length && !main.length) return { top, main: side, side: [], stage: false };
  return { top, main, side, stage: side.length > 0 && look.stage };
}
