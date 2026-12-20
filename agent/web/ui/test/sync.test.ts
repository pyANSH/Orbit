// SPDX-License-Identifier: GPL-3.0-or-later
// Media island + sync settings (docs/SYNC.md 1, 3, 4).
import { describe, expect, test } from 'vitest';
import { applyEvent, emptyLive } from '../src/lib/events';
import { FOREVER, dndLine, dndOn, islandOf, snoozeUntil, syncOf } from '../src/lib/sync';

describe('config', () => {
  test('defaults for an agent that predates the island and sync', () => {
    expect(islandOf({})).toEqual({ media: true, thisPc: true, snoozeUntil: null, snoozedDevices: [], pos: null, hideAfter: 10, callHideAfter: 0, bar: true, reveal: true, popUp: true, shortcuts: true, opening: 'swell', side: 'center', width: 'normal', inShare: false, timerPill: true, layout: 'minimal', design: 'minimal', showTime: false, showDate: false, batteryRing: true, batteryRingAt: 'taskbar', floatShortcuts: true, floatStatus: true, listenButtons: true, answerStay: 'read', rest: 'notch', player: 'card', shortcutStyle: 'icons', background: 'art', outline: 'thin', corners: 'round', accent: '' });
    expect(syncOf({})).toEqual({ media: false, dnd: false });
  });
  test('normalises what the agent sends', () => {
    const i = islandOf({ island: { media: false, thisPc: false, snoozeUntil: 'nope', snoozedDevices: ['a', 3 as any], pos: { monitor: '\\\\.\\DISPLAY2', x: 0.5, y: 0.02 } } });
    expect(i).toEqual({ media: false, thisPc: false, snoozeUntil: null, snoozedDevices: ['a'], pos: { monitor: '\\\\.\\DISPLAY2', x: 0.5, y: 0.02 }, hideAfter: 10, callHideAfter: 0, bar: true, reveal: true, popUp: true, shortcuts: true, opening: 'swell', side: 'center', width: 'normal', inShare: false, timerPill: true, layout: 'minimal', design: 'minimal', showTime: false, showDate: false, batteryRing: true, batteryRingAt: 'taskbar', floatShortcuts: true, floatStatus: true, listenButtons: true, answerStay: 'read', rest: 'notch', player: 'card', shortcutStyle: 'icons', background: 'art', outline: 'thin', corners: 'round', accent: '' });
    expect(islandOf({ island: { pos: { x: '1' } as any } }).pos).toBeNull();
    expect(syncOf({ sync: { media: true, dnd: 'yes' as any } })).toEqual({ media: true, dnd: false });
  });
  test("the island's look (SYNC 2f): its choices, unknown values fall back to 5.0's defaults, the accent checked", () => {
    const i = islandOf({ island: { rest: 'pill', player: 'cover', shortcutStyle: 'tiles', background: 'glass', outline: 'glow', corners: 'square', accent: '#AbCdEf' } as any });
    expect([i.rest, i.player, i.shortcutStyle, i.background, i.outline, i.corners, i.accent]).toEqual(['pill', 'cover', 'tiles', 'glass', 'glow', 'square', '#abcdef']);
    const bad = islandOf({ island: { rest: 'blob', player: 'tall', shortcutStyle: 'list', background: 'plaid', outline: 'thick', corners: 'x', accent: 'red' } as any });
    expect([bad.rest, bad.player, bad.shortcutStyle, bad.background, bad.outline, bad.corners, bad.accent]).toEqual(['notch', 'card', 'icons', 'art', 'thin', 'round', '']);
  });

  test('island layout (SYNC 2a, 2e): minimal by default, unknown values fall back, switches default on', () => {
    for (const l of ['minimal', 'compact', 'classic'] as const) expect(islandOf({ island: { layout: l } }).layout).toBe(l);
    expect(islandOf({ island: { layout: 'tall' as any } }).layout).toBe('minimal');
    const off = islandOf({ island: { batteryRing: false, floatShortcuts: false } });
    expect([off.batteryRing, off.floatShortcuts]).toEqual([false, false]);
    expect(islandOf({ island: { batteryRing: 'no' as any } }).batteryRing).toBe(true);
    const st = islandOf({ island: { floatStatus: false, answerStay: 'closed' } });
    expect([st.floatStatus, st.answerStay]).toEqual([false, 'closed']);
    expect(islandOf({ island: { answerStay: 'forever' as any } }).answerStay).toBe('read'); // an unknown value: the default
  });
  test('battery ring place (SYNC 2e): the taskbar by default (4.9), island kept, off keeps the place', () => {
    expect(islandOf({ island: { batteryRingAt: 'island' } }).batteryRingAt).toBe('island');
    expect(islandOf({ island: { batteryRingAt: 'tray' as any } }).batteryRingAt).toBe('taskbar');
  });
  test('quiet island: valid values kept, invalid ones fall back to the defaults', () => {
    const q = (island: Record<string, unknown>) => {
      const { hideAfter, callHideAfter, bar, reveal, popUp } = islandOf({ island });
      return { hideAfter, callHideAfter, bar, reveal, popUp };
    };
    expect(q({ hideAfter: 0, callHideAfter: 10, bar: false, reveal: false, popUp: false })).toEqual({ hideAfter: 0, callHideAfter: 10, bar: false, reveal: false, popUp: false });
    expect(q({ hideAfter: 3, callHideAfter: 5 })).toMatchObject({ hideAfter: 3, callHideAfter: 5 });
    expect(q({ hideAfter: 60, callHideAfter: 60 })).toMatchObject({ hideAfter: 60, callHideAfter: 60 });
    for (const bad of [2, 61, -5, 7.5, '15', null, NaN]) expect(q({ hideAfter: bad }).hideAfter).toBe(10);
    for (const bad of [4, 61, -1, 10.5, '10', true]) expect(q({ callHideAfter: bad }).callHideAfter).toBe(0);
    expect(q({ bar: 'no', reveal: 0, popUp: null })).toMatchObject({ bar: true, reveal: true, popUp: true }); // only false turns them off
  });
  test('the Mac opening style: one of the four, anything else Swell', () => {
    for (const o of ['classic', 'swell', 'bouncy', 'snappy']) expect(islandOf({ island: { opening: o } as any }).opening).toBe(o);
    for (const bad of ['', 'glow', 'instant', 'Bouncy', 3, null]) expect(islandOf({ island: { opening: bad } as any }).opening).toBe('swell');
  });
  test('the Mac position on the top edge: centre, left or right, anything else centre', () => {
    for (const s of ['center', 'left', 'right']) expect(islandOf({ island: { side: s } as any }).side).toBe(s);
    for (const bad of ['', 'centre', 'top', 'Left', 1, null, undefined]) expect(islandOf({ island: { side: bad } as any }).side).toBe('center');
  });
  test('the config event merges island and sync (local patches and the stream)', () => {
    const s = emptyLive();
    applyEvent(s, 'config', { labs: {}, modules: {}, island: { media: true, thisPc: true, snoozeUntil: null, snoozedDevices: [], pos: null }, sync: { media: false, dnd: false } });
    applyEvent(s, 'config', { island: { snoozeUntil: '2026-11-04T09:00:00Z' } });
    applyEvent(s, 'config', { sync: { dnd: true } });
    expect(islandOf(s.config)).toMatchObject({ media: true, thisPc: true, snoozeUntil: '2026-11-04T09:00:00Z' });
    expect(syncOf(s.config)).toEqual({ media: false, dnd: true });
  });
});

describe('snooze', () => {
  const now = new Date(2026, 10, 4, 13, 30); // local time
  test('1 hour, until tomorrow 07:00, until turned back on', () => {
    expect(Date.parse(snoozeUntil('1h', now)) - now.getTime()).toBe(3600_000);
    const t = new Date(snoozeUntil('tomorrow', now));
    expect([t.getDate(), t.getHours(), t.getMinutes()]).toEqual([5, 7, 0]);
    expect(snoozeUntil('forever', now)).toBe(FOREVER);
  });
});

describe('Do Not Disturb', () => {
  test('lines', () => {
    expect(dndLine({ id: 'p' })).toBe('');
    expect(dndLine({ id: 'p', dnd: true, dndSettable: true })).toBe('Do Not Disturb is on');
    expect(dndLine({ id: 'p', dnd: false })).toBe('Do Not Disturb is off');
    expect(dndLine({ id: 's', dnd: true, dndFollowing: 'Pixel' })).toMatch(/following Pixel/);
    expect(dndLine({ id: 'p', dnd: { on: true } as any })).toBe('');
    expect(dndOn({ id: 'p', dnd: true })).toBe(true);
    expect(dndOn({ id: 'p', dnd: 'x' as any })).toBe(false);
  });
});
