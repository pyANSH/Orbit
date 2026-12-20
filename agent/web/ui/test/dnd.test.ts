// SPDX-License-Identifier: GPL-3.0-or-later
// Do Not Disturb (lib/dnd.ts): what still gets through (config.dnd, which took Focus's lists in 5.1), the app picker,
// the shortcut's toggle, and the palette row. The agent's half is server/dnd_test.go.
import { describe, expect, test, vi } from 'vitest';
import { dndToggled } from '../src/lib/dnd';
import { meetingOf } from '../src/lib/calendar';
import { palItems, type PalCtx } from '../src/lib/palette';

describe('the shortcut and the palette', () => {
  const now = Date.parse('2026-12-12T10:00:00Z');
  test('dndToggled: on for an hour, or the running pause ends; quiet hours stay', () => {
    const on = dndToggled({ hours: true, from: '23:00', to: '06:00' }, now);
    expect(on).toEqual({ on: true, quiet: { hours: true, from: '23:00', to: '06:00', until: new Date(now + 3600_000).toISOString() } });
    expect(dndToggled(on.quiet, now + 60_000)).toEqual({ on: false, quiet: { hours: true, from: '23:00', to: '06:00' } });
    // a pause that is over counts as off: the shortcut turns it on again
    expect(dndToggled({ until: new Date(now - 1000).toISOString() }, now).on).toBe(true);
    expect(dndToggled(undefined, now).quiet).toMatchObject({ hours: false, from: '22:00', to: '07:00' });
  });
  test('the palette row says what it does and runs the toggle', () => {
    const toggle = vi.fn();
    const c: PalCtx = { devices: [], selfId: 's', scenes: [], ringing: {}, phone: null, settings: [], act: vi.fn(), openDevice: vi.fn(), runScene: vi.fn(), dial: vi.fn(), dnd: { on: false, toggle } };
    const [r] = palItems('do not disturb', c);
    expect(r).toMatchObject({ id: 'x|dnd', label: 'Do Not Disturb for an hour', icon: 'moon' });
    r.run();
    expect(toggle).toHaveBeenCalled();
    expect(palItems('focus', c)[0]?.id).toBe('x|dnd'); // Focus's word finds it
    expect(palItems('resume notifications', { ...c, dnd: { on: true, toggle } })[0]).toMatchObject({ label: 'End Do Not Disturb' });
    expect(palItems('timer 25', c).some((i) => i.id.startsWith('t|'))).toBe(false); // timers went in 5.1
  });
});

describe('meeting reminders', () => {
  test('meetingOf: on with 5 min unless set', () => {
    expect(meetingOf({})).toEqual({ meetings: true, lead: 5 });
    expect(meetingOf({ island: { meetings: false, meetingLead: 10 } as never })).toEqual({ meetings: false, lead: 10 });
    for (const bad of [0, 16, 2.5, '5', null]) expect(meetingOf({ island: { meetingLead: bad } as never }).lead).toBe(5);
  });
});
