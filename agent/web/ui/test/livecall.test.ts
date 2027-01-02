// SPDX-License-Identifier: GPL-3.0-or-later
// Live calls: reading the PC's views, merging them by rev and line number, the words on the card, and sending a line once.
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import * as api from '../src/lib/api';
import { Cids, afterSent, callOpen, doingLine, endCall, joinCall, livecall, loadLive, mergeCall, normCall, onLiveCallEvent, openOptions, sendLine, stateLine, type LiveCallView } from '../src/lib/livecall.svelte';
import { agents, normMsg, normSettings, onAgentEvent, waiting, waitingCount } from '../src/lib/agentmsg.svelte';

const line = (seq: number, from = seq % 2 ? 'agent' : 'user', o = {}) => ({ seq, from, text: `t${seq}`, at: '2027-01-02T10:00:00Z', ...o });
const range = (a: number, b: number) => Array.from({ length: b - a + 1 }, (_, i) => line(a + i));
const raw = (o: Record<string, unknown> = {}) => ({ id: 'c1', agent: 'Claude Code', topic: 'The build', state: 'text', started: '2027-01-02T10:00:00Z', rev: 1, first: 1, last: 2, lines: range(1, 2), msg: 'm1', ...o });
const call = (o: Record<string, unknown> = {}) => normCall(raw(o))!;
const seqs = (c: LiveCallView | null) => c?.lines.map((l) => l.seq);

describe('reading a call', () => {
  test('junk is not a call', () => {
    for (const v of [null, undefined, 3, 'x', {}, [], { id: 'a' }, { id: '', state: 'text' }, { id: 'a', state: 'nope' }]) expect(normCall(v)).toBeNull();
  });
  test('a full view, and the least one', () => {
    const c = call({ state: 'live', voiceBy: 'px', voiceName: 'Pixel 8', doing: { state: 'working', tool: 'Bash', text: 'npm test' }, pending: { id: 'm9', title: 'Run rm -rf dist' }, lines: [line(2, 'user', { spoken: true, by: 'Pixel 8', heard: true }), line(1, 'agent', { options: ['Yes', 'Yes', '', 3, 'No'] })] });
    expect(seqs(c)).toEqual([1, 2]);
    expect(c.lines[0].options).toEqual(['Yes', 'No']);
    expect(c.lines[1]).toMatchObject({ spoken: true, heard: true, by: 'Pixel 8', options: [] });
    expect(c).toMatchObject({ voiceName: 'Pixel 8', doing: { state: 'working', tool: 'Bash' }, pending: { id: 'm9' }, msg: 'm1' });
    expect(normCall({ id: 'a', state: 'ringing' })).toMatchObject({ agent: 'An agent', lines: [], first: 0, last: 0, rev: 0, doing: null, pending: null, quiet: false });
  });
  test('bad lines, a strange doing, pending or reason are dropped', () => {
    const c = call({ endReason: 'x', doing: { state: 'x' }, pending: { title: 'no id' }, lines: [null, { seq: 0, from: 'agent' }, { seq: 1, from: 'them' }, line(4)], last: 0 });
    expect([seqs(c), c.last, c.doing, c.pending, c.endReason]).toEqual([[4], 4, null, null, '']);
  });
});

describe('merging', () => {
  test('lines by number, once each, the newer version of a line wins', () => {
    const r = mergeCall(call(), call({ rev: 2, first: 2, last: 3, lines: [line(2, 'user', { heard: true }), line(3)] }));
    expect(seqs(r.call)).toEqual([1, 2, 3]);
    expect(r.call.lines[1].heard).toBe(true);
    expect(r.gap).toBe(false);
  });
  test('a lower rev is ignored, but for lines that were missing', () => {
    const now = call({ rev: 9, state: 'live', first: 5, last: 6, lines: range(5, 6) });
    const r = mergeCall(now, call({ rev: 4, state: 'text', last: 5, lines: [...range(1, 4), line(5, 'agent', { text: 'old' })] }));
    expect(r.call).toMatchObject({ rev: 9, state: 'live', first: 1, last: 6 });
    expect(seqs(r.call)).toEqual([1, 2, 3, 4, 5, 6]);
    expect(r.call.lines[4].text).toBe('t5');
  });
  test('a gap: lines between what is known and what came, or before the first view', () => {
    expect(mergeCall(call(), call({ rev: 5, first: 4, last: 5, lines: range(4, 5) })).gap).toBe(true);
    expect(mergeCall(call(), call({ rev: 5, first: 3, last: 5, lines: range(3, 5) })).gap).toBe(false);
    expect(mergeCall(null, call({ first: 21, last: 50, lines: range(21, 50) })).gap).toBe(true);
    expect(mergeCall(null, call()).gap).toBe(false);
  });
  test('another call takes its place, an older one doesn’t', () => {
    const now = call({ id: 'c2', started: '2027-01-02T11:00:00Z' });
    expect(mergeCall(now, call({ rev: 99, state: 'ended' })).call).toBe(now);
    expect(mergeCall(call({ rev: 99 }), now).call.id).toBe('c2');
  });
});

describe('words', () => {
  test('the state', () => {
    expect(stateLine(call({ state: 'ringing' }))).toBe('Ringing your phone');
    expect(stateLine(call({ state: 'ringing', quiet: true }))).toBe('Wants to talk, without ringing');
    expect(stateLine(call({ state: 'live', voiceName: 'Pixel 8' }))).toBe('Talking on Pixel 8');
    expect(stateLine(call({ state: 'text' }))).toBe('Text chat');
    const ends = ['user', 'agent', 'missed', 'expired', 'gone', 'off'].map((endReason) => stateLine(call({ state: 'ended', endReason })));
    expect(new Set(ends).size).toBe(6);
    for (const e of ends) expect(e).toMatch(/^Ended: ./);
    expect(stateLine(call({ state: 'ended' }))).toBe('Ended');
  });
  test('what the agent does', () => {
    expect(doingLine(null)).toBe('');
    expect(doingLine({ state: 'working', tool: 'Bash', text: 'npm test' })).toBe('Working · Bash · npm test');
    expect(doingLine({ state: 'working', tool: '', text: '' })).toBe('Working');
  });
  test('options: of the newest line, while it is the agent’s and the call is open', () => {
    const lines = [line(1, 'agent', { options: ['A', 'B'] })];
    expect(openOptions(call({ lines, last: 1 }))).toEqual({ seq: 1, options: ['A', 'B'] });
    expect(openOptions(call({ lines: [...lines, line(2)] }))).toBeNull();
    expect(openOptions(call({ lines, last: 1, state: 'ended' }))).toBeNull();
    expect([callOpen(call()), callOpen(call({ state: 'ended' })), callOpen(null)]).toEqual([true, false, false]);
  });
  test('the text box after sending keeps what was typed meanwhile', () => {
    expect([afterSent('hi', 'hi'), afterSent('hi and more', 'hi'), afterSent('other', 'hi')]).toEqual(['', 'and more', 'other']);
  });
  test('a live message is no ordinary question; an older Orbithread has no setting', () => {
    const m = normMsg({ id: 'm1', kind: 'question', state: 'open', live: 'c1' })!;
    expect([m.live, waiting(m, 0), waitingCount([m], 0)]).toEqual(['c1', true, 0]);
    expect(normMsg({ id: 'm2', kind: 'question', state: 'open' })).not.toHaveProperty('live');
    expect([normSettings({}).live, normSettings({ live: false }).live, normSettings({ live: true }).live]).toEqual([undefined, false, true]);
  });
});

describe('with the PC', () => {
  const asked: { path: string; method: string; body: any }[] = [];
  let answer: (path: string, body: any) => unknown;
  beforeEach(() => {
    asked.length = 0;
    livecall.v = null;
    const go = async (path: string, o: api.ApiOpts = {}) => { asked.push({ path, method: o.method || 'GET', body: o.body }); const r = answer(path, o.body); if (r instanceof Error) throw r; return r; };
    vi.stubGlobal('fetch', async (path: string, o: RequestInit) => {
      try { return Response.json(await go(path, { method: o.method, body: o.body ? JSON.parse(String(o.body)) : undefined })); }
      catch (e) { if ((e as api.ApiError).network) throw e; return Response.json({ error: (e as Error).message }, { status: (e as api.ApiError).status }); }
    });
  });
  afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); });
  const settle = () => vi.waitFor(() => expect(livecall.v?.lines.length).toBeGreaterThan(40));
  const lost = () => new api.ApiError('Can’t reach Orbithread', { network: true });

  test('an event with a gap reads the whole call once; a hole the PC itself has is left', async () => {
    onLiveCallEvent(raw());
    answer = () => raw({ rev: 40, last: 50, first: 5, lines: range(5, 50) });
    onLiveCallEvent(raw({ rev: 40, first: 21, last: 50, lines: range(21, 50) }));
    onLiveCallEvent(raw({ rev: 41, first: 22, last: 51, lines: range(22, 51) }));
    await settle();
    expect(asked.map((a) => a.path)).toEqual(['/api/agent/live/c1']);
    expect(livecall.v).toMatchObject({ rev: 41, last: 51 });
    expect(seqs(livecall.v)).toEqual([1, 2, ...range(5, 51).map((l) => l.seq)]);
  });
  test('reading a gap is tried again after a failure', async () => {
    vi.useFakeTimers();
    let n = 0;
    answer = () => (n++ ? raw({ rev: 40, last: 50, lines: range(1, 50) }) : lost());
    onLiveCallEvent(raw({ rev: 40, first: 21, last: 50, lines: range(21, 50) }));
    await vi.advanceTimersByTimeAsync(3000);
    expect(asked.length).toBe(2);
    expect(livecall.v?.lines.length).toBe(50);
  });
  test('hello: the open call, none, and an older Orbithread', async () => {
    answer = () => ({ call: raw() });
    await loadLive();
    expect(livecall.v?.id).toBe('c1');
    answer = () => lost();
    await loadLive();
    expect(livecall.v?.id).toBe('c1'); // no answer says nothing about the call
    answer = () => ({ call: null });
    await loadLive();
    expect(livecall.v).toBeNull();
    onLiveCallEvent(raw());
    answer = () => new api.ApiError('not found', { status: 404 });
    await loadLive();
    expect(livecall.v).toBeNull();
  });
  test('an event that came while "no call" was on its way is kept', async () => {
    answer = () => { onLiveCallEvent(raw()); return { call: null }; };
    await loadLive();
    expect(livecall.v?.id).toBe('c1');
  });
  test('a lost line is sent again with its id; a new line has a new one', async () => {
    let n = 0;
    answer = () => (n++ ? { ok: true, seq: 3 } : lost());
    await sendLine('c1', 'yes');
    expect(asked.length).toBe(2);
    expect(asked[0].body).toEqual(asked[1].body);
    expect(asked[0].body.cid).toMatch(/^[0-9a-f]{32}$/);
    await sendLine('c1', 'yes');
    expect(asked[2].body.cid).not.toBe(asked[0].body.cid);
  });
  test('sending again by hand after an error keeps the id too, and says the PC’s words', async () => {
    answer = () => new api.ApiError('too many', { status: 429 });
    await expect(sendLine('c1', 'stop')).rejects.toMatchObject({ status: 429, message: 'too many' });
    answer = () => ({ ok: true, seq: 3 });
    await sendLine('c1', 'stop');
    expect(asked.map((a) => a.body.cid)).toEqual([asked[0].body.cid, asked[0].body.cid]);
  });
  test('join is by text; the end is noticed once and says why', async () => {
    onLiveCallEvent(raw({ state: 'ringing' }));
    answer = (p) => raw(p.endsWith('/join') ? { rev: 2 } : { rev: 3, state: 'ended', endReason: 'user' });
    await joinCall('c1');
    expect(asked[0]).toMatchObject({ path: '/api/agent/live/c1/join', method: 'POST', body: { mode: 'text' } });
    expect([livecall.v?.state, livecall.endedAt]).toEqual(['text', 0]);
    await endCall('c1');
    expect(livecall.v).toMatchObject({ state: 'ended', endReason: 'user' });
    expect(livecall.endedAt).toBeGreaterThan(0);
  });
  test('while a call is open no question takes the screen from the one typing, but for an urgent one', () => {
    const q = (id: string, o = {}) => ({ id, kind: 'question', state: 'open', options: ['Allow', 'Deny'], created: '2027-01-02T10:00:00Z', ...o });
    const queue = (open: boolean) => {
      livecall.v = open ? call() : null; agents.list = []; agents.queue = [];
      for (const m of [q('tool', { tool: 'Bash', urgent: true }), q('plain'), q('urgent', { urgent: true }), q('live', { live: 'c1' }), { id: 'alert', kind: 'alert' }]) onAgentEvent(m);
      return agents.queue;
    };
    expect(queue(true)).toEqual(['urgent', 'live', 'alert']);
    expect(queue(false)).toEqual(['tool', 'plain', 'urgent', 'live', 'alert']);
    agents.list = []; agents.queue = [];
  });
  test('ids: one per place and text', () => {
    const c = new Cids(), a = c.take('text', 'x');
    expect(c.take('text', 'x')).toBe(a);
    expect(c.take('o1', 'x')).not.toBe(a);
    expect(c.take('text', 'y')).not.toBe(a);
  });
});
