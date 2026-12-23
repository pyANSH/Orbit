// SPDX-License-Identifier: GPL-3.0-or-later
// App lock unlocking shared by the lock screen and the quick launcher (src/lib/lock.ts, PROTOCOL 19.4 / 23.4).
import { afterEach, expect, test, vi } from 'vitest';
import { unlockHello, unlockPin } from '../src/lib/lock';

type Reply = { status: number; body: unknown };
function serve(...replies: Reply[]) {
  const calls: { url: string; body: unknown }[] = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit) => {
    calls.push({ url, body: init.body ? JSON.parse(String(init.body)) : undefined });
    const r = replies.shift() ?? { status: 500, body: { error: 'no reply' } };
    return { ok: r.status >= 200 && r.status < 300, status: r.status, json: async () => r.body } as Response;
  }));
  return calls;
}
afterEach(() => { vi.unstubAllGlobals(); });

test('unlockPin: ok, and a PIN that must be replaced', async () => {
  const calls = serve({ status: 200, body: { ok: true } }, { status: 200, body: { ok: true, mustChangePin: true } });
  expect(await unlockPin(' 482915 ')).toEqual({ ok: true, mustChangePin: false });
  expect(calls[0]).toEqual({ url: '/api/app/unlock', body: { pin: '482915' } });
  expect(await unlockPin('2468')).toEqual({ ok: true, mustChangePin: true });
});

test('unlockPin: not a PIN never reaches the agent', async () => {
  const calls = serve();
  expect(await unlockPin('12a4')).toEqual({ ok: false, msg: 'Enter your PIN (digits only).' });
  expect(await unlockPin('')).toMatchObject({ ok: false });
  expect(calls).toHaveLength(0);
});

test('unlockPin: wrong, wait, Hello instead, session gone', async () => {
  serve(
    { status: 401, body: { error: 'Wrong PIN · 2 tries left before a wait' } },
    { status: 429, body: { error: 'Wrong PIN — try again in 30 s' } },
    { status: 409, body: { error: 'use Windows Hello to unlock Orbithread' } },
    { status: 401, body: { error: 'unauthorized' } },
  );
  expect(await unlockPin('1111')).toEqual({ ok: false, msg: 'Wrong PIN · 2 tries left before a wait' });
  expect(await unlockPin('1111')).toEqual({ ok: false, msg: 'Wrong PIN — try again in 30 s', wait: 30000 });
  expect(await unlockPin('1111')).toMatchObject({ ok: false, hello: true });
  expect(await unlockPin('1111')).toMatchObject({ ok: false, dead: true });
});

test('unlockHello: nonce, then the unlock with it', async () => {
  const calls = serve({ status: 200, body: { nonce: 'n1' } }, { status: 200, body: { ok: true } });
  expect(await unlockHello()).toEqual({ ok: true, mustChangePin: false });
  expect(calls.map((c) => c.url)).toEqual(['/api/app/hello', '/api/app/unlock']);
  expect(calls[1].body).toEqual({ hello: true, nonce: 'n1' });
});

test('unlockHello: unavailable vs already running vs session gone', async () => {
  serve({ status: 409, body: { error: 'Windows Hello isn’t available' } });
  expect(await unlockHello()).toMatchObject({ ok: false, noHello: true });
  serve({ status: 200, body: { nonce: 'n' } }, { status: 409, body: { error: 'Windows Hello is already asking' } });
  expect(await unlockHello()).toMatchObject({ ok: false, noHello: false });
  serve({ status: 401, body: { error: 'unauthorized' } });
  expect(await unlockHello()).toMatchObject({ ok: false, dead: true });
});
