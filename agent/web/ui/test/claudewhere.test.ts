// SPDX-License-Identifier: GPL-3.0-or-later
// Where Claude Code runs (src/lib/claudewhere.ts, PROTOCOL 49.13): which rows Settings shows, the save bodies, and the
// words that name the place.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { distroBody, distroChoice, distroName, placeAt, placeName, whereBody, whereRows, whereSaved, wslDirBody, wslOf } from '../src/lib/claudewhere';
import { claudeLine, getVoice, putVoice, type VoiceClaude } from '../src/lib/voice';
import { searchSettings, settingsItems } from '../src/lib/settings';

const wsl = (distros: string[], def = distros[0] ?? '') => ({ available: distros.length > 0, distros, default: def });
const place = (o: Partial<VoiceClaude> = {}) => ({ where: '' as const, distro: '', wslDir: '', wslHome: '', wsl: wsl([]), ...o });

describe('wslOf', () => {
  it('reads claude.wsl safely', () => {
    expect(wslOf(undefined)).toEqual({ available: false, distros: [], default: '' });
    expect(wslOf({ available: 'yes', distros: 'Ubuntu', default: 3 })).toEqual({ available: false, distros: [], default: '' });
    expect(wslOf({ available: true, distros: ['Ubuntu', '', 4, 'Debian'], default: 'Ubuntu' })).toEqual({ available: true, distros: ['Ubuntu', 'Debian'], default: 'Ubuntu' });
    expect(wslOf({ available: true, distros: ['Ubuntu'], default: 'Ubuntu', notes: 'Claude can\'t read Orbithread Notes from Ubuntu.' }).notes).toBe('Claude can\'t read Orbithread Notes from Ubuntu.');
  });
});

describe('whereRows', () => {
  it('hides everything without WSL', () => {
    expect(whereRows(place())).toEqual({ where: false, distro: '', wslDir: false, pcDir: true });
  });
  it('offers WSL when it is there', () => {
    expect(whereRows(place({ wsl: wsl(['Ubuntu']) }))).toEqual({ where: true, distro: '', wslDir: false, pcDir: true });
  });
  it('shows the one distribution as text, several as a select', () => {
    expect(whereRows(place({ where: 'wsl', wsl: wsl(['Ubuntu']) }))).toEqual({ where: true, distro: 'text', wslDir: true, pcDir: false });
    expect(whereRows(place({ where: 'wsl', wsl: wsl(['Ubuntu', 'Debian']) })).distro).toBe('select');
  });
  it('keeps the choice in view when WSL or the chosen distribution went away', () => {
    expect(whereRows(place({ where: 'wsl' }))).toEqual({ where: true, distro: '', wslDir: true, pcDir: false });
    expect(whereRows(place({ where: 'wsl', distro: 'Old', wsl: wsl(['Ubuntu']) })).distro).toBe('select');
  });
  it('reads an older agent (no WSL fields) as this computer', () => {
    expect(whereRows({})).toEqual({ where: false, distro: '', wslDir: false, pcDir: true });
  });
});

describe('the distribution', () => {
  it('stands for the default one with an empty value', () => {
    const w = wsl(['Ubuntu', 'Debian'], 'Ubuntu');
    expect(distroChoice(place({ where: 'wsl', wsl: w }))).toBe('');
    expect(distroChoice(place({ where: 'wsl', distro: 'Ubuntu', wsl: w }))).toBe('');
    expect(distroChoice(place({ where: 'wsl', distro: 'Debian', wsl: w }))).toBe('Debian');
  });
  it('names the place', () => {
    const w = wsl(['Ubuntu-20.04', 'Debian'], 'Ubuntu-20.04');
    expect(distroName(place({ wsl: w }))).toBe('');
    expect(distroName(place({ where: 'wsl', wsl: w }))).toBe('Ubuntu-20.04');
    expect(placeName(place({ where: 'wsl', distro: 'Debian', wsl: w }), 'this PC')).toBe('WSL (Debian)');
    expect(placeName(place({ where: 'wsl' }), 'this PC')).toBe('WSL');
    expect(placeName(place(), 'this PC')).toBe('this PC');
    expect(placeAt(place(), 'this PC')).toBe('on this PC');
    expect(placeAt(place({ where: 'wsl', wsl: w }), 'this PC')).toBe('in WSL (Ubuntu-20.04)');
    expect(whereSaved(place({ where: 'wsl', wsl: w }), 'this PC')).toBe('Claude Code runs in WSL (Ubuntu-20.04)');
    expect(whereSaved(place(), 'this PC')).toBe('Claude Code runs on this PC');
  });
});

describe('save bodies', () => {
  it('sends one field each', () => {
    expect(whereBody('wsl')).toEqual({ claude: { where: 'wsl' } });
    expect(whereBody('')).toEqual({ claude: { where: '' } });
    expect(distroBody('Debian')).toEqual({ claude: { distro: 'Debian' } });
    expect(distroBody('')).toEqual({ claude: { distro: '' } });
    expect(wslDirBody('  /home/me/notes ')).toEqual({ claude: { wslDir: '/home/me/notes' } });
    expect(wslDirBody('')).toEqual({ claude: { wslDir: '' } });
  });
});

describe('GET / PUT /api/voice with WSL', () => {
  afterEach(() => vi.unstubAllGlobals());
  it('fills the WSL fields an older agent leaves out', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ claude: { enabled: true } }), { status: 200 })));
    const c = (await getVoice()).claude;
    expect([c.where, c.distro, c.wslDir, c.wslHome]).toEqual(['', '', '', '']);
    expect(c.wsl).toEqual({ available: false, distros: [], default: '' });
  });
  it('reads them, and sends a place change as it is', async () => {
    const claude = { where: 'wsl', distro: 'Debian', wslDir: '/srv', wslHome: '/home/me', wsl: { available: true, distros: ['Ubuntu', 'Debian'], default: 'Ubuntu' } };
    const f = vi.fn(async (_u: string, _i?: RequestInit) => new Response(JSON.stringify({ claude }), { status: 200 }));
    vi.stubGlobal('fetch', f);
    const c = (await putVoice(whereBody('wsl'))).claude;
    expect(JSON.parse(String(f.mock.calls[0][1]?.body))).toEqual({ claude: { where: 'wsl' } });
    expect(f.mock.calls[0][1]?.method).toBe('PUT');
    expect({ where: c.where, distro: c.distro, wslDir: c.wslDir, wslHome: c.wslHome, wsl: c.wsl }).toEqual(claude);
  });
  it('passes on the sentence of a refused value', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'There’s no folder /nope in WSL.' }), { status: 400 })));
    await expect(putVoice(wslDirBody('/nope'))).rejects.toThrow('There’s no folder /nope in WSL.');
  });
});

describe('claudeLine names WSL', () => {
  const c = (o: Partial<VoiceClaude>): VoiceClaude => ({
    enabled: false, dir: '', home: '', followUp: true, model: '', found: true, version: '2.1.3 (Claude Code)', speak: true, speakVoice: '', speakRate: 0, voices: [],
    speakEngine: 'windows', naturalVoice: 'F1', natural: { installed: false, installing: false, downloadBytes: 0, voices: [] }, ...o,
  });
  const w = wsl(['Ubuntu-20.04'], 'Ubuntu-20.04');
  it('found', () => {
    expect(claudeLine(c({}))).toEqual({ text: 'Claude Code 2.1.3', tone: '' });
    expect(claudeLine(c({ where: 'wsl', wsl: w }))).toEqual({ text: 'Claude Code 2.1.3 in WSL (Ubuntu-20.04)', tone: '' });
    expect(claudeLine(c({ where: 'wsl', wsl: w, enabled: true }))).toEqual({ text: 'Claude Code 2.1.3 in WSL (Ubuntu-20.04) · on', tone: 'ok' });
  });
  it('not found', () => {
    expect(claudeLine(c({ where: 'wsl', wsl: w, found: false, enabled: true }))).toEqual({
      text: 'Claude Code isn’t installed in WSL (Ubuntu-20.04). Install it there, sign in once in a WSL terminal (run claude), then come back.', tone: 'err' });
  });
});

describe('Settings search', () => {
  it('finds the WSL rows, and the last answer’s shortcut', () => {
    const items = settingsItems({ mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', osName: 'Windows' });
    const anchors = (q: string) => searchSettings(q, items).flatMap((h) => h.items.map((i) => i.anchor));
    expect(anchors('wsl')).toEqual(expect.arrayContaining(['voice-claude-where', 'voice-claude-distro', 'voice-claude-wsldir']));
    expect(anchors('claude chat')).toEqual(expect.arrayContaining(['keys']));
  });
});
