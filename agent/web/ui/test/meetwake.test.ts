// SPDX-License-Identifier: GPL-3.0-or-later
// "Wake me before meetings" as Off / Nudge / Call (lib/calendar.ts) over config.MeetingWake's steps.
import { describe, expect, test } from 'vitest';
import { wakeModeOf, wakeModePatch, type WakeSteps } from '../src/lib/calendar';

const def: WakeSteps = { off: false, nudge: 30, call: 15, last: 2, workCall: true }; // config.DefaultMeetingWake

describe('meeting wake-up modes', () => {
  test('the default is Call; off is Off; no calls is Nudge', () => {
    expect(wakeModeOf(def)).toBe('call');
    expect(wakeModeOf({ ...def, off: true })).toBe('off');
    expect(wakeModeOf({ ...def, call: 0, last: 0 })).toBe('nudge');
    expect(wakeModeOf({ ...def, call: 0 })).toBe('call'); // the last call still rings
  });

  test('Nudge turns both calls off and asks for work meetings too', () => {
    const p = wakeModePatch('nudge', def);
    expect(p).toEqual({ off: false, nudge: 30, call: 0, last: 0, workCall: false });
    expect(wakeModeOf({ ...def, ...p })).toBe('nudge');
    expect(wakeModePatch('nudge', { ...def, nudge: 0 }).nudge).toBe(30); // a nudge that was off comes back
  });

  test('Call from Nudge is the default again, keeping minutes set', () => {
    const n: WakeSteps = { off: false, nudge: 45, call: 0, last: 0, workCall: false };
    const p = wakeModePatch('call', n);
    expect({ ...n, ...p }).toEqual({ off: false, nudge: 45, call: 15, last: 2, workCall: true });
    expect(wakeModePatch('call', { ...n, off: true, call: 0, last: 0 })).toEqual({ off: false, call: 15, last: 2, workCall: true });
  });

  test('Off only turns it off; back on to the same mode only turns it on', () => {
    expect(wakeModePatch('off', def)).toEqual({ off: true });
    const custom = { ...def, off: true, call: 20, workCall: false };
    expect(wakeModePatch('call', custom)).toEqual({ off: false });
    expect(wakeModePatch('nudge', { ...custom, call: 0, last: 0 })).toEqual({ off: false });
  });
});
