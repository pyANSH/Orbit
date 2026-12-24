// SPDX-License-Identifier: GPL-3.0-or-later
// Shared mouse and keyboard (lib/sharemouse.ts): the agent's placement rules mirrored (SHARE-CONTRACT 2), snapping,
// the first free spot, the keyboard's steps and the drawing's scale.
import { describe, expect, test } from 'vitest';
import {
  backKeys, capRect, clampAt, jumpKeys, deviceLabel, fitCaps, firstFree, fromPx, inner, judge, landing, normShare, nudge, placeAt, placesOf, pointerLine, scrollLine, sides, spots, tileRect, toPx, view,
  stateWords, whereWords, withPlace, type Share,
} from '../src/lib/sharemouse';

const PHONE = { w: 432, h: 960 }, MAC = { w: 1920, h: 1080 };
// one screen, a phone placed on its right, a Mac not placed
const one = (): Share => normShare({
  can: true, on: true, screens: [{ index: 0, x: 0, y: 0, w: 2560, h: 1440, primary: true }],
  devices: [
    { id: 'p', name: 'Pixel 9', kind: 'phone', os: 'android', tile: PHONE, state: 'ready', place: { screen: 0, edge: 'right', at: 240 } },
    { id: 'm', name: 'Studio Mac', kind: 'pc', os: 'mac', tile: MAC, state: 'ask' },
  ],
});
// two screens side by side, the second lower and shorter: 0 is 2560×1440 at 0,0; 1 is 1920×1080 at 2560,180
const two = (): Share => normShare({
  can: true, on: true,
  screens: [{ index: 0, x: 0, y: 0, w: 2560, h: 1440, primary: true }, { index: 1, x: 2560, y: 180, w: 1920, h: 1080, primary: false }],
  devices: [
    { id: 'p', name: 'Pixel 9', kind: 'phone', os: 'android', tile: PHONE, state: 'ready', place: { screen: 1, edge: 'right', at: 60 } },
    { id: 'm', name: 'Studio Mac', kind: 'pc', os: 'mac', tile: MAC, state: 'ready', place: { screen: 0, edge: 'top', at: 320 } },
  ],
});

describe('what the agent sends', () => {
  test('a half answer is still a page', () => {
    const s = normShare({ devices: [{ id: 'x', tile: { w: 'a' }, state: 'weird', place: { screen: 4, edge: 'left', at: 3 } }, { name: 'no id' }] });
    expect(s).toMatchObject({ can: false, on: false, clipboard: true, accept: true, back: 'Ctrl+Alt+Esc', screens: [], now: '' });
    expect(s.devices).toEqual([{ id: 'x', name: 'Device', kind: 'pc', os: '', tile: { w: 1, h: 1 }, state: 'offline' }]); // place on no screen: not placed
  });
  test('how and needs (SHAREX-CONTRACT 3): an older agent is "edge" with nothing to allow', () => {
    expect(normShare({ can: true })).toMatchObject({ how: 'edge', needs: [] });
    expect(normShare({ can: true, wifi: 'on' }).wifi).toBe('on'); // a Mac's switch; missing elsewhere
    expect('wifi' in normShare({ can: true, wifi: 'maybe' })).toBe(false);
    const s = normShare({ can: true, how: 'keys', back: 'Control+Option+Esc', needs: [
      { id: 'mac-accessibility', text: 'Allow Orbithread in Accessibility.', action: 'open', command: 'ignored' },
      { id: 'linux-input', text: 'Run this once.', action: 'copy', command: 'sudo true' },
      { id: 'no-command', text: 'Run this.', action: 'copy' }, { id: 'no-text', action: 'open' }, { id: 'odd', text: 'x', action: 'call' }, null,
    ] });
    expect(s.how).toBe('keys');
    expect(s.needs).toEqual([
      { id: 'mac-accessibility', text: 'Allow Orbithread in Accessibility.', action: 'open' },
      { id: 'linux-input', text: 'Run this once.', action: 'copy', command: 'sudo true' },
    ]);
    expect(normShare({ can: false, needs: [{ id: 'a', text: 'b', action: 'open' }] }).needs).toEqual([]); // nothing to allow where it can't share
    expect(backKeys('Control+Option+Esc')).toEqual(['Control', 'Option', 'Esc']);
    expect(jumpKeys('Control+Option+Esc')).toEqual(['Control', 'Option']);
    expect(jumpKeys('Ctrl+Alt+Esc')).toEqual(['Ctrl', 'Alt']);
    expect(jumpKeys('')).toEqual(['Ctrl', 'Alt']);
  });
  test('one screen is the primary when none says so', () => {
    expect(normShare({ screens: [{ x: 0, y: 0, w: 10, h: 10 }] }).screens[0].primary).toBe(true);
  });
  test('places lists the placed devices only', () => {
    expect(placesOf(one().devices)).toEqual([{ id: 'p', screen: 0, edge: 'right', at: 240 }]);
  });
});

describe('the agent’s rules', () => {
  test('where another screen touches a side, nothing may sit', () => {
    const s = two();
    expect(inner(s.screens, s.screens[0], 'right')).toEqual([[180, 1260]]);
    expect(inner(s.screens, s.screens[1], 'left')).toEqual([[0, 1080]]);
    expect(inner(s.screens, s.screens[0], 'left')).toEqual([]);
    expect(inner(s.screens, s.screens[0], 'top')).toEqual([]); // screen 1 doesn't touch screen 0's top
  });
  test('stacked screens touch along top and bottom', () => {
    const scr = [{ index: 0, x: 0, y: 0, w: 1920, h: 1080, primary: true }, { index: 1, x: 400, y: -1080, w: 1920, h: 1080, primary: false }];
    expect(inner(scr, scr[0], 'top')).toEqual([[400, 1920]]);
    expect(inner(scr, scr[1], 'bottom')).toEqual([[0, 1520]]);
  });
  test('corner to corner is not touching', () => {
    const scr = [{ index: 0, x: 0, y: 0, w: 100, h: 100, primary: true }, { index: 1, x: 100, y: 100, w: 100, h: 100, primary: false }];
    expect(inner(scr, scr[0], 'right')).toEqual([]);
  });
  test('clamps "at" into the side, 0 for a device longer than it', () => {
    expect(clampAt(-50, 1440, 960)).toBe(0);
    expect(clampAt(900, 1440, 960)).toBe(480);
    expect(clampAt(300, 900, 960)).toBe(0);
    expect(clampAt(12.6, 1440, 960)).toBe(13);
  });
  test('judge: accepted, clamped', () => {
    expect(judge(one(), [{ id: 'p', screen: 0, edge: 'right', at: 9999 }])).toEqual({ places: [{ id: 'p', screen: 0, edge: 'right', at: 480 }] });
    expect(judge(one(), [])).toEqual({ places: [] });
  });
  test('judge: inner', () => {
    expect(judge(two(), [{ id: 'p', screen: 0, edge: 'right', at: 0 }])).toEqual({ code: 'inner', id: 'p' });
    expect(judge(two(), [{ id: 'p', screen: 1, edge: 'left', at: 0 }])).toEqual({ code: 'inner', id: 'p' });
  });
  test('judge: overlap, and side by side is fine', () => {
    const s = one();
    expect(judge(s, [{ id: 'p', screen: 0, edge: 'top', at: 0 }, { id: 'm', screen: 0, edge: 'top', at: 400 }])).toEqual({ code: 'overlap', id: 'm' });
    expect(judge(s, [{ id: 'p', screen: 0, edge: 'top', at: 0 }, { id: 'm', screen: 0, edge: 'top', at: 432 }])).toMatchObject({ places: expect.any(Array) });
    expect(judge(s, [{ id: 'p', screen: 0, edge: 'top', at: 0 }, { id: 'm', screen: 0, edge: 'bottom', at: 0 }])).toMatchObject({ places: expect.any(Array) });
  });
  test('judge: unknown and bad', () => {
    expect(judge(one(), [{ id: 'zz', screen: 0, edge: 'top', at: 0 }])).toEqual({ code: 'unknown', id: 'zz' });
    expect(judge(one(), [{ id: 'p', screen: 3, edge: 'top', at: 0 }])).toMatchObject({ code: 'bad' });
    expect(judge(one(), [{ id: 'p', screen: 0, edge: 'middle', at: 0 }])).toMatchObject({ code: 'bad' });
    expect(judge(one(), [{ id: 'p', screen: 0, edge: 'top', at: 0 }, { id: 'p', screen: 0, edge: 'left', at: 0 }])).toMatchObject({ code: 'bad' });
    expect(judge(one(), 'x')).toEqual({ code: 'bad' });
  });
});

describe('snapping', () => {
  test('free spots skip the stretch another screen touches', () => {
    expect(spots(two(), 'm', 0, 'right')).toEqual([]); // 1080 doesn't fit in 0…180 or 1260…1440
    const tiny = withPlace(two().devices, 'p', null);
    const s = { ...two(), devices: tiny.map((d) => (d.id === 'p' ? { ...d, tile: { w: 50, h: 100 } } : d)) };
    expect(spots(s, 'p', 0, 'right')).toEqual([[0, 80], [1260, 1340]]);
  });
  test('free spots skip other devices', () => {
    const s = one(); // the phone on the right at 240…1200
    const sm = { ...s, devices: s.devices.map((d) => (d.id === 'm' ? { ...d, tile: { w: 200, h: 100 } } : d)) };
    expect(spots(sm, 'm', 0, 'right')).toEqual([[0, 140], [1200, 1340]]);
  });
  test('every spot it offers is one the agent accepts', () => {
    for (const sh of [one(), two()]) for (const d of sh.devices) for (const sd of sides(sh, d.id).filter((x) => x.free)) {
      const p = placeAt(sh, d.id, sd.screen, sd.edge)!;
      const places = placesOf(withPlace(sh.devices, d.id, p));
      expect(judge(sh, places), `${d.id} ${sd.screen} ${sd.edge}`).toMatchObject({ places: expect.any(Array) });
    }
  });
});

describe('the first free spot', () => {
  test('right of the primary screen, in the middle', () => {
    const s = { ...one(), devices: withPlace(one().devices, 'p', null) };
    expect(firstFree(s, 'p')).toEqual({ screen: 0, edge: 'right', at: 240 });
  });
  test('then left when the right is taken', () => {
    expect(firstFree(one(), 'm')).toEqual({ screen: 0, edge: 'left', at: 180 });
  });
  test('then above, below, then the other screens', () => {
    const s = normShare({
      can: true, screens: [{ index: 0, x: 0, y: 0, w: 100, h: 100, primary: true }, { index: 1, x: 100, y: 0, w: 100, h: 100, primary: false }],
      devices: [{ id: 'a', tile: { w: 300, h: 300 }, state: 'ready' }, { id: 'b', tile: { w: 300, h: 300 }, state: 'ready', place: { screen: 0, edge: 'left', at: 0 } }],
    });
    // longer than any side, so at 0; the primary's right touches screen 2 and its left is taken: above it
    expect(firstFree(s, 'a')).toEqual({ screen: 0, edge: 'top', at: 0 });
    const t = { ...s, devices: s.devices.map((d) => (d.id === 'a' ? d : { ...d, place: { screen: 0, edge: 'top' as const, at: 0 } })) };
    expect(firstFree(t, 'a')).toEqual({ screen: 0, edge: 'left', at: 0 });
    const u = normShare({ ...s, devices: [...s.devices, ...['top', 'bottom'].map((e) => ({ id: e, tile: { w: 300, h: 300 }, state: 'ready', place: { screen: 0, edge: e, at: 0 } }))] });
    expect(firstFree(u, 'a')).toEqual({ screen: 1, edge: 'right', at: 0 }); // the primary is full: the next screen
  });
  test('nowhere free: null', () => {
    const s = normShare({ can: true, screens: [{ index: 0, x: 0, y: 0, w: 100, h: 100, primary: true }], devices: [
      ...['l', 'r', 't', 'b'].map((id, i) => ({ id, tile: { w: 100, h: 100 }, state: 'ready', place: { screen: 0, edge: ['left', 'right', 'top', 'bottom'][i], at: 0 } })),
      { id: 'x', tile: { w: 10, h: 10 }, state: 'ready' }] });
    expect(firstFree(s, 'x')).toBeNull();
  });
});

describe('dragging', () => {
  test('slides along the side it’s dragged along', () => {
    expect(landing(one(), 'p', { x: 2560 + 216, y: 400 + 480 })).toEqual({ screen: 0, edge: 'right', at: 400 });
    expect(landing(one(), 'p', { x: 2560 + 216, y: 1440 })).toEqual({ screen: 0, edge: 'right', at: 480 }); // stops at the end
  });
  test('jumps to the side it’s pulled to', () => {
    expect(landing(one(), 'p', { x: -200, y: 700 })).toMatchObject({ screen: 0, edge: 'left' });
    expect(landing(one(), 'p', { x: 1200, y: -500 })).toMatchObject({ screen: 0, edge: 'top' });
    expect(landing(one(), 'p', { x: 1200, y: 1900 })).toMatchObject({ screen: 0, edge: 'bottom' });
  });
  test('never lands where another screen touches, nor on another device', () => {
    const s = two();
    // pulled into the gap between the screens: it goes to the nearest free spot instead
    const p = landing(s, 'p', { x: 2560, y: 700 })!;
    expect(judge(s, placesOf(withPlace(s.devices, 'p', p)))).toMatchObject({ places: expect.any(Array) });
    // onto the Mac above screen 0: beside it, not on it
    const q = landing(s, 'p', { x: 320 + 960, y: -480 })!;
    expect(judge(s, placesOf(withPlace(s.devices, 'p', q)))).toMatchObject({ places: expect.any(Array) });
    expect(q.edge === 'top' && q.screen === 0 ? q.at + 432 <= 320 || q.at >= 2240 : true).toBe(true);
  });
  test('the second screen’s right side', () => {
    expect(landing(two(), 'p', { x: 4480 + 216, y: 180 + 600 })).toEqual({ screen: 1, edge: 'right', at: 120 });
  });
});

describe('the arrow keys', () => {
  test('a step along the side, a bigger one with Shift', () => {
    expect(nudge(one(), 'p', 1)).toEqual({ screen: 0, edge: 'right', at: 312 }); // 5 % of 1440 = 72
    expect(nudge(one(), 'p', -1, true)).toEqual({ screen: 0, edge: 'right', at: 0 }); // 25 % = 360, clamped
  });
  test('at the end: stays', () => {
    const s = { ...one(), devices: withPlace(one().devices, 'p', { screen: 0, edge: 'right', at: 480 }) };
    expect(nudge(s, 'p', 1)).toEqual({ screen: 0, edge: 'right', at: 480 });
  });
  test('past another device in the way', () => {
    const sh = normShare({ can: true, screens: [{ index: 0, x: 0, y: 0, w: 1000, h: 500, primary: true }], devices: [
      { id: 'a', tile: { w: 50, h: 100 }, state: 'ready', place: { screen: 0, edge: 'top', at: 100 } },
      { id: 'b', tile: { w: 300, h: 100 }, state: 'ready', place: { screen: 0, edge: 'top', at: 150 } }] });
    expect(nudge(sh, 'a', 1)).toEqual({ screen: 0, edge: 'top', at: 450 });
  });
  test('not placed: nothing', () => {
    expect(nudge(one(), 'm', 1)).toBeNull();
  });
});

describe('the drawing', () => {
  test('fits the width: the screens, the devices on them and a margin, and maps back', () => {
    const v = view(one(), 1000, 1000);
    expect(v.w).toBeCloseTo(1000);
    expect(v.x).toBe(-256); // a tenth of the screen's width
    expect(v.y).toBe(-256);
    expect(v.x + v.w / v.scale).toBeCloseTo(2560 + 432 + 256); // the phone on the right, then the margin
    const r = toPx(v, tileRect(one().screens[0], 'right', 240, PHONE));
    expect(fromPx(v, { x: r.x, y: r.y })).toEqual({ x: 2560, y: 240 });
  });
  test('while a device is dragged, room for it on every side', () => {
    const v = view(one(), 1000, 1000, MAC);
    expect(v.x).toBe(-1920 - 128);
    expect(v.y).toBe(-1080 - 128);
  });
  test('a short height wins over the width', () => {
    const v = view(one(), 10000, 100);
    expect(v.h).toBeCloseTo(100);
    expect(v.w).toBeLessThan(10000);
  });
  test('no screens: nothing to draw', () => {
    expect(view(normShare({}), 500, 300).scale).toBe(0);
  });
});

describe('words', () => {
  test('where a device is', () => {
    expect(whereWords(one(), { screen: 0, edge: 'right', at: 0 })).toBe('Right of this PC’s screen');
    expect(whereWords(two(), { screen: 1, edge: 'top', at: 0 })).toBe('Above screen 2');
    expect(whereWords(one(), { screen: 0, edge: 'left', at: 0 }, 'this Mac')).toBe('Left of this Mac’s screen');
    expect(whereWords(one())).toBe('Not placed');
  });
  test('a screen reader hears the device, its side and its state', () => {
    const s = { ...one(), now: 'p' };
    expect(deviceLabel(s, s.devices[0])).toBe('Pixel 9, phone. Right of this PC’s screen. Ready. The mouse is on it now.');
    expect(deviceLabel(s, s.devices[1])).toBe('Studio Mac, PC. Not placed. That PC will ask the first time the mouse arrives.');
  });
});

describe('Settings search finds the page', () => {
  test('by mouse, keyboard, cursor, copy paste and arrange', async () => {
    const { hereOf, searchPages, settingsItems, pageParts } = await import('../src/lib/settings');
    const host = { mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello' };
    const items = settingsItems(host), here = hereOf(host);
    for (const q of ['mouse', 'keyboard', 'cursor', 'copy paste', 'arrange', 'ctrl alt esc'])
      expect(searchPages(q, items, here).map((h) => h.page), q).toContain('feature:screen'); // Screens and control
    expect(pageParts('feature:sharemouse', items, here)).toContain('ShareMouse'); // the old page id: Screens and control's
    // a Mac shares its own mouse too (SHAREX-CONTRACT 3): the same rows, and what it must allow first
    const mac = settingsItems({ mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID' });
    expect(mac.filter((i) => i.feat === 'sharemouse').map((i) => i.anchor)).toEqual(['share-needs', 'share-how', 'share-back', 'share-arrange', 'share-pointer', 'share-scroll']); // the page's one switch is its switch
    for (const q of ['control option esc', 'input monitoring']) expect(searchPages(q, mac, hereOf({ mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID' })).map((h) => h.page), q).toContain('feature:screen');
  });
});

// CTRL-CONTRACT 3: a phone says how this PC controls it ("via") and, in "setup", which way needs it ("why").
describe('phones: the way of control', () => {
  const ph = (extra: Record<string, unknown>) => normShare({ screens: [{ index: 0, x: 0, y: 0, w: 2560, h: 1440 }],
    devices: [{ id: 'p', name: 'Pixel', kind: 'phone', tile: PHONE, state: 'setup', ...extra }] }).devices[0];
  test('via and why are read for phones only, why only in setup', () => {
    expect(ph({ via: 'app', why: 'app' })).toMatchObject({ via: 'app', why: 'app' });
    expect(ph({ via: 'adb', why: 'nope' })).toMatchObject({ via: 'adb' });
    expect(ph({ via: 'adb', why: 'nope' }).why).toBeUndefined();
    expect(ph({ state: 'ready', via: 'app', why: 'app' }).why).toBeUndefined();
    expect(normShare({ devices: [{ id: 'm', kind: 'pc', via: 'app', state: 'setup', why: 'app' }] }).devices[0]).not.toHaveProperty('via');
  });
  test('the setup line says which way needs setting up', () => {
    expect(stateWords(ph({ via: 'app', why: 'app' })).line).toBe('On the phone, turn on Control from your PC');
    expect(stateWords(ph({ via: 'adb', why: 'adb' })).line).toBe('Set up Wireless debugging for this phone');
    expect(stateWords(ph({})).line).toBe('Set up Phone screen for this phone'); // an older agent
    expect(stateWords({ kind: 'phone', state: 'update' }).line).toBe('Update Orbithread on this phone');
    const s = normShare({ screens: [{ index: 0, x: 0, y: 0, w: 2560, h: 1440 }], devices: [{ id: 'p', name: 'Pixel', kind: 'phone', tile: PHONE, state: 'setup', via: 'app', why: 'app' }] });
    expect(deviceLabel(s, s.devices[0])).toBe('Pixel, phone. Not placed. On the phone, turn on Control from your PC.');
  });
  test('no limit on how many: twelve devices round two screens, and forty phones round a wide wall', () => {
    const t = two(), devs: any[] = [], put = (id: string, kind: 'pc' | 'phone', tile: { w: number; h: number }, screen: number, edge: string, at: number) =>
      devs.push({ id, name: id, kind, tile, state: 'ready', place: { screen, edge, at } });
    const LAPTOP = { w: 1536, h: 960 };
    put('mac', 'pc', MAC, 0, 'left', 180); put('laptop', 'pc', LAPTOP, 0, 'top', 0); put('p1', 'phone', PHONE, 0, 'top', 1600); put('p2', 'phone', PHONE, 0, 'top', 2080);
    put('office', 'pc', MAC, 0, 'bottom', 0); put('p3', 'phone', PHONE, 0, 'bottom', 2048);
    for (let i = 0; i < 4; i++) put(`q${i}`, 'phone', PHONE, 1, 'top', i * 480);
    put('work', 'pc', LAPTOP, 1, 'right', 60); put('p4', 'phone', PHONE, 1, 'bottom', 240); put('p5', 'phone', PHONE, 1, 'bottom', 960);
    const s = normShare({ can: true, on: true, screens: t.screens, devices: devs });
    expect(s.devices.length).toBe(13);
    const j = judge(s, placesOf(s.devices));
    expect('places' in j && j.places.length).toBe(13);
    // a wide wall of screens: forty phones along their tops
    const wall = Array.from({ length: 10 }, (_, i) => ({ index: i, x: i * 1920, y: 0, w: 1920, h: 1080, primary: i === 0 }));
    const many = normShare({ can: true, on: true, screens: wall, devices: Array.from({ length: 40 }, (_, i) => ({ id: `x${i}`, kind: 'phone', tile: PHONE, state: 'ready' })) });
    let sh = many;
    for (const d of many.devices) { const p = firstFree(sh, d.id); expect(p, d.id).not.toBeNull(); sh = { ...sh, devices: withPlace(sh.devices, d.id, p) }; }
    const all = judge(sh, placesOf(sh.devices));
    expect('places' in all && all.places.length).toBe(40);
  });
});

describe('names beside small devices', () => {
  test('a name goes inside the screen beside its device', () => {
    expect(capRect({ x: 0, y: 0, w: 20, h: 40 }, 'left', 'Pixel')).toMatchObject({ x: 24, y: 13 });
    expect(capRect({ x: 100, y: 0, w: 20, h: 40 }, 'right', 'Pixel').x).toBeLessThan(96);
    expect(capRect({ x: 0, y: 0, w: 20, h: 40 }, 'top', 'Pixel').y).toBe(44);
  });
  test('names that would run into each other or a label are left out, first come first', () => {
    const a = { id: 'a', r: { x: 0, y: 0, w: 50, h: 14 } }, b = { id: 'b', r: { x: 30, y: 0, w: 50, h: 14 } }, c = { id: 'c', r: { x: 0, y: 40, w: 50, h: 14 } };
    expect([...fitCaps([a, b, c], [])]).toEqual(['a', 'c']);
    expect([...fitCaps([a, b, c], [{ x: 0, y: 38, w: 10, h: 10 }])]).toEqual(['a']);
  });
});

describe('scroll speed', () => {
  test('is 100% until it is set, and stays in range', () => {
    expect(normShare({ can: true }).scroll).toBe(100);
    expect(normShare({ can: true, scroll: 250 }).scroll).toBe(250);
    expect(normShare({ can: true, scroll: 9999 }).scroll).toBe(400);
    expect(scrollLine(250, 'this Mac')).toBe('250% on your other devices. Scrolling on this Mac stays as it is.');
  });
});

describe('pointer size', () => {
  test('is read as a whole number in range', () => {
    expect(normShare({ can: true }).pointer).toBe(0);
    expect(normShare({ can: true, pointer: 5 }).pointer).toBe(5);
    expect(normShare({ can: true, pointer: 99 }).pointer).toBe(15);
    expect(normShare({ can: true, pointer: 'x' }).pointer).toBe(0);
  });
  test('says what happens on disconnect', () => {
    expect(pointerLine(5)).toContain('goes back to its own size');
    expect(pointerLine(0)).toContain('its own size');
  });
});
