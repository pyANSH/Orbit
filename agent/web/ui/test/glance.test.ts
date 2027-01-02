// SPDX-License-Identifier: GPL-3.0-or-later
// Home's glance (lib/glance.ts): what the top says for a given state, what needs you, the four numbers.
import { describe, expect, test } from 'vitest';
import { devicesLine, glance, greeting, lowBattery, lowestBattery, others, stats, statusItem, type GlanceInput, leftItems } from '../src/lib/glance';
import type { Device } from '../src/lib/types';

const NOW = Date.parse('2026-12-15T20:00:00Z');
const min = 60e3;
const iso = (ago: number) => new Date(NOW - ago).toISOString();
const self: Device = { id: 'me', name: 'Desk PC', kind: 'pc', source: 'self', agent: true, online: true } as Device;
const phone = (id: string, name: string, x: Partial<Device> = {}): Device => ({ id, name, kind: 'phone', source: 'report', online: true, battery: { level: 80 }, ...x } as Device);
const pc = (id: string, name: string, x: Partial<Device> = {}): Device => ({ id, name, kind: 'pc', source: 'agent', agent: true, online: true, ...x } as Device);
const acc = (id: string, name: string, parentId: string, x: Partial<Device> = {}): Device =>
  ({ id, name, kind: 'earbuds', source: 'accessory', parentId, online: true, connected: true, ...x } as Device);
const input = (devices: Device[], x: Partial<GlanceInput> = {}): GlanceInput => ({ now: NOW, loaded: true, selfId: 'me', devices, ...x });

describe('greeting', () => {
  test('morning, afternoon, evening (never "good night")', () => {
    expect([4, 5, 11, 12, 17, 18, 23, 2].map(greeting)).toEqual([
      'Good evening', 'Good morning', 'Good morning', 'Good afternoon', 'Good afternoon', 'Good evening', 'Good evening', 'Good evening',
    ]);
  });
});

describe('who is online', () => {
  test('still loading', () => {
    expect(statusItem(input([], { loaded: false })).kind).toBe('loading');
    expect(glance(input([phone('p', 'Pixel')], { loaded: false })).count).toBe(0);
  });
  test('first run: only this computer, offers to pair a phone', () => {
    const s = statusItem(input([self]));
    expect(s).toMatchObject({ kind: 'first', lead: 'Only Desk PC', rest: 'so far' });
    expect(s.acts[0].id).toBe('pair');
  });
  test('all online, one device or many', () => {
    expect(statusItem(input([self, phone('p', 'Pixel')]))).toMatchObject({ tone: 'good', lead: 'Pixel', rest: 'is online' });
    expect(statusItem(input([self, phone('p', 'Pixel'), pc('l', 'Laptop')]))).toMatchObject({ lead: 'All your devices', rest: 'are online' });
  });
  test('accessories, Tailscale peers and this computer do not count', () => {
    const list = [self, phone('p', 'Pixel'), acc('b', 'Buds', 'p'), { id: 't', name: 'nas', source: 'tailscale', online: false } as Device];
    expect(others(list, 'me').map((d) => d.id)).toEqual(['p']);
  });
  test('some offline: who is not, without the "n of m" count (At a glance has it)', () => {
    const s = statusItem(input([self, phone('p', 'Pixel'), pc('l', 'Laptop', { online: false, lastSeen: iso(30 * min) })]));
    expect(s).toMatchObject({ lead: 'Laptop', rest: 'is offline', device: 'l' });
    expect(s.detail).toMatch(/^Seen .*; the rest are online$/);
    const two = statusItem(input([self, phone('p', 'Pixel'), pc('l', 'Laptop', { online: false }), pc('m', 'Mini', { online: false })]));
    expect(two).toMatchObject({ lead: 'Laptop and Mini', rest: 'are offline', detail: 'Pixel is online' });
    for (const x of [s, two]) expect(`${x.lead} ${x.rest} ${x.detail}`).not.toMatch(/\d+ of \d+/);
  });
  test('everything offline: a warning, with Wake when a computer can be woken', () => {
    const wakeable = pc('l', 'Laptop', { online: false, actions: ['wake'], wake: { mac: 'AA:BB:CC:DD:EE:FF', broadcast: '' } } as Partial<Device>);
    const s = statusItem(input([self, phone('p', 'Pixel', { online: false }), wakeable]));
    expect(s).toMatchObject({ tone: 'warn', lead: 'None of your devices', rest: 'answer', detail: 'Only Desk PC is online' });
    const one = statusItem(input([self, phone('p', 'Pixel', { online: false, off: true } as Partial<Device>)]));
    expect(one).toMatchObject({ lead: 'Pixel', rest: 'is off', device: 'p' });
  });
});

describe('what the glance says first', () => {
  const base = [self, phone('p', 'Pixel 8')];
  test('nothing going on: who is online', () => {
    const g = glance(input(base));
    expect(g.head.kind).toBe('status');
    expect(g.count).toBe(0);
  });
  test('a ringing call beats everything', () => {
    const g = glance(input(base, {
      calls: [{ phoneId: 'p', state: 'ringing', name: 'Mum', incoming: true } as never],
      questions: [{ id: 'q', agent: 'Claude', title: 'Deploy?' }],
    }));
    expect(g.head).toMatchObject({ kind: 'call', lead: 'Mum', rest: 'is calling', detail: 'On Pixel 8' });
    expect(g.head.acts.map((a) => a.id)).toEqual(['answer', 'decline']);
    expect(g.needs.map((n) => n.kind)).toEqual(['question']);
    expect(g.count).toBe(2);
  });
  test('questions: the one running out first speaks for all', () => {
    const g = glance(input(base, { questions: [
      { id: 'a', agent: 'A', title: 'Later', expires: iso(-30 * min) }, { id: 'b', agent: 'B', title: 'Sooner', expires: iso(-2 * min) },
    ] }));
    expect(g.head).toMatchObject({ kind: 'question', lead: '2 agent questions', detail: 'Sooner' });
    expect(g.head.acts[0]).toMatchObject({ id: 'ask', arg: 'b' });
  });
  test('an accessory left behind, then low batteries; this computer and charging ones are never low', () => {
    const list = [
      self, phone('p', 'Pixel 8', { battery: { level: 9 } }), phone('q', 'Galaxy', { battery: { level: 5, charging: true } }),
      acc('b', 'Buds', 'p', { connected: false, battery: { level: 4 }, location: { lat: 1, lon: 2, time: iso(20 * min) } } as Partial<Device>),
      { ...self, id: 'me2', source: 'self', battery: { level: 3 } } as Device,
    ];
    const g = glance(input(list));
    expect(g.head).toMatchObject({ kind: 'left', lead: 'Buds', device: 'b' });
    expect(g.head.acts[0].arg).toBe('https://maps.google.com/?q=1,2');
    expect(g.needs.map((n) => n.key)).toEqual(['battery:p']); // the buds are left behind, not "low"
    expect(leftItems(g).map((n) => n.key)).toEqual(['left:b']); // above the board, also when it is the headline
    expect(g.needs[0]).toMatchObject({ tone: 'bad', rest: 'is at 9%' });
  });
  test('a delayed shutdown is about to happen', () => {
    const g = glance(input([self, pc('l', 'Laptop', { pending: { action: 'shutdown', at: iso(-5 * min) } } as Partial<Device>)]));
    expect(g.head).toMatchObject({ kind: 'pending', lead: 'Laptop', tone: 'warn' });
    expect(g.head.acts[0]).toMatchObject({ id: 'cancel', arg: 'l' });
  });
  test('routines: a failed run needs you, a fresh one and the next are worth knowing', () => {
    const runs = [
      { name: 'Buds on', what: 'Buds connected', time: iso(5 * min), failed: '', rule: 'r1' },
      { name: 'Goodnight', what: '', time: iso(30 * min), failed: 'Laptop didn’t answer', rule: 'r2' },
    ];
    const upcoming = [{ rule: 'r3', name: 'Lights out', what: 'Laptop shuts down', at: iso(-20 * min) }];
    const g = glance(input(base, { runs, upcoming: upcoming as never }));
    expect(g.head).toMatchObject({ kind: 'failed', lead: 'Goodnight', detail: 'Laptop didn’t answer' });
    expect(g.notes.map((n) => n.kind)).toEqual(['ran', 'next']);
  });
  test('old runs and far-off routines are not news', () => {
    const g = glance(input(base, {
      runs: [{ name: 'Old', what: '', time: iso(3 * 60 * min), failed: 'x', rule: '' }],
      upcoming: [{ rule: 'r', name: 'n', what: 'w', at: iso(-3 * 60 * min) }] as never,
    }));
    expect(g.head.kind).toBe('status');
    expect(g.notes).toEqual([]);
  });
  test('nothing needs you but music plays: the headline says what plays', () => {
    const g = glance(input([self, phone('p', 'Pixel 8', { media: { state: 'playing', title: 'Hey Jude', artist: 'The Beatles', app: 'Spotify' } } as Partial<Device>)]));
    expect(g.head).toMatchObject({ kind: 'playing', lead: 'Hey Jude', rest: 'is playing on Pixel 8' });
    expect(g.head.acts.map((a) => a.id)).toEqual(['media', 'player']);
  });
  test('first run speaks before small talk', () => {
    const g = glance(input([{ ...self, media: { state: 'playing', title: 'Song' } } as Device]));
    expect(g.head.kind).toBe('first');
  });
  test('everything offline speaks before what just ran', () => {
    const g = glance(input([self, phone('p', 'Pixel', { online: false })], { runs: [{ name: 'R', what: '', time: iso(min), failed: '', rule: '' }] }));
    expect(g.head).toMatchObject({ kind: 'status', tone: 'warn', lead: 'Pixel', rest: 'is offline' });
    expect(g.notes.map((n) => n.kind)).toEqual(['ran']);
  });
  test('while the headline is about something else, "offline" stays among the notes', () => {
    const g = glance(input([self, phone('p', 'Pixel', { online: false })], { questions: [{ id: 'q', agent: 'A', title: 't' }] }));
    expect(g.head.kind).toBe('question');
    expect(g.notes[0].kind).toBe('status');
  });
  test('at most three notes', () => {
    const many = [self, phone('p', 'Pixel', { online: false, media: { state: 'playing', title: 'x' } } as Partial<Device>), phone('q', 'Q', { media: { state: 'playing', title: 'y' } } as Partial<Device>)];
    const g = glance(input(many, {
      questions: [{ id: 'q', agent: 'A', title: 't' }],
      runs: [{ name: 'R', what: '', time: iso(min), failed: '', rule: '' }],
      upcoming: [{ rule: 'r', name: 'n', what: 'w', at: iso(-5 * min) }] as never,
    }));
    expect(g.notes.length).toBe(3);
  });
});

describe('batteries and numbers', () => {
  test('lowBattery: at or under 15 %, here, not charging, not this computer', () => {
    const lost = new Set<string>();
    expect(lowBattery(phone('p', 'P', { battery: { level: 15 } }), 'me', lost)).toBe(15);
    expect(lowBattery(phone('p', 'P', { battery: { level: 16 } }), 'me', lost)).toBeNull();
    expect(lowBattery(phone('p', 'P', { battery: { level: 5, plugged: true } }), 'me', lost)).toBeNull();
    expect(lowBattery(phone('p', 'P', { battery: { level: 5 }, online: false }), 'me', lost)).toBeNull();
    expect(lowBattery({ ...self, battery: { level: 5 } } as Device, 'me', lost)).toBeNull();
    expect(lowBattery(phone('p', 'P', { battery: { level: 5 } }), 'me', new Set(['p']))).toBeNull();
  });
  test('lowestBattery skips charging and offline devices', () => {
    const l = lowestBattery([self, phone('a', 'A', { battery: { level: 40 } }), phone('b', 'B', { battery: { level: 10, charging: true } }), phone('c', 'C', { battery: { level: 5 }, online: false })], 'me');
    expect(l).toMatchObject({ level: 40 });
    expect(l!.d.id).toBe('a');
    expect(lowestBattery([self], 'me')).toBeNull();
  });
  test('stats: online dots, lowest battery tone, what is next', () => {
    const s = stats(input([self, phone('p', 'Pixel', { battery: { level: 12 } }), pc('l', 'Laptop', { online: false })], {
      upcoming: [{ rule: 'r', name: 'n', what: 'Laptop shuts down', at: iso(-10 * min) }] as never,
    }), 2);
    expect(s.online).toEqual({ on: 2, all: 3, dots: [true, true, false] });
    expect(s.low).toMatchObject({ id: 'p', level: 12, tone: 'bad' });
    expect(s.needs).toBe(2);
    expect(s.next).toMatchObject({ kind: 'next', value: '10:00', label: 'Laptop shuts down', arg: 'r' });
    expect(stats(input([self]), 0).next.kind).toBe('none');
  });
  test('devicesLine', () => {
    expect(devicesLine([], 'me')).toBe('No devices yet');
    expect(devicesLine([self], 'me')).toBe('1 device');
    expect(devicesLine([self, phone('p', 'Pixel', { battery: { level: 20 } }), pc('l', 'Laptop', { online: false })], 'me')).toBe('3 devices · 1 offline · Pixel at 20%');
  });
});
