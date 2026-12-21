// SPDX-License-Identifier: GPL-3.0-or-later
// Home's devices (lib/homedevices.ts): grouped by kind, accessories inside their host, and the Rings geometry.
import { describe, expect, test } from 'vitest';
import { BUBBLE_MAX, BUBBLE_MIN, ORBIT_MAX, ORBIT_MIN, deviceGroups, orbit, orbitFits, orbitSlots, orbiting } from '../src/lib/homedevices';
import type { Device } from '../src/lib/types';

const d = (id: string, x: Partial<Device>): Device => ({ id, name: id, online: true, ...x } as Device);
const self = d('me', { kind: 'pc', source: 'self', agent: true });

describe('deviceGroups', () => {
  test('this computer, phones, computers, the rest, offline, peers without Orbithread', () => {
    const g = deviceGroups([
      d('tab', { kind: 'tablet', source: 'report' }), d('lap', { kind: 'laptop', source: 'agent', agent: true }), self,
      d('pix', { kind: 'phone', source: 'report' }), d('buds', { kind: 'earbuds', source: 'accessory', parentId: 'pix' }),
      d('mouse', { kind: 'mouse', source: 'accessory', parentId: 'me' }), d('cam', { kind: 'camera', source: 'report' }),
      d('old', { kind: 'pc', source: 'agent', agent: true, online: false, lastSeen: '2026-12-01T00:00:00Z' }),
      d('older', { kind: 'phone', source: 'report', online: false, lastSeen: '2026-11-01T00:00:00Z' }),
      d('nas', { source: 'tailscale' }), d('hidden', { kind: 'phone', source: 'report', hidden: true } as Partial<Device>),
    ], 'me');
    expect(g.self!.d.id).toBe('me');
    expect(g.self!.kids.map((k) => k.id)).toEqual(['mouse']);
    expect(g.phones.map((h) => h.d.id)).toEqual(['pix', 'tab']);
    expect(g.phones[0].kids.map((k) => k.id)).toEqual(['buds']);
    expect(g.computers.map((h) => h.d.id)).toEqual(['lap']);
    expect(g.more.map((h) => h.d.id)).toEqual(['cam']);
    expect(g.offline.map((h) => h.d.id)).toEqual(['old', 'older']); // most recently seen first
    expect(g.other.map((x) => x.id)).toEqual(['nas']);
    expect(g.count).toBe(6);
    expect(orbiting(g).map((h) => h.d.id)).toEqual(['pix', 'tab', 'lap', 'cam', 'old', 'older']);
  });
  test('an accessory whose host is not listed stands on its own', () => {
    const g = deviceGroups([self, d('buds', { kind: 'earbuds', source: 'accessory', parentId: 'gone' })], 'me');
    expect(g.more.map((h) => h.d.id)).toEqual(['buds']);
  });
  test('this computer stays first even when a stale row calls it offline', () => {
    const g = deviceGroups([{ ...self, online: false }, d('pix', { kind: 'phone', source: 'report' })], 'me');
    expect(g.self!.d.id).toBe('me');
    expect(g.offline).toEqual([]);
  });
  test('nothing, or junk: empty groups', () => {
    const g = deviceGroups(null as never, 'me');
    expect(g).toMatchObject({ self: null, phones: [], computers: [], more: [], offline: [], other: [], count: 0 });
  });
});

describe('orbit', () => {
  test('the stage is clamped; the names need ORBIT_MIN', () => {
    expect(orbit([0], 0, 200).size).toBe(ORBIT_MIN);
    expect(orbit([0], 0, 5000).size).toBe(ORBIT_MAX);
    expect(orbit([0], 0, NaN).size).toBe(ORBIT_MIN);
    expect(orbitFits(ORBIT_MIN - 1)).toBe(false);
    expect(orbitFits(ORBIT_MIN)).toBe(true);
  });
  test('the first host at 12 o\'clock, the rest clockwise; two sit left and right', () => {
    const o = orbit([0, 0, 0, 0], 0, 520);
    expect(o.hosts.map((h) => h.angle)).toEqual([270, 0, 90, 180]);
    expect(o.hosts[0].x).toBeCloseTo(0);
    expect(o.hosts[0].y).toBeLessThan(0);
    expect(orbit([0, 0], 0, 520).hosts.map((h) => h.angle)).toEqual([180, 0]);
  });
  test('more hosts than slots: the rest are counted, bubbles stay within bounds and keep a gap', () => {
    const n = 14, o = orbit(Array(n).fill(1), 2, 600);
    expect(o.shown).toBe(orbitSlots(600));
    expect(o.more).toBe(n - orbitSlots(600));
    expect(o.bubble).toBeGreaterThanOrEqual(BUBBLE_MIN);
    expect(o.bubble).toBeLessThanOrEqual(BUBBLE_MAX);
    const [a, b] = o.hosts;
    expect(Math.hypot(a.x - b.x, a.y - b.y)).toBeGreaterThan(o.bubble);
    expect(o.selfMoons).toHaveLength(2);
    expect(orbitSlots(500)).toBe(8);
  });
  test('everything stays on the stage, moons included', () => {
    for (const size of [ORBIT_MIN, 520, ORBIT_MAX]) {
      const o = orbit([3, 0, 2, 1, 4, 0, 1, 2], 3, size), edge = o.size / 2;
      for (const h of o.hosts) {
        expect(Math.abs(h.x) + o.bubble / 2).toBeLessThanOrEqual(edge);
        expect(Math.abs(h.y) + o.bubble / 2).toBeLessThanOrEqual(edge);
        for (const m of h.moons) expect(Math.max(Math.abs(m.x), Math.abs(m.y)) + o.moon / 2).toBeLessThanOrEqual(edge);
      }
    }
  });
  test('names go under the bubble in the upper half, over it in the lower', () => {
    const o = orbit([0, 0, 0, 0], 0, 520);
    expect(o.hosts.map((h) => h.labelAbove)).toEqual([false, false, true, false]);
  });
});
