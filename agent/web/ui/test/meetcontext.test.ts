// SPDX-License-Identifier: GPL-3.0-or-later
import { expect, test } from 'vitest';
import { contextLine } from '../src/lib/meetcontext';

test('contextLine: nothing given, for the next meeting, for the one on', () => {
  const none = { text: ' ', files: [] }, some = { text: '', files: [{ name: 'a.pdf', size: 1, read: true }] };
  expect(contextLine(none, true)).toContain('answers from this first');
  expect(contextLine(some, false)).toContain('next meeting starts');
  expect(contextLine(some, true)).toContain('on now');
});
