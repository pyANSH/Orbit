// SPDX-License-Identifier: GPL-3.0-or-later
// Another PC on the plane (lib/sharemouse.ts "the plane"): dropped anywhere, it comes to lie on nothing and against a
// screen, and lines up when it nearly does.
import { describe, expect, it } from 'vitest';
import { alongOf, firstSpot, isPlaced, normShare, nudgeSpot, placesOf, rectsOf, settle, settleScreen, spotOnSide, spotsOf, touchOf, view, whereOf, withScreen, withSpot, type Share } from '../src/lib/sharemouse';

// A MacBook (2940 × 1912, primary) with a monitor (3840 × 2160) above it, left sides in line, and a Windows PC whose
// one 1920 × 1080 monitor is 3840 × 2160 of this Mac's pixels.
const mac = (spot?: { x: number; y: number }): Share => normShare({
  can: true, on: true, how: 'edge', needs: [],
  screens: [{ index: 0, x: 0, y: 0, w: 2940, h: 1912, primary: true }, { index: 1, x: 0, y: -2160, w: 3840, h: 2160 }],
  devices: [{ id: 'win', name: 'SATA', kind: 'pc', os: 'windows', state: 'ready', free: true, tile: { w: 3840, h: 2160 }, displays: [{ x: 0, y: 0, w: 3840, h: 2160 }], ...(spot ? { spot } : {}) },
    { id: 'ph', name: 'Pixel', kind: 'phone', os: 'android', state: 'ready', tile: { w: 432, h: 960 }, place: { screen: 0, edge: 'left', at: 100 } }],
});

describe('another PC on the plane', () => {
  it('reads a PC as free, with its displays and where it lies', () => {
    const sh = mac({ x: 3840, y: -2160 });
    const win = sh.devices[0];
    expect(win.free && win.spot).toEqual({ x: 3840, y: -2160 });
    expect(isPlaced(sh, win)).toBe(true);
    expect(isPlaced(mac(), mac().devices[0])).toBe(false);
    expect(rectsOf(sh, win)).toEqual([{ x: 3840, y: -2160, w: 3840, h: 2160 }]);
    expect(spotsOf(sh.devices)).toEqual([{ id: 'win', x: 3840, y: -2160 }]);
    expect(placesOf(sh.devices)).toEqual([{ id: 'ph', screen: 0, edge: 'left', at: 100 }]);
    expect(touchOf(sh, win)).toEqual({ screen: 1, edge: 'right', run: 2160 });
    expect(whereOf(sh, win, 'this Mac')).toBe('Right of screen 2');
    const v = view(sh, 800, 400);
    expect(v.x).toBeLessThan(0);
    expect(v.x + 800 / v.scale).toBeGreaterThan(7680);
  });

  it('stays where it is dropped when it touches a screen and lies on nothing', () => {
    expect(settle(mac(), 'win', { x: 3840, y: -2000 })).toEqual({ x: 3840, y: -2000 });
  });

  it('lines up with the screen beside it when it nearly does', () => {
    expect(settle(mac(), 'win', { x: 3870, y: -2130 }, 50)).toEqual({ x: 3840, y: -2160 });
  });

  it('moves off a screen it was dropped on', () => {
    const p = settle(mac(), 'win', { x: 3000, y: -2100 })!;
    const sh = mac(p);
    const [r] = rectsOf(sh, sh.devices[0]);
    for (const s of sh.screens) expect(Math.min(r.x + r.w, s.x + s.w) - Math.max(r.x, s.x) > 0 && Math.min(r.y + r.h, s.y + s.h) - Math.max(r.y, s.y) > 0).toBe(false);
    expect(touchOf(sh, sh.devices[0])).not.toBeNull();
  });

  it('comes to the nearest screen when dropped far away', () => {
    const p = settle(mac(), 'win', { x: 9000, y: -2160 })!;
    expect(p).toEqual({ x: 3840, y: -2160 });
    expect(settle(mac(), 'win', { x: 200, y: 6000 })).toEqual({ x: 200, y: 1912 });
  });

  it('places, moves by keys and takes off', () => {
    const sh = mac();
    expect(firstSpot(sh, 'win')).toEqual({ x: 2940, y: 0 }); // right of the primary screen, tops in line
    expect(spotOnSide(sh, 'win', 1, 'right')).toEqual({ x: 3840, y: -2160 });
    expect(spotOnSide(sh, 'win', 0, 'top')).toBeNull(); // the monitor is there
    const at = mac({ x: 3840, y: -2160 });
    expect(nudgeSpot(at, 'win', 0, 1)).toEqual({ x: 3840, y: -2136 });
    expect(spotsOf(withSpot(at.devices, 'win', null))).toEqual([]);
  });
});

// This Mac's own screens are dragged too, where the agent says the system lets it ("arrange").
describe("this PC's own screens", () => {
  const sh = mac({ x: 3840, y: -2160 }); // the PC right of the monitor, tops in line

  it('says so only when the agent does, and there is more than one screen', () => {
    expect(sh.arrange).toBeUndefined();
    expect(normShare({ can: true, arrange: true, screens: [{ index: 0, w: 10, h: 10 }, { index: 1, x: 10, w: 10, h: 10 }] }).arrange).toBe(true);
    expect(normShare({ can: true, arrange: true, screens: [{ index: 0, w: 10, h: 10 }] }).arrange).toBeUndefined();
  });

  it('puts the MacBook under the middle of the monitor and the PC when it is dropped near there', () => {
    // the two above span 0 to 7680: the middle is where they meet, 3840; the MacBook is 2940 wide
    expect(settleScreen(sh, 0, { x: 2400, y: 20 }, 60)).toEqual({ x: 2370, y: 0 });
  });

  it('keeps a screen against another screen and off everything', () => {
    // dropped far below: back against the monitor's lower side
    expect(settleScreen(sh, 0, { x: 500, y: 900 })).toEqual({ x: 500, y: 0 });
    // dropped under the PC alone: a screen has to lie against a screen, so as far right as still does
    const p = settleScreen(sh, 0, { x: 5000, y: 0 })!;
    expect(p.y).toBe(0);
    expect(p.x).toBeLessThanOrEqual(3840 - 96);
    // dropped on the monitor: off it
    const q = settleScreen(sh, 0, { x: 400, y: -500 })!;
    expect(q.y === 0 || q.x >= 3840 || q.x <= -2940 || q.y <= -2160 - 1912).toBe(true);
    expect(settleScreen(normShare({ can: true, screens: [{ index: 0, w: 100, h: 100 }] }), 0, { x: 5, y: 5 })).toBeNull();
  });

  it('takes along the PC that lies against the moved screen alone', () => {
    expect(alongOf(sh, 1)).toEqual(['win']);
    expect(alongOf(sh, 0)).toEqual([]);
    // the monitor moves left: the PC comes with it, so it doesn't stop the monitor
    const to = settleScreen(sh, 1, { x: -900, y: -2160 })!;
    expect(to).toEqual({ x: -900, y: -2160 });
    const next = withScreen(sh, 1, to);
    expect(next.screens[1]).toMatchObject({ x: -900, y: -2160 });
    expect(next.devices[0].spot).toEqual({ x: 2940, y: -2160 });
    // the PC against both screens goes with neither
    const both = withScreen(sh, 0, { x: 2370, y: 0 });
    expect(alongOf(both, 0)).toEqual([]);
    expect(alongOf(both, 1)).toEqual([]);
    expect(both.devices[0].spot).toEqual({ x: 3840, y: -2160 });
  });
});
