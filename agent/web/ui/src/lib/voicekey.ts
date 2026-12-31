// SPDX-License-Identifier: GPL-3.0-or-later
// The launcher's shortcut opening voice, Claude taking what Orbit doesn't know, and a model for each use (PROTOCOL
// 49.20): GET/PUT /api/voice/key for the settings, GET/POST /api/voice/key/now for the launcher page. keyOf, nowOf,
// pickerOf, launcherHint, fallbackHint, cleanHint and meetSpeechOptions are pure — tested in test/voicekey.test.ts.
import { api } from './api';
import { CLAUDE_MODELS, MODEL_OTHER, modelChoice } from './claudeagent';

export type LauncherOpens = 'search' | 'voice';
export type VoiceKey = {
  supported: boolean; launcher: LauncherOpens; key: string; claude: boolean; found: boolean; fallback: boolean; fallbackModel: string;
  meetModel: string; meetSpeech: string; fastModel: string; mic: boolean; installed: boolean; installing: boolean; progress: number;
};
export type KeyNow = { can: boolean; run: number; listening: boolean; text: string; query?: string }; // query: what the search box starts with (typed in the glass shell)

const str = (x: unknown) => (typeof x === 'string' ? x : '');

// keyOf reads GET /api/voice/key (null: an older Orbit).
export function keyOf(x: any): VoiceKey | null {
  if (!x || typeof x !== 'object' || typeof x.supported !== 'boolean') return null;
  return { supported: x.supported, launcher: x.launcher === 'voice' ? 'voice' : 'search', key: str(x.key), claude: !!x.claudeSupported,
    found: !!x.found, fallback: !!x.fallback, fallbackModel: str(x.fallbackModel), meetModel: str(x.meetModel), meetSpeech: str(x.meetSpeech),
    fastModel: str(x.fastModel) || 'haiku', mic: !!x.mic, installed: !!x.installed, installing: !!x.installing,
    progress: typeof x.progress === 'number' ? x.progress : 0 };
}

// nowOf reads GET/POST /api/voice/key/now (nothing to do on an older Orbit).
export function nowOf(x: any): KeyNow {
  if (!x || typeof x !== 'object') return { can: false, run: 0, listening: false, text: '' };
  return { can: !!x.can, run: typeof x.run === 'number' ? x.run : 0, listening: !!x.listening, text: str(x.text), query: str(x.query) || undefined };
}

export const LAUNCHER_OPENS: { id: LauncherOpens; label: string }[] = [
  { id: 'search', label: 'Search box' },
  { id: 'voice', label: 'Voice' },
];

// launcherHint is the line under "The shortcut opens".
export function launcherHint(k: VoiceKey): { text: string; tone: '' | 'err' } {
  const key = k.key || 'The shortcut';
  if (k.launcher === 'search') return { text: `${key} opens the search box. Its microphone button listens for one sentence.`, tone: '' };
  if (k.installing) return { text: `Downloading the speech model… ${Math.round(k.progress * 100)}%`, tone: '' };
  if (!k.mic) return { text: 'Choose a microphone on the Voice page.', tone: 'err' };
  if (!k.installed) return { text: 'Needs the speech model: download it on the Voice page.', tone: 'err' };
  return { text: `Press ${key} and say what you want, no “Orbit” needed. Start typing to search instead; press it again to cancel.`, tone: '' };
}

// fallbackHint is the line under "Let Claude take what Orbit doesn't know".
export function fallbackHint(k: VoiceKey): { text: string; tone: '' | 'err' } {
  if (!k.found) return { text: 'Needs Claude Code, which isn’t installed where Ask Claude looks for it.', tone: k.fallback ? 'err' : '' };
  if (!k.fallback) return { text: 'Off: Orbithread asks “Did you mean…?” when it isn’t sure.', tone: '' };
  return { text: 'When Orbithread isn’t sure what a sentence after the shortcut or “Orbit, …” means, Claude picks one of Orbithread’s commands or answers it. Commands that can’t be undone ask first. Never in a meeting.', tone: '' };
}

// The switch's lines about what leaves the PC.
export const FALLBACK_SENDS = 'Your words go to Claude Code as text, with the names of the commands it may pick. The sound doesn’t.';
export const CLEAN_SENDS = 'Your words go to Claude Code as text, never the sound.';

// cleanHint is the line under "Clean up with Claude".
export function cleanHint(on: boolean, found: boolean): { text: string; tone: '' | 'err' } {
  if (!found) return { text: 'Needs Claude Code, which isn’t installed where Ask Claude looks for it.', tone: on ? 'err' : '' };
  if (!on) return { text: 'Punctuation, mishearings and “scratch that” fixed by Claude before it’s typed.', tone: '' };
  return { text: 'Claude fixes punctuation, mishearings, “scratch that”, “new line” and “bullet”, and changes nothing else. When it’s slow or off, your words are typed as they are.', tone: '' };
}

// A Claude model picker: the select's options with the default marked, its value for a saved model, and what to save.
export type Picker = { options: { id: string; label: string }[]; value: string };
export function pickerOf(saved: string, def: string): Picker {
  const options = CLAUDE_MODELS.map((m) => ({ id: m.id, label: m.id === def ? `${m.label} (default)` : m.label }));
  const value = saved ? modelChoice(saved) : def;
  return { options: [...options, { id: MODEL_OTHER, label: 'Another model…' }], value };
}
// modelSave: '' for the default, the alias for the others
export const modelSave = (choice: string, def: string) => (choice === def ? '' : choice);
export const modelLabel = (id: string) => CLAUDE_MODELS.find((m) => m.id === id)?.label ?? id;

// meetSpeechOptions: "Same as commands" and each speech model on this PC, with the memory a model of its own adds
// while a meeting is listened to (none for the light one: it's always loaded while voice is on).
export function meetSpeechOptions(models: { id: string; name: string; installed: boolean; memoryBytes: number }[], commands: string): { id: string; label: string }[] {
  const mb = (b: number) => (b >= 1 << 30 ? `${(b / (1 << 30)).toFixed(1)} GB` : `${Math.round(b / (1 << 20))} MB`);
  return [{ id: '', label: 'Same as commands' },
    ...models.filter((m) => m.installed && m.id !== commands).map((m) => ({ id: m.id, label: m.memoryBytes && m.id !== 'light' ? `${m.name} (+${mb(m.memoryBytes)} during meetings)` : m.name }))];
}

export const getVoiceKey = () => api('/api/voice/key').then(keyOf);
export const putVoiceKey = (p: Partial<{ launcher: LauncherOpens; fallback: boolean; fallbackModel: string; meetModel: string; meetSpeech: string }>) =>
  api('/api/voice/key', { method: 'PUT', body: p }).then(keyOf);

// The launcher page's side.
export const getKeyNow = () => api('/api/voice/key/now', { raw: true, timeout: 3000 }).then(nowOf);
export const keyOp = (op: 'listen' | 'typed' | 'cancel' | 'shown' | 'hidden', run = 0) =>
  api('/api/voice/key/now', { method: 'POST', body: { op, run }, raw: true, timeout: 4000 }).then(nowOf);
