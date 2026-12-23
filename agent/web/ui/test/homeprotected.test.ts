// SPDX-License-Identifier: GPL-3.0-or-later
// Protected Home devices (PROTOCOL 54.13): which commands warn first, and the agent's refusal.
import { describe, expect, test } from 'vitest';
import { needsConfirm, protectedAsk, protectedRefusal, type HomeDevice } from '../src/lib/home';
import { ApiError } from '../src/lib/api';

const fridge: HomeDevice = { id: 'p1', name: 'Fridge', kind: 'plug', protected: true, state: { id: 'p1', online: true, on: true } };

describe('protected devices', () => {
  test('turning one off warns; on, other changes and confirmed commands do not', () => {
    expect(needsConfirm(fridge, { on: false })).toBe(true);
    expect(needsConfirm(fridge, { toggle: true })).toBe(true);
    expect(needsConfirm(fridge, { on: false, confirm: true })).toBe(false);
    expect(needsConfirm(fridge, { on: true })).toBe(false);
    expect(needsConfirm(fridge, { brightness: 20 })).toBe(false);
    expect(needsConfirm({ ...fridge, state: { id: 'p1', online: true, on: false } }, { toggle: true })).toBe(false);
    expect(needsConfirm({ ...fridge, protected: false }, { on: false })).toBe(false);
    expect(needsConfirm({ ...fridge, readOnly: true }, { on: false })).toBe(false);
  });
  test('the warning and the agent’s 409', () => {
    expect(protectedAsk(fridge)).toBe('Fridge is protected. Turn it off anyway?');
    expect(protectedRefusal(new ApiError('Fridge is protected. Turning it off needs the user’s confirmation', { status: 409 }))).toBe(true);
    expect(protectedRefusal(new ApiError('Home isn’t running', { status: 409 }))).toBe(false);
    expect(protectedRefusal(new ApiError('Fridge is protected', { status: 502 }))).toBe(false);
    expect(protectedRefusal(null)).toBe(false);
  });
});
