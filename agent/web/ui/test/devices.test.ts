// SPDX-License-Identifier: GPL-3.0-or-later
// Device semantics: capabilities, the tile's primary action, meta lines, left-behind, trust levels, Home order.
import { describe, expect, test } from 'vitest';
import { FIND_HUB_URL, TRUST_LEVELS, TRUST_TEXT, can, canMirror, capsOf, deviceFeature, deviceStrip, clock, homeList, hostLabel, isFindHub, kindIcon, leftBehind, metaLine, normMac, pairedTitle, pendingText, primaryOf, spotMap, trustHint, trustOf, trustPerms } from '../src/lib/devices';
import { orderDevices } from '../src/lib/core';
import type { Device } from '../src/lib/types';

const SELF = 'self';
const PC_ACTS = ['shutdown', 'restart', 'sleep', 'lock', 'screen_off', 'play_pause', 'volume_set', 'ring', 'screen', 'wake', 'keep_awake_on'];
const desk: Device = { id: SELF, name: 'Desk', kind: 'pc', source: 'self', agent: true, online: true, actions: PC_ACTS.filter((a) => a !== 'wake') };
const lap: Device = { id: 'lap', name: 'Laptop', kind: 'laptop', source: 'agent', agent: true, online: true, actions: PC_ACTS };
const phone: Device = { id: 'px', name: 'Pixel', kind: 'phone', source: 'report', online: true, actions: ['ring', 'ring_stop', 'sms', 'call'] };
const buds: Device = { id: 'acc:b', name: 'Buds', kind: 'earbuds', source: 'accessory', parentId: 'px', online: true, connected: true, actions: ['ring'] };
const PROTO = ['constructor', '__proto__', 'toString', 'hasOwnProperty', 'valueOf'];

describe('device page', () => {
  test('only the open accessory joins its host, and network devices remain reachable', () => {
    const nas = { id:'nas', source:'tailscale' }, watch = { ...buds, id:'watch' };
    const rows = orderDevices([nas, buds, phone, desk, watch], SELF);
    expect(deviceStrip(rows, phone)).toEqual([desk, phone, nas]);
    expect(deviceStrip(rows, buds)).toEqual([desk, phone, buds, nas]);
    expect(deviceStrip(orderDevices([desk, buds], SELF), buds)).toEqual([desk, buds]);
  });
  test('a switch on either side can disable an action, older peers rely on local switches', () => {
    expect(deviceFeature(lap, 'files', true)).toBe(true);
    expect(deviceFeature(lap, 'files', false)).toBe(false);
    expect(deviceFeature({ ...lap, features:{ on:[], off:['files'] } }, 'files', true)).toBe(false);
  });
  test('iPhones and unpaired Android phones do not offer adb', () => {
    expect(canMirror({ ...phone, os:'ios' })).toBe(false);
    expect(canMirror({ ...phone, note:'not paired' })).toBe(false);
    expect(canMirror(phone)).toBe(true);
  });
});

describe('capabilities', () => {
  test('server caps win; older agents derive them from actions', () => {
    expect([...capsOf({ ...lap, caps: ['power', 'ring'] }, SELF)]).toEqual(['power', 'ring']);
    const c = capsOf(lap, SELF);
    for (const k of ['power', 'volume', 'ring', 'send', 'remote', 'screen', 'wake']) expect(c.has(k)).toBe(true);
    expect(capsOf(desk, SELF).has('send')).toBe(false); // nothing to send to yourself
    expect(capsOf(desk, SELF).has('screen')).toBe(false);
    expect(capsOf(phone, SELF).has('calls')).toBe(true);
    expect(capsOf({ ...lap, caps: [1, 'ring'] as unknown as string[] }, SELF).has('ring')).toBe(true);
  });
  test('can: wake only offline, ring never on this PC, others only online', () => {
    expect(can(lap, 'wake', SELF)).toBe(false);
    expect(can({ ...lap, online: false }, 'wake', SELF)).toBe(true);
    expect(can(desk, 'ring', SELF)).toBe(false);
    expect(can({ ...lap, online: false }, 'lock', SELF)).toBe(false);
    expect(can({ ...phone, online: false }, 'ring', SELF)).toBe(true); // phones take messages through their inbox
    expect(can({ ...lap, note: 'not paired' }, 'lock', SELF)).toBe(false);
  });
});

describe('primary action', () => {
  test('server pick when usable, else: wake / play_pause / lock / ring', () => {
    expect(primaryOf({ ...lap, primary: 'sleep' }, SELF)).toBe('sleep');
    expect(primaryOf({ ...lap, primary: 'sleep', online: false }, SELF)).toBe('wake'); // stale pick
    expect(primaryOf({ ...lap, online: false }, SELF)).toBe('wake');
    expect(primaryOf({ ...lap, media: { state: 'playing' } }, SELF)).toBe('play_pause');
    expect(primaryOf(lap, SELF)).toBe('lock');
    expect(primaryOf(desk, SELF)).toBe('lock');
    expect(primaryOf(phone, SELF)).toBe('ring');
    expect(primaryOf({ ...phone, media: { state: 'playing' } }, SELF)).toBe('play_pause');
    expect(primaryOf(buds, SELF)).toBe('ring');
    // a PC's mouse: no ring, no button; its headphones: ring
    const mouse: Device = { id: 'acc:bt:m', kind: 'mouse', source: 'accessory', parentId: SELF, online: true, connected: true, actions: [], caps: [] };
    expect(primaryOf(mouse, SELF)).toBe('');
    expect(primaryOf({ ...mouse, kind: 'headphones', actions: ['ring', 'ring_stop'], caps: ['ring'], primary: 'ring' }, SELF)).toBe('ring');
    expect(kindIcon({ kind: 'tag' })).toBe('tag');
    expect(kindIcon({ kind: 'controller' })).toBe('gamepad');
    expect(primaryOf({ id: 'ts:x', source: 'tailscale', online: true }, SELF)).toBe('');
  });
});

describe('lines', () => {
  const at = Date.parse('2026-11-02T10:00:00Z');
  test('metaLine', () => {
    expect(metaLine({ ...lap, network: { type: 'wifi', ssid: 'Home', latencyMs: 18.4 } }, at)).toBe('Home · 18 ms');
    expect(metaLine({ ...lap, network: { type: 'ethernet' }, via: 'lan' }, at)).toBe('Ethernet · via home network');
    expect(metaLine({ ...lap, online: false, lastSeen: new Date(at - 2 * 3600e3).toISOString() }, at)).toBe('Seen 2 h ago');
    // Orbit turned off there (PROTOCOL 11.1): "Off", not when it was last seen; an older agent sends no "off"
    expect(metaLine({ ...phone, online: false, off: true, lastSeen: new Date(at - 2 * 3600e3).toISOString() }, at)).toBe('Off');
    expect(metaLine({ ...lap, online: false, off: true }, at)).toBe('Off');
    expect(metaLine({ ...lap, online: true, off: true, network: { type: 'ethernet' } }, at)).toBe('Ethernet'); // online wins
    expect(metaLine(buds, at, 'Pixel')).toBe('With Pixel');
    const t = new Date(at - 600e3).toISOString();
    expect(metaLine({ ...buds, connected: false, lastConnected: t }, at, 'this PC')).toBe(`Last connected ${clock(t, at)} · this PC`);
    expect(metaLine({ ...buds, connected: false, lastConnected: t }, at)).toBe(`Last connected ${clock(t, at)}`);
    expect(metaLine({ ...buds, connected: false }, at)).toBe('Not connected');
    expect(hostLabel(desk, SELF)).toBe('this PC');
    expect(hostLabel(desk, SELF, 'this Mac')).toBe('this Mac');
    expect(hostLabel(lap, SELF, 'this Mac')).toBe('Laptop');
    expect(hostLabel(null, SELF, 'this Mac')).toBe('');
    expect(hostLabel(phone, SELF)).toBe('Pixel');
    for (const k of PROTO) {
      const line = metaLine({ id: 'x', online: true, via: k, os: k, network: { type: k } }, at);
      expect(line).not.toContain('function');
      expect(line).not.toContain('[object');
    }
  });
  test('pendingText survives odd actions', () => {
    const at2 = Date.parse('2026-11-02T10:00:00Z'), when = new Date(at2 + 25 * 60000).toISOString();
    expect(pendingText({ pending: { action: 'shutdown', at: when } }, at2)).toMatch(/^Shuts down at .+ · in 25 min$/);
    for (const action of ['', ...PROTO, undefined, 5, null]) expect(() => pendingText({ pending: { action: action as string, at: when } }, at2)).not.toThrow();
    expect(pendingText({ pending: { action: '', at: when } }, at2)).toBe('');
    expect(pendingText({ pending: { action: 'shutdown', at: new Date(at2 - 1).toISOString() } }, at2)).toBe('');
  });
  test('leftBehind: a disconnected accessory with a position', () => {
    const t = new Date(at - 2 * 3600e3).toISOString();
    const lost = leftBehind({ ...buds, connected: false, location: { lat: 12.9, lon: 77.6, time: t } }, at);
    expect(lost).toEqual({ text: 'Left behind 2 h ago', map: 'https://maps.google.com/?q=12.9,77.6' });
    expect(leftBehind(buds, at)).toBeNull();
    expect(leftBehind({ ...lap, connected: false, location: { lat: 1, lon: 2 } }, at)).toBeNull();
    expect(leftBehind({ ...buds, connected: false, location: { lat: NaN, lon: 2 } }, at)).toBeNull();
    // a PC's accessory: no left-behind alert, just where it was
    const pcAcc = { ...buds, parentId: SELF, connected: false, location: { lat: 1, lon: 2, time: t } };
    expect(leftBehind(pcAcc, at, desk)).toBeNull();
    expect(leftBehind(pcAcc, at, lap)).toBeNull();
    expect(leftBehind(pcAcc, at, phone)).not.toBeNull();
    expect(spotMap(pcAcc)).toBe('https://maps.google.com/?q=1,2');
    expect(spotMap({ ...pcAcc, connected: true })).toBe('');
  });
  test('normMac', () => {
    expect(normMac('aa-bb-cc-dd-ee-ff')).toBe('AA:BB:CC:DD:EE:FF');
    expect(normMac('nope')).toBe('');
  });
});

describe('trust levels', () => {
  const names = ['power', 'media', 'ring', 'wake', 'notify', 'clipboard', 'files', 'telephony', 'location', 'scenes', 'relay', 'screen_view', 'screen_control'];
  test('trustPerms maps a level onto the v2 table', () => {
    const full = trustPerms('full', names), ctl = trustPerms('control', names), ask = trustPerms('ask', names);
    expect(full.clipboard).toBe('allow');
    expect(full.screen_view).toBe('ask');
    expect(ctl.power).toBe('allow');
    expect(ctl.relay).toBe('allow');
    expect(ctl.clipboard).toBe('deny');
    expect(ctl.telephony).toBe('deny');
    expect(ctl.screen_control).toBe('ask');
    expect(Object.values(ask).every((v) => v === 'ask')).toBe(true);
  });
  test('everything allows every permission, and reads back only when all allow', () => {
    const run = [...names, 'commands', 'approve', 'home', 'run_saved'];
    const all = trustPerms('everything', run);
    expect(Object.values(all).every((v) => v === 'allow')).toBe(true);
    expect(trustOf({ perms: all })).toBe('everything');
    expect(trustOf({ perms: { ...all, relay: 'deny' } })).toBe('everything'); // phones: relay doesn't apply
    expect(trustOf({ perms: { ...all, run_saved: 'deny' } })).toBe('full');
    expect(trustOf({ trust: 'everything', perms: {} })).toBe('everything');
    expect(TRUST_LEVELS[0]).toBe('everything');
  });
  test('trustOf reads the level back, custom when it matches none', () => {
    for (const lv of ['full', 'control', 'ask'] as const) expect(trustOf({ perms: trustPerms(lv, names) })).toBe(lv);
    expect(trustOf({ trust: 'control', perms: {} })).toBe('control');
    expect(trustOf({ perms: { ...trustPerms('full', names), relay: 'deny' } })).toBe('full'); // phones: relay doesn't apply
    expect(trustOf({ perms: { ...trustPerms('full', names), screen_view: 'allow' } })).toBe('full'); // "always allow" given
    expect(trustOf({ perms: { ...trustPerms('full', names), files: 'ask' } })).toBe('custom');
    expect(trustOf({ perms: {} })).toBe('custom');
    const talk = [...names, 'agent_prompt']; // no level turns it on, "ask" neither; given on its own it leaves the level
    for (const lv of ['full', 'control', 'ask'] as const) {
      expect(trustPerms(lv, talk).agent_prompt).toBe('deny');
      for (const d of ['allow', 'ask']) expect(trustOf({ perms: { ...trustPerms(lv, talk), agent_prompt: d } })).toBe(lv);
    }
    const run = [...names, 'run_saved']; // given on its own: off at every level but ask, and it never changes the level
    expect(trustPerms('full', run).run_saved).toBe('deny');
    expect(trustPerms('control', run).run_saved).toBe('deny');
    expect(trustOf({ perms: { ...trustPerms('full', run), run_saved: 'allow' } })).toBe('full');
    expect(trustOf({ perms: { ...trustPerms('ask', run), run_saved: 'allow' } })).toBe('custom');
  });
});

test('homeList: hosts in order, each followed by its accessories; hidden and tailscale peers apart', () => {
  const l = homeList([buds, phone, { ...lap, online: false, lastSeen: '2026-11-01T00:00:00Z' }, desk, { id: 'h', hidden: true, online: true, agent: true },
    { id: 'ts:n', source: 'tailscale', online: true }], SELF);
  expect(l.main.map((d) => d.id)).toEqual([SELF, 'px', 'acc:b', 'lap']);
  expect(l.other.map((d) => d.id)).toEqual(['ts:n']);
});

describe('home layout', async () => {
  const { masonry } = await import('../src/lib/layout');
  test('hosts go to the shortest column, accessories stay under their host', () => {
    const L = masonry([[{ id: 'desk', h: 170 }, { id: 'phones', h: 60 }], [{ id: 'lap', h: 170 }], [{ id: 'px', h: 170 }, { id: 'buds', h: 60 }, { id: 'watch', h: 60 }], [{ id: 'q', h: 170 }]], 410, 150, 10);
    expect(L.cols).toBe(2);
    const at = Object.fromEntries(L.items.map((i) => [i.id, [i.x, i.y]]));
    expect(at).toEqual({ desk: [0, 0], phones: [0, 180], lap: [210, 0], px: [210, 180], buds: [210, 360], watch: [210, 430], q: [0, 250] });
    expect(L.items[0].w).toBe(200);
    expect(L.height).toBe(490);
  });
  test('one column when narrow; nothing to place', () => {
    expect(masonry([[{ id: 'a', h: 10 }], [{ id: 'b', h: 10 }]], 200).items.map((i) => [i.x, i.y])).toEqual([[0, 0], [0, 20]]);
    expect(masonry([], 500)).toEqual({ items: [], cols: 3, height: 0 });
  });
});

describe('tags (PHONE-LINK 5)', () => {
  const fh: Device = { id: 'acc:fh:0a1b2c3d', name: 'JioTag Go', kind: 'tag', source: 'accessory', parentId: 'px', online: false, connected: false,
    actions: [], caps: ['findhub'], primary: 'find' };
  const keys: Device = { id: 'acc:bt:140000006A21', name: 'Keys', kind: 'tag', source: 'accessory', parentId: 'px', online: true, connected: true,
    battery: { level: 80 }, actions: ['ring', 'ring_stop'], caps: ['ring'], primary: 'ring' };
  test('a Find Hub tag: Find (opens Find Hub), "In Find Hub", tag icon, no map, never ring', () => {
    expect(isFindHub(fh)).toBe(true);
    expect(primaryOf(fh, SELF)).toBe('find');
    expect(primaryOf({ ...fh, primary: undefined }, SELF)).toBe('find'); // the caps decide
    expect(metaLine(fh, Date.now(), 'Pixel')).toBe('In Find Hub');
    expect(kindIcon(fh)).toBe('tag');
    expect(spotMap(fh)).toBe('');
    expect(can(fh, 'ring', SELF)).toBe(false);
    expect(FIND_HUB_URL).toBe('https://www.google.com/android/find');
  });
  test('a plain Bluetooth tag rings like any accessory while in range', () => {
    expect(isFindHub(keys)).toBe(false);
    expect(primaryOf(keys, SELF)).toBe('ring');
    expect(primaryOf({ ...keys, online: false, connected: false, actions: [], caps: [], primary: undefined }, SELF)).toBe('');
    expect(metaLine(keys, Date.now(), 'Pixel')).toBe('With Pixel');
  });
});

test('pairedTitle keeps the count only once something is paired', () => {
  expect(pairedTitle(0, 32)).toBe('Paired devices');
  expect(pairedTitle(null, 32)).toBe('Paired devices');
  expect(pairedTitle(2, 1000)).toBe('2 paired'); // no limit shown
});

test('trustHint names this computer for "ask"', () => {
  expect(trustHint('ask')).toBe('A prompt on this PC for anything it asks to do.');
  expect(trustHint('ask', 'this Mac')).toBe('A prompt on this Mac for anything it asks to do.');
  expect(trustHint('full', 'this Mac')).toBe(TRUST_TEXT.full[1]);
});
