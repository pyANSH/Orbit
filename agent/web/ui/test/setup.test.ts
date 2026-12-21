// SPDX-License-Identifier: GPL-3.0-or-later
// First-run setup (docs/ONBOARDING.md): the two pages' pure helpers.
import { describe, expect, test } from 'vitest';
import {
  PAGES, PAGE_TITLE, allSet, awayRows, desktopSetup, homeLine, homeQuestion, mergeChecks, newPhone, normChecks, normResults, pageOnePoll,
  pageOneRows, testFailures, testRow, type Check,
} from '../src/lib/setup';

const c = (id: string, group: Check['group'], state: Check['state'], extra: Partial<Check> = {}): Check => ({ id, group, title: id, detail: '', state, ...extra });
const ALL: Check[] = [
  c('autostart', 'permissions', 'bad', { fix: { id: 'autostart.on', label: 'Turn on' } }),
  c('tailscale.address', 'tailscale', 'ok'),
  c('tailscale.installed', 'tailscale', 'ok'),
  c('lan', 'network', 'warn', { optional: true }),
  c('firewall', 'network', 'bad', { fix: { id: 'firewall.allow', label: 'Allow' } }),
  c('listen.tailscale', 'network', 'warn'),
  c('os.screen', 'permissions', 'ok'),
  c('tailscale.running', 'tailscale', 'ok'),
  c('tailscale.login', 'tailscale', 'ok'),
  c('phone.paired', 'phone', 'unknown'),
];

describe('setup', () => {
  test('two pages: what to use Orbithread for (with this PC), then the phone', () => {
    expect(PAGES).toEqual(['pc', 'phone']);
    expect(PAGE_TITLE).toEqual({ pc: 'What do you want to use Orbithread for?', phone: 'Add your phone' });
  });
  test('page 1 lists only the rows the picked features need', () => {
    expect(pageOneRows(ALL, (id) => id !== 'firewall').map((r) => r.id)).toEqual(['autostart']);
    expect(pageOneRows(ALL).map((r) => r.id)).toEqual(['firewall', 'autostart']);
    expect(pageOnePoll(ALL.filter((r) => r.id !== 'lan'), () => false)).toBe(false);
  });
  test('only Windows and macOS have OS permissions to ask for', () => {
    expect(desktopSetup('windows')).toBe(true);
    expect(desktopSetup('darwin')).toBe(true);
    expect(desktopSetup('linux')).toBe(false);
    expect(desktopSetup(undefined)).toBe(false);
  });
  test('normChecks drops junk and duplicates, defaults state and fix label', () => {
    const n = normChecks([
      { id: 'firewall', group: 'network', title: 'Firewall', detail: 'x', state: 'bad', fix: { id: 'firewall.allow' } },
      { id: 'firewall', group: 'network', state: 'ok' },
      { id: 'x', group: 'nope', state: 'ok' },
      { group: 'network', state: 'ok' },
      null, 'str',
      { id: 'lan', group: 'network', state: 'weird', optional: 1, fix: { label: 'no id' } },
    ]);
    expect(n).toEqual([
      { id: 'firewall', group: 'network', title: 'Firewall', detail: 'x', state: 'bad', fix: { id: 'firewall.allow', label: 'Fix' } },
      { id: 'lan', group: 'network', title: 'lan', detail: '', state: 'unknown', optional: true },
    ]);
    expect(normChecks(null)).toEqual([]);
  });
  test('page 1 lists only what failed and has a fix: never Tailscale, never a tick, never the permissions', () => {
    expect(pageOneRows(ALL).map((x) => x.id)).toEqual(['firewall', 'autostart']);
    expect(pageOneRows(null)).toEqual([]);
    const ok = ALL.map((x) => ({ ...x, state: 'ok' as const }));
    expect(pageOneRows(ok)).toEqual([]);
    // the question isn't a failure row; it is asked on its own
    const q = c('lan', 'network', 'warn', { fix: { id: 'lan.trust.0123456789ab', label: 'Yes' }, no: { id: 'lan.nothome.0123456789ab', label: 'Not here' }, network: 'Home' });
    expect(pageOneRows([q])).toEqual([]);
    expect(homeQuestion([q])?.network).toBe('Home');
    expect(homeQuestion(ALL)).toBeNull();
    expect(pageOnePoll([q])).toBe(true);
    expect(pageOnePoll(ok)).toBe(false);
    expect(pageOnePoll(null)).toBe(true);
    // a failed home network (the firewall "Allow") is a row with its fix
    expect(pageOneRows([c('lan', 'network', 'warn', { fix: { id: 'lan.on', label: 'Allow' } })]).map((x) => x.id)).toEqual(['lan']);
    expect(homeLine([c('lan', 'network', 'ok', { network: 'Home' })])?.network).toBe('Home');
  });
  test('away from home lists the Tailscale rows in order', () => {
    expect(awayRows(ALL).map((x) => x.id)).toEqual(['listen.tailscale', 'tailscale.installed', 'tailscale.running', 'tailscale.login', 'tailscale.address']);
  });
  test('all set: every required row ok, the phone aside; optional Tailscale rows never count', () => {
    expect(allSet(ALL)).toBe(false);
    const noTs = [c('tailscale.installed', 'tailscale', 'unknown', { optional: true }), c('listen.tailscale', 'network', 'unknown', { optional: true }),
      c('lan', 'network', 'ok'), c('autostart', 'permissions', 'ok'), c('phone.paired', 'phone', 'bad')];
    expect(allSet(noTs)).toBe(true);
    expect(allSet(null)).toBe(false);
  });
  test('the check after pairing speaks only about failures', () => {
    expect(testFailures([{ name: 'A', ip: '1', kind: 'phone', paired: true, ok: true }, { name: 'B', ip: '2', kind: 'phone', paired: true, ok: false }]).map((r) => r.name)).toEqual(['B']);
    expect(testFailures(null)).toEqual([]);
  });
  test('normChecks keeps the home question\'s "Not here", network and cable', () => {
    const [q] = normChecks([{ id: 'lan', group: 'network', state: 'warn', fix: { id: 'lan.trust.a', label: 'Yes' }, no: { id: 'lan.nothome.a', label: 'Not here' }, network: 'Home', wired: true }]);
    expect(q).toMatchObject({ no: { id: 'lan.nothome.a', label: 'Not here' }, network: 'Home', wired: true });
  });
  test('mergeChecks replaces by id, keeps the rest, appends new rows', () => {
    const m = mergeChecks(ALL, [c('firewall', 'network', 'ok'), c('os.mic', 'permissions', 'bad')]);
    expect(m.find((x) => x.id === 'firewall')!.state).toBe('ok');
    expect(m).toHaveLength(ALL.length + 1);
    expect(m.slice(0, 3).map((x) => x.id)).toEqual(ALL.slice(0, 3).map((x) => x.id));
    expect(mergeChecks(null, [c('a', 'network', 'ok')])).toHaveLength(1);
  });
  test('testRow words a result', () => {
    expect(testRow({ name: 'Pixel 9', ip: '100.1.1.1', kind: 'phone', paired: true, ok: true, ms: 12.4, via: 'direct' }))
      .toEqual({ title: 'Pixel 9', detail: 'direct · 12 ms', state: 'ok' });
    expect(testRow({ name: 'Laptop', ip: '100.1.1.2', kind: 'pc', paired: true, ok: true, ms: 84, via: 'relay' }))
      .toEqual({ title: 'Laptop', detail: 'via relay · 84 ms', state: 'warn' });
    expect(testRow({ name: 'Q', ip: '100.1.1.3', kind: 'phone', paired: true, ok: false, error: 'timeout' }))
      .toEqual({ title: 'Q', detail: 'not reachable · timeout', state: 'bad' });
    expect(testRow({ name: '', ip: '100.1.1.4', kind: 'phone', paired: false, ok: false }).detail).toBe('not reachable');
    expect(testRow({ name: 'X', ip: '1', kind: 'phone', paired: false, ok: true, via: 'lan' }).detail).toBe('home network');
  });
  test('normResults keeps valid entries only', () => {
    expect(normResults([{ name: 'P', ip: '1', kind: 'pc', ok: 1, ms: 3, via: 'bogus' }, {}, null])).toEqual([
      { name: 'P', ip: '1', kind: 'pc', paired: false, ok: true, ms: 3 },
    ]);
  });
  test('newPhone finds a phone that just paired', () => {
    const list = [{ id: 'a', kind: 'phone' }, { id: 'b', kind: 'laptop' }, { id: 'c', kind: 'phone', name: 'S24' }];
    expect(newPhone(['a'], list)?.id).toBe('c');
    expect(newPhone(['a', 'c'], list)).toBeNull();
    expect(newPhone([], null)).toBeNull();
  });
});
