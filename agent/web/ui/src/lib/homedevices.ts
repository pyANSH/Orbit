// SPDX-License-Identifier: GPL-3.0-or-later
// The board’s devices, as the kinds of thing they are: this computer, the phones, the other computers, whatever else is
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
