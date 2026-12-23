// SPDX-License-Identifier: GPL-3.0-or-later
import { afterEach, describe, expect, it, vi } from 'vitest';
import { claudeLine, getVoice, LISTEN, listenHint, listenOf, hotkeyHint, installModel, KEEP_DAYS, meetLine, modelCost, modelState, naturalLine, promptIntent, putVoice, quoted, rateLabel, recordLine,
  RECORD_HINT, recordHint, recordMeeting, setMeeting, SHOTS, shotsHint, statusLine, systemVoice, uninstallModel,
  type SpeechModelView, type VoiceSettings } from '../src/lib/voice';

const commands = [
  { intent: 'pause', label: 'Pause', phrases: ['pause', 'stop'] },
  { intent: 'next', label: 'Next', phrases: ['next', 'next track'] },
];
const base = (o: Partial<VoiceSettings> = {}, st: Partial<VoiceSettings['status']> = {}): VoiceSettings => ({
  enabled: false, mid: true, aliases: [], off: [], custom: [], targets: [], commands, prompts: [], downloadBytes: 60 << 20,
  claude: { enabled: false, dir: '', home: 'C:\\Users\\me', followUp: true, model: '', found: false, speak: true, speakVoice: '', speakRate: 0, voices: [],
    speakEngine: 'windows', naturalVoice: 'F1', natural: { installed: false, installing: false, downloadBytes: 128_774_318, voices: [] } },
  model: 'light', language: 'en', hindi: { models: [], voice: '' }, models: [
    { id: 'light', name: 'Light', kind: 'nemo-ctc', line: 'The quickest.', licence: 'CC-BY-4.0', downloadBytes: 60 << 20, memoryBytes: 300 << 20,
      installed: true, installing: false, chosen: true, loaded: false },
    { id: 'whisper-large', name: 'Whisper large-v3', kind: 'whisper', line: 'The most careful, and slow.', licence: 'MIT',
      downloadBytes: 1_068_482_488, memoryBytes: 4.8 * (1 << 30), installed: false, installing: false, chosen: false, loaded: false },
  ],
  meeting: { supported: true, auto: true, hotkey: true, hotkeyName: 'Alt+Space', on: false, sound: false, lines: 0, dropped: 0,
    record: false, ask: true, consent: '', consentDefault: 'I’m using a notetaker…', keepDays: 30, instructions: '', folder: 'C:\\Notes\\Meetings' },
  status: { supported: true, installed: true, installing: false, listening: false, ...st }, ...o,
});

afterEach(() => vi.unstubAllGlobals());

describe('voice', () => {
  it('finds the command a prompt asks for', () => {
    expect(promptIntent('Hey Orbit, next track', commands)).toBe('next');
    expect(promptIntent('Orbit, pause', commands)).toBe('pause');
    expect(promptIntent('Orbit, dance', commands)).toBe('');
  });
  it('quotes a command', () => expect(quoted(commands[1])).toBe('“Orbit, next”'));
  it('says what state it is in', () => {
    expect(statusLine(base({}, { installed: false })).text).toContain('60 MB');
    expect(statusLine(base({}, { installing: true, progress: 0.42 })).text).toContain('42%');
    expect(statusLine(base({ enabled: true, micName: 'Desk mic' }, { listening: true }))).toEqual({ text: 'Listening on Desk mic', tone: 'ok' });
    expect(statusLine(base({ enabled: true, micName: 'Desk mic' }, { micMissing: true })).tone).toBe('err');
    expect(statusLine(base({ enabled: true }, { gaming: true })).text).toBe('Off in gaming mode. Orbithread listens again when it ends.');
    expect(statusLine(base()).text).toBe('Off');
  });
  it('listens Live or On demand (PROTOCOL 49.22)', () => {
    expect(LISTEN.map((l) => l.id)).toEqual(['live', 'demand']);
    expect(listenOf(base())).toBe('live'); // an older Orbit leaves it out
    expect(listenOf(base({ listen: 'demand' }))).toBe('demand');
    expect(listenHint(base(), false)).toEqual({ text: 'Always listening for “Orbit, …”.', tone: '' });
    const demand = base({ enabled: true, listen: 'demand', micName: 'Desk mic' });
    expect(listenHint(demand, false).tone).toBe('err'); // no shortcut listens
    expect(listenHint(demand, true).tone).toBe('err'); // the Ask Claude shortcut needs Ask Claude on
    expect(listenHint({ ...demand, claude: { ...demand.claude, enabled: true } }, true)).toEqual({ text: 'Only listens when you press a shortcut.', tone: '' });
    expect(listenHint({ ...demand, launcher: 'voice' }, false).tone).toBe('');
    expect(statusLine(demand)).toEqual({ text: 'On demand: Desk mic is used only when you press a shortcut', tone: 'ok' });
    expect(statusLine({ ...demand, status: { ...demand.status, listening: true } }).text).toBe('Listening on Desk mic'); // a meeting
  });
  it('says whether Claude Code is there', () => {
    const c = base().claude;
    expect(claudeLine(c)).toEqual({ text: expect.stringContaining('isn’t installed'), tone: '' });
    expect(claudeLine({ ...c, enabled: true }).tone).toBe('err');
    expect(claudeLine({ ...c, found: true, version: '2.1.326 (Claude Code)' })).toEqual({ text: 'Claude Code 2.1.326', tone: '' });
    expect(claudeLine({ ...c, found: true, enabled: true, version: '2.1.326 (Claude Code)' })).toEqual({ text: 'Claude Code 2.1.326 · on', tone: 'ok' });
  });
  it('says what the natural voice needs', () => {
    const n = base().claude.natural;
    expect(naturalLine(n)).toEqual({ text: 'A one-time 123 MB download.', tone: '' });
    expect(naturalLine({ ...n, installing: true, progress: 0.42 }).text).toBe('Downloading the natural voice… 42%');
    expect(naturalLine({ ...n, error: 'Couldn’t download the natural voice: server answered 404' }).tone).toBe('err');
  });
  it('fills what an older agent leaves out of claude', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...base(), claude: { enabled: true, voices: null } }), { status: 200 })));
    const v = await getVoice();
    expect(v.claude.speakEngine).toBe('windows');
    expect(v.claude.naturalVoice).toBe('F1');
    expect(v.claude.natural).toEqual({ installed: false, installing: false, downloadBytes: 0, voices: [] });
  });
  it('has commands in the middle of speech on when an older agent leaves it out', async () => {
    const { mid: _, ...old } = base();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(old), { status: 200 })));
    expect((await getVoice()).mid).toBe(true);
  });
  it('says how a meeting is listened to', () => {
    const m = base().meeting;
    expect(meetLine(m)).toEqual({ text: 'Off', tone: '' });
    expect(meetLine({ ...m, on: true, sound: true })).toEqual({ text: 'Listening: Me and PC sound', tone: 'ok' });
    expect(meetLine({ ...m, on: true }).text).toBe('Listening: microphone only (PC sound not available)');
    expect(meetLine({ ...m, on: true, sound: true, call: 'Zoom' }).text).toBe('Listening to the Zoom call: Me and PC sound');
  });
  it('says each speech model’s state on this PC', () => {
    const w: SpeechModelView = base().models[1];
    expect(modelState(w)).toEqual({ text: 'Not downloaded', tone: '' });
    expect(modelState({ ...w, installing: true, progress: 0.42 }).text).toBe('Downloading 42%');
    expect(modelState({ ...w, error: 'Couldn’t download Whisper large-v3: server answered 404' }).tone).toBe('err');
    expect(modelState({ ...w, installed: true })).toEqual({ text: 'Downloaded', tone: '' });
    expect(modelState({ ...w, installed: true, chosen: true, loaded: true })).toEqual({ text: 'In use', tone: 'ok' });
    expect(modelState({ ...w, installed: true, chosen: true, note: 'Whisper large-v3 couldn’t be loaded: the light model reads everything' }))
      .toEqual({ text: 'Whisper large-v3 couldn’t be loaded: the light model reads everything.', tone: 'err' });
    expect(modelState(base().models[0])).toEqual({ text: 'In use', tone: 'ok' });
  });
  it('says what a speech model costs, from the agent’s numbers', () => {
    const [l, w] = base().models;
    expect(modelCost(l)).toBe('60 MB download · about 300 MB of memory in use');
    expect(modelCost(w)).toBe('1019 MB download · about 4.8 GB of memory in use');
    expect(modelCost({ ...w, downloadBytes: 1.2 * (1 << 30) })).toBe('1.2 GB download · about 4.8 GB of memory in use');
  });
  it('names the hotkey that answers', () => {
    const m = base().meeting;
    expect(hotkeyHint(m)).toBe('While a meeting is on, Alt+Space shows what to say. Press it twice to open the launcher.');
    expect(hotkeyHint({ ...m, hotkeyName: '' })).toBe('While a meeting is on, the Orbithread hotkey shows what to say. Press it twice to open the launcher.');
  });
  it('fills what an older agent leaves out of meeting and the model', async () => {
    const { meeting: _, model: _m, models: _h, ...old } = base();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(old), { status: 200 })));
    const v = await getVoice();
    expect(v.meeting).toEqual({ supported: false, auto: true, hotkey: true, hotkeyName: '', on: false, sound: false, lines: 0, dropped: 0,
      record: false, ask: true, consent: '', consentDefault: '', keepDays: 30, instructions: '', folder: '' });
    expect(v.model).toBe('light');
    expect(v.models).toEqual([]);
  });
  it('chooses the speech model for everything and the meeting switches', async () => {
    const f = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify(base()), { status: 200 }));
    vi.stubGlobal('fetch', f);
    await putVoice({ model: 'whisper-turbo' });
    await putVoice({ meeting: { auto: false } });
    await installModel('whisper-turbo');
    await uninstallModel('heavy');
    expect(f.mock.calls.map((c) => [String(c[0]).replace(/^.*\/api/, '/api'), c[1]?.method, c[1]?.body ? JSON.parse(String(c[1].body)) : undefined])).toEqual([
      ['/api/voice', 'PUT', { model: 'whisper-turbo' }], ['/api/voice', 'PUT', { meeting: { auto: false } }],
      ['/api/voice/models/whisper-turbo/install', 'POST', {}], ['/api/voice/models/heavy/install', 'DELETE', undefined]]);
  });
  it('starts a meeting', async () => {
    const f = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ ...base(), meeting: { ...base().meeting, on: true, sound: true } }), { status: 200 }));
    vi.stubGlobal('fetch', f);
    const v = await setMeeting(true);
    expect(f.mock.calls[0][0]).toContain('/api/voice/meeting');
    expect(JSON.parse(String(f.mock.calls[0][1]?.body))).toEqual({ on: true });
    expect(meetLine(v.meeting).text).toBe('Listening: Me and PC sound');
  });
  it('records off and asking first when an older agent leaves the recording out', async () => {
    const { record: _r, ask: _a, keepDays: _k, ...old } = base().meeting;
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...base(), meeting: old }), { status: 200 })));
    const m = (await getVoice()).meeting;
    expect([m.record, m.ask, m.keepDays]).toEqual([false, true, 30]);
  });
  it('saves the recording settings and starts or skips a recording', async () => {
    const f = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify(base()), { status: 200 }));
    vi.stubGlobal('fetch', f);
    await putVoice({ meeting: { record: true, ask: false, consent: 'Recording, OK?', keepDays: -1, instructions: 'I lead the team.' } });
    await recordMeeting(true);
    await recordMeeting(false);
    expect(f.mock.calls.map((c) => [String(c[0]).replace(/^.*\/api/, '/api'), c[1]?.method, c[1]?.body ? JSON.parse(String(c[1].body)) : undefined])).toEqual([
      ['/api/voice', 'PUT', { meeting: { record: true, ask: false, consent: 'Recording, OK?', keepDays: -1, instructions: 'I lead the team.' } }],
      ['/api/voice/meeting/record', 'POST', { on: true }], ['/api/voice/meeting/record', 'POST', { on: false }]]);
  });
  it('says whether this meeting is recorded', () => {
    const m = { ...base().meeting, on: true };
    expect(recordLine({ ...m, on: false, recording: 'on' }).text).toBe('');
    expect(recordLine(m).text).toBe('');
    expect(recordLine({ ...m, recording: 'asking' }).text).toContain('Start recording');
    expect(recordLine({ ...m, recording: 'on' })).toEqual({ text: 'Recording', tone: 'ok' });
    expect(recordLine({ ...m, recording: 'skipped' }).text).toBe('Not recording this meeting');
    expect(recordLine({ ...m, recording: 'failed', recordingError: 'the disk is full' })).toEqual({ text: 'Recording stopped: the disk is full', tone: 'err' });
    expect(KEEP_DAYS.map((k) => k.days)).toEqual([7, 30, 90, -1]);
  });
  it('says how many screenshots a recording has, where, and why none are taken', () => {
    const m = { ...base().meeting, on: true, recording: 'on' as const };
    expect(recordLine({ ...m, shots: 'window', shotsKept: 0 }).text).toBe('Recording · no screenshots yet');
    expect(recordLine({ ...m, shots: 'window', shotsKept: 1 }).text).toBe('Recording · 1 screenshot in shots/');
    expect(recordLine({ ...m, shots: 'screen', shotsKept: 12, shotsNote: 'the screen is locked' }).text)
      .toBe('Recording · 12 screenshots in shots/ · the screen is locked');
    expect(recordLine({ ...m, shots: 'window', shotsNote: 'no meeting window found (no Chrome window open)' }).text)
      .toBe('Recording · no screenshots yet · no meeting window found (no Chrome window open)');
    expect(recordLine({ ...m, shots: 'off', shotsKept: 3 }).text).toBe('Recording');
    expect(SHOTS.map((o) => o.id)).toEqual(['window', 'screen', 'off']);
    expect(shotsHint(undefined)).toContain('the meeting window only');
    expect(shotsHint('screen')).toContain('other apps too');
    expect(shotsHint('off')).toBe('No screenshots are taken.');
  });
  it('sets what the screenshots are of', async () => {
    const f = vi.fn(async () => new Response(JSON.stringify(base()), { status: 200 }));
    vi.stubGlobal('fetch', f);
    await putVoice({ meeting: { shots: 'screen' } });
    const [, init] = f.mock.calls[0] as unknown as [string, RequestInit];
    expect([init.method, JSON.parse(String(init.body))]).toEqual(['PUT', { meeting: { shots: 'screen' } }]);
  });
  it('says a reading speed in words', () => {
    expect([-5, -3, -1, 0, 2, 4, 5].map(rateLabel)).toEqual(['Much slower', 'Slower', 'A little slower', 'Normal', 'A little faster', 'Faster', 'Much faster']);
  });
});

describe('the Mac', () => {
  it('names the system’s voices and leaves screenshots out of recording', () => {
    expect(systemVoice(true)).toBe('Mac voice');
    expect(systemVoice(false)).toBe('Windows voice');
    expect(recordHint(false)).toBe(RECORD_HINT);
    expect(recordHint(true)).not.toContain('screenshot');
    expect(recordHint(true)).toContain('audio and the transcript');
  });
});
