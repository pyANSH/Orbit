// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { callLine, callOf, countdown, filterMsgs, formReady, normQuestions, hurry, kindIcon, needsCount, normLink, normMorning, normList, normMsg, normSession, keepSteps, normSessions, normSettings, normSteps, sessionLabel, stepLine, optionKey, pageOrder, stateLabel, stateOf, unreadCount, upsert, waiting, waitingCount, wantsPage, when, type AgentMsg } from '../src/lib/agentmsg.svelte';

const now = Date.parse('2026-11-14T12:00:00Z');
const at = (s: number) => new Date(now + s * 1000).toISOString();
const msg = (o: Partial<AgentMsg> & { id: string }): AgentMsg => ({ kind: 'alert', agent: 'Claude Code', title: 'T', state: 'done', device: 'Desk PC', created: at(-60), read: false, ...o });
const q = (id: string, o: Partial<AgentMsg> = {}) => msg({ id, kind: 'question', state: 'open', expires: at(600), options: ['Yes', 'No'], ...o });

describe('agent messages: what the agent sends', () => {
  it('normalizes a message and refuses what isn’t one', () => {
    const m = normMsg({ id: 'a1', kind: 'question', agent: 'Claude', title: 'Go?', options: ['Yes', '', 7, 'No'], state: 'open', expires: at(60), answeredAt: '0001-01-01T00:00:00Z', device: 'PC', created: at(-5), read: false })!;
    expect(m.options).toEqual(['Yes', 'No']);
    expect([m.allowText, m.answeredAt, m.level, m.urgent]).toEqual([false, '', '', false]);
    expect(normMsg({ id: 'a', kind: 'question', title: 'x', state: 'open' })!.allowText).toBe(true); // no options: the text box
    expect(normMsg({ id: 'a', kind: 'report', title: 'x', urgent: true, state: 'weird', level: 'loud' })).toMatchObject({ urgent: false, state: 'done', level: '', agent: 'An agent' });
    expect(normMsg({ id: 'a', kind: 'question', title: 'x', options: ['1', '2', '3', '4', '5', '6', '7'] })!.options).toHaveLength(6);
    for (const bad of [null, 'x', {}, { id: '', kind: 'alert' }, { id: 'a', kind: 'poll' }, { id: 3, kind: 'alert' }]) expect(normMsg(bad)).toBeNull();
  });
  it('lists newest first and replaces a message by id', () => {
    const l = normList([{ id: 'old', kind: 'alert', title: 'a', created: at(-500) }, { nope: 1 }, { id: 'new', kind: 'report', title: 'b', created: at(-5) }]);
    expect(l.map((m) => m.id)).toEqual(['new', 'old']);
    const l2 = upsert(l, msg({ id: 'old', title: 'changed', created: at(-500) }));
    expect(l2.map((m) => `${m.id}:${m.title}`)).toEqual(['new:b', 'old:changed']);
    expect(upsert(l2, msg({ id: 'newest', created: at(0) }))[0].id).toBe('newest');
    expect(normList('nope')).toEqual([]);
  });
});

describe('agent messages: forms', () => {
  it('reads a form’s questions and answers, and leaves ordinary questions alone', () => {
    const m = normMsg({ id: 'f', kind: 'question', title: 'Release plan', body: 'for old apps', details: 'Two things.', state: 'answered', options: ['Ship it'],
      questions: [{ question: 'Deploy?', options: ['Ship it', '', 'Wait'] }, { question: '  ' }, { question: 'Region?', details: 'EU is quieter.', allowText: false }], answers: ['Ship it', 7] })!;
    expect(m.questions).toEqual([{ question: 'Deploy?', options: ['Ship it', 'Wait'], allowText: false }, { question: 'Region?', details: 'EU is quieter.', options: [], allowText: true }]);
    expect([m.details, m.answers]).toEqual(['Two things.', ['Ship it', '']]);
    expect(normMsg({ id: 'q', kind: 'question', title: 'x', questions: [] })!.questions).toBeUndefined();
    expect(normMsg({ id: 'r', kind: 'report', title: 'x', questions: [{ question: 'a' }] })!.questions).toBeUndefined();
    expect(normQuestions(Array.from({ length: 12 }, (_, i) => ({ question: `Q${i}` })))).toHaveLength(8);
  });
  it('sends only when every question has an answer it allows', () => {
    const qs = normQuestions([{ question: 'Deploy?', options: ['Yes', 'No'], allowText: false }, { question: 'Why?' }])!;
    expect(formReady(qs, ['Yes', 'because'])).toBe(true);
    expect(formReady(qs, ['Yes', '  '])).toBe(false);
    expect(formReady(qs, ['Maybe', 'because'])).toBe(false); // typed where only the buttons count
    expect(formReady([], [])).toBe(false);
  });
});

describe('agent messages: states', () => {
  it('an open question past its time counts as expired', () => {
    expect(stateOf(q('a'), now)).toBe('open');
    expect(stateOf(q('a', { expires: at(-1) }), now)).toBe('expired');
    expect(stateOf(q('a', { expires: at(0) }), now)).toBe('expired');
    expect(stateOf(q('a', { expires: '' }), now)).toBe('open');
    expect(waiting(q('a'), now)).toBe(true);
    expect(waiting(q('a', { state: 'answered' }), now)).toBe(false);
    expect(waiting(msg({ id: 'x' }), now)).toBe(false);
    expect(waitingCount([q('a'), q('b', { expires: at(-9) }), msg({ id: 'c' })], now)).toBe(1);
  });
  it('labels the rows of the inbox', () => {
    expect(stateLabel(q('a'), now)).toEqual({ text: 'Waiting for you', tone: 'wait' });
    expect(stateLabel(q('a', { state: 'answered', answer: 'Deploy  now\nplease' }), now)).toEqual({ text: 'Answered: “Deploy now please”', tone: 'ok' });
    expect(stateLabel(q('a', { state: 'answered', answer: 'x'.repeat(90) }), now).text).toMatch(/^Answered: “x{39}…”$/);
    expect(stateLabel(q('a', { expires: at(-5) }), now)).toEqual({ text: 'Expired', tone: 'muted' });
    expect(stateLabel(q('a', { state: 'dismissed' }), now)).toEqual({ text: 'Dismissed', tone: 'muted' });
    expect(stateLabel(msg({ id: 'r', kind: 'report', level: 'success' }), now).text).toBe('Done');
    expect(stateLabel(msg({ id: 'r', kind: 'report', level: 'error' }), now)).toEqual({ text: 'Failed', tone: 'error' });
    expect(stateLabel(msg({ id: 'r', kind: 'report' }), now).text).toBe('Report');
    expect(stateLabel(msg({ id: 'a', urgent: true }), now)).toEqual({ text: 'Urgent', tone: 'error' });
    expect(stateLabel(msg({ id: 'a', level: 'warn' }), now).text).toBe('Warning');
    expect(stateLabel(msg({ id: 'a' }), now)).toEqual({ text: 'Alert', tone: 'info' });
  });
  it('icons, filters, counts', () => {
    expect([kindIcon(q('a')), kindIcon(msg({ id: 'a', urgent: true })), kindIcon(msg({ id: 'a', kind: 'report' })), kindIcon(msg({ id: 'a', level: 'success' })), kindIcon(msg({ id: 'a', level: 'error' })), kindIcon(msg({ id: 'a' }))])
      .toEqual(['help', 'call', 'list_checks', 'check_circle', 'alert', 'bell']);
    const l = [q('a'), msg({ id: 'b', kind: 'report', read: true }), msg({ id: 'c' })];
    expect(filterMsgs(l, 'all')).toHaveLength(3);
    expect(filterMsgs(l, 'question').map((m) => m.id)).toEqual(['a']);
    expect(filterMsgs(l, 'report').map((m) => m.id)).toEqual(['b']);
    expect(filterMsgs(l, 'alert').map((m) => m.id)).toEqual(['c']);
    expect(unreadCount(l)).toBe(2);
  });
});

describe('agent messages: the full-page queue', () => {
  it('new alerts and open questions come up; reports, updates and read ones do not', () => {
    expect(wantsPage(q('a'), undefined, now)).toBe(true);
    expect(wantsPage(msg({ id: 'a' }), undefined, now)).toBe(true);
    expect(wantsPage(msg({ id: 'a', kind: 'report' }), undefined, now)).toBe(false);
    expect(wantsPage(msg({ id: 'a', read: true }), undefined, now)).toBe(false);
    expect(wantsPage(q('a', { expires: at(-1) }), undefined, now)).toBe(false);
    expect(wantsPage(q('a', { state: 'answered' }), q('a'), now)).toBe(false); // an answer from another device
    expect(wantsPage(q('a'), q('a'), now)).toBe(false); // already known: never twice
    // quiet hours, a pause, a muted agent: it waits in the inbox; a priority call later still comes up
    expect(wantsPage(q('a', { quiet: true }), undefined, now)).toBe(false);
    expect(wantsPage(msg({ id: 'a', quiet: true }), undefined, now)).toBe(false);
    expect(wantsPage(q('a', { quiet: true, call: 'priority' }), q('a', { quiet: true }), now)).toBe(true);
  });
  it('orders: opened by hand, then urgent, then questions by expiry, then the rest oldest first', () => {
    const list = [
      msg({ id: 'alert-new', created: at(-10) }), msg({ id: 'alert-old', created: at(-300) }),
      q('q-late', { expires: at(900) }), q('q-soon', { expires: at(60) }),
      msg({ id: 'urgent', urgent: true, created: at(-5) }), msg({ id: 'report', kind: 'report' }),
    ];
    const ids = ['alert-new', 'q-late', 'report', 'alert-old', 'urgent', 'q-soon'];
    expect(pageOrder(ids, list, now)).toEqual(['urgent', 'q-soon', 'q-late', 'alert-old', 'report', 'alert-new']);
    expect(pageOrder(ids, list, now, 'report')[0]).toBe('report');
    expect(pageOrder(ids, list, now, 'report').slice(1, 3)).toEqual(['urgent', 'q-soon']);
  });
  it('drops ids that are gone and repeats; an answered or expired question loses its place', () => {
    const list = [q('a', { expires: at(30) }), q('b', { state: 'answered', created: at(-900) }), q('c', { expires: at(-1), urgent: true, created: at(-800) }), msg({ id: 'd', created: at(-100) })];
    expect(pageOrder(['a', 'gone', 'a', 'b', 'c', 'd'], list, now)).toEqual(['a', 'b', 'c', 'd']);
    expect(pageOrder([], list, now)).toEqual([]);
  });
  it('answer keys: 1–6 for the options there are', () => {
    expect(optionKey('1', ['a', 'b'])).toBe(0);
    expect(optionKey('2', ['a', 'b'])).toBe(1);
    expect(optionKey('3', ['a', 'b'])).toBe(-1);
    expect(optionKey('0', ['a'])).toBe(-1);
    expect(optionKey('a', ['a'])).toBe(-1);
    expect(optionKey('1')).toBe(-1);
  });
});

describe('agent messages: time', () => {
  it('counts down', () => {
    expect(countdown(at(582), now)).toBe('9:42');
    expect(countdown(at(59), now)).toBe('0:59');
    expect(countdown(at(0.2), now)).toBe('0:01');
    expect(countdown(at(3600), now)).toBe('1 h 00 min');
    expect(countdown(at(3900), now)).toBe('1 h 05 min');
    expect(countdown(at(86400 + 3 * 3600 + 5), now)).toBe('1 d 3 h');
    expect(countdown(at(0), now)).toBe('');
    expect(countdown(at(-30), now)).toBe('');
    expect(countdown(undefined, now)).toBe('');
    expect(countdown('not a date', now)).toBe('');
  });
  it('hurries in the last minute', () => {
    expect(hurry(at(59), now)).toBe(true);
    expect(hurry(at(61), now)).toBe(false);
    expect(hurry(at(-1), now)).toBe(false);
    expect(hurry(undefined, now)).toBe(false);
  });
  it('says when', () => {
    expect(when(at(-20), now)).toBe('just now');
    expect(when(at(-300), now)).toBe('5 min ago');
    expect(when(at(-7200), now)).toBe('2 h ago');
    expect(when(at(-30 * 86400), now)).toMatch(/Oct/);
    expect(when('', now)).toBe('');
  });
});

describe('agent messages: calls', () => {
  it('reads the call of a question and nothing else', () => {
    expect(normMsg({ id: 'a', kind: 'question', title: 'x', state: 'open', call: 'priority', callReason: 'disk full', urgent: true })).toMatchObject({ call: 'priority', callReason: 'disk full', urgent: true });
    expect(normMsg({ id: 'a', kind: 'question', title: 'x', call: 'loud' })!.call).toBe('');
    expect(normMsg({ id: 'a', kind: 'alert', title: 'x', call: 'call' })!.call).toBe('');
  });
  it('a call is on only while the question is open', () => {
    expect(callOf(q('a', { call: 'call' }), now)).toBe('call');
    expect(callOf(q('a', { call: 'priority', expires: at(-1) }), now)).toBe('');
    expect(callOf(q('a', { call: 'priority', state: 'answered' }), now)).toBe('');
    expect(callOf(q('a'), now)).toBe('');
  });
  it('says what is ringing: a call, a priority call, or just urgent', () => {
    expect(callLine(q('a', { call: 'call', urgent: true }), now)).toMatchObject({ title: 'Calling your phones', priority: false });
    expect(callLine(q('a', { call: 'priority', urgent: true }), now)).toMatchObject({ title: 'Priority call', priority: true });
    expect(callLine(q('a', { call: 'priority', urgent: true }), now)!.text).toContain('Do Not Disturb');
    expect(callLine(q('a', { call: 'priority', urgent: true }), now)!.text).toContain('for 30 seconds'); // the phones ring 30 s, not until answered
    expect(callLine(q('a', { call: 'call', urgent: true }), now)!.text).toBe('They ring for 30 seconds.');
    expect(callLine(q('a', { urgent: true }), now)!.title).toBe('Your phones are ringing');
    expect(callLine(msg({ id: 'x', urgent: true }), now)!.text).toBe('They stop when you dismiss this.');
    expect(callLine(msg({ id: 'x', urgent: true, read: true }), now)).toBeNull();
    expect(callLine(q('a', { call: 'priority', state: 'dismissed' }), now)).toBeNull();
    expect(callLine(q('a'), now)).toBeNull();
  });
  it('labels called questions in the inbox', () => {
    expect(stateLabel(q('a', { call: 'call' }), now)).toEqual({ text: 'Calling you', tone: 'wait' });
    expect(stateLabel(q('a', { call: 'priority' }), now)).toEqual({ text: 'Priority call', tone: 'error' });
    expect(stateLabel(q('a', { call: 'call', expires: at(-5) }), now)).toEqual({ text: 'Called · missed', tone: 'muted' });
    expect(stateLabel(q('a', { call: 'priority', expires: at(-5) }), now)).toEqual({ text: 'Priority call · missed', tone: 'error' });
    expect(stateLabel(q('a', { call: 'call', state: 'dismissed' }), now).text).toBe('Called · dismissed');
    expect(stateLabel(q('a', { call: 'priority', state: 'answered', answer: 'Stop' }), now).text).toBe('Answered: “Stop”');
    expect(kindIcon(q('a', { call: 'call' }))).toBe('call');
  });
  it('a question that becomes a call comes up again, and a priority call goes first', () => {
    expect(wantsPage(q('a', { call: 'call' }), q('a'), now)).toBe(true);
    expect(wantsPage(q('a', { call: 'call' }), q('a', { call: 'call' }), now)).toBe(false);
    expect(wantsPage(q('a', { call: 'call', state: 'answered' }), q('a'), now)).toBe(false);
    const list = [msg({ id: 'urgent', urgent: true, created: at(-900) }), q('prio', { call: 'priority', urgent: true, expires: at(900) }), q('plain', { expires: at(30) })];
    expect(pageOrder(['plain', 'urgent', 'prio'], list, now)).toEqual(['prio', 'urgent', 'plain']);
  });
});

describe('live agent sessions (PROTOCOL 42)', () => {
  it('normalizes and orders: needs you, working, ready, done; the latest first', () => {
    const l = normSessions([
      { id: 'a', agent: 'Claude Code', project: 'orbit', state: 'done', updated: at(-10) },
      { id: 'b', agent: 'Codex', project: 'api', state: 'working', updated: at(-300) },
      { id: 'c', agent: 'Claude Code', project: 'site', state: 'needs', detail: 'Bash: npm test', updated: at(-600) },
      { id: 'd', agent: 'Cursor', state: 'working', updated: at(-5), source: 'mcp' },
      { nope: true }, null, { id: '', state: 'done' },
    ]);
    expect(l.map((s) => s.id)).toEqual(['c', 'd', 'b', 'a']);
    expect(l[1].source).toBe('mcp');
    expect(l[2].source).toBe('hook');
    expect(needsCount(l)).toBe(1);
    expect(normSession({ id: 'x', state: 'sleeping', started: '0001-01-01T00:00:00Z' })).toMatchObject({ state: 'working', agent: 'An agent', started: '' });
    expect(normSessions('nope')).toEqual([]);
  });
  it('labels each state', () => {
    const s = (state: string) => sessionLabel(normSession({ id: 'x', state })!);
    expect([s('needs'), s('working'), s('idle'), s('done')].map((l) => `${l.text}/${l.tone}`)).toEqual(['Needs you/wait', 'Working/info', 'Ready/muted', 'Done/ok']);
  });
  it('keeps a session\'s steps (PROTOCOL 42.4): tools and prompts, the last 20', () => {
    const st = normSteps([
      { at: at(-60), kind: 'prompt', text: 'Fix the header' },
      { at: at(-30), kind: 'tool', tool: 'Bash', text: 'npm test' },
      { at: '0001-01-01T00:00:00Z', kind: 'tool', tool: 'github/create_issue' },
      { kind: 'prompt', text: '' }, { kind: 'thought', text: 'x' }, null, 'nope',
    ]);
    expect(st).toEqual([
      { at: at(-60), kind: 'prompt', tool: '', text: 'Fix the header' },
      { at: at(-30), kind: 'tool', tool: 'Bash', text: 'npm test' },
      { at: '', kind: 'tool', tool: 'github/create_issue', text: '' },
    ]);
    expect(st.map(stepLine)).toEqual(['You: Fix the header', 'Bash · npm test', 'github/create_issue']);
    expect(normSteps(Array.from({ length: 30 }, (_, i) => ({ kind: 'tool', tool: 'Read', text: `f${i}` }))).map((x) => x.text)).toEqual(Array.from({ length: 20 }, (_, i) => `f${i + 10}`));
    expect(normSession({ id: 'x', state: 'working' })!.steps).toEqual([]);
    expect(normSteps('nope')).toEqual([]);
  });
  it('keeps the steps a row had when the live list comes without them', () => {
    const prev = normSessions([{ id: 'a', state: 'working', steps: [{ kind: 'tool', tool: 'Bash', text: 'make' }] }]);
    const next = keepSteps(normSessions([{ id: 'a', state: 'done' }, { id: 'b', state: 'idle' }]), prev);
    expect(next.map((s) => [s.id, s.state, s.steps.length])).toEqual([['b', 'idle', 0], ['a', 'done', 1]]);
  });
  it('shows a closed permission request as back in the terminal', () => {
    const m = normMsg({ id: 'p', kind: 'question', agent: 'Codex', title: 'Allow Bash: ls?', state: 'expired', tool: 'Bash', options: ['Allow once', 'Deny'] })!;
    expect(m.tool).toBe('Bash');
    expect(stateLabel(m, now).text).toBe('In the terminal');
    expect(normMsg({ id: 'q', kind: 'question', title: 'x', state: 'open' })!.tool).toBeUndefined();
  });
});

describe('the Morning card (docs/PROTOCOL.md 63)', () => {
  it('keeps the lines that open something, and an app only for a session', () => {
    const open = { kind: 't3code', env: 'e1', thread: 't1', label: 'Open in T3 Code' };
    const c = normMorning({ title: 'Overnight: 2 finished', at: at(0), lines: [
      { kind: 'waiting', id: 'm1', agent: 'Codex', title: 'Deploy?', at: at(-60), open }, { kind: 'finished', session: 'x:1', title: 'Done', project: 'api', at: at(-90), open },
      { kind: 'finished', session: 'x:2', title: 'Done', open: { ...open, kind: 'other' } }, { kind: 'toString', id: 'm2' }, { kind: 'failed' }, null] })!;
    expect(c.lines.map((l) => [l.kind, l.id || l.session, l.agent, l.open?.thread])).toEqual([['waiting', 'm1', 'Codex', undefined], ['finished', 'x:1', 'An agent', 't1'], ['finished', 'x:2', 'An agent', undefined]]);
  });
  it('no lines, no card', () => {
    for (const r of [{ lines: [] }, {}, null, { title: 'x', lines: 'y' }]) expect(normMorning(r)).toBeNull();
  });
  it('is on unless turned off', () => {
    expect([normSettings({}).morning, normSettings({ morning: false }).morning]).toEqual([true, false]);
  });
});

describe('the AI agent connection (docs/PROTOCOL.md 40)', () => {
  it('normalizes GET /api/agentlink', () => {
    expect(normLink({ connected: true, addedAt: '2026-11-01T10:00:00Z' })).toEqual({ connected: true, addedAt: '2026-11-01T10:00:00Z' });
    expect(normLink({ connected: false, pending: { request: 'ab12', at: '2026-11-14T12:00:00Z' } })).toEqual({ connected: false, pending: { request: 'ab12', at: '2026-11-14T12:00:00Z' } });
    expect(normLink({ connected: true, addedAt: '0001-01-01T00:00:00Z', pending: { request: '' } })).toEqual({ connected: true });
    expect(normLink(null)).toEqual({ connected: false });
  });
  it('questions from AI agents: auto unless always Orbithread', () => {
    expect(normSettings({ questions: 'orbit' }).questions).toBe('orbit');
    expect(normSettings({ questions: 'forge' }).questions).toBe('auto');
    expect(normSettings({}).questions).toBe('auto');
  });
  it('reading phone notifications: off unless turned on', () => {
    expect(normSettings({ readNotifications: true }).readNotifications).toBe(true);
    expect(normSettings({ readNotifications: 'yes' }).readNotifications).toBe(false);
    expect(normSettings({}).readNotifications).toBe(false);
  });
});
