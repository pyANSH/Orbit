// SPDX-License-Identifier: GPL-3.0-or-later
// Home's looks and sections (lib/homelook.ts): the looks, reading the stored value, order, switches, styles, where
// the sections go at a given width.
import { describe, expect, test } from 'vitest';
import {
  BLOCKS, DEFAULT_LAYOUT, LOOKS, arrange, customised, isOn, layoutOf, lookOf, move, moveTo, normalise, readLayout, reset, styleOf, toStored,
  toggle, withLook, withStyle, type BlockId,
} from '../src/lib/homelook';

const ids = (l: { blocks: readonly { id: BlockId }[] }) => l.blocks.map((b) => b.id);
const look = (id: string) => lookOf(id)!;

describe('looks', () => {
  test('four looks, each listing every section once, Right now first and on, with styles the section has', () => {
    expect(LOOKS.map((l) => l.id)).toEqual(['overview', 'focus', 'console', 'rings']);
    for (const l of LOOKS) {
      expect([...ids(l)].sort()).toEqual(BLOCKS.map((b) => b.id).sort());
      expect(l.blocks[0]).toMatchObject({ id: 'header', on: true });
      for (const s of l.blocks) expect(BLOCKS.find((b) => b.id === s.id)!.styles).toContain(s.style);
      for (const id of l.side) expect(ids(l)).toContain(id);
    }
  });
  test('the looks really differ: devices are drawn four ways', () => {
    expect(new Set(LOOKS.map((l) => l.blocks.find((b) => b.id === 'devices')!.style)).size).toBe(4);
  });
  test('Overview is the default', () => {
    expect(DEFAULT_LAYOUT.look.id).toBe('overview');
    expect(customised(DEFAULT_LAYOUT)).toBe(false);
  });
});

describe('reading the stored value', () => {
  test('nothing, junk, broken JSON or an unknown look: the default', () => {
    for (const v of [null, undefined, '', 'nope', '{', 42, [], { look: 'cards' }, { v: 1 }]) {
      const l = readLayout(v);
      expect(l.look.id).toBe('overview');
      expect(l.blocks).toEqual(DEFAULT_LAYOUT.blocks);
    }
  });
  test('a round trip keeps look, order, switches and styles (object or text)', () => {
    let l = withLook(DEFAULT_LAYOUT, look('console'));
    l = move(l, 'routines', -3);
    l = toggle(l, 'needs', false);
    l = withStyle(l, 'devices', 'rings');
    expect(readLayout(toStored(l))).toEqual(l);
    expect(readLayout(JSON.stringify(toStored(l)))).toEqual(l);
    expect(toStored(l)).toMatchObject({ v: 1, look: 'console' });
  });
  test('unknown sections and duplicates are dropped; a bad switch or style falls back to the look', () => {
    const l = readLayout({ look: 'focus', blocks: [
      { id: 'header', on: false, style: 'compact' }, { id: 'weather', on: true }, { id: 'devices', on: 'yes', style: 'pie' },
      { id: 'devices', on: false, style: 'table' }, null, 'x',
    ] });
    expect(l.look.id).toBe('focus');
    expect(l.blocks[0]).toEqual({ id: 'header', on: true, style: 'compact' }); // Right now can't be off
    expect(l.blocks.find((b) => b.id === 'devices')).toEqual({ id: 'devices', on: true, style: 'line' });
    expect(l.blocks.filter((b) => b.id === 'devices')).toHaveLength(1);
    expect([...ids(l)].sort()).toEqual(BLOCKS.map((b) => b.id).sort());
  });
  test('missing sections come back after the one they follow in the look', () => {
    const l = readLayout({ look: 'overview', blocks: [{ id: 'devices', on: true, style: 'table' }, { id: 'header', on: true, style: 'title' }] });
    // header first; summary/needs/shortcuts follow header in the look, routines follows devices
    expect(ids(l)).toEqual(['header', 'summary', 'needs', 'shortcuts', 'devices', 'routines']);
    expect(styleOf(l, 'devices')).toBe('table');
  });
  test('normalise puts Right now first even when stored last', () => {
    const o = look('overview');
    const list = normalise([{ id: 'routines', on: true, style: 'card' }, { id: 'header', on: true, style: 'compact' }], o);
    expect(list[0].id).toBe('header');
    expect(list).toHaveLength(BLOCKS.length);
  });
});

describe('changing it', () => {
  test('toggle: a section goes off and back on; Right now stays', () => {
    const off = toggle(DEFAULT_LAYOUT, 'routines', false);
    expect(isOn(off, 'routines')).toBe(false);
    expect(customised(off)).toBe(true);
    expect(isOn(toggle(off, 'routines', true), 'routines')).toBe(true);
    expect(toggle(DEFAULT_LAYOUT, 'header', false)).toBe(DEFAULT_LAYOUT);
  });
  test('withStyle: only styles the section has', () => {
    expect(styleOf(withStyle(DEFAULT_LAYOUT, 'devices', 'table'), 'devices')).toBe('table');
    expect(withStyle(DEFAULT_LAYOUT, 'devices', 'tiles')).toBe(DEFAULT_LAYOUT);
  });
  test('move and moveTo: nothing passes Right now, out of range is clamped or ignored', () => {
    const l = DEFAULT_LAYOUT;
    expect(ids(move(l, 'routines', -1))).toEqual(['header', 'summary', 'needs', 'shortcuts', 'routines', 'devices']);
    expect(ids(move(l, 'summary', -5))).toEqual(ids(l));
    expect(ids(move(l, 'summary', 99))).toEqual(['header', 'needs', 'shortcuts', 'devices', 'routines', 'summary']);
    expect(moveTo(l, 0, 3)).toBe(l);
    expect(moveTo(l, 9, 1)).toBe(l);
    expect(moveTo(l, 1.5, 2)).toBe(l);
    expect(ids(moveTo(l, 5, 0))[0]).toBe('header');
    expect(move(l, 'nope' as BlockId, 1)).toBe(l);
  });
  test('reset and withLook start over from the look', () => {
    const changed = toggle(move(layoutOf(look('rings')), 'routines', -2), 'needs', false);
    expect(reset(changed)).toEqual(layoutOf(look('rings')));
    expect(withLook(changed, look('focus'))).toEqual(layoutOf(look('focus')));
  });
});

describe('arrange', () => {
  test('Overview: glance with the tiles on top; needs, shortcuts and routines in a rail once wide enough', () => {
    const wide = arrange(DEFAULT_LAYOUT, 1000);
    expect(wide).toEqual({ top: ['header', 'summary'], main: ['devices'], side: ['needs', 'shortcuts', 'routines'], stage: false });
    const narrow = arrange(DEFAULT_LAYOUT, 600);
    expect(narrow).toEqual({ top: ['header', 'summary'], main: ['needs', 'shortcuts', 'devices', 'routines'], side: [], stage: false });
  });
  test('sections that are off or have nothing to show are left out; an empty rail folds away', () => {
    const p = arrange(DEFAULT_LAYOUT, 1000, { needs: false, routines: false });
    expect(p.side).toEqual(['shortcuts']); // the rail still has something: both columns stay filled
    expect(p.main).toEqual(['devices']);
    const bare = arrange(toggle(DEFAULT_LAYOUT, 'shortcuts', false), 1000, { needs: false, routines: false });
    expect(bare.side).toEqual([]);
    expect(bare.main).toEqual(['devices']);
  });
  test('the tiles only join the glance when they come right after it as tiles', () => {
    expect(arrange(withStyle(DEFAULT_LAYOUT, 'summary', 'row'), 1000).top).toEqual(['header']);
    expect(arrange(move(DEFAULT_LAYOUT, 'summary', 1), 1000).top).toEqual(['header']);
    expect(arrange(withStyle(DEFAULT_LAYOUT, 'header', 'compact'), 1000).top).toEqual(['header']);
  });
  test('Rings: the map is a stage beside the rest when wide, one column with the glance on top when narrow', () => {
    const r = layoutOf(look('rings'));
    const wide = arrange(r, 1000);
    expect(wide.top).toEqual([]);
    expect(wide.side).toEqual(['devices']);
    expect(wide.main[0]).toBe('header');
    expect(wide.stage).toBe(true);
    const narrow = arrange(r, 700);
    expect(narrow.top).toEqual(['header']);
    expect(narrow.side).toEqual([]);
    expect(narrow.stage).toBe(false);
  });
  test('a side column never stands alone', () => {
    let o = DEFAULT_LAYOUT;
    for (const id of ['shortcuts', 'devices'] as BlockId[]) o = toggle(o, id, false);
    expect(arrange(o, 1000)).toEqual({ top: ['header', 'summary'], main: ['needs', 'routines'], side: [], stage: false });
    expect(arrange(toggle(DEFAULT_LAYOUT, 'devices', false), 1000)).toEqual({ top: ['header', 'summary'], main: ['needs', 'shortcuts', 'routines'], side: [], stage: false });
    // Rings with only the map left: Right now stands beside it
    let r = layoutOf(look('rings'));
    for (const id of ['needs', 'shortcuts', 'routines', 'summary'] as BlockId[]) r = toggle(r, id, false);
    expect(arrange(r, 1000)).toEqual({ top: [], main: ['header'], side: ['devices'], stage: true });
  });
  test('Focus is one column at any width; Console gets a rail on a wide page', () => {
    expect(arrange(layoutOf(look('focus')), 2000).side).toEqual([]);
    expect(arrange(layoutOf(look('console')), 900).side).toEqual([]);
    expect(arrange(layoutOf(look('console')), 1200)).toMatchObject({ main: ['summary', 'devices'], side: ['needs', 'shortcuts', 'routines'] });
  });
});
