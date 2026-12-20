// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, test } from 'vitest';
import { bookSize, lastSpread, pageOf, pageRange, pagesText, placeAt, readPlaces, spreadOf, turnTo, withPlace, type Span } from '../src/lib/book';
import { absPath } from '../src/lib/notes.svelte';

const spans: Span[] = [{ from: 0, to: 0, y: 0 }, { from: 0, to: 3, y: 200 }, { from: 3, to: 3, y: 90 }, { from: 4, to: 4, y: 0 }];

describe('a note as a book', () => {
  test('two pages in a wide window, one in a narrow or tall one, and they fit', () => {
    expect([[1100, 800], [1600, 900], [420, 800], [900, 1200]].map(([w, h]) => bookSize(w, h).two)).toEqual([true, true, false, false]);
    for (const [w, h] of [[1100, 800], [420, 700], [320, 480], [3000, 1600], [900, 1200]]) {
      const s = bookSize(w, h);
      expect(s.w * (s.two ? 2 : 1), `${w}x${h}`).toBeLessThanOrEqual(w);
      expect(s.h).toBeLessThanOrEqual(h);
    }
  });
  test('turns by a spread and stays inside the book', () => {
    expect([spreadOf(5, true), spreadOf(5, false), lastSpread(5, true), lastSpread(0, true)]).toEqual([4, 5, 4, 0]);
    expect([turnTo(0, -1, 5, true), turnTo(2, 1, 5, true), turnTo(4, 1, 5, true), turnTo(3, 1, 5, false)]).toEqual([0, 4, 4, 4]);
  });
  test('finds the blocks of a page', () => {
    expect([0, 1, 2, 3, 4, 5].map((p) => pageRange(spans, p))).toEqual([[0, 1], [1, 1], [1, 1], [1, 2], [3, 3], null]);
    expect(pageRange([], 0)).toBeNull();
  });
  test('a place comes back to its page, also in a book of other pages', () => {
    for (const p of [0, 1, 2, 4]) expect(pageOf(spans, placeAt(spans, p)), `page ${p}`).toBe(p);
    const wide: Span[] = [{ from: 0, to: 0, y: 0 }, { from: 0, to: 7, y: 0 }, { from: 7, to: 8, y: 0 }, { from: 9, to: 9, y: 0 }];
    expect(pageOf(wide, placeAt(spans, 2))).toBe(4); // halfway through the long block, as before
    expect(pageOf(spans, null)).toBe(0);
    expect(pageOf([], { b: 3, f: 0 })).toBe(0);
  });
  test('says where it is', () => {
    expect([pagesText(0, 5, true), pagesText(4, 5, true), pagesText(2, 5, false)]).toEqual(['Pages 1–2 of 5', 'Page 5 of 5', 'Page 3 of 5']);
  });
  test('keeps places per note, the first page needs none, and junk is dropped', () => {
    let all = withPlace([], 'a.md', { b: 2, f: 0.5 });
    all = withPlace(all, 'b.md', { b: 1, f: 0 });
    expect(withPlace(all, 'a.md', { b: 0, f: 0 })).toEqual([['b.md', 1, 0]]);
    expect(readPlaces(JSON.stringify([...all, ['c', -1, 0], 4, ['d', 1]]))).toEqual(all);
    expect(readPlaces('{')).toEqual([]);
  });
});

test('a note’s path in its folder, the way that system writes it', () => {
  expect(absPath('C:\\Users\\a\\Notes\\', 'Inbox/b.md')).toBe('C:\\Users\\a\\Notes\\Inbox\\b.md');
  expect(absPath('\\\\nas\\notes', 'a/b.md')).toBe('\\\\nas\\notes\\a\\b.md');
  expect(absPath('/home/a/Notes', 'Inbox/b.md')).toBe('/home/a/Notes/Inbox/b.md');
});
