// SPDX-License-Identifier: GPL-3.0-or-later
// A folder of notes read as one book (docs/NOTES.md 10): which notes are its chapters and in what order, which book a
// note belongs to, and where a bookmark or highlight is in a chapter's text. Pure.
import { baseName, labelOf, parentOf, stem, type Entry } from './notes.svelte';

export interface BookInfo { path: string; title: string; description?: string; order?: string[]; chapters: number; marks: number }
export interface Chapter { path: string; title: string; ver: string; units: string[]; size: number } // units: the folders around it, inside the book
export type MarkKind = 'bookmark' | 'highlight';
export interface Mark { id: string; path: string; kind: MarkKind; at: number; len?: number; quote?: string; color?: string; note?: string; made?: number }
export type NewMark = Omit<Mark, 'id'> & { id?: string };
export const COLORS = ['yellow', 'green', 'blue', 'pink'] as const;
export const MAX_QUOTE = 4000; // characters the server keeps (vault/book.go)

const low = (s: string) => s.toLowerCase();
const inside = (p: string, dir: string) => low(p).startsWith(`${low(dir)}/`);
// "01 — Unit", "01.3a — Chapter", "Chapter 2", but not a day ("14-11 …") or a year
const NUMBERED = /^(?:(?:unit|chapter|part|section|lesson|module|week|day|book|act)\s+)?\d{1,3}(?:\.\d+)*[a-z]?(?![\w-])/i;
export const numbered = (name: string) => NUMBERED.test(name);
const FRONT = /^(readme|index|start( here)?|overview|about|intro(duction)?|preface|foreword|contents|table of contents)$/i;

// chaptersOf: the book's notes in reading order: by number and name at each level, a folder where its name falls.
// First come what `order` names, a note called like its folder and front matter (README, Introduction…).
export function chaptersOf(entries: Entry[], root: string, order: string[] = []): Chapter[] {
  interface Dir { name: string; path: string; dirs: Map<string, Dir>; notes: Entry[] }
  const top: Dir = { name: baseName(root), path: root, dirs: new Map(), notes: [] };
  const dbs = entries.filter((e) => baseName(e.path) === '_database.json' && inside(e.path, root)).map((e) => parentOf(e.path)).filter((d) => low(d) !== low(root));
  for (const e of entries) {
    if (e.kind !== 'note' || e.checklist || !inside(e.path, root) || /\(conflict \d{4}-/.test(baseName(e.path)) || dbs.some((d) => inside(e.path, d))) continue;
    let d = top;
    for (const part of e.path.slice(root.length + 1).split('/').slice(0, -1)) {
      let n = d.dirs.get(low(part));
      if (!n) d.dirs.set(low(part), n = { name: part, path: `${d.path}/${part}`, dirs: new Map(), notes: [] });
      d = n;
    }
    d.notes.push(e);
  }
  const place = new Map(order.map((p, i) => [low(`${root}/${p}`), i]));
  const out: Chapter[] = [];
  const walk = (d: Dir, units: string[]) => {
    const kids = [
      ...d.notes.map((e) => { const name = stem(baseName(e.path)); return { path: e.path, name, e: e as Entry | null, dir: null as Dir | null, rank: low(name) === low(d.name) ? 0 : FRONT.test(name) ? 1 : 2 }; }),
      ...[...d.dirs.values()].map((x) => ({ path: x.path, name: x.name, e: null as Entry | null, dir: x as Dir | null, rank: 2 })),
    ];
    const first = (p: string) => place.get(low(p)) ?? Infinity;
    kids.sort((a, b) => {
      const i = first(a.path), j = first(b.path);
      return (i === j ? 0 : i - j) || a.rank - b.rank || a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' }) || (a.e ? -1 : 1);
    });
    for (const k of kids) {
      if (k.e) out.push({ path: k.e.path, title: labelOf(k.e), ver: `${k.e.mtime}|${k.e.size}`, units, size: k.e.size || 0 });
      else walk(k.dir!, [...units, k.name]);
    }
  };
  walk(top, []);
  return out;
}

// bookFinder: which book a note is a chapter of: the outermost folder made one, else, for a numbered chapter among
// others, the outermost folder that numbering leads up to. null = read it on its own.
export function bookFinder(entries: Entry[], books: Pick<BookInfo, 'path'>[]): (path: string) => string | null {
  const count = new Map<string, number>(); // the numbered notes and folders in each folder
  for (const e of entries) if (e.kind !== 'file' && numbered(baseName(e.path))) { const d = low(parentOf(e.path)); count.set(d, (count.get(d) || 0) + 1); }
  return (path) => {
    const made = books.filter((b) => inside(path, b.path)).sort((a, b) => a.path.length - b.path.length)[0];
    if (made) return made.path;
    let at = stem(baseName(path)), dir = parentOf(path), root: string | null = null;
    while (dir && numbered(at)) {
      if (root || (count.get(low(dir)) || 0) > 1) root = dir;
      at = baseName(dir);
      dir = parentOf(dir);
    }
    return root;
  };
}
export const bookOf = (path: string, entries: Entry[], books: Pick<BookInfo, 'path'>[]) => bookFinder(entries, books)(path);

// shelfOf: the books to list: those made, and folders whose numbered notes and folders make them one by themselves.
export function shelfOf(entries: Entry[], books: BookInfo[]): { path: string; title: string; chapters: number }[] {
  const find = bookFinder(entries, books), dbs = new Set(entries.filter((e) => baseName(e.path) === '_database.json').map((e) => low(parentOf(e.path))));
  const n = new Map<string, number>();
  for (const e of entries) if (e.kind === 'note' && !dbs.has(low(parentOf(e.path)))) { const r = find(e.path); if (r) n.set(r, (n.get(r) || 0) + 1); }
  for (const b of books) n.delete(b.path);
  return [...books.map((b) => ({ path: b.path, title: b.title, chapters: b.chapters })), ...[...n].filter(([, c]) => c > 2).map(([p, c]) => ({ path: p, title: baseName(p), chapters: c }))]
    .sort((a, b) => a.title.localeCompare(b.title, undefined, { numeric: true, sensitivity: 'base' }));
}

// shareRead: how much of the book lies before a point `share` into chapter i, by the length of its text.
export function shareRead(chapters: Pick<Chapter, 'size'>[], i: number, share: number): number {
  const w = (c: Pick<Chapter, 'size'>) => c.size + 400; // a short chapter is a page too
  let all = 0, read = 0;
  chapters.forEach((c, k) => { all += w(c); if (k < i) read += w(c); else if (k === i) read += w(c) * share; });
  return all ? Math.min(1, read / all) : 0;
}

// findMark: where a mark is in the chapter's text now: its old place if the words are still there, else the nearest
// place that has them. null = they were edited away.
export function findMark(text: string, m: Pick<Mark, 'at' | 'len' | 'quote'>): { at: number; end: number } | null {
  const q = m.quote || '', len = Math.max(m.len || 0, q.length);
  if (!q) return m.at <= text.length ? { at: m.at, end: m.at } : null;
  if (text.startsWith(q, m.at)) return { at: m.at, end: Math.min(text.length, m.at + len) };
  let best = -1;
  for (let i = text.indexOf(q); i >= 0; i = text.indexOf(q, i + 1)) {
    if (best >= 0 && Math.abs(i - m.at) >= Math.abs(best - m.at)) break;
    best = i;
  }
  return best < 0 ? null : { at: best, end: Math.min(text.length, best + len) };
}

// sortMarks: in reading order.
export function sortMarks<T extends Pick<Mark, 'path' | 'at'>>(marks: T[], chapters: Pick<Chapter, 'path'>[]): T[] {
  const n = new Map(chapters.map((c, i) => [low(c.path), i]));
  return marks.filter((m) => n.has(low(m.path))).sort((a, b) => n.get(low(a.path))! - n.get(low(b.path))! || a.at - b.at);
}

const KEY = 'orbit.notes.bookat', KEEP = 50;
function readAt(): [string, string][] {
  try { const v = JSON.parse(localStorage.getItem(KEY) || '[]'); return Array.isArray(v) ? v.filter((x) => Array.isArray(x) && typeof x[0] === 'string' && typeof x[1] === 'string') : []; } catch { return []; }
}
// the chapter a book was left at (the place in it: lib/book.ts), this browser only
export const loadChapter = (root: string) => readAt().find((x) => x[0] === root)?.[1] || '';
export function saveChapter(root: string, chapter: string) {
  try { localStorage.setItem(KEY, JSON.stringify([...readAt().filter((x) => x[0] !== root), [root, chapter]].slice(-KEEP))); } catch { /* private mode */ }
}
