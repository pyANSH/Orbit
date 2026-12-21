// SPDX-License-Identifier: GPL-3.0-or-later
// Home's devices, as the kinds of thing they are: this computer, the phones, the other computers, whatever else is
// online, and what is offline; each with its accessories. And the geometry of the Rings style: this computer in the
// middle, the others on one orbit around it, their accessories as small moons beside them.
// Pure; covered by test/homedevices.test.ts.
import { orderDevices } from './core';
import { isSelf } from './devices';
import type { Device } from './types';

/** A device with the accessories that belong to it. */
export interface Host { d: Device; kids: Device[] }
export interface DeviceGroups {
  self: Host | null;
  phones: Host[]; // online phones and tablets
  computers: Host[]; // the other online computers
  more: Host[]; // anything else online (an accessory whose host isn't listed, a kind Orbit doesn't know)
  offline: Host[]; // most recently seen first
  other: Device[]; // plain Tailscale peers without Orbit
  count: number; // every host but this computer
}

const computerish = (d: Device) => !!d.agent || /^(pc|laptop|server)$/.test(String(d.kind || ''));
const phoneish = (d: Device) => d.kind === 'phone' || d.kind === 'tablet';

/** deviceGroups: lib/core.ts orderDevices' order (state only, so an update that changes nothing moves nothing), split by kind. */
export function deviceGroups(devices: Device[], selfId: string): DeviceGroups {
  const g = orderDevices((Array.isArray(devices) ? devices : []).filter((d) => d && !d.hidden), selfId);
  const host = (d: Device): Host => ({ d, kids: ((g.kids.get(d.id) || []) as Device[]).filter((k) => !k.hidden) });
  const out: DeviceGroups = { self: null, phones: [], computers: [], more: [], offline: [], other: g.other as Device[], count: 0 };
  for (const d of g.online as Device[]) {
    if (isSelf(d, selfId)) { if (!out.self) out.self = host(d); else out.computers.push(host(d)); continue; }
    (d.parentId || d.source === 'accessory' ? out.more : phoneish(d) ? out.phones : computerish(d) ? out.computers : out.more).push(host(d));
  }
  for (const d of g.offline as Device[]) {
    // this computer is never "offline" to itself: a row that says so (a stale snapshot) still leads the page
    if (isSelf(d, selfId) && !out.self) out.self = host(d); else out.offline.push(host(d));
  }
  out.count = out.phones.length + out.computers.length + out.more.length + out.offline.length;
  return out;
}

/** Every host but this computer, in page order (the Rings style's orbit, the One line style). */
export const orbiting = (g: DeviceGroups): Host[] => [...g.phones, ...g.computers, ...g.more, ...g.offline];

// ---- Rings ----
export interface Pt { x: number; y: number }
export interface OrbitHost { x: number; y: number; angle: number; labelAbove: boolean; moons: Pt[] }
/**
 * Sizes and places in px, relative to the stage's centre (x right, y down). centre / bubble / moon: diameters of
 * this computer's ring, a host's and an accessory's; radius: the orbit. shown: how many hosts are on the orbit; the
 * rest (more) are listed under it. selfMoons: this computer's accessories, on a small arc over it.
 */
export interface Orbithread { size: number; centre: number; bubble: number; moon: number; radius: number; shown: number; more: number; hosts: OrbitHost[]; selfMoons: Pt[] }

export const ORBIT_MIN = 440, ORBIT_MAX = 600;
/** Narrower than this the orbit has no room for the names: the Rings style draws Groups instead (the phone falls back the same way). */
export const orbitFits = (width: number) => width >= ORBIT_MIN;
export const BUBBLE_MIN = 40, BUBBLE_MAX = 64;
const MOON_MAX_FAN = 150; // degrees a host's moons may spread over, on its outer side
const round = (n: number) => Math.round(n * 10) / 10;
const polar = (r: number, deg: number): Pt => ({ x: round(r * Math.cos((deg * Math.PI) / 180)), y: round(r * Math.sin((deg * Math.PI) / 180)) });

/** How many hosts fit on the orbit of a stage this wide before the rest go to the list. */
export const orbitSlots = (size: number) => (size >= 580 ? 10 : 8); // ten only where neighbours' names keep apart

/**
 * orbit: lays `kids.length` hosts (kids[i] = how many accessories host i has) around this computer in a square
 * stage `width` px wide (clamped to ORBIT_MIN..ORBIT_MAX; see orbitFits). The first host sits at 12 o'clock, the rest clockwise;
 * two hosts sit left and right. Bubbles shrink as hosts grow so neighbours keep a gap.
 */
export function orbit(kids: number[], selfKids: number, width: number): Orbithread {
  const size = Math.max(ORBIT_MIN, Math.min(ORBIT_MAX, Math.floor(Number.isFinite(width) ? width : ORBIT_MIN)));
  const slots = orbitSlots(size), n = Math.min(kids.length, slots), more = kids.length - n;
  const centre = Math.round(Math.max(72, Math.min(112, size * 0.2)));
  const moon = 30;
  // the orbit leaves room outside it for a bubble, its moons and a name
  let bubble = BUBBLE_MAX, radius = 0;
  for (let k = 0; k < 4; k++) {
    radius = size / 2 - bubble / 2 - moon - 14;
    const chord = n > 1 ? 2 * radius * Math.sin(Math.PI / n) : Infinity;
    bubble = Math.max(BUBBLE_MIN, Math.min(BUBBLE_MAX, chord - 44));
  }
  bubble = Math.round(bubble);
  radius = round(size / 2 - bubble / 2 - moon - 14);
  const start = n === 2 ? 180 : -90, moonDist = bubble / 2 + moon / 2 + 5;
  const hosts: OrbitHost[] = [];
  for (let i = 0; i < n; i++) {
    const angle = start + (360 * i) / n, at = polar(radius, angle), m = Math.max(0, Math.floor(kids[i] || 0));
    const step = m > 1 ? Math.min(46, MOON_MAX_FAN / (m - 1)) : 0;
    const moons = Array.from({ length: m }, (_, j) => { const p = polar(moonDist, angle + (j - (m - 1) / 2) * step); return { x: round(at.x + p.x), y: round(at.y + p.y) }; });
    // the name goes on the side away from the moons: under the bubble in the upper half, over it in the lower
    hosts.push({ x: at.x, y: at.y, angle: round(((angle % 360) + 360) % 360), labelAbove: Math.sin((angle * Math.PI) / 180) > 0.35, moons });
  }
  const sk = Math.max(0, Math.floor(selfKids || 0)), sStep = sk > 1 ? Math.min(44, 170 / (sk - 1)) : 0;
  const selfMoons = Array.from({ length: sk }, (_, j) => polar(centre / 2 + moon / 2 + 6, -90 + (j - (sk - 1) / 2) * sStep));
  return { size, centre, bubble, moon, radius, shown: n, more, hosts, selfMoons };
}
