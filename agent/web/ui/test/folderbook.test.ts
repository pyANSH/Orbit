// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, test } from 'vitest';
import { bookOf, chaptersOf, findMark, numbered, shareRead, shelfOf, sortMarks } from '../src/lib/folderbook';
import { buildTree, hiddenFile, type Entry } from '../src/lib/notes.svelte';

const note = (path: string, size = 1000): Entry => ({ path, kind: 'note', size, mtime: 1 });
const dir = (path: string): Entry => ({ path, kind: 'folder' });
const prep: Entry[] = [
  dir('Prep'), dir('Prep/10 — Ten'), dir('Prep/02 — Two'), dir('Prep/01 — One'), note('Prep/10 — Ten/10.1 — X.md'), note('Prep/02 — Two/02.10 — J.md'),
  note('Prep/02 — Two/02.2 — B.md'), note('Prep/01 — One/01.3b — D.md'), note('Prep/01 — One/01.3a — C.md'), note('Prep/01 — One/01.0 Overview — One.md'),
  note('Prep/01 — One/01.3 — B.md'), note('Prep/00 — Start Here.md'), { path: 'Prep/pic.png', kind: 'file' }, { path: 'Prep/_book.json', kind: 'file' },
  note('Prep/01 — One/01.3 — B (conflict 2026-12-01 1000 Laptop).md'), note('Prep/Log/a row.md'), { path: 'Prep/Log/_database.json', kind: 'file' }, note('Other.md'),
];
const names = (e: Entry[], root: string, order?: string[]) => chaptersOf(e, root, order).map((c) => c.path.slice(root.length + 1));

describe('a folder as a book', () => {
  test('units and chapters in the order of their numbers; no files, database rows or conflict copies', () => {
    expect(names(prep, 'Prep')).toEqual(['00 — Start Here.md', '01 — One/01.0 Overview — One.md', '01 — One/01.3 — B.md', '01 — One/01.3a — C.md', '01 — One/01.3b — D.md',
      '02 — Two/02.2 — B.md', '02 — Two/02.10 — J.md', '10 — Ten/10.1 — X.md']);
    expect(chaptersOf(prep, 'Prep')[1].units).toEqual(['01 — One']);
  });
  test('front matter first, then names; an order given by hand wins', () => {
    const e = ['Guide/Zoo.md', 'Guide/README.md', 'Guide/Chapter 10.md', 'Guide/Chapter 2.md', 'Guide/Guide.md', 'Guide/Apes/Ape.md'].map((p) => note(p));
    expect(names(e, 'Guide')).toEqual(['Guide.md', 'README.md', 'Apes/Ape.md', 'Chapter 2.md', 'Chapter 10.md', 'Zoo.md']);
    expect(names(e, 'Guide', ['Zoo.md', 'Chapter 10.md'])).toEqual(['Zoo.md', 'Chapter 10.md', 'Guide.md', 'README.md', 'Apes/Ape.md', 'Chapter 2.md']);
  });
  test('the book a chapter belongs to', () => {
    expect(bookOf('Prep/01 — One/01.3 — B.md', prep, [])).toBe('Prep');
    expect(bookOf('Prep/00 — Start Here.md', prep, [])).toBe('Prep');
    expect(bookOf('Other.md', prep, [])).toBe(null);
    const days = [note('Inbox/2026-11-14.md'), note('Inbox/2026-11-15.md'), note('Trips/14-11 Rome.md'), note('Trips/15-11 Oslo.md'), note('A/Zoo.md'), note('A/Ape.md')];
    for (const d of days) expect(bookOf(d.path, days, []), d.path).toBe(null);
    expect(bookOf('A/Zoo.md', days, [{ path: 'A' }])).toBe('A');
    expect(['01 — A', '01.3a — B', 'Chapter 2', 'Unit 4: X', '2026-11-14', '14-11 x', 'Zoo'].map(numbered)).toEqual([true, true, true, true, false, false, false]);
  });
  test('books are listed by themselves, without being made', () => {
    expect(shelfOf([...prep, note('Two/1 a.md'), note('Two/2 b.md')], [])).toEqual([{ path: 'Prep', title: 'Prep', chapters: 9 }]);
    expect(shelfOf(prep, [{ path: 'Prep', title: 'My prep', chapters: 8, marks: 0 }])).toEqual([{ path: 'Prep', title: 'My prep', chapters: 8 }]);
  });
  test('its own file stays out of the tree', () => {
    expect(['_book.json', 'A/_book (conflict 2026-12-22 0100 Laptop).json', 'my_book.json', '_books.json'].map(hiddenFile)).toEqual([true, true, false, false]);
    expect(JSON.stringify(buildTree(prep))).not.toContain('_book.json');
  });
  test('how far in the book', () => {
    const c = [{ size: 600 }, { size: 1600 }, { size: 600 }];
    expect([shareRead(c, 0, 0), shareRead(c, 1, 0.5), shareRead(c, 2, 1), shareRead([], 0, 0)]).toEqual([0, 0.5, 1, 0]);
  });
});

describe('bookmarks and highlights', () => {
  const text = 'the cat sat. the dog sat. the cat ran.';
  test('found where they were, or where the words went', () => {
    expect(findMark(text, { at: 4, len: 3, quote: 'cat' })).toEqual({ at: 4, end: 7 });
    expect(findMark(text, { at: 28, len: 3, quote: 'cat' })).toEqual({ at: 30, end: 33 });
    expect(findMark(`New. ${text}`, { at: 4, len: 3, quote: 'cat' })).toEqual({ at: 9, end: 12 });
    expect(findMark(text, { at: 4, len: 3, quote: 'cow' })).toBe(null);
    expect(findMark(text, { at: 900, quote: '' })).toBe(null);
  });
  test('in reading order, without those of notes that are gone', () => {
    expect(sortMarks([{ path: 'b', at: 1 }, { path: 'gone', at: 0 }, { path: 'a', at: 9 }, { path: 'A', at: 2 }], [{ path: 'a' }, { path: 'b' }]).map((m) => m.at)).toEqual([2, 9, 1]);
  });
});
