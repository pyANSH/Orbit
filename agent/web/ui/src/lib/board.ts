// SPDX-License-Identifier: GPL-3.0-or-later
import { widget, type Size } from './widgets';

export const widths = [4, 8, 12, 16, 20] as const;
export type Columns = typeof widths[number];
// A column of cards is four cells, and every card is half a column or whole columns wide, so their edges line up.
export const columns = (width: number): Columns => width < 640 ? 4 : width < 1000 ? 8 : width < 1440 ? 12 : width < 1880 ? 16 : 20;
export interface BoardItem { id: string; type: string; style: string; option?: string }
export interface Spot { id: string; x: number; y: number; w: number; h: number }
// auto: nobody has arranged this Hub yet, so it shows what the devices and features here call for (starter).
export interface Board { v: 2; look: string; items: BoardItem[]; spots: Partial<Record<Columns, Spot[]>>; auto?: true }
export const looks = ['hub', 'overview', 'focus', 'console', 'rings'];
const clamp = (x: number, min: number, max: number) => Math.min(max, Math.max(min, Math.round(x)));
export function limits(type: string, cols: Columns) {
  const { min, max } = widget(type).sizes;
  return { minW: Math.min(min[0],cols), maxW: Math.min(max[0],cols), minH: min[1], maxH: max[1] };
}
const grid = (w: number) => w < 4 ? 2 : 4;
/** The width a card may have that is nearest to w: half a column (2) or whole ones. */
export function snapped(w: number, min: number, max: number) {
  const all = [2,4,8,12,16,20].filter(n => n >= min && n <= max);
  return all.reduce((a,b) => Math.abs(b-w) < Math.abs(a-w) ? b : a, all[0] ?? max);
}
function sized(it: BoardItem, cols: Columns, size?: Size): Spot {
  const s = widget(it.type).sizes;
  const [w,h] = size || (cols === 4 ? s.tray || [Math.min(4,s.normal[0]),s.normal[1]] : s.normal);
  const m = limits(it.type, cols);
  return { id: it.id, x: 0, y: 0, w: snapped(w,m.minW,m.maxW), h: clamp(h,m.minH,m.maxH) };
}
const across = (a: Spot, b: Spot) => a.x < b.x+b.w && b.x < a.x+a.w;
export const hit = (a: Spot, b: Spot) => across(a,b) && a.y < b.y+b.h && b.y < a.y+a.h;
const reading = (a: Spot, b: Spot) => a.y-b.y || a.x-b.x;
const copy = (spots: Spot[]) => spots.map(s => ({ ...s }));
export function place(list: Spot[], spot: Spot, cols: Columns) {
  const p = { ...spot, w: Math.min(cols, spot.w) };
  for (p.y = 0; ; p.y++) for (p.x = 0; p.x+p.w <= cols; p.x += grid(p.w)) {
    if (!list.some(d => hit(d,p))) return p;
  }
}

// Place the lead first. Others pack upwards in reading order, then the lead drops any gap beneath its top edge.
export function settle(list: Spot[], id?: string): Spot[] {
  const out = copy(list), lead = out.find(p => p.id === id);
  const done = lead ? [lead] : [];
  for (const p of [...out].sort(reading)) {
    if (p === lead) continue;
    p.y = 0;
    let d;
    while ((d = done.find(q => hit(q,p)))) p.y = d.y + d.h;
    done.push(p);
  }
  if (lead) {
    const top = Math.max(0,...out.filter(p => across(p,lead) && p.y+p.h <= lead.y).map(p => p.y+p.h));
    if (top < lead.y) { lead.y = top; return settle(out); }
  }
  return out;
}

// Cards that are a picture or a page use a taller place well. The others would only show more empty space.
const roomy = new Set(['photos','view','camera','pinned']);
/** Lets the last card of each column reach the bottom of the window. */
export function fill(list: Spot[], items: BoardItem[], cols: Columns, rows: number) {
  const out = copy(list), bottom = Math.max(rows,...out.map(p => p.y+p.h));
  for (const p of out) {
    const type = items.find(it => it.id === p.id)!.type;
    if (!roomy.has(type) || out.some(q => q !== p && across(p,q) && q.y >= p.y+p.h)) continue;
    p.h = Math.min(bottom-p.y,p.h+1,limits(type,cols).maxH);
  }
  return out;
}

const sizes: Record<string,Record<string,Size>> = {
  hub: {},
  overview: { now:[8,1], glance:[4,1], devices:[8,3], ask:[4,2], quick:[4,2], routines:[4,1] },
  focus: { now:[8,2], ask:[4,2], quick:[4,2], devices:[8,2] },
  console: { now:[8,1], glance:[4,1], devices:[8,3], ask:[4,2], quick:[4,1], routines:[4,1] },
  rings: { devices:[8,3], now:[4,1], ask:[4,2], quick:[4,1], routines:[4,1] },
};
const defaults: Record<string,Record<string,string>> = {
  focus: { now:'greeting', quick:'chips', devices:'cards' },
  console: { now:'compact', quick:'chips' },
  rings: { devices:'rings', quick:'chips' },
};
const item = (id: string, type: string, style?: string, option?: string): BoardItem =>
  ({ id, type, style: style && widget(type).styles.includes(style) ? style : widget(type).styles[0], ...(option ? { option } : {}) });
export function layout(look = 'hub'): Board {
  // Hub ids identify a card's place, never the names or ids of somebody's machines.
  const items = look === 'hub' ? [
    item('pc','device','cards','@self'), item('phone','device','cards','@phone'), item('lap','device','cards','@computer'),
    item('play','player'), item('jot','note'), item('qk','quick'), item('clp','clips'), item('pho','photos'), item('acc','acc'),
    item('mtr','meter'), item('hog','hogs'), item('use','usage'), item('met','meeting'), item('cod','coding'), item('rou','routines'), item('all','devices'),
    item('ntf','notif'), item('lts','lights'), item('cam','camera'), item('chk','list'),
  ] : Object.keys(sizes[look]).map(t => item(t,t,defaults[look]?.[t]));
  return { v: 2, look, items, spots: {}, ...(look === 'hub' ? { auto: true as const } : {}) };
}

/** The Hub to show until somebody arranges one: only what has a use here. */
export function starter(b: Board, use: (id: string) => boolean): Board {
  return { v: 2, look: b.look, items: b.items.filter(i => use(i.id)), spots: {} };
}

export function arrange(b: Board, cols: Columns, rows: number, tidy = false): Spot[] {
  if (!tidy && b.spots[cols]) return b.spots[cols]!;
  const out: Spot[] = [];
  for (const it of b.items) {
    out.push(place(out,sized(it,cols,cols !== 4 && !tidy ? sizes[b.look]?.[it.id] : undefined),cols));
  }
  return fill(settle(out),b.items,cols,cols === 4 && !tidy ? 0 : rows);
}

export function move(list: Spot[], id: string, x: number, y: number, cols: Columns) {
  return settle(list.map(p => p.id === id ? {...p,x:clamp(Math.round(x/grid(p.w))*grid(p.w),0,cols-p.w),y:Math.max(0,Math.round(y))} : p),id);
}
export function resize(list: Spot[], it: BoardItem, w: number, h: number, cols: Columns, shift = false) {
  const p = list.find(s => s.id === it.id)!;
  const s = sized(it,cols,[shift ? w : Math.min(w,cols-p.x),h]);
  return settle(list.map(q => q !== p ? q : {...s,x:Math.min(Math.floor(p.x/grid(s.w))*grid(s.w),cols-s.w),y:p.y}),it.id);
}
export function step(list: Spot[], id: string, dx: number, dy: number, cols: Columns) {
  const p = list.find(q => q.id === id)!;
  if (!dy) return move(list,id,p.x+dx*grid(p.w),p.y,cols);
  const near = list.filter(q => across(q,p) && (q.y-p.y)*dy > 0).sort((a,b) => dy*(a.y-b.y))[0];
  if (!near) return list;
  if (dy < 0) return move(list,id,p.x,near.y,cols);
  return settle(list.map(q => ({...q,y:q === near ? p.y : q === p ? p.y+near.h : q.y})), near.id);
}

export function update(b: Board, cols: Columns, spots: Spot[]): Board {
  const { auto: _, ...rest } = b;
  return { ...rest, spots: { ...b.spots,[cols]: spots } };
}
export function tidy(b: Board, cols: Columns, rows: number) {
  const items = [...arrange(b,cols,rows)].sort(reading).map(p => b.items.find(i => i.id === p.id)!);
  return update(b,cols,arrange({...b,items},cols,rows,true));
}
export function add(b: Board, type: string, cols: Columns, rows: number, option?: string, at?: {x:number;y:number}, id?: string) {
  let n = 1;
  while (b.items.some(i => i.id === type+'-'+n)) n++;
  const it = item(id || type+'-'+n,type,undefined,option);
  const next = update(b,cols,arrange(b,cols,rows));
  next.items = [...b.items,it];
  for (const c of widths) {
    const list = next.spots[c];
    if (!list) continue;
    const p = sized(it,c);
    next.spots[c] = c === cols && at ? move([...list,p],it.id,at.x,at.y,c) : [...list,place(list,p,c)];
  }
  return next;
}
export function remove(b: Board, id: string) {
  const { auto: _, ...rest } = b;
  const next: Board = {...rest,items:b.items.filter(i => i.id !== id),spots:{...b.spots}};
  for (const c of widths) if (b.spots[c]) next.spots[c] = settle(b.spots[c]!.filter(p => p.id !== id));
  return next;
}
export interface History { current: Board; past: Board[] }
export const change = (h: History, next: Board): History => ({current:next,past:[...h.past.slice(-39),h.current]});
export const undo = (h: History): History => h.past.length ? {current:h.past.at(-1)!,past:h.past.slice(0,-1)} : h;

const valid = (s: unknown): s is string => typeof s === 'string' && s.length > 0 && s.length <= 256 && !(s in Object.prototype);
const record = (v: unknown): v is Record<string,unknown> => !!v && typeof v === 'object' && !Array.isArray(v);
export function readBoard(raw: unknown): Board {
  if (typeof raw === 'string') { try { raw = JSON.parse(raw); } catch { return layout(); } }
  if (!record(raw) || (raw.v !== 1 && raw.v !== 2) || !Array.isArray(raw.items) || !valid(raw.look) || !looks.includes(raw.look) || raw.auto === true) return layout();
  const items: BoardItem[] = [], spots: Board['spots'] = {};
  for (const i of raw.items) {
    if (!record(i) || !valid(i.id) || !valid(i.type) || !widget(i.type) || items.some(o => o.id === i.id)) continue;
    items.push(item(i.id,i.type,valid(i.style) ? i.style : undefined,valid(i.option) ? i.option : undefined));
  }
  if (!items.length && raw.items.length) return layout();
  // Version 1 had cards of any size. Keep which cards there are and their order; they get this version's sizes. It also
  // put these two on the board by itself, empty.
  if (raw.v === 1) {
    const all = Object.values(record(raw.spots) ? raw.spots : {}).filter(Array.isArray), last: unknown[] = all.at(-1) || [];
    const at = (id: string) => { const p = last.find(p => record(p) && p.id === id) as Spot | undefined; return p ? Number(p.y)*100+Number(p.x) : 1e6; };
    return { v:2, look:raw.look, items:items.filter(i => i.id !== 'ask' && i.id !== 'ntf').sort((a,b) => at(a.id)-at(b.id)), spots:{} };
  }
  const unknown = new Set(raw.items.filter(i => record(i) && valid(i.type) && !widget(i.type) && valid(i.id)).map(i => i.id));
  for (const c of widths) {
    const list = record(raw.spots) && raw.spots[c];
    // Future-only positions do not override a layout. Damaged positions still go through repair.
    if (!Array.isArray(list) || (list.length && list.every(p => record(p) && unknown.has(p.id)))) continue;
    const out: Spot[] = [];
    for (const it of items) {
      const p = list.find(p => record(p) && p.id === it.id);
      const m = limits(it.type,c);
      if (!p || ![p.x,p.y,p.w,p.h].every(Number.isSafeInteger) || p.w !== snapped(p.w,m.minW,m.maxW) || p.x%grid(p.w) ||
        p.h < m.minH || p.h > m.maxH || p.x < 0 || p.x+p.w > c || p.y < 0 || p.y > items.length*8 || out.some(q => hit(q,p))) continue;
      out.push({id:it.id,x:p.x,y:p.y,w:p.w,h:p.h});
    }
    for (const it of items) if (!out.some(p => p.id === it.id)) out.push(place(out,sized(it,c),c));
    spots[c] = out;
  }
  return { v:2, look:raw.look, items, spots };
}

// Preserve widgets this build cannot render, including their per-width positions.
// Never pass their unchecked geometry to the layout engine.
export function forStorage(b: Board, original: unknown) {
  if (!record(original) || original.v !== 2 || !Array.isArray(original.items)) return b;
  const ids = new Set(b.items.map(i => i.id));
  const unknown = original.items.filter(i => record(i) && valid(i.type) && !widget(i.type) && valid(i.id) && !ids.has(i.id));
  if (!unknown.length) return b;
  const keep = new Set(unknown.map(i => i.id));
  const spots: Record<string, unknown[]> = {...b.spots};
  if (record(original.spots)) for (const [cols, list] of Object.entries(original.spots)) {
    if (!Array.isArray(list)) continue;
    const retained = list.filter(p => record(p) && keep.has(p.id));
    if (retained.length) spots[cols] = [...(spots[cols] || []), ...retained];
  }
  return {...b, items:[...b.items,...unknown], spots};
}
