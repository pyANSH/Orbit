// SPDX-License-Identifier: GPL-3.0-or-later
// Windows beside Windows, with phones round both (lib/sharemouse.ts isAround; the agent: internal/sharemouse/around.go).
import { describe, expect, test } from 'vitest';
import {
  capSpots, deviceLabel, firstFree, isAround, judge, landing, normShare, nudgeAround, nudgeDisplay, ownLayout, placeAt, placeCaps, placesOf, rectsOf, settle, settleDisplay, sides, spotOnSide, spotsOf,
  stateWords, throughWords, tidy, toPx, view, whereOf, withPlace, withSpot, type Rect, type Share, type ShareDevice,
} from '../src/lib/sharemouse';

const PHONE = { w: 432, h: 960 };
const Z1 = { x: 0, y: 0, w: 1920, h: 1080 }, Z2 = { x: 1920, y: 0, w: 1920, h: 1080 };
// the arrangement of the bug: Q's side is where Z lies
const conf = (os = 'windows'): Share => normShare({
  can: true, on: true, screens: [{ index: 0, x: 0, y: 0, w: 1920, h: 1080, primary: true }, { index: 1, x: 0, y: -1080, w: 1920, h: 1080 }],
  devices: [
    { id: 'z', name: 'Z', kind: 'pc', os, tile: { w: 3840, h: 1080 }, state: 'ask', free: true, spot: { x: 1920, y: 108 }, displays: [Z1, Z2], ...(os === 'windows' ? { around: true } : {}) },
    { id: 'm07', name: 'M07', kind: 'phone', os: 'android', tile: PHONE, state: 'ready', place: { screen: 1, edge: 'left', at: 120 } },
    { id: 'q', name: 'Q', kind: 'phone', os: 'android', tile: PHONE, state: 'ready', place: { screen: 0, edge: 'right', at: 120 } }],
});
const ready = () => { const s = conf(); return { ...s, devices: tidy(s) }; };
const dev = (s: Share, id: string) => s.devices.find((d) => d.id === id)!;
const swap = (s: Share, d: ShareDevice): Share => ({ ...s, devices: s.devices.map((x) => (x.id === d.id ? d : x)) });
const cross = (a: Rect, b: Rect) => Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) > 0 && Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) > 0;
function clean(s: Share) {
  const rs: Rect[] = [...s.screens, ...s.devices.flatMap((d) => rectsOf(s, d))];
  for (let i = 0; i < rs.length; i++) for (let j = 0; j < i; j++) expect(cross(rs[i], rs[j]), `${i} on ${j}`).toBe(false);
}

describe('why the other PC doesn’t take the mouse', () => {
  test('a Windows PC is named, with the permission that decides it', () => {
    const z = dev(conf(), 'z');
    expect(stateWords(z)).toEqual({ short: 'Will ask first', line: 'Z asks when the mouse arrives. To skip that, on Z open Settings → Permissions and set “Control the screen” to Allow for this PC.' });
    expect(stateWords({ ...z, state: 'refused' })).toEqual({ short: 'Not allowed', line: 'Z doesn’t allow it. On Z, open Settings → Permissions and set “Control the screen” to Allow for this PC. If it is, turn on Shared mouse and keyboard there.' });
    expect(stateWords({ ...z, state: 'offline' }).line).toBe('Offline. It works again once it’s back.');
  });
  test('with a Mac the words are as before', () => {
    const z = dev(conf('macos'), 'z');
    expect(stateWords(z).line).toBe('That PC will ask the first time the mouse arrives');
    expect(stateWords({ ...z, state: 'refused' }).line).toMatch(/^That PC doesn’t allow it\. On that PC, turn on “Let my other PCs/);
  });
});

describe('phones round both PCs', () => {
  test('the clash is resolved: Q goes beside, M07 stays', () => {
    const s = ready();
    expect(dev(s, 'm07').place).toEqual({ screen: 1, edge: 'left', at: 120 });
    expect(dev(s, 'q').place).toBeTruthy();
    clean(s);
    expect(judge(s, placesOf(s.devices))).toEqual({ places: placesOf(s.devices) });
  });
  test('dragged to the far side of Z, and to its top', () => {
    const s = ready();
    expect(landing(s, 'q', { x: 6000, y: 600 })).toEqual({ screen: 1, edge: 'right', at: 12, on: 'z' });
    expect(landing(s, 'q', { x: 4800, y: -400 })).toMatchObject({ screen: 1, edge: 'top', on: 'z' });
    const p = { ...s, devices: withPlace(s.devices, 'q', { screen: 1, edge: 'right', at: 12, on: 'z' }) };
    clean(p);
    expect(whereOf(p, dev(p, 'q'))).toBe('Right of Z’s screen 2');
    expect(placesOf(p.devices)[1]).toEqual({ id: 'q', screen: 1, edge: 'right', at: 12, on: 'z' });
    expect('places' in judge(p, placesOf(p.devices))).toBe(true);
  });
  test('the side menu has Z’s screens, the taken sides off', () => {
    const s = ready(), l = sides(s, 'q');
    expect(l.length).toBe(16);
    expect(l.find((o) => o.on === 'z' && o.screen === 1 && o.edge === 'right')!.free).toBe(true);
    expect(l.find((o) => o.on === 'z' && o.screen === 0 && o.edge === 'right')!.free).toBe(false);
    expect(l.find((o) => !o.on && o.screen === 0 && o.edge === 'right')!.free).toBe(false);
    expect(firstFree(s, 'q')).toMatchObject({ screen: 0, edge: 'left' });
  });
  test('refused: on a screen, on another phone, at a display that isn’t there', () => {
    const s = ready();
    expect(judge(s, [{ id: 'q', screen: 0, edge: 'right', at: 10 }])).toMatchObject({ code: 'inner' });
    expect(judge(s, [{ id: 'q', screen: 1, edge: 'right', at: 0, on: 'z' }, { id: 'm07', screen: 1, edge: 'right', at: 20, on: 'z' }])).toMatchObject({ code: 'overlap' });
    expect(judge(s, [{ id: 'q', screen: 4, edge: 'right', at: 0, on: 'z' }])).toMatchObject({ code: 'bad' });
  });
  test('arrow keys take a phone right round', () => {
    let s = ready();
    const seen = new Set<string>();
    for (const [dx, dy, n] of [[1, 0, 60], [0, 1, 30], [-1, 0, 60], [0, -1, 40]]) for (let i = 0; i < n; i++) {
      const p = nudgeAround(s, 'q', dx, dy)!;
      s = { ...s, devices: withPlace(s.devices, 'q', p) };
      seen.add(`${p.on ?? ''}${p.screen}${p.edge}`);
      clean(s);
    }
    expect([...seen]).toEqual(expect.arrayContaining(['z1right', 'z1bottom', 'z0bottom', '0bottom']));
  });
  test('Z dropped on a phone goes beside it; put there from the menu it moves the phone; a phone at Z goes along', () => {
    const s = ready(), at = settle(s, 'z', { x: -3900, y: -1000 })!;
    clean({ ...s, devices: withSpot(s.devices, 'z', at) });
    const m = spotOnSide(s, 'z', 1, 'left')!;
    clean({ ...s, devices: tidy({ ...s, devices: withSpot(s.devices, 'z', m) }, s) });
    const p = { ...s, devices: withPlace(s.devices, 'q', placeAt(s, 'q', 1, 'right', 50, undefined, 'z')) };
    const n = { ...p, devices: tidy({ ...p, devices: withSpot(p.devices, 'z', settle(p, 'z', { x: 100, y: 1200 })) }, p) };
    expect(dev(n, 'q').place).toEqual(dev(p, 'q').place);
    clean(n);
    // Z taken off: its phone comes to this PC
    const off = { ...p, devices: tidy({ ...p, devices: withSpot(p.devices, 'z', null) }, p) };
    expect(dev(off, 'q').place!.on).toBeUndefined();
    clean(off);
  });
  test('Z offline: the phone says how it is reached', () => {
    const s = ready();
    const p = swap({ ...s, devices: withPlace(s.devices, 'q', { screen: 1, edge: 'right', at: 12, on: 'z' }) }, { ...dev(s, 'z'), state: 'offline' });
    expect(throughWords(p, dev(p, 'q'))).toContain('through Z, which is offline');
    expect(deviceLabel(p, dev(p, 'q'))).toContain('through Z');
    expect(throughWords(p, dev(p, 'm07'))).toBe('');
  });
  test('names: in the device or in free space, inside the drawing', () => {
    const s = ready(), v = view(s, 640, 420), bounds = { x: 0, y: 0, w: v.w, h: v.h };
    const rs = [...s.screens, ...s.devices.flatMap((d) => rectsOf(s, d))].map((r) => toPx(v, r));
    const caps = s.devices.filter((d) => d.place).map((d) => { const own = toPx(v, rectsOf(s, d)[0]); return { id: d.id, own, rs: capSpots(own, d.name) }; });
    const at = placeCaps(caps, rs, bounds);
    expect(at.size).toBe(2);
    for (const c of caps) { const r = at.get(c.id)!; for (const o of rs) if (JSON.stringify(o) !== JSON.stringify(c.own)) expect(cross(r, o)).toBe(false); }
    for (const r of rs) { expect(r.x).toBeGreaterThanOrEqual(0); expect(r.x + r.w).toBeLessThanOrEqual(v.w + 0.01); }
  });
});

describe('Z’s screens laid out here', () => {
  test('swapped by dragging screen 1 past screen 2', () => {
    const s = ready(), z = settleDisplay(s, 'z', 0, { x: 5700, y: 108 }, 40)!;
    expect(z.displays).toEqual([{ ...Z1, x: 1920 }, { ...Z2, x: 0 }]);
    expect(z.spot).toEqual({ x: 1920, y: 108 });
    expect(z.own).toEqual([Z1, Z2]);
    expect(spotsOf([z])).toEqual([{ id: 'z', x: 1920, y: 108, displays: [{ x: 1920, y: 0 }, { x: 0, y: 0 }] }]);
    clean({ ...s, devices: tidy(swap(s, z), s) });
    const back = ownLayout(swap(s, z), 'z')!;
    expect(back.displays).toEqual([Z1, Z2]);
    expect(back.own).toBeUndefined();
    expect(spotsOf([back])[0].displays).toEqual([]);
  });
  test('on two sides of this PC, and never apart', () => {
    const s = ready(), z = settleDisplay(s, 'z', 1, { x: -2000, y: 100 }, 40)!;
    expect(rectsOf(s, z)[1].x).toBe(-1920);
    expect(rectsOf(s, z)[0].x).toBe(1920);
    const far = settleDisplay(s, 'z', 0, { x: 9000, y: 5000 })!;
    clean(swap({ ...s, devices: s.devices.filter((d) => d.id === 'z') }, far));
  });
  test('swapped with the arrow keys', () => {
    let s = ready();
    for (let i = 0; i < 6 && dev(s, 'z').displays![0].x <= dev(s, 'z').displays![1].x; i++) {
      const n = nudgeDisplay(s, 'z', 0, 1, 0);
      if (n) s = { ...s, devices: tidy(swap(s, n), s) };
      clean(s);
    }
    expect(dev(s, 'z').displays![0].x).toBeGreaterThan(dev(s, 'z').displays![1].x);
  });
  test('nothing is sent for screens that weren’t laid out now', () => expect(spotsOf(conf().devices)).toEqual([{ id: 'z', x: 1920, y: 108 }]));
});

test('a Mac beside: as before', () => {
  const s = conf('darwin');
  expect(isAround(s)).toBe(false);
  expect(tidy(s)).toBe(s.devices);
  expect(sides(s, 'q').length).toBe(8);
  expect(dev(s, 'q').place).toEqual({ screen: 0, edge: 'right', at: 120 });
  expect(landing(s, 'q', { x: 6000, y: 600 })!.on).toBeUndefined();
  expect(settleDisplay(s, 'z', 0, { x: 5700, y: 108 })).toBeNull();
  expect(judge(s, [{ id: 'q', screen: 1, edge: 'right', at: 0, on: 'z' }])).toEqual({ places: [{ id: 'q', screen: 1, edge: 'right', at: 0 }] });
  expect(settle(s, 'z', { x: 1920, y: 108 })).toEqual({ x: 1920, y: 108 });
});
