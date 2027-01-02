// SPDX-License-Identifier: GPL-3.0-or-later
// Permissions and work between two Windows PCs (PROTOCOL 65), and that a Mac, Linux or a phone sees none of it.
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ASK_WAIT, accessLine, accessOf, askAccess, askedText, bothWindows, showAccess, canAsk, getAccess, noteRefusal, refusalIn, refusalOf, thereRows, waitFor } from '../src/lib/access';
import { api } from '../src/lib/api';
import { PERM_TEXT, permRows } from '../src/lib/perms';
import { canAskIt, deviceLine, whereText, workOf } from '../src/lib/work';

const pc = (os: string, o = {}) => ({ os, agent: true, source: 'report', ...o });
const all = (v: string) => Object.fromEntries(Object.keys(PERM_TEXT).map((p) => [p, v]));
const ok = (perms: Record<string, string>) => accessOf({ state: 'ok', name: 'Desk', perms })!;
const reply = (status: number, body: unknown) => vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status })));
afterEach(() => vi.unstubAllGlobals());

describe('only between two Windows PCs', () => {
  test('both sides must run Windows', () => {
    expect(bothWindows(true, pc('windows'))).toBe(true);
    expect(bothWindows(true, pc(''), 'windows')).toBe(true);
    for (const os of ['darwin', 'linux', 'android', 'ios', '']) expect(bothWindows(true, pc(os)), os).toBe(false);
    expect(bothWindows(false, pc('windows'))).toBe(false); // a Mac or Linux host
    expect(bothWindows(true, pc('windows', { agent: false }))).toBe(false);
    expect(bothWindows(true, pc('windows', { source: 'self' }))).toBe(false);
    expect(bothWindows(true, null)).toBe(false);
  });
  test('waits for the other person only there', () => {
    expect(waitFor(true, pc('windows'), 12000)).toBe(ASK_WAIT);
    expect(waitFor(true, pc('darwin'), 12000)).toBe(12000);
    expect(waitFor(false, pc('windows'), 12000)).toBe(12000);
  });
  test('a Mac peer keeps its permission rows', () => {
    const listen = (win?: boolean) => permRows(Object.keys(PERM_TEXT), all('ask'), { pc: true, win }).find((r) => r.name === 'listen')!.other;
    expect([listen(), listen(false), listen(true)]).toEqual([true, true, false]);
  });
  test('only a paired Windows peer on a Windows host offers access controls', () => {
    const peer = pc('windows');
    expect(showAccess(true,peer,undefined,false,false)).toBe(true);
    expect(showAccess(true,pc(''),'windows',false,false)).toBe(true);
    expect(showAccess(true,peer,undefined,true,false)).toBe(false);
    expect(showAccess(true,peer,undefined,false,true)).toBe(false);
    expect(showAccess(false,peer,undefined,false,false)).toBe(false);
    expect(showAccess(true,pc('darwin'),'windows',false,false)).toBe(false);
  });
});

describe('what this PC may do there', () => {
  test('every permission, with the decision, in words from this side', () => {
    const rows = thereRows(ok({ ...all('allow'), heavy_work: 'deny', approve: 'ask' }), 'this PC');
    expect(rows.map((r) => r.name).sort()).toEqual(Object.keys(PERM_TEXT).sort());
    expect(rows.find((r) => r.name === 'heavy_work')).toMatchObject({ value: 'deny', text: { label: 'Do heavy work for this PC' } });
    for (const r of rows) expect(r.text.label + r.text.hint, r.name).not.toMatch(/[{}]|undefined/);
  });
  test('asks only for what isn’t allowed, never for saved commands', () => {
    const rows = thereRows(ok({ files: 'allow', home: 'ask', heavy_work: 'deny', run_saved: 'deny' }), 'this PC');
    expect(rows.filter(canAsk).map((r) => r.name).sort()).toEqual(['heavy_work', 'home']);
  });
  test('older, unpaired, away and junk', () => {
    const line = (state: string, error = '') => accessLine(accessOf({ state, name: 'Desk', error }), 'this PC');
    expect(line('older')).toContain('Update Orbithread on Desk');
    expect(line('unpaired')).toContain('Pair them again');
    expect(line('away', 'Desk is off or away')).toContain('Desk is off or away.');
    expect(accessLine(null, 'this PC')).toBe('Checking…');
    expect(accessOf({ state: 'x' })).toBeNull();
    expect(accessOf(null)).toBeNull();
    expect(accessOf({ state: 'ok', perms: { files: 'yes', home: 'ask' } })!.perms).toEqual({ home: 'ask' });
  });
  test('asking goes through this PC, and says what was decided', async () => {
    reply(200, { decision: 'ask' });
    expect(await askAccess('a/b', 'home')).toBe('ask');
    const [url, init] = (fetch as any).mock.calls[0];
    expect([url, init.method, init.body]).toEqual(['/api/devices/a%2Fb/perms/ask', 'POST', '{"perm":"home"}']);
    expect(askedText('ask', 'Desk', 'home')).toContain('Desk asks each time now');
    expect(askedText('allow', 'Desk', 'home')).toContain('Desk allows it now');
    reply(200, { state: 'older', name: 'Desk' });
    expect((await getAccess('x'))?.state).toBe('older');
  });
});

describe('refusals', () => {
  const no = { error: 'Desk doesn’t allow Laptop to use its files', perm: 'files', pc: { id: 'desk', name: 'Desk' } };
  test('only one that names the permission and the PC', () => {
    expect(refusalOf(no, 5)).toEqual({ text: no.error, perm: 'files', id: 'desk', name: 'Desk', at: 5 });
    expect(refusalOf({ error: 'Laptop isn’t allowed files on this Mac' })).toBeNull(); // a Mac, or an older one
    expect(refusalOf(null)).toBeNull();
  });
  test('found in the text shown for it, for a minute', () => {
    noteRefusal(refusalOf(no, 1000));
    expect(refusalIn(`Desk: ${no.error}`, 2000)?.perm).toBe('files');
    expect(refusalIn('Something else', 2000)).toBeNull();
    expect(refusalIn(no.error, 62000)).toBeNull();
  });
  test('kept from a 403', async () => {
    reply(403, { ...no, error: 'Desk doesn’t allow Laptop to make it ring', perm: 'ring' });
    await expect(api('/api/x')).rejects.toThrow('make it ring');
    expect(refusalIn('Desk doesn’t allow Laptop to make it ring')).toMatchObject({ perm: 'ring', id: 'desk' });
  });
});

describe('where work is done', () => {
  const w = (os: string, where = '') => workOf({ auto: true, kinds: [{ id: 'dictation', where }], devices: [{ id: 'd1', name: 'Desk', os, known: true, can: [], why: 'heavy work isn’t allowed there' }] })!;
  // the choice itself is in Settings → Processing device; only a Windows PC that refuses can be asked, on its page here
  test('a PC that refuses can be asked only between two Windows PCs', () => {
    const d = (os: string) => w(os).devices[0];
    expect(canAskIt(d('windows'), true, pc('windows'))).toBe(true);
    expect(canAskIt(d('darwin'), true, pc('darwin'))).toBe(false);
    expect(canAskIt(d('windows'), false, pc('windows'))).toBe(false);
    expect(canAskIt(d('windows'), true, undefined)).toBe(false); // no page to go to
    expect(canAskIt({ ...d('windows'), why: 'off or away' }, true, pc('windows'))).toBe(false);
    expect(canAskIt({ ...d('windows'), can: ['jobs'] }, true, pc('windows'))).toBe(false);
  });
  test('the choice in words', () => {
    const say = (where: string) => { const x = w('windows', where); return whereText(x, x.kinds[0], 'this PC'); };
    expect([say(''), say('auto'), say('d1')]).toEqual(['On this PC', 'Automatic: the best device each time', 'On Desk']);
    expect(say('gone')).toContain('isn’t paired any more');
  });
  test('a refusal points to the page, a Mac’s as before', () => {
    const old = deviceLine(w('darwin').devices[0]).text;
    expect(old).toContain('Settings → Devices, this computer');
    expect(deviceLine(w('darwin').devices[0], true).text).toBe(old);
    expect(deviceLine(w('windows').devices[0]).text).toBe(old);
    expect(deviceLine(w('windows').devices[0], true).text).toContain('Permissions and work');
  });
});
