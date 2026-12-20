// SPDX-License-Identifier: GPL-3.0-or-later
// Plain sentences in the palette (PROTOCOL 49.11): the agent's answer becomes the top row, run the way the palette's
// own rows run; Ask Claude for what it didn't understand.
import { describe, expect, test, vi } from 'vitest';
import { callQuery, mediaAct, normIntent, saidHint, saidItems, withSaid, type SaidCtx } from '../src/lib/intent';
import { palItems, type PalCtx } from '../src/lib/palette';
import type { Device } from '../src/lib/types';

const SELF = 'self';
const desk: Device = { id: SELF, name: 'Desk PC', kind: 'pc', source: 'self', agent: true, online: true,
  actions: ['lock', 'sleep', 'shutdown', 'restart', 'logoff', 'hibernate', 'screen_off', 'play_pause', 'next', 'previous', 'pause_media', 'mute', 'mute_on', 'mute_off', 'volume_up', 'volume_down'] };
const lap: Device = { id: 'lap', name: 'Laptop', kind: 'laptop', source: 'agent', agent: true, online: true, actions: ['lock', 'sleep', 'shutdown', 'ring'] };
const phone: Device = { id: 'px', name: 'Pixel 8', kind: 'phone', source: 'report', online: true, actions: ['ring', 'sms', 'call'] };
const phone2: Device = { id: 'px2', name: 'Work phone', kind: 'phone', source: 'report', online: true, actions: ['ring'] };

function ctx(over: Partial<PalCtx> = {}): PalCtx {
  return {
    devices: [desk, lap, phone], selfId: SELF, scenes: [{ id: 's1', name: 'Movie night', steps: [] }], ringing: {},
    phone: null, contacts: null, settings: [], act: vi.fn(), openDevice: vi.fn(), runScene: vi.fn(), dial: vi.fn(),
    dnd: { on: false, toggle: vi.fn() }, ...over,
  };
}
const said = (): SaidCtx => ({ meet: vi.fn(), answer: vi.fn(), ask: vi.fn() });
const ans = (q: string, intent: unknown, o: Record<string, unknown> = {}) => normIntent(q, { intent, claude: false, meeting: false, ...o });

describe('plain sentences', () => {
  test('Do Not Disturb runs as the palette’s row; a kind the dashboard doesn’t know shows nothing', () => {
    const c = ctx(), [r] = saidItems(ans('do not disturb', { kind: 'dnd_on', text: 'Do Not Disturb for an hour' }), c, said());
    expect(r).toMatchObject({ k: 'Action', id: 'x|dnd', label: 'Do Not Disturb for an hour', icon: 'moon' });
    r.run();
    expect(c.dnd!.toggle).toHaveBeenCalled();
    expect(saidItems(ans('dnd off', { kind: 'dnd_off', text: 'End Do Not Disturb' }), c, said())).toEqual([]); // not on
    expect(saidItems(ans('dnd off', { kind: 'dnd_off', text: 'End Do Not Disturb' }), ctx({ dnd: { on: true, toggle: vi.fn() } }), said())[0]).toMatchObject({ id: 'x|dnd' });
    expect(saidItems(ans('dnd', { kind: 'dnd_on', text: 'Do Not Disturb for an hour' }), ctx({ dnd: { on: true, toggle: vi.fn() } }), said())).toEqual([]); // on already
    // an older agent's timer and focus answers (5.1 removed them)
    for (const kind of ['timer', 'focus_on', 'leave']) expect(saidItems(ans('x', { kind, minutes: 25, text: 'T' }), c, said()), kind).toEqual([]);
  });
  test('a delayed action has the terse row’s id, passes delaySec and shows the hint', () => {
    const c = ctx(), a = ans('put the desk to sleep in half an hour', { kind: 'action', action: 'sleep', device: SELF, delaySec: 1800, text: 'Sleep Desk PC in 30 min' });
    const [r] = saidItems(a, c, said());
    expect(r).toMatchObject({ id: `a|${SELF}|sleep|1800`, label: 'Sleep Desk PC in 30 min', icon: 'sleep' });
    r.run();
    expect(c.act).toHaveBeenCalledWith(desk, 'sleep', { delaySec: 1800 });
    expect(saidHint(a)).toBe('Runs in 30 min');
    // the terse search found the same row: once, where the terse search put it
    const items = withSaid(palItems('sleep desk in 30', c), [r]);
    expect(items.filter((i) => i.id === r.id)).toHaveLength(1);
    expect(items[0].id).toBe(r.id);
    // a sentence the terse search doesn't read: the understood row on top of whatever it found
    const lock = saidItems(ans('could you lock the laptop', { kind: 'action', action: 'lock', device: 'lap', text: 'Lock Laptop' }), c, said());
    expect(palItems('could you lock the laptop', c)).toEqual([]);
    expect(withSaid([{ k: 'Settings', id: 'x|y', label: 'Y', icon: 'i', text: 'y', run: () => {} }], lock).map((i) => i.id)).toEqual(['a|lap|lock|', 'x|y']);
    // terse ranking stays as it was (usage boosts)
    const boosted = ctx({ usage: (id) => (id === 'lap' ? 5 : 0) }), terse = palItems('lock', boosted);
    const mine = saidItems(ans('lock', { kind: 'action', action: 'lock', device: SELF, text: 'Lock Desk PC' }), boosted, said());
    expect(withSaid(terse, mine).map((i) => i.id)).toEqual(terse.map((i) => i.id));
  });
  test('what can’t be undone still asks twice; what the device can’t do shows nothing', () => {
    expect(saidItems(ans('sign out', { kind: 'action', action: 'logoff', device: SELF, text: 'Sign out Desk PC' }), ctx(), said())[0]).toMatchObject({ hold: true });
    expect(saidItems(ans('screen off laptop', { kind: 'action', action: 'screen_off', device: 'lap', text: 'Screen off Laptop' }), ctx(), said())).toEqual([]);
    expect(saidItems(ans('lock gone', { kind: 'action', action: 'lock', device: 'gone', text: 'Lock Gone' }), ctx(), said())).toEqual([]);
    expect(saidItems(ans('lock offline', { kind: 'action', action: 'lock', device: 'lap', text: 'Lock Laptop' }), ctx({ devices: [desk, { ...lap, online: false }] }), said())).toEqual([]);
  });
  test('"ring my phone": one phone is its row, several ring together', () => {
    const one = saidItems(ans('ring my phone', { kind: 'action', action: 'ring', device: 'px', text: 'Ring Pixel 8' }), ctx(), said());
    expect(one[0]).toMatchObject({ id: 'a|px|ring|' });
    const c = ctx({ devices: [desk, phone, phone2] }), [all] = saidItems(ans('ring my phone', { kind: 'action', action: 'ring', text: 'Ring your phones' }), c, said());
    expect(all).toMatchObject({ id: 'i|ring-all', sub: 'Pixel 8, Work phone' });
    all.run();
    expect(c.act).toHaveBeenCalledTimes(2);
  });
  test('media: pause is pause_media where it exists; play while playing is nothing', () => {
    expect(mediaAct(desk, 'pause', SELF)).toBe('pause_media');
    expect(mediaAct({ ...phone, media: { state: 'playing' } }, 'pause', SELF)).toBe('play_pause');
    expect(mediaAct({ ...phone, media: { state: 'paused' } }, 'pause', SELF)).toBe('');
    expect(mediaAct({ ...desk, media: { state: 'playing' } }, 'play', SELF)).toBe('');
    expect(mediaAct(desk, 'mute', SELF)).toBe('mute_on');
    const c = ctx(), [r] = saidItems(ans('next song', { kind: 'media', action: 'next', device: SELF, text: 'Next track' }), c, said());
    r.run();
    expect(c.act).toHaveBeenCalledWith(desk, 'next', {});
  });
  test('shortcuts', () => {
    const c = ctx();
    const [s] = saidItems(ans('run movie night', { kind: 'scene', scene: 's1', text: 'Run Movie night' }), c, said());
    s.run();
    expect(c.runScene).toHaveBeenCalled();
  });
  test('meetings: only what changes something, and not on Linux', () => {
    const x = said(), q = (kind: string, meeting: boolean) => saidItems(ans('m', { kind, text: 'T' }, { meeting }), ctx(), x);
    expect(q('meeting_on', true)).toEqual([]);
    q('meeting_on', false)[0].run();
    expect(x.meet).toHaveBeenCalledWith(false);
    q('record_on', false)[0].run();
    expect(x.meet).toHaveBeenCalledWith(true);
    expect(q('record_off', false)).toEqual([]);
    expect(saidItems(ans('m', { kind: 'meeting_off', text: 'T' }, { meeting: true }), ctx(), { ...x, meet: null })).toEqual([]);
  });
  test('calls: a number dials, a name is the contact search', () => {
    const c = ctx({ phone, contacts: { q: 'mom', items: [{ name: 'Mom', numbers: [{ number: '+1 2' }] }] } });
    const a = ans('can you call mom', { kind: 'call', contact: 'mom', text: 'Call mom' });
    expect(callQuery(a)).toBe('mom');
    const [r] = saidItems(a, c, said());
    expect(r).toMatchObject({ k: 'Contact', label: 'Call Mom' });
    const [n] = saidItems(ans('dial 555 0100', { kind: 'call', contact: '555 0100', text: 'Call 555 0100' }), c, said());
    n.run();
    expect(c.dial).toHaveBeenCalledWith(phone, '555 0100');
    expect(saidItems(a, ctx(), said())).toEqual([]); // no phone for calls
  });
  test('not understood: Ask Claude when it is on, at the end', () => {
    const x = said(), a = ans('what’s the weather like', null, { claude: true });
    const rows = saidItems(a, ctx(), x);
    expect(rows).toEqual([expect.objectContaining({ k: 'Claude', label: 'Ask Claude: what’s the weather like' })]);
    rows[0].run();
    expect(x.ask).toHaveBeenCalledWith('what’s the weather like');
    expect(saidItems(ans('what’s the weather', null), ctx(), x)).toEqual([]);
    // whatever isn't one of Orbit's commands can go to Claude, at the end
    const found = palItems('laptop', ctx());
    expect(withSaid(found, saidItems(ans('laptop', null, { claude: true }), ctx(), x)).at(-1)!.k).toBe('Claude');
    expect(withSaid([], saidItems(ans('zzz', null, { claude: true }), ctx(), x))).toHaveLength(1);
    expect(withSaid(found, rows).at(-1)!.k).toBe('Claude');
  });
  test('a malformed answer is no intent', () => {
    expect(normIntent('x', null)).toEqual({ q: 'x', intent: null, claude: false, meeting: false });
    expect(normIntent('x', { intent: { kind: 'action' } }).intent).toBeNull();
    expect(normIntent(' x ', { intent: { kind: 'action', text: 'T', delaySec: '5' }, claude: 'yes' })).toMatchObject({ q: 'x', claude: false, intent: { delaySec: 0 } });
  });
});
