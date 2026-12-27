// SPDX-License-Identifier: GPL-3.0-or-later
import { expect, test } from 'vitest';
import { pictureError } from '../src/lib/pclook';

test('only a picture the agent takes is uploaded', () => {
  expect(pictureError({ type: 'image/png', size: 12 << 20 })).toBe('');
  expect(pictureError({ type: 'image/jpeg', size: 1 })).toBe('');
  expect(pictureError({ type: 'image/jpeg', size: (12 << 20) + 1 })).toContain('12 MB');
  expect(pictureError({ type: 'image/webp', size: 1 })).toContain('PNG or JPEG');
  expect(pictureError({ type: '', size: 1 })).toContain('PNG or JPEG');
});
