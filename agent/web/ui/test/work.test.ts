// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { AUTO, choicesOf, deviceLine, kindLine, moved, shortWhy, workOf } from '../src/lib/work';

const offer = { models: [{ id: 'heavy', name: 'Heavy', ms: 900 }, { id: 'light', name: 'Light', ms: 0 }], cpu: 0.12, memFree: 8 * 2 ** 30, memAll: 16 * 2 ** 30, jobs: 0 };
const raw = {
  kinds: [{ id: 'dictation', where: 'a', last: { device: 'a', name: 'Desk', at: '', ms: 640 } }, { id: 'later', where: '' }],
  devices: [{ id: 'a', name: 'Desk', kind: 'pc', known: true, can: ['dictation'], via: 'lan', rtt: 3, offer },
    { id: 'b', name: 'Attic', kind: 'pc', known: true, can: [], why: 'heavy work: denied on Attic' }, { id: 'c', name: 'Mac', known: false, can: [] }],
};

describe('where heavy work runs', () => {
  it('reads the view, and nothing from an older Orbit', () => {
    expect(workOf(null)).toBeNull();
    expect(workOf({ error: 'not found' })).toBeNull();
    const w = workOf(raw)!;
    expect(w.kinds.map((k) => k.id)).toEqual(['dictation']);
    expect(w.auto).toBe(false);
    expect(w.noClaude).toBeNull();
  });
  it('offers only devices that can do it, with the reason for the others', () => {
    const w = workOf(raw)!;
    expect(choicesOf(w, w.kinds[0], 'this PC').map((c) => [c.id, c.label, c.off])).toEqual([
      ['', 'On this PC', false], ['a', 'Desk', false], ['b', 'Attic (not allowed there)', true], ['c', 'Mac (looking…)', true]]);
    const a = workOf({ ...raw, auto: true, kinds: [{ id: 'dictation', where: 'gone' }] })!;
    expect(choicesOf(a, a.kinds[0], 'this PC').map((c) => c.id)).toEqual(['', AUTO, 'a', 'b', 'c', 'gone']);
    const p = workOf({ ...raw, noClaude: true, kinds: [{ id: 'prompts', where: '' }] })!;
    expect(choicesOf(p, p.kinds[0], 'this PC')[1]).toEqual({ id: 'a', label: 'Desk (no Claude Code)', off: true });
    expect(p.noClaude).toBe(true);
  });
  it('says what a device can do and how busy it is, or what to do about it', () => {
    const w = workOf(raw)!;
    expect(deviceLine(w.devices[0])).toEqual({ text: 'Reads 10 s of speech in 0.9 s · 12% busy · 8.0 GB free · home network, 3 ms', tone: '' });
    expect(deviceLine(w.devices[1]).text).toContain('Do heavy work for this device');
    expect(deviceLine(w.devices[2]).tone).toBe('');
    expect(shortWhy('off or away')).toBe('off or away');
  });
  it('uses a device that Tailscale reaches through a relay, and says it may be slower', () => {
    const w = workOf({ ...raw, devices: [{ ...raw.devices[0], via: 'tailscale', rtt: 80, relay: true }, { ...raw.devices[0], id: 'd', via: 'tailscale', rtt: 9 }] })!;
    expect(choicesOf(w, w.kinds[0], 'this PC')[1]).toEqual({ id: 'a', label: 'Desk', off: false });
    expect(deviceLine(w.devices[0])).toEqual({ text: 'Reads 10 s of speech in 0.9 s · 12% busy · 8.0 GB free · Tailscale, 80 ms · goes through a relay, may be slower', tone: '' });
    expect(deviceLine(w.devices[1]).text).not.toContain('relay');
  });
  it('says where the last one ran', () => {
    const w = workOf(raw)!;
    expect(kindLine(w.kinds[0], 'this PC').text).toBe('Last one ran on Desk, in 0.6 s.');
    expect(kindLine({ ...w.kinds[0], last: { device: '', name: 'Lap', at: '', ms: 0, why: 'it isn’t answering' } }, 'this PC')).toEqual({ text: 'Last one ran on this PC: it isn’t answering.', tone: 'err' });
    expect(kindLine({ ...w.kinds[0], where: '' }, 'this PC').text).toBe('');
  });
  it('moves a device up and down, and not off the ends', () => {
    expect(moved(['a', 'b', 'c'], 'c', -1)).toEqual(['a', 'c', 'b']);
    expect(moved(['a', 'b', 'c'], 'a', -1)).toEqual(['a', 'b', 'c']);
    expect(moved(['a', 'b'], 'x', 1)).toEqual(['a', 'b']);
  });
});

describe('with voice commands off', () => {
  it('the settings stay: dictation and meetings work without them', async () => {
    const { offAnchors, settingsItems } = await import('../src/lib/settings');
    const hidden = offAnchors(settingsItems({ mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', osName: 'Windows' }), new Set(['voice']));
    expect(hidden.has('voice-cmds')).toBe(true);
    expect(hidden.has('voice-work')).toBe(false);
    expect(hidden.has('voice-work-claude')).toBe(false);
  });
});
