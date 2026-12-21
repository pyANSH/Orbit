// SPDX-License-Identifier: GPL-3.0-or-later
// What a call does (Settings → Meetings, PROTOCOL 49.8): nothing, ask on screen (Start, or the Orbit hotkey,
// within 15 seconds), or start listening by itself. Pure functions — tested in test/meetauto.test.ts.
import type { VoiceMeeting } from './voice';

export type MeetAuto = 'off' | 'ask' | 'start';

export const MEET_AUTO: { mode: MeetAuto; label: string }[] = [
  { mode: 'start', label: 'Start' }, { mode: 'ask', label: 'Ask me' }, { mode: 'off', label: 'Only when I say' },
];

// meetAuto is the choice; an older agent sends only auto, which then meant starting by itself.
export const meetAuto = (m: Pick<VoiceMeeting, 'auto' | 'autoMode'>): MeetAuto => m.autoMode ?? (m.auto ? 'start' : 'off');

// meetAutoHint is the hint under "When a call starts", with the hotkey's name while it starts an offered meeting.
export function meetAutoHint(m: Pick<VoiceMeeting, 'auto' | 'autoMode' | 'hotkey' | 'hotkeyName' | 'record'>): string {
  const does = m.record ? 'record' : 'listen';
  switch (meetAuto(m)) {
    case 'off': return 'Calls start nothing. Say “Orbit, start meeting”, or use a shortcut or Quick search.';
    case 'start': return 'Orbithread begins listening when a call app uses the microphone, and shows it on screen. You can cancel there.';
  }
  const how = m.hotkey && m.hotkeyName ? `${m.hotkeyName} or Start` : 'Start';
  return `When a call app uses the microphone, Orbithread asks on screen first. Press ${how} within 15 seconds to ${does}.`;
}
