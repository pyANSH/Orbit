// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { CLAUDE_KEY_ACTIONS, chatKey, chatKeysLine, claudeKeyHint, claudeKeysOf, claudeRows, lastTyped } from '../src/lib/claudekeys';

const keys = [{ id: 'ctrl+alt+shift+q', name: 'Ctrl+Alt+Shift+Q' }, { id: 'win+ctrl+shift+q', name: 'Win+Ctrl+Shift+Q' }];
const ev = (key: string, m: { ctrl?: boolean; meta?: boolean; shift?: boolean; alt?: boolean; composing?: boolean } = {}) =>
  ({ key, ctrlKey: !!m.ctrl, metaKey: !!m.meta, shiftKey: !!m.shift, altKey: !!m.alt, isComposing: !!m.composing });
const box = { mac: false, busy: false, inBox: true, empty: true };

describe('claudekeys', () => {
  it('reads the five shortcuts, or none', () => {
    const k = claudeKeysOf({ supported: true, claude: { claude: { supported: true, key: 'win+ctrl+shift+q', name: 'Win+Ctrl+Shift+Q', keys },
      claudeTerminal: { supported: false, keys: [] }, claudeLang: { supported: true, keys: 'nope' } } });
    expect(k.claude).toEqual({ key: 'win+ctrl+shift+q', name: 'Win+Ctrl+Shift+Q', error: '', keys });
    expect(k.claudeTerminal).toBeNull(); // not on this OS (a Mac)
    expect(k.claudeLang).toBeNull(); // no presets
    expect(k.claudeChat).toBeNull(); // missing
    expect(Object.keys(k)).toEqual(CLAUDE_KEY_ACTIONS);
    expect(claudeKeysOf({ supported: false, claude: { claude: { supported: true, keys } } }).claude).toBeNull();
    expect(claudeKeysOf({ supported: true, meeting: {} }).claude).toBeNull(); // an older Orbit
    expect(claudeKeysOf(null).claudeNew).toBeNull();
  });

  it('says what each does, with its keys, or why it is not set up', () => {
    const off = { key: '', name: '', error: '', keys };
    expect(claudeKeyHint('claude', off)).toBe('Ask Claude from any app without saying “Orbit, ask Claude”.');
    expect(claudeKeyHint('claude', { ...off, key: keys[0].id })).toMatch(/^Ctrl\+Alt\+Shift\+Q listens for your question/);
    expect(claudeKeyHint('claudeChat', { ...off, key: keys[1].id, name: keys[1].name })).toBe('Win+Ctrl+Shift+Q opens Quick search on Claude’s last answer.');
    expect(claudeKeyHint('claudeLang', { ...off, key: keys[0].id, error: 'Ctrl+Alt+Shift+Q is used by another app' })).toBe('Ctrl+Alt+Shift+Q is used by another app');
    for (const a of CLAUDE_KEY_ACTIONS) {
      expect(claudeKeyHint(a, off)).toMatch(/^[A-Z].*\.$/);
      expect(claudeKeyHint(a, { ...off, key: keys[0].id })).toContain('Ctrl+Alt+Shift+Q');
    }
  });

  it('knows the keys inside the chat', () => {
    expect(chatKey(ev('Escape'), { ...box, busy: true })).toBe('stop');
    expect(chatKey(ev('Escape'), box)).toBe(''); // the sheet closes as before
    expect(chatKey(ev('O', { ctrl: true, shift: true }), box)).toBe('new');
    expect(chatKey(ev('n', { ctrl: true }), box)).toBe(''); // WebView2's new window
    expect(chatKey(ev('o', { meta: true, shift: true }), { ...box, mac: true })).toBe('new');
    expect(chatKey(ev('o', { meta: true, shift: true }), box)).toBe(''); // ⊞ on Windows is not Ctrl
    expect(chatKey(ev('o', { ctrl: true, shift: true }), { ...box, mac: true })).toBe('');
    expect(chatKey(ev('C', { ctrl: true, shift: true }), box)).toBe('copy');
    expect(chatKey(ev('c', { ctrl: true }), box)).toBe(''); // plain copy stays copy
    expect(chatKey(ev('c', { ctrl: true, shift: true, alt: true }), box)).toBe('');
    expect(chatKey(ev('ArrowUp'), box)).toBe('recall');
    expect(chatKey(ev('ArrowUp'), { ...box, empty: false })).toBe(''); // moves the caret
    expect(chatKey(ev('ArrowUp'), { ...box, inBox: false })).toBe(''); // scrolls
    expect(chatKey(ev('Escape', { composing: true }), { ...box, busy: true })).toBe(''); // an IME's own Esc
    expect(chatKeysLine(false)).toContain('Ctrl+Shift+O');
    expect(chatKeysLine(true)).toContain('⇧⌘C');
  });

  it('brings back the last typed question', () => {
    const turns = [{ q: 'typed one', voice: false }, { q: 'spoken', voice: true }];
    expect(lastTyped(turns, 'sent')).toBe('typed one');
    expect(lastTyped([{ q: 'spoken', voice: true }], 'sent')).toBe('sent');
    expect(lastTyped([], '')).toBe('');
  });

  it('lists the palette rows per OS', () => {
    const base = { os: 'windows' as const, lang: 'en' as const, where: '' as const, wsl: true, here: 'this PC' };
    const labels = (c: Parameters<typeof claudeRows>[0]) => claudeRows(c).map((r) => r.label);
    expect(labels(base)).toEqual(['Ask Claude by voice', 'New Claude conversation', 'Stop Claude’s answer',
      'Copy the command to continue this conversation', 'Continue the Claude conversation in a terminal',
      'Ask Claude in Hindi and English', 'Claude Code runs in WSL']);
    expect(labels({ ...base, lang: 'hi-en', where: 'wsl' }).slice(-2)).toEqual(['Ask Claude in English only', 'Claude Code runs on this PC']);
    expect(labels({ ...base, wsl: false })).not.toContain('Claude Code runs in WSL');
    expect(labels({ ...base, where: null })).not.toContain('Claude Code runs in WSL'); // not read yet
    expect(labels({ ...base, lang: '' })).toContain('Switch Ask Claude’s language');
    const mac = labels({ ...base, os: 'darwin', here: 'this Mac' });
    expect(mac).not.toContain('Continue the Claude conversation in a terminal');
    expect(mac).not.toContain('Claude Code runs in WSL');
    expect(labels({ ...base, os: 'linux' })).toEqual(mac); // Linux: as a Mac (no terminal, no WSL)
    expect(labels(base)).not.toContain('Ask Claude chat'); // the palette has it already
    for (const r of claudeRows(base)) if (r.act === 'key') expect(CLAUDE_KEY_ACTIONS).toContain(r.action);
  });
});
