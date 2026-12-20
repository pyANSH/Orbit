// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { dictHint, dictLangLine, dictLangs, dictLine, dictOf, dictSpeechLine, dictSpeechOptions, dictSuggestion } from '../src/lib/dictate';

const raw = {
  supported: true, on: false, hold: '', toggle: '', mic: true, installed: true, installing: false, downloadBytes: 120586240,
  keys: [{ id: 'ctrl+win', name: 'Ctrl+Win' }, { id: 'ctrl+space', name: 'Ctrl+Space' }, { id: 'ctrl+shift+win', name: 'Ctrl+Shift+Win' }],
  suggest: { hold: 'ctrl+win', toggle: 'ctrl+space' },
};

describe('dictation settings', () => {
  it('reads the view, and nothing where Dictation isn’t', () => {
    expect(dictOf(null)).toBeNull();
    expect(dictOf({ ...raw, supported: false })).toBeNull();
    expect(dictOf({ ...raw, keys: [] })).toBeNull();
    const d = dictOf({ ...raw, holdError: 7, progress: 'x' })!;
    expect(d.holdError).toBe('');
    expect(d.progress).toBe(0);
    expect(d.keys).toHaveLength(3);
  });

  it('suggests Ctrl+Win and Ctrl+Space only while nothing is picked, and never what the other picker has', () => {
    const d = dictOf(raw)!;
    expect(dictSuggestion(d, 'hold')?.name).toBe('Ctrl+Win');
    expect(dictSuggestion(d, 'toggle')?.name).toBe('Ctrl+Space');
    expect(dictSuggestion({ ...d, hold: 'ctrl+shift+win' }, 'hold')).toBeNull();
    expect(dictSuggestion({ ...d, hold: 'ctrl+space' }, 'toggle')).toBeNull();
  });

  it('says what each shortcut does, or why it isn’t set up', () => {
    const d = dictOf({ ...raw, on: true, hold: 'ctrl+win', toggle: 'ctrl+space', toggleError: 'Ctrl+Space is used by another app' })!;
    expect(dictHint(d, 'hold')).toBe('Hold Ctrl+Win, speak, and let go: the words are typed where the cursor is.');
    expect(dictHint(d, 'toggle')).toBe('Ctrl+Space is used by another app');
    expect(dictLine(d)).toEqual({ text: 'On: Ctrl+Win or Ctrl+Space from any app.', tone: 'ok' });
  });

  it('offers Hindi and English only with a model that can read Hindi, and says why not', () => {
    const d = dictOf({ ...raw, language: 'fr', hindiModels: ['Whisper large-v3-turbo', 'Whisper large-v3'] })!;
    expect(d.language).toBe('');
    expect(dictLangs(d).map((l) => l.label)).toEqual(['As set for voice', 'English']);
    expect(dictLangLine(d)).toBe('Hindi needs Whisper large-v3-turbo or Whisper large-v3 to read dictations. Until then, they’re read in English.');
    const h = dictOf({ ...raw, language: 'hi-en', hindi: true, hindiModels: ['Whisper large-v3'] })!;
    expect(h.language).toBe('hi-en');
    expect(dictLangs(h).map((l) => l.id)).toEqual(['', 'en', 'hi-en']);
    expect(dictLangLine(h)).toContain('switch it too');
  });

  it('the status line', () => {
    const d = dictOf(raw)!;
    expect(dictLine(d).tone).toBe('');
    expect(dictLine({ ...d, on: true }).text).toBe('Pick a shortcut on the Keyboard shortcuts page.');
    expect(dictLine({ ...d, on: true, mic: false }).tone).toBe('err');
    expect(dictLine({ ...d, on: true, installing: true, progress: 0.42 }).text).toBe('Downloading the speech model… 42%');
    expect(dictLine({ ...d, on: true, installed: false, error: 'Couldn\'t download the speech model: offline' }).tone).toBe('err');
    expect(dictLine({ ...d, installed: false }).text).toBe('Needs a one-time 115 MB download. Recognition then runs offline.');
  });

  it('offers the commands’ speech model and each other one on this PC, with the memory it adds', () => {
    const models = [{ id: 'light', name: 'Light', memoryBytes: 150 << 20, hindi: false },
      { id: 'parakeet', name: 'Parakeet', memoryBytes: 700 << 20, hindi: false },
      { id: 'whisper-large-v3', name: 'Whisper large-v3', memoryBytes: 3 * 2 ** 30, hindi: true }, { name: 'bad' }];
    const d = dictOf({ ...raw, commandsSpeech: 'parakeet', speechModels: models })!;
    expect(d.speech).toBe('');
    expect(d.speechModels).toHaveLength(3);
    expect(dictSpeechOptions(d)).toEqual([{ id: '', label: 'Same as for commands' }, { id: 'light', label: 'Light' },
      { id: 'whisper-large-v3', label: 'Whisper large-v3 (+3.0 GB while dictating)' }]);
    expect(dictSpeechLine(d)).toMatch(/^Reads what you dictate\./);
    const own = dictOf({ ...raw, speech: 'gone', commandsSpeech: 'light', speechModels: models })!;
    expect(dictSpeechOptions(own).map((o) => o.id)).toEqual(['', 'parakeet', 'whisper-large-v3', 'gone']);
    expect(dictSpeechOptions(own)[1].label).toBe('Parakeet (+700 MB while dictating)');
    expect(dictSpeechLine(own)).toContain('freed a minute after');
    // an older Orbit: no picker data, only "Same as for commands"
    expect(dictSpeechOptions(dictOf(raw)!)).toEqual([{ id: '', label: 'Same as for commands' }]);
  });
});
