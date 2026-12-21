// SPDX-License-Identifier: GPL-3.0-or-later
// The control screen's alerts (src/lib/controlalert.ts, PROTOCOL 55.4): what Orbit emits → a level, the edge light's
// rhythm, the repeat / acknowledge / escalation state machine with fake time, and the film / DND / quiet rules.
import { describe, expect, test } from 'vitest';
import type { AgentMsg } from '../src/lib/agentmsg.svelte';
import {
  DIM, EDGE_FRAMES, PULSE, REPEAT, TRY_MS, ack, cardLevel, dueAt, edgeFrames, edgeOf, filmNow, gate, marks, msgLevel, sources, step, sync, unseen,
  type Source,
} from '../src/lib/controlalert';
import { cards, sessionOf, type MonSession } from '../src/lib/controlagents';
import { LEVELS, defaultAlerts } from '../src/lib/controllayout';

const T = Date.parse('2026-12-15T10:00:00Z');
const iso = (agoS: number) => new Date(T - agoS * 1000).toISOString();
const msg = (o: Partial<AgentMsg>): AgentMsg => ({
  id: 'm1', kind: 'question', agent: 'Codex', title: 'Ship it?', state: 'open', device: 'Desk PC', created: iso(30), read: false,
  options: ['Yes', 'No'], expires: new Date(T + 600000).toISOString(), ...o,
} as AgentMsg);
const sess = (id: string, o: Partial<MonSession> = {}): MonSession => ({
  id, agent: 'Claude Code', project: id, state: 'working', detail: '', source: 'hook', started: iso(600), updated: iso(10), since: iso(60),
  step: '', progress: null, muted: false, also: [], ...o,
});
const src = (key: string, level: Source['level']): Source => ({ key, level, who: 'Claude Code in orbit', card: 'c' });

describe('from what Orbithread emits to a level', () => {
  test('messages', () => {
    expect(msgLevel(msg({}), T)).toBe('turn');
    expect(msgLevel(msg({ call: 'call' }), T)).toBe('urgent');
    expect(msgLevel(msg({ urgent: true }), T)).toBe('urgent');
    expect(msgLevel(msg({ state: 'answered' }), T)).toBeNull();
    expect(msgLevel(msg({ kind: 'alert', level: 'error' }), T)).toBe('caution');
    expect(msgLevel(msg({ kind: 'alert', level: 'warn' }), T)).toBe('caution');
    expect(msgLevel(msg({ kind: 'alert', urgent: true }), T)).toBe('urgent');
    expect(msgLevel(msg({ kind: 'alert', level: 'success' }), T)).toBe('done');
    expect(msgLevel(msg({ kind: 'alert', level: 'error', read: true }), T)).toBeNull();
    expect(msgLevel(msg({ kind: 'report', level: 'success' }), T)).toBe('done');
    expect(msgLevel(msg({ kind: 'report', level: 'error' }), T)).toBe('caution');
    expect(msgLevel(msg({ quiet: true, call: 'call' }), T)).toBeNull(); // kept in the inbox by the quiet time
  });
  test('cards', () => {
    expect(cardLevel({ state: 'turn', urgent: false })).toBe('turn');
    expect(cardLevel({ state: 'turn', urgent: true })).toBe('urgent');
    expect(cardLevel({ state: 'caution', urgent: false })).toBe('caution');
    expect(cardLevel({ state: 'done', urgent: false })).toBe('done');
    expect(cardLevel({ state: 'working', urgent: false })).toBeNull();
    expect(cardLevel({ state: 'idle', urgent: false })).toBeNull();
  });
  test('sources: a call, each card, and messages without a card; muted and quiet ones never', () => {
    const sessions = [sess('a', { state: 'needs' }), sess('b', { state: 'done' }), sess('m', { agent: 'Cursor', state: 'needs', muted: true })];
    const msgs = [msg({ id: 'x', agent: 'Gemini CLI', kind: 'alert', level: 'error' }), msg({ id: 'y', agent: 'Cursor', kind: 'alert', level: 'error' })];
    const list = cards(sessions, msgs, T);
    const s = sources(list, msgs, { id: 'p1', who: 'Mom', phone: 'Pixel 8' }, '', T, (m) => sessionOf(m, sessions));
    expect(s.map((x) => [x.level, x.who])).toEqual([['urgent', 'Mom'], ['turn', 'Claude Code in a'], ['done', 'Claude Code in b'], ['caution', 'Gemini CLI']]);
    // the agents' quiet time: nothing from them, only the call
    expect(sources(list, msgs, { id: 'p1', who: 'Mom', phone: '' }, 'quiet', T, (m) => sessionOf(m, sessions)).map((x) => x.level)).toEqual(['urgent', 'caution']);
  });
  test('a calling card gets through a pause (Orbithread let the call through)', () => {
    const sessions = [sess('a')], msgs = [msg({ session: 'a', call: 'priority' })];
    const s = sources(cards(sessions, msgs, T), msgs, null, 'paused', T, (m) => sessionOf(m, sessions));
    expect(s).toHaveLength(1);
    expect(s[0]).toMatchObject({ level: 'urgent', card: 'a' });
  });
  test('a second finish of the same session is news again', () => {
    const one = sources(cards([sess('a', { state: 'done', since: iso(100) })], [], T), [], null, '', T, () => '');
    const two = sources(cards([sess('a', { state: 'done', since: iso(5) })], [], T), [], null, '', T, () => '');
    expect(one[0].key).not.toBe(two[0].key);
  });
});

describe('the edge light', () => {
  test('never more than one beat a second, never a hard flash', () => {
    for (const l of LEVELS) {
      const f = EDGE_FRAMES[l], b = PULSE[l].beats;
      for (let i = 1; i < b.length; i++) expect(b[i] - b[i - 1], l).toBeGreaterThanOrEqual(1000);
      for (let i = 1; i < f.length; i++) if (f[i][1] > f[i - 1][1]) expect(f[i][0] - f[i - 1][0], `${l} rise`).toBeGreaterThanOrEqual(180);
      if (l === 'urgent') expect(PULSE.urgent.ms).toBeGreaterThanOrEqual(1000); // it loops: one throb a cycle
    }
  });
  test('each level has its own rhythm', () => {
    const sig = LEVELS.map((l) => JSON.stringify(EDGE_FRAMES[l]));
    expect(new Set(sig).size).toBe(4);
    expect(PULSE.turn.beats).toHaveLength(2);
    expect(PULSE.caution.beats).toHaveLength(2);
    expect(PULSE.done.beats).toHaveLength(1);
  });
  test('edgeFrames: keyframes 0 to 1; reduced motion is one soft fade that doesn’t loop', () => {
    const e = edgeFrames('urgent');
    expect(e.frames[0].offset).toBe(0);
    expect(e.frames.at(-1)!.offset).toBe(1);
    expect(e.loop).toBe(true);
    const c = edgeFrames('urgent', true);
    expect(c.loop).toBe(false);
    expect(c.ms).toBe(1000);
  });
});

describe('the state machine (fake time)', () => {
  test('raise, pulse on its schedule, stay marked until seen', () => {
    let list = sync([], [src('k', 'turn')], T);
    expect(list[0]).toMatchObject({ level: 'turn', fired: 0, seen: false });
    let r = step(list, T);
    expect(r.fire).toEqual([{ key: 'k', level: 'turn', step: 0 }]);
    list = r.list;
    expect(edgeOf(list, T + 100)).toMatchObject({ level: 'turn', mode: 'pulse' });
    expect(edgeOf(list, T + 10_000)).toMatchObject({ level: 'turn', mode: 'steady' }); // after the pulse, a dim light
    expect(step(list, T + 59_000).fire).toEqual([]);
    r = step(list, T + 60_000);
    expect(r.fire).toEqual([{ key: 'k', level: 'turn', step: 1 }]);
    list = step(r.list, T + 180_000).list;
    expect(step(list, T + 3_600_000).fire).toEqual([]); // turn repeats at 60 and 180 s, then only stays
    expect(marks(list).get('c')).toBe('turn');
    list = ack(list);
    expect(edgeOf(list, T + 3_600_000)).toBeNull();
    expect(marks(list).size).toBe(0);
    expect(unseen(list).size).toBe(0);
  });
  test('done: one pulse, then only the card’s mark', () => {
    const list = step(sync([], [src('d', 'done')], T), T).list;
    expect(edgeOf(list, T + 500)).toMatchObject({ mode: 'pulse' });
    expect(edgeOf(list, T + PULSE.done.ms + 10)).toBeNull();
    expect(unseen(list).has('c')).toBe(true);
  });
  test('caution repeats every 45 s, five times', () => {
    expect(REPEAT.caution.at).toEqual([0, 45, 90, 135, 180]);
    let list = sync([], [src('c', 'caution')], T), n = 0;
    for (let t = T; t <= T + 600_000; t += 1000) { const r = step(list, t); n += r.fire.length; list = r.list; }
    expect(n).toBe(5);
  });
  test('urgent never stops by itself and escalates at 30 and 90 s, then every minute', () => {
    const a = { level: 'urgent' as const, at: T };
    expect([0, 1, 2, 3, 4].map((n) => (dueAt(a, n)! - T) / 1000)).toEqual([0, 30, 90, 150, 210]);
    const list = step(sync([], [src('u', 'urgent')], T), T).list;
    expect(edgeOf(list, T + 3_600_000)).toMatchObject({ level: 'urgent', mode: 'throb' });
  });
  test('a screen that slept fires one pulse, not a backlog', () => {
    const list = step(sync([], [src('u', 'urgent')], T), T).list;
    const r = step(list, T + 1_000_000);
    expect(r.fire).toHaveLength(1);
    expect(step(r.list, T + 1_000_000).fire).toHaveLength(0);
  });
  test('the agent moving on takes the alert away; a rise starts again at the new level', () => {
    let list = step(sync([], [src('k', 'turn')], T), T).list;
    list = sync(list, [src('k', 'urgent')], T + 5000);
    expect(list[0]).toMatchObject({ level: 'urgent', fired: 0, at: T + 5000 });
    list = sync(list, [], T + 6000);
    expect(list).toEqual([]);
  });
  test('what was so when the screen opened is no news, except a wait or a call', () => {
    const list = sync([], [src('d', 'done'), src('t', 'turn')], T, true);
    expect(list.find((a) => a.key === 'd')!.seen).toBe(true);
    expect(list.find((a) => a.key === 't')!.seen).toBe(false);
  });
  test('the highest level owns the edge', () => {
    let list = sync([], [src('a', 'done'), src('b', 'caution'), src('c', 'turn')], T);
    list = step(list, T).list;
    expect(edgeOf(list, T + 100)!.level).toBe('caution');
  });
  test('a "Try it" leaves by itself', () => {
    let list = sync([], [{ ...src('try:1', 'caution'), test: true }], T);
    list = sync(list, [], T + 1000);
    expect(list).toHaveLength(1);
    expect(sync(list, [], T + TRY_MS + 1)).toEqual([]);
    expect(sync(ack(list), [], T + 1000)).toEqual([]);
  });
});

describe('what may show and sound', () => {
  const a = defaultAlerts();
  test('as the layout says, per level', () => {
    expect(gate('done', a, { film: false, dnd: false })).toEqual({ edge: 1, sound: true });
    const off = { ...a, edge: { ...a.edge, done: false }, sound: { ...a.sound, done: false } };
    expect(gate('done', off, { film: false, dnd: false })).toEqual({ edge: 0, sound: false });
    expect(gate('turn', { ...a, sound: { ...a.sound, volume: 0 } }, { film: false, dnd: false }).sound).toBe(false);
  });
  test('film mode and Do Not Disturb: only urgent sounds; the other edges are dimmer', () => {
    for (const ctx of [{ film: true, dnd: false }, { film: false, dnd: true }]) {
      for (const l of ['done', 'turn', 'caution'] as const) expect(gate(l, a, ctx)).toEqual({ edge: DIM, sound: false });
      expect(gate('urgent', a, ctx)).toEqual({ edge: 1, sound: true });
    }
  });
  test('a call that already rings on this PC makes no second sound', () => {
    expect(gate('urgent', a, { film: false, dnd: false, ringsHere: true })).toEqual({ edge: 1, sound: false });
  });
  test('filmNow', () => {
    expect(filmNow({ film: 'auto' }, true)).toBe(true);
    expect(filmNow({ film: 'auto' }, false)).toBe(false);
    expect(filmNow({ film: 'on' }, false)).toBe(true);
    expect(filmNow({ film: 'off' }, true)).toBe(false);
  });
});

