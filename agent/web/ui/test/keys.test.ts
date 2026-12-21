// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, test } from 'vitest';
import { dictOf } from '../src/lib/dictate';
import { keyGroups, norm, usedBy, type FixedKey } from '../src/lib/keys';

const keys = [{ id: 'ctrl+space', name: 'Ctrl+Space' }, { id: 'alt+space', name: 'Alt+Space' }, { id: 'ctrl+win', name: 'Ctrl+Win' }];
const k = (key: string) => ({ supported: true, key, name: '', keys });
const shell = { supported: true, hotkey: 'Ctrl+Alt+O', hotkeyOn: true, launcher: { supported: true, on: true, key: '', name: 'Alt+Space', keys },
  meeting: k('ctrl+space'), record: k(''), claude: { claudeChat: k('alt+space') } };
const dict = dictOf({ supported: true, on: true, hold: 'ctrl+win', toggle: '', keys, suggest: {} });
const rows = (off: string[] = []) => keyGroups(shell, dict, new Set(off));

describe('every shortcut on one page', () => {
  test('gathers them from each endpoint, with the keys they have now', () => {
    expect(rows().map((g) => [g.title, g.rows.map((r) => `${r.what}=${r.now}`)])).toEqual([
      ['Orbithread', ['launcher=Alt+Space', 'flyout=Ctrl+Alt+O']], ['Dictation', ['hold=Ctrl+Win', 'toggle=']],
      ['Claude', ['claudeChat=Alt+Space']], ['Meetings', ['meeting=Ctrl+Space', 'record=']],
    ]);
  });
  test('a feature that is off has none, and nothing breaks without an answer', () => {
    expect(rows(['dictation', 'claude', 'meetings']).map((g) => g.title)).toEqual(['Orbithread']);
    expect(keyGroups(null, null, new Set())).toEqual([]);
  });
  test('the same keys in any spelling are the same', () => {
    for (const x of ['Option+Space', '⌥Space', 'space + alt', 'Alt+Space']) expect(norm(x), x).toBe('alt+space');
    expect(norm('Shift+Ctrl+K')).toBe(norm('⌃⇧K'));
    expect(norm('')).toBe('');
  });
  test('names the shortcut that has the keys already, fixed ones too', () => {
    const g = rows(), meeting = g[3].rows[0], fixed: FixedKey[] = [{ keys: ['Ctrl', 'K'], what: 'Search and run anything' }];
    expect(usedBy('Alt+Space', meeting, g, fixed)).toBe('Quick search');
    expect(usedBy('Ctrl+Space', meeting, g, fixed)).toBe(''); // its own
    expect(usedBy('Ctrl+K', meeting, g, fixed)).toBe('Search and run anything');
    expect(usedBy('Ctrl+Shift+9', meeting, g, fixed)).toBe('');
  });
});
