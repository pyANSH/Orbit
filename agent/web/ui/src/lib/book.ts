// SPDX-License-Identifier: GPL-3.0-or-later
// The arithmetic of a note read as a book (notes/NoteBook.svelte): how big its pages are, which pages lie open
// together, and the place kept per note. A place is a block of the text and how far into it, not a page number: pages
// change with the window's size. Pure, except load/savePlace (localStorage, this browser only).
export interface Size { two: boolean; w: number; h: number; px: number; py: number } // one page, and its margins
export interface Span { from: number; to: number; y: number } // a block: its first and last page, where it starts on the first
export interface Place { b: number; f: number } // block, and the share of it before the page (0 to 1)

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

// bookSize: the pages that fit a stage: two side by side when there is room for both, else one.
export function bookSize(sw: number, sh: number): Size {
  const two = sw >= 860 && sw > sh * 0.95, small = sw < 560;
  const h = Math.floor(clamp(sh - (small ? 16 : 40), 240, 940));
  const w = Math.floor(two ? Math.min((sw - 112) / 2, h * 0.78) : Math.min(sw - (small ? 16 : 96), Math.max(h * 0.8, 340)));
  return { two, w, h, px: small ? 24 : Math.round(clamp(w * 0.1, 28, 60)), py: small ? 26 : Math.round(clamp(h * 0.065, 28, 54)) };
}

// spreadOf: the left page of the two that show page p (pages are counted from 0).
export const spreadOf = (p: number, two: boolean) => (two ? p - (p % 2) : p);
export const lastSpread = (pages: number, two: boolean) => spreadOf(Math.max(0, pages - 1), two);
// turnTo: where a turn of n (1 next, -1 back) goes, kept inside the book.
export const turnTo = (cur: number, n: number, pages: number, two: boolean) => clamp(cur + n * (two ? 2 : 1), 0, lastSpread(pages, two));

// pageRange: the blocks with something on page p: [first, last], or null for an empty page. Blocks are in order.
export function pageRange(spans: Span[], p: number): [number, number] | null {
  let lo = 0, hi = spans.length; // the first block that ends on p or later
  while (lo < hi) { const m = (lo + hi) >> 1; if (spans[m].to < p) lo = m + 1; else hi = m; }
  let last = lo - 1;
  while (last + 1 < spans.length && spans[last + 1].from <= p) last++;
  return last >= lo ? [lo, last] : null;
}

export function placeAt(spans: Span[], p: number): Place {
  const r = pageRange(spans, p);
  if (!r) return { b: 0, f: 0 };
  let b = r[0];
  if (spans[b].from < p && b < r[1] && spans[b].to === p) b++; // the block that starts here, not the last lines of the one before
  const s = spans[b];
  return { b, f: s.from >= p ? 0 : (p - s.from) / (s.to - s.from + 1) };
}
export function pageOf(spans: Span[], at: Place | null): number {
  const s = at && spans[clamp(at.b, 0, spans.length - 1)];
  return s ? s.from + Math.round(at.f * (s.to - s.from + 1)) : 0;
}

// pagesText: "Pages 3–4 of 20", "Page 3 of 20".
export function pagesText(cur: number, pages: number, two: boolean): string {
  const b = Math.min(cur + 2, pages);
  return two && b > cur + 1 ? `Pages ${cur + 1}–${b} of ${pages}` : `Page ${cur + 1} of ${pages}`;
}

const KEY = 'orbit.notes.book', KEEP = 200;
type Places = [string, number, number][]; // path, block, share: the last read at the end
export function readPlaces(raw: string | null): Places {
  try {
    const v = JSON.parse(raw || '[]');
    return Array.isArray(v) ? v.filter((x) => Array.isArray(x) && typeof x[0] === 'string' && Number.isInteger(x[1]) && x[1] >= 0 && x[2] >= 0 && x[2] <= 1) : [];
  } catch { return []; }
}
export function withPlace(all: Places, path: string, at: Place): Places {
  const rest = all.filter((x) => x[0] !== path);
  if (at.b || at.f) rest.push([path, at.b, Math.round(at.f * 1000) / 1000]);
  return rest.slice(-KEEP);
}
export function loadPlace(path: string): Place | null {
  try { const x = readPlaces(localStorage.getItem(KEY)).find((p) => p[0] === path); return x ? { b: x[1], f: x[2] } : null; } catch { return null; }
}
export function savePlace(path: string, at: Place) {
  try { localStorage.setItem(KEY, JSON.stringify(withPlace(readPlaces(localStorage.getItem(KEY)), path, at))); } catch { /* private mode */ }
}
