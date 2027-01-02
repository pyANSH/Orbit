// SPDX-License-Identifier: GPL-3.0-or-later
// Orbit Notes: Obsidian Bases (docs/NOTES.md 9). A .base file (YAML) is a saved query over the vault's notes with
// views (table, board, calendar, cards). The agent reads and writes the file and answers queries; this file has the
// API, its types and the pure helpers the base views use: filter chips <-> filter strings, groups, the month grid,
// card pictures.
import { api, enc, post } from './api';
import { isImagePath, relPath } from './markdown';
import type { Note } from './notes.svelte';

export type ViewType = 'table' | 'board' | 'calendar' | 'cards';
export const VIEW_TYPES: { id: ViewType; label: string; icon: string }[] = [
  { id: 'table', label: 'Table', icon: 'list' }, { id: 'board', label: 'Board', icon: 'dashboard' },
  { id: 'calendar', label: 'Calendar', icon: 'calendar' }, { id: 'cards', label: 'Cards', icon: 'grid' },
];
// viewKind: how a view's type is shown: Obsidian's kanban is the board here (the file keeps its own word).
export const viewKind = (type: string): string => (type === 'kanban' ? 'board' : type);
export interface SortRule { property: string; direction?: 'ASC' | 'DESC' | string }
// A view as the file has it. Unknown keys (Obsidian-only settings) are kept as they are.
export interface BaseViewDef {
  type: string; name: string; limit?: number; filters?: unknown; order?: string[]; sort?: SortRule[];
  groupBy?: { property: string; direction?: string }; groupOrder?: (string | null)[]; image?: string; date?: string; [k: string]: unknown;
}
export interface Base { filters?: unknown; formulas?: Record<string, string>; properties?: Record<string, { displayName?: string; [k: string]: unknown }>; views?: BaseViewDef[]; [k: string]: unknown }
export interface BaseFile { path: string; name: string; hash: string; base: Base }
export interface BaseInfo { path: string; name: string; views: { name: string; type: string }[] }
export type ColType = 'text' | 'number' | 'date' | 'checkbox' | 'select' | 'multi' | 'url';
export interface Column { id: string; name: string; type: ColType | string; options?: string[]; editable?: boolean }
export interface BaseRow { path: string; title: string; props: Record<string, unknown>; values: Record<string, unknown>; mtime: number; hash: string }
export interface BaseResult {
  view: { name: string; type: string; index: number }; views: { name: string; type: string }[]; columns: Column[];
  groupBy?: string; groups?: { key: string; rows: number[] }[]; rows: BaseRow[]; total: number; errors?: { expr: string; error: string }[];
}
export interface BaseQuery { path?: string; base?: string | Base; view?: string | number; text?: string; limit?: number; from?: string }

const q = (p: string) => `?path=${enc(p)}`;
export const bases = {
  list: async () => (await api<{ bases: BaseInfo[] }>('/api/vault/bases')).bases || [],
  get: (p: string) => api<BaseFile>(`/api/vault/base${q(p)}`),
  put: (p: string, base: Base, ifHash = '') => api<BaseFile>(`/api/vault/base${q(p)}`, { method: 'PUT', body: { base, ifHash } }),
  query: (o: BaseQuery) => post<BaseResult>('/api/vault/base/query', o),
  addRow: (o: { path: string; view?: string | number; title: string; props?: Record<string, unknown>; folder?: string }) => post<Note>('/api/vault/base/row', o),
  fromDb: (folder: string) => post<{ path: string }>(`/api/vault/base/from-db${q(folder)}`),
};

export const isBasePath = (p: string) => /\.base$/i.test(p);

// propKey: a property id → the front matter key behind it ("note.status" and "status" → "status"); null for file.*
// and formula.* (computed, never written).
export function propKey(id: string): string | null {
  if (/^(file|formula|this)\./.test(id)) return null;
  return id.startsWith('note.') ? id.slice(5) : id;
}

// propLabel: how a property id is named in the UI: its displayName, else the id without "note.".
export function propLabel(id: string, base?: Base | null, cols?: Column[]): string {
  const d = base?.properties?.[id]?.displayName ?? (propKey(id) ? base?.properties?.[propKey(id)!]?.displayName : undefined);
  if (typeof d === 'string' && d) return d;
  const c = cols?.find((x) => x.id === id);
  if (c?.name) return c.name;
  return id.startsWith('note.') ? id.slice(5) : id === 'file.name' ? 'Name' : id;
}

// ---- filter chips: simple `prop op value` conditions ------------------------------------------------------------

export type Op = '==' | '!=' | '>' | '>=' | '<' | '<=' | 'contains';
export const OPS: { id: Op; label: string }[] = [
  { id: '==', label: 'is' }, { id: '!=', label: 'is not' }, { id: 'contains', label: 'contains' },
  { id: '>', label: '>' }, { id: '>=', label: '≥' }, { id: '<', label: '<' }, { id: '<=', label: '≤' },
];
export type Lit = string | number | boolean | null;
export interface Cond { prop: string; op: Op; value: Lit }
// A chip: one item of the view's filter list. cond = it is a simple condition (editable); else raw shows read-only.
export interface Chip { item: unknown; text: string; cond?: Cond }

const ID = String.raw`[A-Za-z_\p{L}][\w\p{L}\p{N}-]*(?:\.[A-Za-z_\p{L}][\w\p{L}\p{N}-]*)*`;
const LIT = String.raw`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|-?\d+(?:\.\d+)?|true|false|null`;
const CMP = new RegExp(String.raw`^\s*(${ID})\s*(==|!=|>=|<=|>|<)\s*(${LIT})\s*$`, 'u');
const CONTAINS = new RegExp(String.raw`^\s*(${ID})\.contains\(\s*(${LIT})\s*\)\s*$`, 'u');

// parseLit: a literal of the expression language → its value (undefined: not a literal).
export function parseLit(s: string): Lit | undefined {
  const t = s.trim();
  if (t === 'true') return true;
  if (t === 'false') return false;
  if (t === 'null') return null;
  if (/^-?\d+(?:\.\d+)?$/.test(t)) return Number(t);
  if (/^"(?:[^"\\]|\\.)*"$/.test(t)) { try { return JSON.parse(t); } catch { return undefined; } }
  if (/^'(?:[^'\\]|\\.)*'$/.test(t)) return t.slice(1, -1).replace(/\\(.)/g, '$1');
  return undefined;
}
export const litText = (v: Lit): string => (typeof v === 'string' ? JSON.stringify(v) : String(v));

// parseCond: a filter string → a simple condition, or null when it is anything else.
export function parseCond(s: string): Cond | null {
  let m = CMP.exec(s);
  if (m) { const v = parseLit(m[3]); return v === undefined ? null : { prop: m[1], op: m[2] as Op, value: v }; }
  m = CONTAINS.exec(s);
  if (m) { const v = parseLit(m[2]); return v === undefined ? null : { prop: m[1], op: 'contains', value: v }; }
  return null;
}
// condText: a simple condition → its filter string (what parseCond reads back).
export function condText(c: Cond): string {
  return c.op === 'contains' ? `${c.prop}.contains(${litText(c.value)})` : `${c.prop} ${c.op} ${litText(c.value)}`;
}

// filterText: any filter (string, {and}, {or}, {not}) as one line of text, for read-only chips.
export function filterText(f: unknown): string {
  if (typeof f === 'string') return f.trim();
  if (Array.isArray(f)) return f.map(filterText).join(' && ');
  if (f && typeof f === 'object') {
    const o = f as Record<string, unknown>;
    const list = (k: string) => (Array.isArray(o[k]) ? (o[k] as unknown[]) : o[k] !== undefined ? [o[k]] : []);
    if ('and' in o) return list('and').map((x) => wrap(filterText(x), x)).join(' && ');
    if ('or' in o) return list('or').map((x) => wrap(filterText(x), x)).join(' || ');
    if ('not' in o) { const l = list('not'); return `!(${l.map(filterText).join(' && ')})`; }
    return JSON.stringify(f);
  }
  return f === undefined || f === null ? '' : String(f);
}
const wrap = (t: string, x: unknown) => (x && typeof x === 'object' && Object.keys(x as object).length ? `(${t})` : t);

// filterChips: a view's filters → its chips, and whether chips can be added and removed (a string, or an {and}
// list; an {or} / {not} at the top is shown whole, read-only).
export function filterChips(f: unknown): { chips: Chip[]; editable: boolean } {
  if (f === undefined || f === null || f === '') return { chips: [], editable: true };
  const chip = (item: unknown): Chip => { const text = filterText(item); const cond = typeof item === 'string' ? parseCond(item) : null; return cond ? { item, text, cond } : { item, text }; };
  if (typeof f === 'string') return { chips: [chip(f)], editable: true };
  if (typeof f === 'object' && !Array.isArray(f)) {
    const o = f as Record<string, unknown>;
    if (Object.keys(o).length === 1 && 'and' in o) {
      const l = Array.isArray(o.and) ? o.and : [o.and];
      return { chips: l.map(chip), editable: true };
    }
  }
  return { chips: [{ item: f, text: filterText(f) }], editable: false };
}

// buildFilters: the chips' items back into a view's filters (none: undefined, the key is removed). The items
// that weren't simple conditions are kept as they were.
export function buildFilters(items: unknown[]): unknown {
  const l = items.filter((x) => x !== undefined && x !== null && x !== '');
  return l.length ? { and: l } : undefined;
}

// ---- groups (board columns, table group headers) ----------------------------------------------------------------

// groupKey: a value → the key of its group ("" = no value; lists by their text).
export function groupKey(v: unknown): string {
  if (v === null || v === undefined || v === '') return '';
  if (Array.isArray(v)) return v.map((x) => groupKey(x)).filter(Boolean).join(', ');
  if (typeof v === 'object') return JSON.stringify(v);
  return String(v);
}

export interface Group<R> { key: string; rows: R[] }
// groupRows: rows into groups by the value of a property. order: keys that come first in this order (the server's
// groups, then a select field's options, so empty columns show); others follow sorted; "" (no value) last. With
// keepEmpty false, groups with no rows are left out.
export function groupRows<R>(rows: R[], value: (r: R) => unknown, order: string[] = [], keepEmpty = true, desc = false): Group<R>[] {
  const m = new Map<string, R[]>();
  for (const k of order) if (!m.has(k)) m.set(k, []);
  const extra: string[] = [];
  for (const r of rows) {
    const k = groupKey(value(r));
    if (!m.has(k)) { m.set(k, []); extra.push(k); }
    m.get(k)!.push(r);
  }
  extra.sort((a, b) => a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' }));
  if (desc) extra.reverse();
  const keys = [...new Set([...order.filter((k) => k !== ''), ...extra.filter((k) => k !== '')])];
  if (m.has('')) keys.push('');
  return keys.map((key) => ({ key, rows: m.get(key) || [] })).filter((g) => keepEmpty || g.rows.length);
}

// valueForKey: the value to store so a row lands in a group (board drop, a new card in a column).
export function valueForKey(key: string, type: string | undefined): unknown {
  if (key === '') return null;
  if (type === 'number') { const n = Number(key); return Number.isFinite(n) ? n : key; }
  if (type === 'checkbox') return key === 'true';
  if (type === 'multi') return key.split(',').map((x) => x.trim()).filter(Boolean);
  return key;
}

// ---- calendar ----------------------------------------------------------------------------------------------------

const pad = (n: number) => String(n).padStart(2, '0');
export const isoDay = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

export interface Day { date: string; day: number; inMonth: boolean; today: boolean; weekend: boolean }
// monthGrid: the weeks a month calendar shows (whole weeks, from weekStart: 0 Sunday, 1 Monday), month 0-11.
export function monthGrid(year: number, month: number, weekStart = 1, today = new Date()): Day[][] {
  const first = new Date(year, month, 1);
  const lead = (first.getDay() - weekStart + 7) % 7;
  const days = new Date(year, month + 1, 0).getDate();
  const weeks = Math.ceil((lead + days) / 7);
  const t = isoDay(today);
  const out: Day[][] = [];
  for (let w = 0; w < weeks; w++) {
    const row: Day[] = [];
    for (let i = 0; i < 7; i++) {
      const d = new Date(year, month, 1 - lead + w * 7 + i);
      row.push({ date: isoDay(d), day: d.getDate(), inMonth: d.getMonth() === month, today: isoDay(d) === t, weekend: d.getDay() === 0 || d.getDay() === 6 });
    }
    out.push(row);
  }
  return out;
}

// dayOf: a date value's day ("2026-12-03", "2026-12-03T09:30" → "2026-12-03"); null when it isn't a date.
export function dayOf(v: unknown): string | null {
  const s = Array.isArray(v) ? v[0] : v;
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(typeof s === 'string' ? s.trim() : '');
  return m ? `${m[1]}-${m[2]}-${m[3]}` : null;
}
// moveDay: a date value moved to another day, its time kept ("2026-12-03T09:30" to "2026-12-05" → "2026-12-05T09:30").
export function moveDay(v: unknown, day: string): string {
  const s = typeof v === 'string' ? v.trim() : '';
  return /^\d{4}-\d{2}-\d{2}/.test(s) ? day + s.slice(10) : day;
}
// addDays: an ISO day plus n days.
export function addDays(day: string, n: number): string {
  const [y, m, d] = day.split('-').map(Number);
  return isoDay(new Date(y, m - 1, d + n));
}

// ---- cards -------------------------------------------------------------------------------------------------------

// cardImage: a card's picture from its image property, found as a note's pictures are: [[name.png]], ![[…]],
// ![](path) or a plain path; a path starting with ./ or ../ (or a bare name) next to the note, else from the vault
// root. Web pictures are never loaded (null), nor anything that isn't a picture.
export function cardImage(v: unknown, notePath: string): string | null {
  let s = Array.isArray(v) ? v[0] : v;
  if (typeof s !== 'string') return null;
  s = s.trim();
  const wl = /^!?\[\[([^\]|#]+)(?:[#|][^\]]*)?\]\]$/.exec(s), md = /^!?\[[^\]]*\]\(\s*<?([^)>]+?)>?\s*\)$/.exec(s);
  let t = (wl?.[1] ?? md?.[1] ?? s).trim();
  if (!t || /^[a-z][\w+.-]*:/i.test(t)) return null;
  try { t = decodeURIComponent(t); } catch { /* as written */ }
  const dir = notePath.includes('/') ? notePath.slice(0, notePath.lastIndexOf('/')) : '';
  const p = /^\.\.?\//.test(t) || !t.includes('/') ? relPath(dir, t) : relPath('', t);
  return p && isImagePath(p) ? p : null;
}

// valueOf: a row's value for a property id (the server's values first, then the front matter).
export function valueOf(r: Pick<BaseRow, 'values' | 'props'>, id: string): unknown {
  if (r.values && id in r.values) return r.values[id];
  const k = propKey(id);
  return k ? r.props?.[k] : undefined;
}

// withValue: a row with a property changed (front matter and the values that show it).
export function withValue<R extends Pick<BaseRow, 'values' | 'props'>>(r: R, key: string, v: unknown): R {
  const values = { ...r.values };
  for (const id of [key, `note.${key}`]) if (id in values || id === key) values[id] = v ?? null;
  return { ...r, props: { ...r.props, [key]: v ?? undefined }, values };
}
