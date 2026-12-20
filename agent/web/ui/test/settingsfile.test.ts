// SPDX-License-Identifier: GPL-3.0-or-later
// The settings file (lib/settingsfile.ts): what it takes as one, and what the preview shows.
import { expect, test } from 'vitest';
import { parseDoc, planOf, show } from '../src/lib/settingsfile';

const doc = { orbit: 'settings', version: 1, settings: { island: { bar: false } } };
test('a settings file, also in an AI agent’s code fence', () => {
  expect(parseDoc(JSON.stringify(doc))).toEqual(doc);
  expect(parseDoc(`\`\`\`json\n${JSON.stringify(doc, null, 2)}\n\`\`\`\n`)).toEqual(doc);
});
test('anything else says what is wrong', () => {
  for (const [t, m] of [['  ', /Paste/], ['{', /JSON/], ['[]', /settings file/], ['{"orbit":"notes","settings":{}}', /settings file/], ['{"orbit":"settings","settings":[]}', /settings file/]] as const) expect(() => parseDoc(t), t).toThrow(m);
});
test('the preview: changes and what is skipped, odd entries dropped', () => {
  expect(planOf({ changes: [{ key: 'a', from: 1, to: 2 }, { from: 1 }, 4], skipped: [{ key: 'lock', why: 'no' }, null] })).toEqual({ changes: [{ key: 'a', from: 1, to: 2 }], skipped: [{ key: 'lock', why: 'no' }] });
  expect(planOf(null)).toEqual({ changes: [], skipped: [] });
  expect([undefined, '', true, false, 5, { a: 1 }].map(show)).toEqual(['not set', 'not set', 'on', 'off', '5', '{"a":1}']);
  expect(show('x'.repeat(200))).toHaveLength(80);
});
