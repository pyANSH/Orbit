// SPDX-License-Identifier: GPL-3.0-or-later
// Dictation (Settings → Voice → Dictation, PROTOCOL 49.18): hold a shortcut, speak, and the words are typed into the
// app in front; or press one to start and again to stop. Off, each shortcut unset, until picked; Windows and the
// Mac. dictOf, dictHint and dictLine are pure — tested in test/dictate.test.ts.
import { api } from './api';
import { mb } from './voice';

export type DictRole = 'hold' | 'toggle';
export type DictKey = { id: string; name: string };
export type Dictation = {
  supported: boolean; on: boolean; hold: string; toggle: string; keys: DictKey[]; suggest: Partial<Record<DictRole, string>>;
  holdError: string; toggleError: string; mic: boolean; installed: boolean; installing: boolean; progress: number; error: string;
  downloadBytes: number; language: DictLang; hindi: boolean; hindiModels: string[];
  clean: boolean; cleanModel: string; fastModel: string; found: boolean; // Claude's cleanup (PROTOCOL 49.20)
  copy: boolean; // what was typed also goes on the clipboard (private)
  pointer: boolean; pointerSupported: boolean; // shown at the mouse pointer instead of on the island (Windows)
  speech: string; commandsSpeech: string; speechModels: DictSpeech[]; // the speech model reading dictations ("" = the commands' one)
};
export type DictSpeech = { id: string; name: string; memoryBytes: number; hindi: boolean };

// What dictations are read in: as set for voice (Settings → Voice → Languages), English, or Hindi and English.
export type DictLang = '' | 'en' | 'hi-en';

export const DICT_ROLES: DictRole[] = ['hold', 'toggle'];
export const DICT_LABEL: Record<DictRole, string> = { hold: 'Hold to dictate', toggle: 'Hands-free' };
const DICT_LANGS: { id: DictLang; label: string }[] = [
  { id: '', label: 'As set for voice' },
  { id: 'en', label: 'English' },
  { id: 'hi-en', label: 'Hindi and English' },
];

const str = (x: unknown) => (typeof x === 'string' ? x : '');

// dictOf reads GET /api/voice/dictation (null: an older Orbit or not this OS).
export function dictOf(x: any): Dictation | null {
  if (!x || typeof x !== 'object' || !x.supported) return null;
  const keys = (Array.isArray(x.keys) ? x.keys : []).filter((k: any) => k && typeof k.id === 'string' && typeof k.name === 'string');
  if (!keys.length) return null;
  const suggest = x.suggest && typeof x.suggest === 'object' ? x.suggest : {};
  return { supported: true, on: !!x.on, hold: str(x.hold), toggle: str(x.toggle), keys,
    suggest: { hold: str(suggest.hold), toggle: str(suggest.toggle) }, holdError: str(x.holdError), toggleError: str(x.toggleError),
    mic: !!x.mic, installed: !!x.installed, installing: !!x.installing, progress: typeof x.progress === 'number' ? x.progress : 0,
    error: str(x.error), downloadBytes: typeof x.downloadBytes === 'number' ? x.downloadBytes : 0,
    clean: !!x.clean, cleanModel: str(x.cleanModel), fastModel: str(x.fastModel) || 'haiku', found: !!x.found, copy: !!x.copy, pointer: !!x.pointer, pointerSupported: !!x.pointerSupported,
    language: (['', 'en', 'hi-en'] as const).find((l) => l === x.language) ?? '', hindi: !!x.hindi,
    hindiModels: (Array.isArray(x.hindiModels) ? x.hindiModels : []).filter((m: unknown) => typeof m === 'string'),
    speech: str(x.speech), commandsSpeech: str(x.commandsSpeech),
    speechModels: (Array.isArray(x.speechModels) ? x.speechModels : []).filter((m: any) => m && typeof m.id === 'string' && typeof m.name === 'string')
      .map((m: any) => ({ id: m.id, name: m.name, memoryBytes: typeof m.memoryBytes === 'number' ? m.memoryBytes : 0, hindi: !!m.hindi })) };
}

// dictSpeechOptions: "Same as for commands" and each other speech model on this PC, with the memory it adds while
// dictating (none for the light one: it's always loaded while voice is on). One that's set but gone stays listed.
export function dictSpeechOptions(d: Dictation): { id: string; label: string }[] {
  const size = (b: number) => (b >= 1 << 30 ? `${(b / (1 << 30)).toFixed(1)} GB` : `${Math.round(b / (1 << 20))} MB`);
  const out = [{ id: '', label: 'Same as for commands' },
    ...d.speechModels.filter((m) => m.id !== d.commandsSpeech).map((m) => ({ id: m.id, label: m.memoryBytes && m.id !== 'light' ? `${m.name} (+${size(m.memoryBytes)} while dictating)` : m.name }))];
  if (d.speech && !out.some((o) => o.id === d.speech)) out.push({ id: d.speech, label: d.speech });
  return out;
}

// dictSpeechLine is the line under the speech model picker.
export function dictSpeechLine(d: Dictation): string {
  if (!d.speech) return 'Reads what you dictate. The one chosen for commands above, unless another on this PC is picked.';
  return 'Reads what you dictate. Loaded at the first press, beside the one commands use, and freed a minute after the last dictation: the memory shown is added meanwhile.';
}

const nameOf = (d: Dictation, id: string) => d.keys.find((k) => k.id === id)?.name || id;

// dictHint is the line under a picker: what the shortcut does, or why it isn't set up.
export function dictHint(d: Dictation, r: DictRole): string {
  const err = r === 'hold' ? d.holdError : d.toggleError;
  if (err) return err;
  const id = r === 'hold' ? d.hold : d.toggle;
  if (r === 'hold') return id ? `Hold ${nameOf(d, id)}, speak, and let go: the words are typed where the cursor is.` : 'Hold a shortcut while you speak.';
  return id ? `Press ${nameOf(d, id)} to start, speak, and press it again to stop. Its sign on the island has Stop and Cancel.` : 'Press once to start and again to stop.';
}

// dictLangs are the language choices: Hindi and English only with a speech model that can read Hindi (or while it is
// chosen, so the setting shows as it is).
export function dictLangs(d: Dictation): { id: DictLang; label: string }[] {
  return DICT_LANGS.filter((l) => l.id !== 'hi-en' || d.hindi || d.language === 'hi-en');
}

// dictLangLine is the line under the language choice: why Hindi isn't offered, in the words of the voice setting.
export function dictLangLine(d: Dictation): string {
  if (d.hindi || !d.hindiModels.length) return 'What your dictations are read in. Its sign on the island can switch it too.';
  return `Hindi needs ${d.hindiModels.join(' or ')} to read dictations. Until then, they’re read in English.`;
}

// dictSuggestion is the one-click suggestion under a picker with nothing picked ("" when there's none, it's taken by
// the other picker, or something is picked).
export function dictSuggestion(d: Dictation, r: DictRole): DictKey | null {
  const id = d.suggest[r] || '';
  const mine = r === 'hold' ? d.hold : d.toggle, other = r === 'hold' ? d.toggle : d.hold;
  if (mine || !id || id === other) return null;
  return d.keys.find((k) => k.id === id) ?? null;
}

// dictLine is the switch's status line.
export function dictLine(d: Dictation): { text: string; tone: '' | 'ok' | 'err' } {
  if (d.installing) return { text: `Downloading the speech model… ${Math.round(d.progress * 100)}%`, tone: '' };
  if (d.error) return { text: d.error, tone: 'err' };
  if (!d.installed) return { text: `Needs a one-time ${mb(d.downloadBytes)} download. Recognition then runs offline.`, tone: d.on ? 'err' : '' };
  if (!d.on) return { text: 'Speak and the words are typed into the app you’re in.', tone: '' };
  if (!d.mic) return { text: 'Choose a microphone on this page.', tone: 'err' };
  if (!d.hold && !d.toggle) return { text: 'Pick a shortcut on the Keyboard shortcuts page.', tone: '' };
  const keys = [d.hold, d.toggle].filter(Boolean).map((id) => nameOf(d, id)).join(' or ');
  return { text: `On: ${keys} from any app.`, tone: 'ok' };
}

export const getDictation = () => api('/api/voice/dictation');
export type DictPatch = Partial<{ on: boolean; hold: string; toggle: string; clean: boolean; cleanModel: string; copy: boolean; pointer: boolean; language: DictLang; speech: string }>;
export const putDictation = (p: DictPatch) =>
  api('/api/voice/dictation', { method: 'PUT', body: p });
