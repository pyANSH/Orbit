// SPDX-License-Identifier: GPL-3.0-or-later
// Quiet hours, pause and muted agents: the pure parts (lib/quiet.ts).
import { describe, expect, test } from 'vitest';
import { MAX_PAUSE_MS, hoursError, isMuted, morningLabel, muteList, normQuiet, pauseHour, pauseMorning, paused, quietPut, toggleMute, untilLabel, validTime } from '../src/lib/quiet';
import { normSettings, paceLine } from '../src/lib/agentmsg.svelte';
import { searchSettings, settingsItems } from '../src/lib/settings';

// local times: the helpers work on this computer's clock, whatever its time zone
const local = (day: number, h: number, m = 0) => new Date(2026, 10, day, h, m).getTime();
const iso = (t: number) => new Date(t).toISOString();

describe('quiet hours', () => {
  test('a value from the agent gets both times; junk becomes the defaults', () => {
    expect(normQuiet(undefined)).toEqual({ hours: false, from: '22:00', to: '07:00' });
    expect(normQuiet({ hours: true, from: '23:30', to: '06:15' })).toEqual({ hours: true, from: '23:30', to: '06:15' });
    expect(normQuiet({ hours: 'yes', from: '25:00', to: 7, until: 'soon' })).toEqual({ hours: false, from: '22:00', to: '07:00' });
    expect(normQuiet({ until: '2026-11-14T12:00:00Z' }).until).toBe('2026-11-14T12:00:00Z');
  });
  test('times are HH:MM on a 24-hour clock and must differ', () => {
    for (const ok of ['00:00', '07:05', '23:59']) expect(validTime(ok), ok).toBe(true);
    for (const bad of ['7:05', '24:00', '12:60', '10pm', '', null, 700]) expect(validTime(bad), String(bad)).toBe(false);
    expect(hoursError('22:00', '07:00')).toBe('');
    expect(hoursError('07:00', '22:00')).toBe('');
    expect(hoursError('08:00', '08:00')).toMatch(/differ/);
    expect(hoursError('', '08:00')).toMatch(/both/);
  });
});

describe('pause', () => {
  test('an hour from now', () => {
    const now = local(14, 13, 30);
    expect(Date.parse(pauseHour(now)) - now).toBe(3600000);
  });
  test('until the next 08:00: tomorrow by day, today in the small hours, and the button says which', () => {
    expect(pauseMorning(local(14, 13, 30))).toBe(iso(local(15, 8)));
    expect(morningLabel(local(14, 13, 30))).toBe('Until tomorrow 8:00');
    expect(pauseMorning(local(14, 8))).toBe(iso(local(15, 8))); // at 08:00 sharp: the next one
    expect(pauseMorning(local(14, 23, 59))).toBe(iso(local(15, 8)));
    expect(pauseMorning(local(15, 2))).toBe(iso(local(15, 8)));
    expect(morningLabel(local(15, 2))).toBe('Until 8:00');
    expect(Date.parse(pauseMorning(local(14, 8))) - local(14, 8)).toBeLessThan(MAX_PAUSE_MS);
  });
  test('paused only while the end is ahead', () => {
    const now = local(14, 13);
    expect(paused({ until: iso(now + 1000) }, now)).toBe(true);
    expect(paused({ until: iso(now) }, now)).toBe(false);
    expect(paused({ until: 'nope' }, now)).toBe(false);
    expect(paused({}, now)).toBe(false);
  });
  test('"until" shows the time, and the date when it is not today', () => {
    const now = local(14, 13);
    expect(untilLabel(iso(local(14, 14, 30)), now)).toBe('14:30');
    expect(untilLabel(iso(local(14, 9, 5)), now)).toBe('09:05');
    expect(untilLabel(iso(local(15, 8)), now)).toBe('Sun 15 Nov, 08:00');
    expect(untilLabel(undefined, now)).toBe('');
    expect(untilLabel('nope', now)).toBe('');
  });
  test('what is saved: a pause that is over is left out', () => {
    const now = local(14, 13);
    expect(quietPut({ hours: true, from: '23:00', to: '06:00', until: iso(now - 1) }, now)).toEqual({ hours: true, from: '23:00', to: '06:00' });
    expect(quietPut({ until: iso(now + 60000) }, now)).toEqual({ hours: false, from: '22:00', to: '07:00', until: iso(now + 60000) });
    expect(quietPut({ hours: true, until: undefined }, now)).toEqual({ hours: true, from: '22:00', to: '07:00' }); // Resume
  });
});

describe('muted agents', () => {
  test('the list: who wrote first, then muted names that never did, each once', () => {
    expect(muteList(['Claude Code', 'Codex'], ['codex', 'Backup agent'])).toEqual(['Claude Code', 'Codex', 'Backup agent']);
    expect(muteList([], [])).toEqual([]);
    expect(muteList(['', ' '], ['Codex'])).toEqual(['Codex']);
  });
  test('muting ignores case', () => {
    expect(isMuted(['codex'], 'Codex')).toBe(true);
    expect(isMuted(['codex'], 'Claude Code')).toBe(false);
    expect(toggleMute(['codex'], 'Claude Code')).toEqual(['codex', 'Claude Code']);
    expect(toggleMute(['codex', 'Claude Code'], 'CODEX')).toEqual(['Claude Code']);
  });
});

describe('agent settings', () => {
  test('an older Orbithread: no quiet time, nobody muted, no full page, no gaming mode', () => {
    expect(normSettings({ calls: true, priority: true, bypass: false })).toEqual({
      calls: true, priority: true, bypass: false, questions: 'auto', pace: 'normal',
      quiet: { hours: false, from: '22:00', to: '07:00' }, muted: [], fullPage: false, finishedOnly: false, quietPriority: true, readNotifications: false, talk: false, content: false,
      gaming: { auto: false, on: false, until: undefined }, quietNow: false, quietUntil: undefined, gamingNow: false, known: [],
      ladder: { '': {} }, presencePush: true, digestAt: '08:00', morning: true,
    });
  });
  test('the ladder, presence push and the digest time: only known steps, a time or off', () => {
    const s = normSettings({ ladder: { '': { urgent: 'notify', low: 'loud' }, Codex: { low: 'island' } }, presencePush: false, digestAt: 'off' });
    expect(s.ladder).toEqual({ '': { urgent: 'notify' }, Codex: { low: 'island' } });
    expect(s.presencePush).toBe(false);
    expect(s.digestAt).toBe('off');
    expect(normSettings({ digestAt: '7am' }).digestAt).toBe('08:00');
    expect(normSettings({ digestAt: '06:45' }).digestAt).toBe('06:45');
  });
  test('how often agents may call: rarely, normal or often, and its numbers in a line', () => {
    expect(normSettings({ pace: 'rarely' }).pace).toBe('rarely');
    expect(normSettings({ pace: 'often' }).pace).toBe('often');
    expect(normSettings({ pace: 'sometimes' }).pace).toBe('normal');
    expect(paceLine('rarely')).toBe('At most 1 call in 15 minutes, 2 an hour and 6 a day, from all agents together.');
    expect(paceLine('normal')).toBe('At most 2 calls in 10 minutes, 4 an hour and 15 a day, from all agents together.');
    expect(paceLine('often')).toBe('At most 3 calls in 10 minutes, 8 an hour and 30 a day, from all agents together.');
  });
  test('notify only when finished', () => {
    expect(normSettings({ finishedOnly: true }).finishedOnly).toBe(true);
  });
  test('gaming mode', () => {
    expect(normSettings({ gaming: { auto: true, on: true, until: '2026-11-14T12:00:00Z' }, gamingNow: true, quietPriority: false })).toMatchObject({
      gaming: { auto: true, on: true, until: '2026-11-14T12:00:00Z' }, gamingNow: true, quietPriority: false });
  });
  test('the new members', () => {
    const s = normSettings({ calls: true, quiet: { hours: true, from: '23:00', to: '06:00', until: '2026-11-14T12:00:00Z' }, muted: ['Codex', 3, ''], fullPage: false,
      quietNow: true, quietUntil: '2026-11-14T12:00:00Z', known: ['Claude Code', null] });
    expect(s).toMatchObject({ quiet: { hours: true, from: '23:00', to: '06:00', until: '2026-11-14T12:00:00Z' }, muted: ['Codex'], fullPage: false, quietNow: true,
      quietUntil: '2026-11-14T12:00:00Z', known: ['Claude Code'] });
  });
});

describe('settings search', () => {
  const items = settingsItems({ mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello' });
  const anchors = (q: string) => searchSettings(q, items).flatMap((h) => h.items.map((i) => i.anchor));
  test('finds the quiet rows by the words people use', () => {
    expect(anchors('quiet hours')).toEqual(['popups-quiet']); // one place, for phones and agents alike
    expect(anchors('do not disturb')).toEqual(expect.arrayContaining(['dnd', 'popups-quiet']));
    expect(anchors('snooze')).toEqual(expect.arrayContaining(['popups-pause']));
    expect(anchors('pause agents')).toContain('popups-pause');
    expect(anchors('mute')).toEqual(expect.arrayContaining(['n-muted']));
    expect(anchors('full page')).toEqual([]); // the settings file's now (agents.fullPage)
    expect(anchors('gaming')).toEqual(expect.arrayContaining(['n-gaming', 'n-gaming-auto']));
  });
});
