// SPDX-License-Identifier: GPL-3.0-or-later
// Talking with Claude in Hindi and English (PROTOCOL 49.15): voice.language picks what questions are said in. Hindi
// needs a speech model that can read it (the agent lists them in hindi.models); commands and meetings stay English.
import { mb, type VoiceLanguage, type VoiceSettings } from './voice';

export const LANGUAGES: { id: VoiceLanguage; label: string }[] = [
  { id: 'en', label: 'English' },
  { id: 'hi-en', label: 'Hindi and English' },
];

// languageLines are what Hindi and English needs and does here, shown under the choice while it's chosen: the model
// that reads it (or which to download), and whether answers in Hindi are read aloud. here: "this PC" / "this Mac".
export function languageLines(v: VoiceSettings, here: string): string[] {
  if (v.language !== 'hi-en') return [];
  const can = v.models.filter((m) => v.hindi.models.includes(m.id));
  const used = can.find((m) => m.id === v.model);
  const out: string[] = [];
  if (used) {
    out.push(`${used.name} reads each question in Hindi or English, whichever you speak. Hindi takes a few seconds, longer than English.`);
  } else if (can.length) {
    const first = can[0];
    const size = first.installed ? '' : ` (${first.name} is a ${mb(first.downloadBytes)} download)`;
    out.push(`Hindi needs ${can.map((m) => m.name).join(' or ')} in use above${size}. Until then, questions are read in English.`);
  }
  if (v.claude.enabled && v.claude.speak) {
    if (v.hindi.voice) out.push(`Answers in Hindi are read by ${v.hindi.voice}.`);
    else if (v.claude.speakEngine === 'natural') out.push('Answers in Hindi are shown, not read aloud: the natural voice reads English only.');
    else out.push(`Answers in Hindi are shown, not read aloud: ${here} has no Hindi voice.`);
  }
  return out;
}

// langsOf: every language chosen (ids of languageChoices). An older agent has only `language`.
export const langsOf = (v: Pick<VoiceSettings, 'language' | 'languages'>): string[] =>
  v.languages?.length ? v.languages : v.language === 'hi-en' ? ['en', 'hi'] : ['en'];
// langsToggled: the list with one language ticked or not (a new one last: the first one is the main one).
export const langsToggled = (on: string[], id: string): string[] => (on.includes(id) ? on.filter((x) => x !== id) : [...on, id]);
// langsLine: what's missing for the languages chosen: English alone needs nothing; any other needs a model that reads
// more than English ('' when it's there).
export function langsLine(v: VoiceSettings): string {
  if (langsOf(v).every((l) => l === 'en') || v.hindi.models.includes(v.model)) return '';
  const can = v.models.filter((m) => v.hindi.models.includes(m.id));
  return can.length ? `Only ${can.map((m) => m.name).join(' or ')} reads more than English: use it for voice commands above.` : '';
}
