// SPDX-License-Identifier: GPL-3.0-or-later
// The Ask Claude shortcuts (PROTOCOL 49.16): five global shortcuts in Settings → Voice → Ask Claude, each off until a
// preset is picked (state in GET /api/app/shell's "claude", as the meeting shortcuts', lib/meetkeys.ts), the same
// actions as Quick search and command palette rows, and the keys inside the chat sheet (components/ClaudeChat.svelte).
// Pure apart from the requests; covered by test/claudekeys.test.ts.
import { api, post } from './api';
import type { MeetKey } from './meetkeys';

export type ClaudeKeyAction = 'claude' | 'claudeChat' | 'claudeNew' | 'claudeTerminal' | 'claudeLang';
export const CLAUDE_KEY_ACTIONS: ClaudeKeyAction[] = ['claude', 'claudeChat', 'claudeNew', 'claudeTerminal', 'claudeLang'];

export const CLAUDE_KEY_LABEL: Record<ClaudeKeyAction, string> = {
  claude: 'Ask Claude shortcut', claudeChat: 'Last answer shortcut', claudeNew: 'New conversation shortcut',
  claudeTerminal: 'Terminal shortcut', claudeLang: 'Language shortcut',
};

// claudeKeysOf picks the shortcuts out of GET /api/app/shell (null: not on this OS, or an older Orbit).
export function claudeKeysOf(shell: any): Record<ClaudeKeyAction, MeetKey | null> {
  const all = shell?.claude && typeof shell.claude === 'object' ? shell.claude : {};
  const one = (x: any): MeetKey | null => {
    if (!shell?.supported || !x || typeof x !== 'object' || !x.supported) return null;
    const keys = (Array.isArray(x.keys) ? x.keys : []).filter((k: any) => k && typeof k.id === 'string' && typeof k.name === 'string');
    if (!keys.length) return null;
    return { key: typeof x.key === 'string' ? x.key : '', name: typeof x.name === 'string' ? x.name : '',
      error: typeof x.error === 'string' ? x.error : '', keys };
  };
  return Object.fromEntries(CLAUDE_KEY_ACTIONS.map((a) => [a, one(all[a])])) as Record<ClaudeKeyAction, MeetKey | null>;
}

// claudeKeyHint is the hint under a shortcut: what it does, from any app (or why it isn't set up).
export function claudeKeyHint(a: ClaudeKeyAction, k: MeetKey): string {
  if (k.error) return k.error;
  const key = k.key ? k.name || k.keys.find((x) => x.id === k.key)?.name || '' : '';
  switch (a) {
    case 'claude':
      return key ? `${key} listens for your question, as if you said “Orbit, ask Claude”. Press it again to cancel, or to stop an answer being written.`
        : 'Ask Claude from any app without saying “Orbit, ask Claude”.';
    case 'claudeChat': return key ? `${key} opens Quick search on Claude’s last answer.` : 'Open Quick search on Claude’s last answer.';
    case 'claudeNew': return key ? `${key} starts a new conversation. Your next question starts it.` : 'Start a new conversation from any app.';
    case 'claudeTerminal': return key ? `${key} continues this conversation in a terminal.` : 'Continue this conversation in a terminal from any app.';
    case 'claudeLang': return key ? `${key} switches questions between Hindi and English, and English only.` : 'Switch between Hindi and English, and English only, from any app.';
  }
}

// setClaudeKey picks a shortcut's preset ("" = off) → the new GET /api/app/shell.
export const setClaudeKey = (a: ClaudeKeyAction, key: string) => api('/api/app/shell', { method: 'PUT', body: { [`${a}Key`]: key } });

// runClaudeKey does what the shortcut does; the island shows the outcome (a refusal rejects with its sentence too).
export const runClaudeKey = (action: ClaudeKeyAction) => post<{ ok: boolean }>('/api/voice/claude/key', { action });

// --- keys inside the chat sheet ---

export type ChatKey = 'stop' | 'new' | 'copy' | 'recall' | '';

// chatKey is what a key press in the chat sheet does: Esc stops an answer being written (else the sheet closes as
// sheets do), Ctrl+Shift+O (⇧⌘O) starts a new conversation (Ctrl+N is WebView2's own new-window key), Ctrl+Shift+C
// (⇧⌘C) copies the command that continues it, Up in an empty question box brings the last typed question back.
export function chatKey(e: Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'shiftKey' | 'altKey' | 'isComposing'>,
  o: { mac: boolean; busy: boolean; inBox: boolean; empty: boolean }): ChatKey {
  if (e.isComposing) return '';
  const mod = o.mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  if (e.key === 'Escape' && !mod && !e.shiftKey && !e.altKey) return o.busy ? 'stop' : '';
  if (mod && e.shiftKey && !e.altKey) {
    const k = e.key.toLowerCase();
    if (k === 'o') return 'new';
    if (k === 'c') return 'copy';
  }
  if (e.key === 'ArrowUp' && o.inBox && o.empty && !mod && !e.shiftKey && !e.altKey) return 'recall';
  return '';
}

// chatKeysLine: the keys listed under the box (Enter and Shift+Enter are shown there already).
export const chatKeysLine = (mac: boolean) =>
  `Esc stops an answer · ${mac ? '⇧⌘O' : 'Ctrl+Shift+O'} new conversation · ${mac ? '⇧⌘C' : 'Ctrl+Shift+C'} copies the command · ↑ brings back your last question`;

// lastTyped: the newest question typed (not spoken) in the conversation, else the last one sent from this sheet.
export function lastTyped(turns: { q: string; voice: boolean }[], sent: string): string {
  for (let i = turns.length - 1; i >= 0; i--) if (!turns[i].voice && turns[i].q) return turns[i].q;
  return sent;
}

// --- Quick search and command palette rows ---

export interface ClaudeRowsCtx {
  os: 'darwin' | 'windows' | 'linux';
  lang: '' | 'en' | 'hi-en'; // '' until GET /api/voice answered
  where: '' | 'wsl' | null; // null: unknown
  wsl: boolean; // WSL is on this PC
  here: string; // "this PC"
}
export interface ClaudeRow { label: string; icon: string; words: string; act: 'key' | 'stop' | 'copy' | 'where'; action?: ClaudeKeyAction; to?: '' | 'wsl' }

// claudeRows: the palette's Ask Claude rows (the chat row, "Ask Claude chat", is there already); the palette drops
// them where Ask Claude isn't (lib/shared/features.json). No terminal off Windows: the agent opens one only there
// (server/voice_claude_chat.go claudeTerminal answers 409 elsewhere). The place only where WSL is.
export function claudeRows(c: ClaudeRowsCtx): ClaudeRow[] {
  const rows: ClaudeRow[] = [
    { label: 'Ask Claude by voice', icon: 'mic', words: 'ask claude voice listen question speak talk say', act: 'key', action: 'claude' },
    { label: 'New Claude conversation', icon: 'plus', words: 'claude new conversation chat fresh start over reset', act: 'key', action: 'claudeNew' },
    { label: 'Stop Claude’s answer', icon: 'stop', words: 'claude stop answer cancel quiet never mind', act: 'stop' },
    { label: 'Copy the command to continue this conversation', icon: 'copy', words: 'claude copy command continue conversation resume session id terminal', act: 'copy' },
  ];
  if (c.os === 'windows') rows.push({ label: 'Continue the Claude conversation in a terminal', icon: 'terminal', words: 'claude continue conversation terminal resume session open', act: 'key', action: 'claudeTerminal' });
  rows.push({
    label: c.lang === 'hi-en' ? 'Ask Claude in English only' : c.lang === 'en' ? 'Ask Claude in Hindi and English' : 'Switch Ask Claude’s language',
    icon: 'globe', words: 'claude language hindi english hinglish speech', act: 'key', action: 'claudeLang',
  });
  if (c.os === 'windows' && c.wsl && c.where !== null) {
    rows.push(c.where === 'wsl'
      ? { label: `Claude Code runs on ${c.here}`, icon: 'terminal', words: 'claude code runs windows pc place where local', act: 'where', to: '' }
      : { label: 'Claude Code runs in WSL', icon: 'terminal', words: 'claude code runs wsl linux ubuntu place where', act: 'where', to: 'wsl' });
  }
  return rows;
}
