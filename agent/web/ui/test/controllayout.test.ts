// SPDX-License-Identifier: GPL-3.0-or-later
// The control screen's layout (src/lib/controllayout.ts, PROTOCOL 55.2): its checks, the file, the colours and what shows.
import { describe, expect, test } from 'vitest';
import {
  BLOCKS, COLOR_KEYS, IDLE_CHOICES, MAX_COLUMNS, MAX_IDLE, MAX_NAME, THEMES, checkLayout, columnParts, defaultLayout, exportLayout,
  gridColumns, mix, normLayout, parseLayout, resting, themeVars, type Layout,
} from '../src/lib/controllayout';

const err = (v: unknown) => checkLayout(v).error;
const isObj = (v: unknown): v is object => !!v && typeof v === 'object' && !Array.isArray(v);

describe('checkLayout', () => {
  test('the default passes, and an empty object is the default', () => {
    expect(checkLayout(defaultLayout())).toEqual({ layout: defaultLayout(), error: '' });
    expect(checkLayout({}).layout).toEqual(defaultLayout());
  });
  test('each wrong field is named', () => {
    const cases: [unknown, string][] = [
      [[], 'The file must hold one JSON object'],
      [null, 'The file must hold one JSON object'],
      [{ name: 'x'.repeat(MAX_NAME + 1) }, 'name:'],
      [{ name: 'a\nb' }, 'name:'],
      [{ name: 3 }, 'name:'],
      [{ theme: 'neon' }, 'theme:'],
      [{ colors: [] }, 'colors:'],
      [{ colors: { border: '#000000' } }, 'colors.border:'],
      [{ colors: { bg: 'red' } }, 'colors.bg:'],
      [{ glow: 'yes' }, 'glow:'],
      [{ columns: [] }, 'columns:'],
      [{ columns: Array.from({ length: MAX_COLUMNS + 1 }, (_, i) => ({ blocks: [BLOCKS[i]] })) }, 'columns:'],
      [{ columns: ['clock'] }, 'columns[0]:'],
      [{ columns: [{ width: 0.5, blocks: ['clock'] }] }, 'columns[0].width:'],
      [{ columns: [{ blocks: ['clock'] }, { width: 101, blocks: ['media'] }] }, 'columns[1].width:'],
      [{ columns: [{ blocks: [] }] }, 'columns[0].blocks:'],
      [{ columns: [{ blocks: ['clock', 'weather'] }] }, 'columns[0].blocks[1]:'],
      [{ columns: [{ blocks: ['clock'] }, { blocks: ['clock'] }] }, 'columns[1].blocks[0]: "clock" is on the screen twice'],
      [{ idle: 5 }, 'idle:'],
      [{ idle: { after: -1 } }, 'idle.after:'],
      [{ idle: { after: 1.5 } }, 'idle.after:'],
      [{ idle: { after: MAX_IDLE + 1 } }, 'idle.after:'],
      [{ takeover: [] }, 'takeover:'],
      [{ takeover: { calls: 1 } }, 'takeover.calls:'],
      [{ takeover: { seconds: 2 } }, 'takeover.seconds:'],
      [{ takeover: { seconds: 61 } }, 'takeover.seconds:'],
      [{ clock: 'x' }, 'clock:'],
      [{ clock: { seconds: 1 } }, 'clock.seconds:'],
      [{ clock: { hour12: 'yes' } }, 'clock.hour12:'],
    ];
    // version 2: a file of today (an older one would first get the agents block: migrateLayout)
    for (const [v, want] of cases) expect(err(isObj(v) ? { version: 2, ...v } : v), JSON.stringify(v)).toMatch(new RegExp(`^${want.replace(/[\\[\]().]/g, '\\$&')}`));
  });
  test('unknown keys are ignored; colours are kept in lower case; widths rounded', () => {
    const r = checkLayout({ version: 2, _about: 'x', later: 1, colors: { accent: '#FF8A4C' }, columns: [{ width: 33.3333, blocks: ['clock'], note: 'x' }] });
    expect(r.error).toBe('');
    expect(r.layout!.colors).toEqual({ accent: '#ff8a4c' });
    expect(r.layout!.columns).toEqual([{ width: 33.33, blocks: ['clock'] }]);
    expect(r.layout).not.toHaveProperty('later');
  });
  test('the limits themselves pass', () => {
    expect(err({ idle: { after: 0 } })).toBe('');
    expect(err({ idle: { after: MAX_IDLE } })).toBe('');
    expect(err({ takeover: { seconds: 3 } })).toBe('');
    expect(err({ takeover: { seconds: 60 } })).toBe('');
    expect(err({ name: 'x'.repeat(MAX_NAME), clock: { hour12: null } })).toBe('');
    expect(err({ columns: [{ width: 1, blocks: ['clock'] }, { width: 100, blocks: ['media'] }, { blocks: ['home'] }, { blocks: ['voice'] }] })).toBe('');
  });
});

describe('the layout file', () => {
  test('not JSON says so', () => {
    expect(parseLayout('{').error).toMatch(/JSON/);
  });
  test('exportLayout round-trips through parseLayout, notes and all', () => {
    const l: Layout = {
      ...defaultLayout(), name: 'Desk', theme: 'ember', colors: { accent: '#123456' }, glow: false,
      columns: [{ width: 40, blocks: ['clock', 'media'] }, { width: 60, blocks: ['home', 'shortcuts'] }],
      idle: { after: 300 }, takeover: { calls: true, agents: false, notifications: true, seconds: 12 }, clock: { seconds: true, hour12: false, style: 'flip' },
    };
    const text = exportLayout(l);
    expect(text.endsWith('\n')).toBe(true);
    expect(JSON.parse(text)._themes).toEqual(THEMES.map((t) => t.id));
    expect(parseLayout(text)).toEqual({ layout: l, error: '' });
    expect(parseLayout(exportLayout(defaultLayout())).layout).toEqual(defaultLayout());
  });
  test('normLayout: anything that isn’t a layout is the default', () => {
    expect(normLayout(undefined)).toEqual(defaultLayout());
    expect(normLayout({ theme: 'neon' })).toEqual(defaultLayout());
    expect(normLayout({ theme: 'paper' }).theme).toBe('paper');
  });
});

describe('colours', () => {
  test('mix', () => {
    expect(mix('#000000', '#ffffff', 0)).toBe('#000000');
    expect(mix('#000000', '#ffffff', 1)).toBe('#ffffff');
    expect(mix('#000000', '#ffffff', 0.5)).toBe('#808080');
    expect(mix('#ff0000', '#0000ff', 0.25)).toBe('#bf0040');
  });
  test('themeVars: nothing for Orbithread, everything for a theme, the rest from Orbithread dark for single colours', () => {
    expect(themeVars({ theme: 'orbit', colors: {} })).toEqual({});
    const keys = ['--bg', '--surface', '--raised', '--raised-hover', '--line', '--text', '--muted', '--faint', '--accent', '--accent-text'];
    for (const t of THEMES.filter((x) => x.id !== 'orbit')) {
      const v = themeVars({ theme: t.id, colors: {} });
      expect(Object.keys(v).sort()).toEqual([...keys].sort());
      expect(v['--bg']).toBe(t.colors.bg);
      expect(Object.keys(t.colors).sort()).toEqual([...COLOR_KEYS].sort());
    }
    const one = themeVars({ theme: 'orbit', colors: { accent: '#ff0000' } });
    expect(one['--accent']).toBe('#ff0000');
    expect(one['--bg']).toBe('#09090b');
    expect(themeVars({ theme: 'ember', colors: { bg: '#010203' } })['--bg']).toBe('#010203');
  });
});

describe('what shows', () => {
  test('columnParts: shortcuts and home are one deck where the first of them stands', () => {
    expect(columnParts({ width: 1, blocks: ['clock', 'home', 'media', 'shortcuts'] })).toEqual([
      { kind: 'block', block: 'clock' }, { kind: 'deck', groups: ['home', 'shortcuts'] }, { kind: 'block', block: 'media' },
    ]);
    expect(columnParts({ width: 1, blocks: ['shortcuts'] })).toEqual([{ kind: 'deck', groups: ['shortcuts'] }]);
    expect(columnParts({ width: 1, blocks: ['voice', 'phones'] })).toEqual([{ kind: 'block', block: 'voice' }, { kind: 'block', block: 'phones' }]);
  });
  test('gridColumns', () => {
    expect(gridColumns(defaultLayout())).toBe('minmax(0, 46fr) minmax(0, 34fr) minmax(0, 20fr)');
    expect(gridColumns({ columns: [{ width: 1.5, blocks: ['clock'] }] })).toBe('minmax(0, 1.5fr)');
  });
  test('resting: only after the wait, never when off or taken over', () => {
    expect(resting(60, 0, 59_999, false)).toBe(false);
    expect(resting(60, 0, 60_000, false)).toBe(true);
    expect(resting(60, 0, 60_000, true)).toBe(false);
    expect(resting(0, 0, 1e12, false)).toBe(false);
  });
  test('IDLE_CHOICES are valid idle.after values, Never first', () => {
    expect(IDLE_CHOICES[0][0]).toBe(0);
    for (const [n] of IDLE_CHOICES) expect(err({ idle: { after: n } })).toBe('');
  });
});
