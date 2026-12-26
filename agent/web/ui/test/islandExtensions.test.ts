// SPDX-License-Identifier: GPL-3.0-or-later
import { afterEach, expect, test, vi } from 'vitest';
import { islandExtensionsMock } from '../mock/islandExtensions';
import {
  addExtension, getExtensions, openExtension, readManifest, removeExtension, saveExtension, scheduleProblem,
  type ExtensionManifest,
} from '../src/lib/islandExtensions';

const board: ExtensionManifest = {
  version: 1, id: 'org.example.board-1', name: 'Board', title: 'Open board', url: 'https://board.example.org/tasks',
  loginHosts: ['login.example.org'], window: { width: 640, height: 480 },
};
const file = (content: string) => new File([content], 'extension.json');

afterEach(() => vi.unstubAllGlobals());

test('preview reads at most 16 KiB locally and never contacts a site or the agent', async () => {
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  const json = JSON.stringify(board).padEnd(16 * 1024);
  expect(await readManifest(file(json))).toEqual(board);
  const large = file(json + ' ');
  const read = vi.spyOn(large, 'text');
  await expect(readManifest(large)).rejects.toThrow('16 KiB');
  expect(read).not.toHaveBeenCalled();
  await expect(readManifest(new File([json], 'extension.txt'))).rejects.toThrow('.json');
  await expect(readManifest(file('{'))).rejects.toThrow('valid JSON');
  await expect(readManifest(file('null'))).rejects.toThrow('manifest');
  expect(fetch).not.toHaveBeenCalled();
});

test('untrusted files cannot disguise the destination or supply settings', async () => {
  for (const bad of [
    { version: 2 }, { id: 'a..b' }, { id: '1-board' }, { id: 'b'.repeat(65) },
    { name: {} }, { title: ' ' }, { title: 'Open\u202eboard' }, { url: [] },
    { url: 'http://board.example.org' }, { url: 'https://board.example.org@example.org' },
    { url: 'https://board.example.org:443' }, { url: 'https://board.example.org/tasks?token=example' },
    { url: 'https://127.0.0.1/' }, { url: 'https://board.local' },
    { loginHosts: ['login.example.org', 'Login.Example.Org'] }, { loginHosts: ['BOARD.example.org'] },
    { loginHosts: ['-not-valid.example.org'] }, { loginHosts: ['login.internal'] }, { loginHosts: ['example.lan'] },
    { loginHosts: ['x'.repeat(64) + '.example.org'] }, { url: 'https://example-.org' },
    { loginHosts: 'login.example.org' }, { loginHosts: [null] }, { loginHosts: ['login.example.org/path'] },
    { window: null }, { window: { width: 320, height: 961 } }, { enabled: true }, { schedule: {} }, { instance: 'other' },
  ]) await expect(readManifest(file(JSON.stringify({ ...board, ...bad })))).rejects.toThrow();
});

function mockAgent() {
  const route = islandExtensionsMock();
  const fetch = vi.fn(async (path: string, init: RequestInit) => {
    const [status, body] = route(path, init.method!, JSON.parse(String(init.body || '{}')));
    return Response.json(body, { status });
  });
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

test('only Add posts the manifest, then manual launch works with reminders off', async () => {
  const fetch = mockAgent();
  expect((await getExtensions()).extensions).toEqual([]);
  const manifest = await readManifest(file(JSON.stringify(board)));
  expect(fetch).toHaveBeenCalledTimes(1);
  const [added] = (await addExtension(manifest)).extensions;
  expect(added).toMatchObject({ ...board, installed: true, enabled: true, schedule: { enabled: false } });
  await openExtension(added.instance);
  await saveExtension(added.instance, false, added.schedule);
  const base = '/api/island/extensions', path = base + '/' + added.instance;
  expect(fetch.mock.calls.map(([url, init]) => [url, init.method, init.body])).toEqual([
    [base, 'GET', undefined],
    [base, 'POST', JSON.stringify(board)],
    [path + '/open', 'POST', '{}'],
    [path, 'PUT', JSON.stringify({ enabled: false, schedule: added.schedule })],
  ]);
  await expect(openExtension(added.instance)).rejects.toThrow('Turn on the extension');
  expect((await removeExtension(added.instance)).extensions).toEqual([]);
  expect(fetch.mock.calls.at(-1)).toMatchObject([path, { method: 'DELETE' }]);
});

test('a failed import or removal of another extension preserves the installed schedule', async () => {
  mockAgent();
  const [added] = (await addExtension(board)).extensions;
  const schedule = { ...added.schedule, enabled: true, start: '12:30' };
  await saveExtension(added.instance, true, schedule);
  const other = await readManifest(file(JSON.stringify({
    version: 1, id: 'board', name: board.name, title: board.title, url: 'https://board.example.org',
  })));
  const [, second] = (await addExtension(other)).extensions;
  await expect(addExtension(board)).rejects.toThrow('already installed');
  expect((await removeExtension(second.instance)).extensions).toEqual([{ ...added, schedule }]);
});

test('an older tab cannot mutate or open a new installation of the same manifest', async () => {
  mockAgent();
  const [first] = (await addExtension(board)).extensions;
  await removeExtension(first.instance);
  const [second] = (await addExtension({ ...board, url: 'https://next.example.org' })).extensions;
  expect(second.instance).not.toBe(first.instance);
  await expect(saveExtension(first.instance, false, first.schedule)).rejects.toThrow('Unknown extension');
  await expect(openExtension(first.instance)).rejects.toThrow('Unknown extension');
  expect((await removeExtension(first.instance)).extensions).toEqual([second]);
});

test('reminder windows can cross midnight, with whole limits and gaps in range', () => {
  const s = { enabled: true, start: '22:00', end: '06:00', limit: 1, gapMinutes: 15 };
  expect(scheduleProblem(s)).toBe('');
  expect(scheduleProblem({ ...s, start: '01:00', limit: 6, gapMinutes: 360 })).toBe('');
  for (const bad of [{ end: s.start }, { start: '' }, { end: '25:00' }, { limit: 0 }, { limit: 7 }, { limit: 1.5 },
    { gapMinutes: 14 }, { gapMinutes: 361 }, { gapMinutes: 60.5 }]) expect(scheduleProblem({ ...s, ...bad })).toBeTruthy();
});
