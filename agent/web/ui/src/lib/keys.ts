// SPDX-License-Identifier: GPL-3.0-or-later
// Every keyboard shortcut Orbit has, for the one page that lists and changes them (Settings → Keyboard shortcuts,
// components/KeySettings.svelte): the global ones of GET /api/app/shell (Quick search, the meeting and Ask Claude
// ones, the small Orbit window), dictation's two (GET /api/voice/dictation) and the fixed ones. Each is saved through
// the endpoint that always held it. Pure; covered by test/keys.test.ts.
import { CLAUDE_KEY_ACTIONS, claudeKeyHint, claudeKeysOf, type ClaudeKeyAction } from './claudekeys';
import { DICT_LABEL, DICT_ROLES, dictHint, type Dictation, type DictRole } from './dictate';
import { meetKeyHint, meetKeysOf, type MeetKeyAction } from './meetkeys';

export type KeyOpt = { id: string; name: string };
// One shortcut. via: what saves it. id: the chosen option; options: what can be chosen ('' = off or automatic).
export type KeyRow = {
  via: 'launcher' | 'flyout' | 'meet' | 'claude' | 'dictate'; what: string; label: string; hint: string; error: boolean;
  id: string; options: KeyOpt[]; suggest?: KeyOpt; now: string; // now: the keys it has now ('' = none)
};
export type KeyGroup = { title: string; rows: KeyRow[] };
export type FixedKey = { keys: string[]; what: string; global?: boolean };

const CLAUDE_LABEL: Record<ClaudeKeyAction, string> = {
  claude: 'Ask Claude by voice', claudeChat: 'Show Claude’s last answer', claudeNew: 'New Claude conversation', claudeTerminal: 'Continue in a terminal', claudeLang: 'Switch language',
};
const MEET_LABEL: Record<MeetKeyAction, string> = { meeting: 'Start or end a meeting', record: 'Start or stop recording' };
const OFF: KeyOpt = { id: '', name: 'Off' };

// keyGroups: every shortcut that can be changed, as this computer has them. off: the features that are off.
export function keyGroups(shell: any, d: Dictation | null, off: Set<string>): KeyGroup[] {
  const out: KeyGroup[] = [];
  const l = shell?.launcher, search: KeyRow[] = [];
  if (l?.supported && Array.isArray(l.keys)) {
    search.push({ via: 'launcher', what: 'launcher', label: 'Quick search', error: !!l.on && !!l.error, hint: l.on && l.error ? String(l.error) : 'Search and run anything, from any app.',
      id: l.on ? String(l.key || '') : 'off', options: [{ id: '', name: 'Automatic' }, ...l.keys, { id: 'off', name: 'Off' }], now: l.on && !l.error ? String(l.name || '') : '' });
  }
  if (shell?.supported && typeof shell.hotkey === 'string' && shell.hotkey) {
    search.push({ via: 'flyout', what: 'flyout', label: 'Small Orbithread window', error: !!shell.hotkeyOn && !!shell.hotkeyError, hint: shell.hotkeyOn && shell.hotkeyError ? String(shell.hotkeyError) : 'Opens by the clock, from any app.',
      id: shell.hotkeyOn ? 'on' : '', options: [OFF, { id: 'on', name: shell.hotkey }], now: shell.hotkeyOn && !shell.hotkeyError ? shell.hotkey : '' });
  }
  if (search.length) out.push({ title: 'Orbithread', rows: search });
  if (d && !off.has('dictation')) out.push({ title: 'Dictation', rows: DICT_ROLES.map((r: DictRole): KeyRow => {
    const id = r === 'hold' ? d.hold : d.toggle, sug = !id && d.suggest[r];
    return { via: 'dictate', what: r, label: DICT_LABEL[r], hint: dictHint(d, r), error: !!(r === 'hold' ? d.holdError : d.toggleError), id, options: [OFF, ...d.keys],
      ...(sug ? { suggest: d.keys.find((k) => k.id === sug) } : {}), now: d.keys.find((k) => k.id === id)?.name || id };
  }) });
  const claude = claudeKeysOf(shell), cr = off.has('claude') ? [] : CLAUDE_KEY_ACTIONS.flatMap((a): KeyRow[] => {
    const k = claude[a];
    return k ? [{ via: 'claude', what: a, label: CLAUDE_LABEL[a], hint: claudeKeyHint(a, k), error: !!k.error, id: k.key, options: [OFF, ...k.keys], now: k.key && (k.name || nameOf(k.keys, k.key)) }] : [];
  });
  if (cr.length) out.push({ title: 'Claude', rows: cr });
  const meet = meetKeysOf(shell), mr = off.has('meetings') ? [] : (['meeting', 'record'] as const).flatMap((a): KeyRow[] => {
    const k = meet[a];
    return k ? [{ via: 'meet', what: a, label: MEET_LABEL[a], hint: meetKeyHint(a, k), error: !!k.error, id: k.key, options: [OFF, ...k.keys], now: k.key && (k.name || nameOf(k.keys, k.key)) }] : [];
  });
  if (mr.length) out.push({ title: 'Meetings', rows: mr });
  return out;
}
const nameOf = (keys: KeyOpt[], id: string) => keys.find((k) => k.id === id)?.name || '';

// norm: one shortcut's keys in one spelling and order, so "⌥Space", "Option+Space" and "Alt+Space" are the same.
const MODS: Record<string, string> = { control: 'ctrl', ctrl: 'ctrl', option: 'alt', opt: 'alt', alt: 'alt', shift: 'shift', win: 'meta', super: 'meta', cmd: 'meta', command: 'meta', meta: 'meta' };
export function norm(name: string): string {
  const parts = name.replace(/⌃/g, 'ctrl+').replace(/⌥/g, 'alt+').replace(/⇧/g, 'shift+').replace(/⌘/g, 'meta+').toLowerCase()
    .split('+').map((x) => x.trim()).filter(Boolean).map((x) => MODS[x] ?? (x === 'escape' ? 'esc' : x));
  return [...parts.filter((x) => Object.values(MODS).includes(x)).sort(), ...parts.filter((x) => !Object.values(MODS).includes(x))].join('+');
}

// usedBy: which other shortcut has these keys now ('' = none), for each shortcut's choices and a clash already there.
export function usedBy(keys: string, self: KeyRow | null, groups: KeyGroup[], fixed: FixedKey[]): string {
  const k = norm(keys);
  if (!k) return '';
  for (const g of groups) for (const r of g.rows) if (!(self && r.via === self.via && r.what === self.what) && r.now && norm(r.now) === k) return r.label;
  return fixed.find((f) => norm(f.keys.join('+')) === k)?.what ?? '';
}
