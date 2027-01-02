// SPDX-License-Identifier: GPL-3.0-or-later
// Settings → Glass shell (lib/glassshell.ts): reading the agent's answer, and its words.
import { describe, expect, test } from 'vitest';
import { GLASS_RESTS, GLASS_STYLES, glassLine, glassOf, keysLine, noticesLine, perfText, restLine, savedLine, speedLine } from '../src/lib/glassshell';

const answer = { supported: true, style: 'bar', rest: 'small', hideTaskbar: false, light: true, takeKeys: true, running: true, hotkey: 'Ctrl+Alt+Shift+H', notices: 'denied' };

describe('the agent’s answer', () => {
  test('is read as it is', () => {
    expect(glassOf(answer)).toEqual({ ...answer, reason: '', error: '', hotkeyError: '', speed: null });
    expect(glassOf({ ...answer, error: 'a', hotkeyError: 'b' })).toMatchObject({ error: 'a', hotkeyError: 'b' });
  });
  test('something else is no answer', () => {
    for (const x of [null, undefined, '', 3, [], {}, { error: 'not found' }, { ok: true }]) expect(glassOf(x)).toBeNull();
  });
  test('odd values fall back to what is safe: off, the taskbar hidden, no keys read, access unknown', () => {
    expect(glassOf({ supported: false, reason: 'too old', style: 'neon', rest: 'sometimes', takeKeys: 'yes', running: 1, notices: 'maybe' }))
      .toEqual({ supported: false, reason: 'too old', style: 'off', rest: 'notch', hideTaskbar: true, light: false, takeKeys: false, running: false, error: '', hotkey: '', hotkeyError: '', notices: 'unknown', speed: null });
  });
});

describe('the words', () => {
  test('five styles, Off first, then Float', () => {
    expect(GLASS_STYLES.map((s) => s.id)).toEqual(['off', 'float', 'bar', 'rail', 'hub']);
    expect(GLASS_STYLES.map((s) => s.name)).toEqual(['Off', 'A Float', 'B Bar and island', 'C Rail and sidecar', 'D Nothing, then the hub']);
    expect(GLASS_STYLES.every((s) => s.about.length > 0 && s.about.length < 80)).toBe(true);
  });
  test('every style says that it is only a handle until you want it, and none that it stays', () => {
    for (const s of GLASS_STYLES.slice(1)) expect(s.about).toMatch(/handle/);
  });
  test('B is three tabs at the top now: no bar, and no apps at the bottom', () => {
    const about = GLASS_STYLES.find((s) => s.id === 'bar')!.about;
    expect(about).toMatch(/at the top.*three tabs.*apps.*island.*status/);
    expect(about).not.toMatch(/\bbar\b|bottom/);
  });
  test('five ways to rest, the recommended one first; each saved one is read as it is', () => {
    expect(GLASS_RESTS.map((r) => r.id)).toEqual(['clear', 'notch', 'small', 'always', 'none']);
    expect(GLASS_RESTS[0]).toEqual({ id: 'clear', name: 'When there is room', about: 'All of it while no window is there, else a small handle.', recommended: true });
    expect(GLASS_RESTS.filter((r) => r.recommended).map((r) => r.id)).toEqual(['clear']);
    expect(GLASS_RESTS.every((r) => r.about.length > 0 && r.about.length < 60)).toBe(true);
    for (const r of GLASS_RESTS.map((x) => x.id)) expect(glassOf({ ...answer, rest: r })?.rest).toBe(r);
    expect(glassOf({ supported: true })?.rest).toBe('notch');
    for (const s of ['float', 'bar', 'rail'] as const) {
      expect(restLine(s, 'notch')).toMatch(/^Only the handle shows.*also on an empty desktop\.$/);
      for (const r of ['clear', 'small', 'always', 'none'] as const) expect(restLine(s, r)).toBe('Your windows keep the whole screen with all of them.');
    }
    for (const r of GLASS_RESTS) {
      expect(restLine('hub', r.id)).toBe('D has only its handle: Nothing hides that too, the others show it.');
      expect(restLine('float', r.id)).not.toContain('settings file');
    }
    expect(new Set((['always', 'small', 'notch', 'none', 'clear'] as const).map((rest) => savedLine({ rest }))).size).toBe(5);
  });
  test('each change says what it did', () => {
    expect(savedLine({ style: 'off' })).toBe('Glass shell off');
    expect(savedLine({ style: 'rail' })).toBe('C Rail and sidecar on');
    expect(new Set([savedLine({ hideTaskbar: true }), savedLine({ hideTaskbar: false }), savedLine({ takeKeys: true }), savedLine({ takeKeys: false }), savedLine({ light: true }), savedLine({ light: false })]).size).toBe(6);
  });
  test('the Microsoft Store version says that Windows’ notifications aren’t available, and sends nobody to Windows', () => {
    expect(glassOf({ ...answer, notices: 'unavailable' })?.notices).toBe('unavailable');
    expect(noticesLine('unavailable')).toContain('Not available in the Microsoft Store version');
    expect(noticesLine('unavailable')).not.toMatch(/Windows|allow/i);
    expect(new Set((['allowed', 'denied', 'unknown', 'unavailable'] as const).map(noticesLine)).size).toBe(4);
  });
  test('Alt+Tab is promised only where it is taken', () => {
    expect(keysLine('hub')).toContain('Alt+Tab switches');
    for (const s of ['off', 'float', 'bar', 'rail'] as const) expect(keysLine(s)).toContain('only taken in D');
  });
  test('every key that is taken is named, in every style', () => {
    for (const s of ['off', 'float', 'bar', 'rail', 'hub'] as const)
      for (const k of ['Win alone', 'Win+A', 'Win+N', 'Win+Tab', 'Win+1 to 0', 'Alt+Tab']) expect(keysLine(s), s).toContain(k);
  });
});

describe('how fast it is here', () => {
  const fast = { openings: 12, opensInMs: 262.4, slow: false, glass: 'blur', glassWhy: '0 of 5 judged openings were slow' };
  const view = (speed: unknown, running = true) => glassOf({ ...answer, running, speed })!;
  test('one line: the number, or in the warning colour what is slow', () => {
    expect(speedLine(view(fast))).toEqual({ text: 'Opens in about 262 ms on this PC', warn: false });
    expect(speedLine(view({ ...fast, slow: true, slowMs: 640.2, cause: 'the graphics card is too slow for the blur' })))
      .toEqual({ text: 'Slow on this PC: about 640 ms. The graphics card is too slow for the blur.', warn: true });
    expect(speedLine(view({ ...fast, slow: true, slowMs: 640 }))!.text).toBe('Slow on this PC: about 640 ms.');
    // In time and yet not smooth.
    expect(speedLine(view({ ...fast, slow: true, stuttered: 3, missedPercent: 0.4, cause: 'the graphics card is too slow for the blur' })))
      .toEqual({ text: 'Stutters on this PC: 3 of 12 openings. The graphics card is too slow for the blur.', warn: true });
    expect(speedLine(view({ ...fast, slow: true, slowMs: 640, missedPercent: 38 }))!.text).toBe('Slow on this PC: about 640 ms, 38 % of the frames missing.');
    expect(speedLine(view({ ...fast, missedPercent: 4.2 }))!.text).toBe('Opens in about 262 ms on this PC, 4 % of the frames missing');
    // Every one was closed before it stood: no number is better than a wrong one.
    expect(speedLine(view({ ...fast, opensInMs: 0 }))).toEqual({ text: 'How fast it opens shows here after you have used it.', warn: false });
  });
  test('nothing while it is off or an older Orbithread answers; no number before it was used', () => {
    expect(speedLine(view(fast, false))).toBeNull();
    for (const x of [undefined, null, 'fast', 3]) expect(speedLine(view(x))).toBeNull();
    expect(speedLine(view({}))!.text).not.toMatch(/\d/);
  });
  test('which glass is in use, and why', () => {
    expect(glassLine(view(fast).speed!)).toBe('Blurred glass.');
    expect(glassLine(view({ ...fast, glass: 'tint', glassWhy: 'chosen in the settings' }).speed!)).toContain('chosen in the settings');
    expect(glassLine(view({ ...fast, glass: 'opaque', glassWhy: 'x' }).speed!)).toContain('Solid');
  });
  test('the details are plain text with every part, also of an answer with holes', () => {
    const t = perfText({ since: 'a', at: 'b', opensInMs: 262, openings: 12, slow: true, slowMs: 640, phase: 'ink', all: { count: 12, firstP95Ms: 21 }, kinds: [{ kind: 'open launcher', count: 7, firstP95Ms: 33 }],
      stallCount: 3, stalls: [{ at: 'c', turn: 'timer ink', ms: 80, cpuMs: 2, phasesMs: { other: 1, ink: 70 }, gc: true }], calls: { state: { count: 5, p95Ms: 0.4 } }, minutes: [{ at: '12:00', changed: 9 }],
      interactions: [{ at: 'd', kind: 'open', what: 'launcher', by: 'click', firstMs: 14, frames: 60, missed: 2, phasesMs: {} }, { at: 'e', kind: 'act', what: 'app', by: 'click', actMs: 31 }], around: { cpu: 'P', cores: 8, graphics: ['G1', 'G2'], draws: 'G2', power: 'battery' } });
    for (const x of ['SLOW: 640 ms, ink', 'P, 8 threads', 'G1, G2; the desktop: G2', 'battery', 'open launcher | 7 | 33 ms', 'timer ink: 80 ms (2 ms of work), ink 70, other 1, garbage collection', 'state | 5', '12:00 | 9', 'open launcher by click: first 14 ms', 'missed 2 of 62', 'act app by click: took 31 ms']) expect(t).toContain(x);
    expect(perfText({ openings: 12, slow: true, stuttered: 3, phase: 'missed' })).toContain('SLOW: 3 stuttered, missed');
    for (const x of [null, {}, { kinds: 3, stalls: [null], around: [] }]) expect(perfText(x)).not.toMatch(/undefined|NaN|null|\[object/);
  });
});
