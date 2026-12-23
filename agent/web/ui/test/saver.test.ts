// Orbit power saver in the dashboard (PROTOCOL 18): what the mode slows, hides and turns off (lib/saver.ts).
import { describe, expect, test } from 'vitest';
import { SAVER_LIST, everyText, noSeconds, normSaver, saverHere, saverOf, saverText, slowMs, tickMs } from '../src/lib/saver';
import { reduced } from '../src/lib/ui.svelte';
import { applySaver, saver } from '../src/lib/saver.svelte';

describe('Orbithread power saver gating', () => {
  test('on only when the PC says so: orbitSaver, not the old powerSaver', () => {
    expect(saverOf({ orbitSaver: true })).toBe(true);
    expect(saverOf({ powerSaver: true })).toBe(false);
    expect(saverOf(null)).toBe(false);
    expect(saverHere({ actions: ['orbit_saver_on', 'orbit_saver_off'] })).toBe(true);
    expect(saverHere({ actions: ['power_saver_on'] })).toBe(false); // an older agent: its system power saver
  });
  test('polls slow down, the clock drops its seconds and ticks once a minute', () => {
    expect(slowMs(5000, false)).toBe(5000);
    expect(slowMs(5000, true)).toBe(20000);
    const o = { hour: 'numeric', minute: '2-digit', second: '2-digit' } as const;
    expect(noSeconds(o, false)).toBe(o);
    expect(noSeconds(o, true)).toEqual({ hour: 'numeric', minute: '2-digit' });
    expect(tickMs(false)).toBe(1000);
    expect(tickMs(true)).toBe(60000);
  });
  test('reduced motion is forced while on', () => {
    applySaver(true);
    expect(saver.on).toBe(true);
    expect(reduced()).toBe(true);
    applySaver(false);
    expect(saver.on).toBe(false);
  });
  test('the chip says why', () => {
    expect(saverText({ orbitSaver: false })).toBe('Off');
    expect(saverText({ orbitSaver: true, orbitSaverWhy: 'battery' })).toBe('On · low battery');
    expect(saverText({ orbitSaver: true, orbitSaverWhy: 'system' })).toBe('On · with battery saver');
    expect(saverText({ orbitSaver: true, orbitSaverWhy: 'hand' })).toBe('On · tap to turn off');
  });
  test('the settings list: one line each, ids unique', () => {
    const ids = SAVER_LIST.map((x) => x.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const x of SAVER_LIST) expect(x.title.length, x.id).toBeLessThan(60);
    expect(ids).toEqual(expect.arrayContaining(['voice', 'meetings', 'clock', 'motion', 'refresh', 'media', 'phones']));
  });
  test('the agent’s answer is checked', () => {
    expect(normSaver(null)).toBeNull();
    expect(normSaver({ on: 'yes' })).toBeNull();
    const v = normSaver({ on: true, why: 'battery', autoBelow: 999, waiting: [{ title: 'Standup' }, 3], scans: [{ id: 'battery', every: 60, saver: 300 }, { id: 'x', every: 0, saver: 1 }] });
    expect(v?.autoBelow).toBe(0);
    expect(v?.waiting).toEqual([{ title: 'Standup' }]);
    expect(v?.scans.map((s) => s.id)).toEqual(['battery']);
    expect(everyText(30)).toBe('every 30 s');
    expect(everyText(300)).toBe('every 5 min');
    expect(everyText(3600)).toBe('every hour');
  });
});
