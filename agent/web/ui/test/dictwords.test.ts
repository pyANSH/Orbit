// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { wordHow, wordLabel, wordsFind, wordsOf } from '../src/lib/dictwords';

const raw = {
  max: 500,
  words: [
    { id: 'b', heard: 'cube netties', meant: 'Kubernetes', how: 'spoken', at: '2026-12-09T10:00:00Z', uses: 3 },
    { id: 'a', meant: 'Ignyte', how: 'fix', at: '2026-12-08T10:00:00Z', uses: 1 },
    { id: 'c', heard: 'v senine', meant: 'the Seine', how: 'hand', at: '2026-12-07T10:00:00Z' },
    { id: 'd', heard: 'x', meant: '' }, { meant: 'no id' }, null,
  ],
};

describe('your words', () => {
  it('reads the list as sent (newest first), and nothing from an older Orbithread', () => {
    expect(wordsOf(null)).toBeNull();
    expect(wordsOf({ max: 500 })).toBeNull();
    const w = wordsOf(raw)!;
    expect(w.words.map((x) => x.id)).toEqual(['b', 'a', 'c']);
    expect(w.max).toBe(500);
    expect(wordsOf({ words: [{ id: 'z', meant: 'Z', how: 'weird', uses: -2 }] })!.words[0]).toMatchObject({ how: 'hand', uses: 0, heard: '' });
  });

  it('shows a correction as heard → meant and a word as itself, with how it was learned', () => {
    const [b, a, c] = wordsOf(raw)!.words;
    expect(wordLabel(b)).toBe('cube netties → Kubernetes');
    expect(wordLabel(a)).toBe('Ignyte');
    expect(wordHow(b)).toBe('Said while dictating · used 3 times');
    expect(wordHow(a)).toBe('From a fix in the panel · used once');
    expect(wordHow(c)).toBe('Added by you');
  });

  it('searches both sides, any case', () => {
    const w = wordsOf(raw)!.words;
    expect(wordsFind(w, '  ').map((x) => x.id)).toEqual(['b', 'a', 'c']);
    expect(wordsFind(w, 'NETT').map((x) => x.id)).toEqual(['b']);
    expect(wordsFind(w, 'seine').map((x) => x.id)).toEqual(['c']);
    expect(wordsFind(w, 'zzz')).toEqual([]);
  });
});
