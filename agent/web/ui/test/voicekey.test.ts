// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { cleanHint, fallbackHint, keyOf, launcherHint, meetSpeechOptions, modelSave, nowOf, pickerOf } from '../src/lib/voicekey';
import { dictOf } from '../src/lib/dictate';

const raw = {
  supported: true, launcher: 'voice', key: 'Alt+Space', claudeSupported: true, found: true, fallback: false, fallbackModel: '',
  meetModel: 'opus', meetSpeech: '', fastModel: 'haiku', mic: true, installed: true, installing: false,
};

describe('the shortcut opens voice', () => {
  it('reads the settings, and nothing from an older Orbithread', () => {
    expect(keyOf(null)).toBeNull();
    expect(keyOf({})).toBeNull();
    const k = keyOf({ ...raw, launcher: 'both', progress: 'x' })!;
    expect(k.launcher).toBe('search');
    expect(k.progress).toBe(0);
    expect(keyOf(raw)!.claude).toBe(true);
    expect(keyOf({ ...raw, fastModel: undefined })!.fastModel).toBe('haiku');
  });
  it('reads the launcher page’s view', () => {
    expect(nowOf(null)).toEqual({ can: false, run: 0, listening: false, text: '' });
    expect(nowOf({ can: true, run: 3, listening: true, text: 'volume' })).toEqual({ can: true, run: 3, listening: true, text: 'volume' });
    expect(nowOf({ can: false, query: 'what is new?' }).query).toBe('what is new?'); // typed in the glass shell
    expect(nowOf({ query: 5 }).query).toBeUndefined();
    expect(nowOf({ run: '3', text: 5 })).toEqual({ can: false, run: 0, listening: false, text: '' });
  });
  it('says what the shortcut does, and what it needs', () => {
    const k = keyOf(raw)!;
    expect(launcherHint(k).text).toContain('Press Alt+Space and say what you want');
    expect(launcherHint({ ...k, launcher: 'search' }).text).toContain('opens the search box');
    expect(launcherHint({ ...k, mic: false })).toEqual({ text: 'Choose a microphone on the Voice page.', tone: 'err' });
    expect(launcherHint({ ...k, installed: false }).tone).toBe('err');
    expect(launcherHint({ ...k, installing: true, progress: 0.42 }).text).toContain('42%');
    expect(launcherHint({ ...k, key: '' }).text).toContain('Press The shortcut');
  });
});

describe('Claude for what Orbithread doesn’t know, and the cleanup', () => {
  it('says what it does, and that it needs Claude Code', () => {
    const k = keyOf(raw)!;
    expect(fallbackHint(k).text).toContain('Did you mean');
    expect(fallbackHint({ ...k, fallback: true }).text).toContain('ask first');
    expect(fallbackHint({ ...k, found: false })).toEqual({ text: expect.stringContaining('Needs Claude Code'), tone: '' });
    expect(fallbackHint({ ...k, found: false, fallback: true }).tone).toBe('err');
    expect(cleanHint(false, true).tone).toBe('');
    expect(cleanHint(true, false).tone).toBe('err');
    expect(cleanHint(true, true).text).toContain('typed as they are');
  });
  it('reads the cleanup in Dictation’s view', () => {
    const d = dictOf({ supported: true, keys: [{ id: 'a', name: 'A' }], clean: true, cleanModel: 'sonnet', found: true })!;
    expect([d.clean, d.cleanModel, d.fastModel, d.found]).toEqual([true, 'sonnet', 'haiku', true]);
    expect(dictOf({ supported: true, keys: [{ id: 'a', name: 'A' }] })!.clean).toBe(false);
  });
});

describe('a model for each use', () => {
  it('marks the default, and saves it as nothing', () => {
    const p = pickerOf('', 'haiku');
    expect(p.value).toBe('haiku');
    expect(p.options.find((o) => o.id === 'haiku')!.label).toBe('Haiku (default)');
    expect(p.options.at(-1)!.id).toBe('other');
    expect(pickerOf('sonnet', 'haiku').value).toBe('sonnet');
    expect(pickerOf('claude-x-1', 'opus').value).toBe('other');
    expect(modelSave('haiku', 'haiku')).toBe('');
    expect(modelSave('opus', 'haiku')).toBe('opus');
  });
  it('offers the speech models on this PC for meetings, with the memory one adds', () => {
    const models = [
      { id: 'light', name: 'Light', installed: true, memoryBytes: 300 << 20 },
      { id: 'heavy', name: 'Accurate', installed: true, memoryBytes: 700 << 20 },
      { id: 'whisper-turbo', name: 'Whisper', installed: false, memoryBytes: 2 << 30 },
    ];
    expect(meetSpeechOptions(models, 'light')).toEqual([
      { id: '', label: 'Same as commands' }, { id: 'heavy', label: 'Accurate (+700 MB during meetings)' },
    ]);
    expect(meetSpeechOptions(models, 'heavy')).toEqual([{ id: '', label: 'Same as commands' }, { id: 'light', label: 'Light' }]);
  });
});
