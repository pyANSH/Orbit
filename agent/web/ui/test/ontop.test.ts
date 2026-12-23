// SPDX-License-Identifier: GPL-3.0-or-later
// Keep on top for the phone's screen window (src/screen/ontop.svelte.ts, PROTOCOL 20.6).
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { onTop, rememberTop, topWanted } from '../src/screen/ontop.svelte';

let store: Record<string, string>;
let calls: unknown[];
let native: boolean;
beforeEach(() => {
  store = {}; calls = []; native = true;
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => store[k] ?? null,
    setItem: (k: string, v: string) => { store[k] = v; },
    removeItem: (k: string) => { delete store[k]; },
  });
  vi.stubGlobal('fetch', vi.fn(async (_url: string, init: RequestInit) => {
    calls.push(JSON.parse(String(init.body)));
    return { ok: true, status: 200, json: async () => ({ ok: true, native }) } as Response;
  }));
});
afterEach(() => { vi.unstubAllGlobals(); });

test('remembered per kind of screen, prototype-free', () => {
  expect(topWanted('mirror')).toBe(false);
  rememberTop('mirror', true);
  expect(topWanted('mirror')).toBe(true);
  expect(topWanted('screen')).toBe(false);
  rememberTop('mirror', false);
  expect(store['orbit.onTop']).toBeUndefined();
  store['orbit.onTop'] = '{"__proto__":{"mirror":true},"screen":"yes"}';
  expect(topWanted('mirror')).toBe(false);
  expect(topWanted('screen')).toBe(false);
});

test('opens with the remembered choice, toggles, and the Orbithread window is normal again on close', async () => {
  rememberTop('mirror', true);
  const t = onTop('mirror', () => false);
  expect(t.can).toBe(false);
  await t.open();
  expect([t.can, t.on]).toEqual([true, true]);
  await t.toggle();
  expect(t.on).toBe(false);
  expect(topWanted('mirror')).toBe(false);
  t.close();
  await vi.waitFor(() => expect(calls).toHaveLength(3));
  expect(calls).toEqual([{ on: true, pop: false }, { on: false, pop: false }, { on: false, pop: false }]);
});

test('a pop-out window: nothing to undo when it closes', async () => {
  const t = onTop('mirror', () => true);
  await t.open();
  await t.toggle();
  t.close();
  await Promise.resolve();
  expect(calls).toEqual([{ on: false, pop: true }, { on: true, pop: true }]);
  expect(topWanted('mirror')).toBe(true);
});

test('no window to keep on top (a browser): no button, toggling does nothing', async () => {
  native = false;
  rememberTop('mirror', true);
  const t = onTop('mirror', () => false);
  await t.open();
  expect([t.can, t.on]).toEqual([false, false]);
  await t.toggle();
  expect(calls).toHaveLength(1);
  expect(topWanted('mirror')).toBe(true); // the choice stays for a window that can
});

test('requests go in order: a quick close lands after the open', async () => {
  let release = () => {};
  const gate = new Promise<void>((r) => { release = r; });
  vi.stubGlobal('fetch', vi.fn(async (_url: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    if (body.on) await gate;
    calls.push(body);
    return { ok: true, status: 200, json: async () => ({ ok: true, native: true }) } as Response;
  }));
  rememberTop('mirror', true);
  const t = onTop('mirror', () => false);
  const opening = t.open();
  t.close();
  release();
  await opening;
  await vi.waitFor(() => expect(calls).toHaveLength(2));
  expect(calls).toEqual([{ on: true, pop: false }, { on: false, pop: false }]);
  expect(t.can).toBe(false); // closed before the answer: the state isn't touched
});
