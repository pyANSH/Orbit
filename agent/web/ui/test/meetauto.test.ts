// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { MEET_AUTO, meetAuto, meetAutoHint } from '../src/lib/meetauto';

const m = { auto: true, autoMode: 'ask' as const, hotkey: true, hotkeyName: 'Alt+Space', record: false };

describe('meetauto', () => {
  it('offers three choices', () => expect(MEET_AUTO.map((a) => a.label)).toEqual(['Start', 'Ask me', 'Only when I say']));
  it('reads an older agent’s switch as it worked then', () => {
    expect(meetAuto(m)).toBe('ask');
    expect(meetAuto({ auto: true })).toBe('start');
    expect(meetAuto({ auto: false })).toBe('off');
  });
  it('names the hotkey while it starts an offered meeting', () => {
    expect(meetAutoHint(m)).toBe('When a call app uses the microphone, Orbithread asks on screen first. Press Alt+Space or Start within 15 seconds to listen.');
    expect(meetAutoHint({ ...m, record: true })).toContain('Press Alt+Space or Start within 15 seconds to record.');
    expect(meetAutoHint({ ...m, hotkey: false })).toContain('Press Start within 15 seconds to listen.');
    expect(meetAutoHint({ ...m, hotkeyName: '' })).toContain('Press Start within');
    expect(meetAutoHint({ ...m, autoMode: 'start' })).toContain('You can cancel there.');
    expect(meetAutoHint({ ...m, autoMode: 'off', auto: false })).toBe('Calls start nothing. Say “Orbit, start meeting”, or use a shortcut or Quick search.');
  });
});
