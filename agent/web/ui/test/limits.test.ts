// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, test } from 'vitest';
import { limitsOf, limitTone, resetText, statusCommand } from '../src/lib/limits';

describe('agents’ limits (GET /api/deck)', () => {
  test('reads what is there and nothing else', () => {
    expect(limitsOf(null)).toEqual([]);
    expect(limitsOf({ limits: 'x' })).toEqual([]);
    const w = { id: '5h', label: '5 hours', used: 61.6, resetsAt: 100 };
    expect(limitsOf({ limits: [{ agent: 'claude', name: 'Claude Code', at: 5, windows: [w, { id: 'bad' }, { ...w, used: 140 }] }, { agent: 'codex', name: 'Codex', windows: [] }] })).toEqual([
      { agent: 'claude', name: 'Claude Code', at: 5, windows: [{ ...w, used: 62 }, { ...w, used: 100 }] },
    ]);
  });
  test('says when a window starts over', () => {
    const now = Date.UTC(2026, 10, 14, 12);
    const at = (min: number) => resetText(now / 1000 + min * 60, now);
    expect([at(-5), at(45), at(60), at(190)]).toEqual(['in 0 min', 'in 45 min', 'in 1 h', 'in 3 h 10 min']);
    expect(at(3 * 24 * 60)).not.toContain('in ');
  });
  test('its colour, and the command that turns it on', () => {
    expect([10, 80, 95].map(limitTone)).toEqual(['', 'warn', 'bad']);
    expect(statusCommand(false)).toBe('orbit statusline install --write');
    expect(statusCommand(false, true)).toBe('/Applications/Orbit.app/Contents/MacOS/Orbit statusline install --write');
    expect(statusCommand(true)).toContain('Orbit.exe statusline install --write');
  });
});
