// SPDX-License-Identifier: GPL-3.0-or-later
// Meeting reminders from the phone's calendar (PROTOCOL 25.1): the island settings with their defaults.
import type { Config } from './types';

const isObj = (v: unknown): v is Record<string, any> => !!v && typeof v === 'object' && !Array.isArray(v);

// meetingOf: island.meetings (on unless false) and island.meetingLead (1 to 15 minutes, default 5).
export function meetingOf(cfg: Config | null | undefined): { meetings: boolean; lead: number } {
  const i = isObj(cfg?.island) ? (cfg!.island as Record<string, unknown>) : {};
  const lead = i.meetingLead;
  return { meetings: i.meetings !== false, lead: typeof lead === 'number' && Number.isInteger(lead) && lead >= 1 && lead <= 15 ? lead : 5 };
}

// "Wake me before meetings" (PROTOCOL 39, config.MeetingWake) as one choice while Advanced settings is off: Off, Nudge
// (only "Are you ready?", no call to the phones) or Call (the ask, then calls: the default). Its steps' minutes and
// the rest only Advanced shows; picking a mode keeps the ones it can.
export type WakeMode = 'off' | 'nudge' | 'call';
export interface WakeSteps { off: boolean; nudge: number; call: number; last: number; workCall: boolean }
export const WAKE_MODES: { id: WakeMode; name: string }[] = [{ id: 'off', name: 'Off' }, { id: 'nudge', name: 'Nudge' }, { id: 'call', name: 'Call' }];
// config.DefaultMeetingWake's minutes, for a step a mode turns back on
const WAKE_DEFAULT = { nudge: 30, call: 15, last: 2 };

// wakeModeOf: the mode wake settings w are: Nudge when neither call is on, else Call.
export function wakeModeOf(w: WakeSteps): WakeMode {
  return w.off ? 'off' : w.call <= 0 && w.last <= 0 ? 'nudge' : 'call';
}

// wakeModePatch: what picking mode m sends (with the rest of w). Turning back on to the mode the steps already are
// only turns it on; Nudge turns both calls off and asks for work meetings too (else they'd get nothing); Call turns
// back on each call that's off at its default minutes, and work meetings call right away (the default).
export function wakeModePatch(m: WakeMode, w: WakeSteps): Partial<WakeSteps> {
  if (m === 'off') return { off: true };
  if (wakeModeOf({ ...w, off: false }) === m) return { off: false };
  const nudge = w.nudge > 0 ? w.nudge : WAKE_DEFAULT.nudge;
  return m === 'nudge'
    ? { off: false, nudge, call: 0, last: 0, workCall: false }
    : { off: false, call: w.call > 0 ? w.call : WAKE_DEFAULT.call, last: w.last > 0 ? w.last : WAKE_DEFAULT.last, workCall: true };
}
