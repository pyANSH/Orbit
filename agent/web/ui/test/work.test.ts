// SPDX-License-Identifier: GPL-3.0-or-later
import { afterEach, describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { AUTO, HERE, KIND_LABEL, advancedLine, choicesOf, deviceLine, kindLine, lacking, moved, optionsOf, putWork, shortWhy, whereText, workOf } from '../src/lib/work';

const offer = { models: [{ id: 'heavy', name: 'Heavy', ms: 900 }, { id: 'light', name: 'Light', ms: 0 }], cpu: 0.12, memFree: 8 * 2 ** 30, memAll: 16 * 2 ** 30, jobs: 0 };
const raw = {
  kinds: [{ id: 'dictation', where: 'a', last: { device: 'a', name: 'Desk', at: '', ms: 640 } }, { id: 'later', where: '' }],
  devices: [{ id: 'a', name: 'Desk', kind: 'pc', known: true, can: ['dictation'], via: 'lan', rtt: 3, offer },
    { id: 'b', name: 'Attic', kind: 'pc', known: true, can: [], why: 'heavy work: denied on Attic' }, { id: 'c', name: 'Mac', known: false, can: [] }],
};

describe('where heavy work runs', () => {
  it('reads the view, and nothing from an older Orbit', () => {
    expect(workOf(null)).toBeNull();
    expect(workOf({ error: 'not found' })).toBeNull();
    const w = workOf(raw)!;
    expect(w.kinds.map((k) => k.id)).toEqual(['dictation']);
    expect(w.auto).toBe(false);
    expect(w.noClaude).toBeNull();
  });
  it('offers only devices that can do it, with the reason for the others', () => {
    const w = workOf(raw)!;
    expect(choicesOf(w, w.kinds[0]).map((c) => [c.id, c.label, c.off])).toEqual([
      ['', 'Same as Processing device', false], [HERE, 'This computer', false], ['a', 'Desk', false], ['b', 'Attic (not allowed there)', true], ['c', 'Mac (looking…)', true]]);
    const a = workOf({ ...raw, auto: true, kinds: [{ id: 'dictation', where: 'gone' }] })!;
    expect(choicesOf(a, a.kinds[0]).map((c) => c.id)).toEqual(['', HERE, AUTO, 'a', 'b', 'c', 'gone']);
    const p = workOf({ ...raw, noClaude: true, kinds: [{ id: 'prompts', where: '' }] })!;
    expect(choicesOf(p, p.kinds[0])[2]).toEqual({ id: 'a', label: 'Desk (no Claude Code)', off: true });
    expect(p.noClaude).toBe(true);
  });
  it('says what a device can do and how busy it is, or what to do about it', () => {
    const w = workOf(raw)!;
    expect(deviceLine(w.devices[0])).toEqual({ text: 'Reads 10 s of speech in 0.9 s · 12% busy · 8.0 GB free · home network, 3 ms', tone: '' });
    expect(deviceLine(w.devices[1]).text).toContain('Do heavy work for this device');
    expect(deviceLine(w.devices[2]).tone).toBe('');
    expect(shortWhy('off or away')).toBe('off or away');
  });
  it('uses a device that Tailscale reaches through a relay, and says it may be slower', () => {
    const w = workOf({ ...raw, devices: [{ ...raw.devices[0], via: 'tailscale', rtt: 80, relay: true }, { ...raw.devices[0], id: 'd', via: 'tailscale', rtt: 9 }] })!;
    expect(choicesOf(w, w.kinds[0])[2]).toEqual({ id: 'a', label: 'Desk', off: false });
    expect(deviceLine(w.devices[0])).toEqual({ text: 'Reads 10 s of speech in 0.9 s · 12% busy · 8.0 GB free · Tailscale, 80 ms · goes through a relay, may be slower', tone: '' });
    expect(deviceLine(w.devices[1]).text).not.toContain('relay');
  });
  it('says where the last one ran', () => {
    const w = workOf(raw)!;
    expect(kindLine(w.kinds[0], 'this PC').text).toBe('Last one ran on Desk, in 0.6 s.');
    expect(kindLine({ ...w.kinds[0], last: { device: '', name: 'Lap', at: '', ms: 0, why: 'it isn’t answering' } }, 'this PC')).toEqual({ text: 'Last one ran on this PC: it isn’t answering.', tone: 'err' });
    expect(kindLine({ ...w.kinds[0], where: '' }, 'this PC').text).toBe('');
  });
  it('moves a device up and down, and not off the ends', () => {
    expect(moved(['a', 'b', 'c'], 'c', -1)).toEqual(['a', 'c', 'b']);
    expect(moved(['a', 'b', 'c'], 'a', -1)).toEqual(['a', 'b', 'c']);
    expect(moved(['a', 'b'], 'x', 1)).toEqual(['a', 'b']);
  });
});

const KINDS = ['dictation', 'meetings', 'prompts', 'jobs', 'phoneMeetings'];
const view = (o: Record<string, unknown> = {}) => workOf({ device: '', name: 'Z', auto: true, noClaude: false, here: offer,
  kinds: KINDS.map((id) => ({ id, where: '' })),
  devices: [{ id: 'a', name: 'Desk', kind: 'pc', known: true, can: KINDS, via: 'lan', rtt: 3, offer }, { id: 'l', name: 'Lap', kind: 'laptop', known: true, can: ['prompts', 'jobs'], via: 'tailscale', rtt: 40 },
    { id: 's', name: 'Attic', kind: 'server', known: true, can: [], why: 'off or away' }, { id: 'n', name: 'New', kind: 'laptop', known: false, can: [] }], ...o })!;

describe('the Processing device', () => {
  it('offers this computer, Auto and every paired computer, a laptop and a server too', () => {
    const os = optionsOf(view(), 'this PC');
    expect(os.map((o) => [o.id, o.label, o.off])).toEqual([['', 'This computer', false], [AUTO, 'Auto (fastest reachable)', false], ['a', 'Desk', false], ['l', 'Lap', false], ['s', 'Attic', true], ['n', 'New', true]]);
    expect(os[0].line).toMatch(/^Z · reads 10 s of speech in 0.9 s/);
    // nobody's choice so far reads the same, so agents' jobs keep leaving; chosen for them, or with no other computer, nothing to say
    const keeps = { kinds: KINDS.map((id) => ({ id, where: id === 'jobs' ? HERE : '' })) };
    expect(os[0].line).toContain('agent jobs still go to your strongest other computer');
    for (const o of [keeps, { devices: [] }]) expect(optionsOf(view(o), 'this PC')[0].line).not.toContain('agent jobs');
    expect(os[1].line).toContain('This PC when none does');
    expect(os[2].line).toMatch(/^PC · .*home network, 3 ms$/);
    expect(os[3].line).toMatch(/^Laptop · Tailscale, 40 ms\. No speech model on it: /);
    expect(os[4].line).toBe('Server · Off or away.');
    expect(os[5].line).toBe('Laptop · Asking what it can do…');
    expect(optionsOf(view({ auto: false }), 'this PC').some((o) => o.id === AUTO)).toBe(false); // an Orbit without Automatic
    expect(optionsOf(view({ devices: [] }), 'this PC').map((o) => o.id)).toEqual(['', AUTO]);
  });
  it('keeps the chosen one when it’s away, or isn’t paired any more', () => {
    expect(optionsOf(view({ device: 's' }), 'this PC').find((o) => o.id === 's')).toMatchObject({ off: false, tone: 'err' });
    expect(optionsOf(view({ device: 'gone' }), 'this PC').at(-1)).toMatchObject({ id: 'gone', off: false, tone: 'err', line: 'This PC does the work until you pick another.' });
  });
  it('says which kinds stay here when a device can’t do them all', () => {
    const w = view();
    expect(lacking(w, w.devices[0], 'this PC')).toBe('');
    expect(lacking(w, w.devices[1], 'this PC')).toBe('No speech model on it: dictation, meetings and phone meeting recordings stay on this PC.');
    expect(lacking(w, { ...w.devices[0], can: ['jobs', 'dictation', 'meetings', 'phoneMeetings'] }, 'this PC')).toBe('No Claude Code on it: Claude prompts stay on this PC.');
    expect(lacking(w, w.devices[2], 'this PC')).toBe(''); // it does nothing now, and says why
  });
  it('each kind follows it until it has a choice of its own', () => {
    const w = view({ device: 'a', kinds: [{ id: 'dictation', where: '' }, { id: 'meetings', where: 'here' }, { id: 'prompts', where: 'auto' }, { id: 'jobs', where: 'l' }] });
    expect(w.kinds.map((k) => k.effective)).toEqual(['a', '', AUTO, 'l']);
    expect(w.kinds.map((k) => whereText(w, k, 'this PC'))).toEqual(['On Desk', 'On this PC', 'Automatic: the best device each time', 'On Lap']);
    expect(workOf({ kinds: [{ id: 'dictation', where: '', effective: 'x' }] })!.kinds[0].effective).toBe('x'); // the agent's word counts
    expect(kindLine(w.kinds[0], 'this PC', w.kinds[0].effective).text).toBe('Nothing has run yet.');
  });
  it('an agent’s job with no choice anywhere goes to the strongest computer; only an own choice keeps it here', () => {
    const say = (where: string) => { const w = view({ kinds: [{ id: 'jobs', where }] }); return whereText(w, w.kinds[0], 'this PC'); };
    expect(say('')).toBe('The strongest paired computer with that command');
    expect(say('here')).toContain('on this PC, not on another computer');
  });
  it('Advanced says what differs while it’s closed', () => {
    expect(advancedLine(view())).toBe('Everything runs on the Processing device');
    expect(advancedLine(view({ noClaude: true, kinds: [{ id: 'dictation', where: 'here' }] }))).toBe('Chosen on its own: Dictation · Claude is kept out');
    expect(advancedLine(view({ kinds: [{ id: 'meetings', where: 'a' }, { id: 'prompts', where: 'a' }, { id: 'jobs', where: 'a' }] }))).toBe('Chosen on their own: Meetings, Claude prompts and agent jobs');
  });
});

describe('saving it', () => {
  afterEach(() => vi.unstubAllGlobals());
  const reply = (status: number, body: unknown) => vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status })));
  it('sends the device, or one kind’s choice, and reads the answer', async () => {
    reply(200, { device: 'a', kinds: [{ id: 'jobs', where: '', effective: 'a' }], devices: [], auto: true, noClaude: false });
    expect((await putWork({ device: 'a' }))!.device).toBe('a');
    await putWork({ where: { phoneMeetings: HERE } });
    const calls = (fetch as any).mock.calls.map(([url, i]: any) => [url, i.method, i.body]);
    expect(calls).toEqual([['/api/work/local', 'PUT', '{"device":"a"}'], ['/api/work/local', 'PUT', '{"where":{"phoneMeetings":"here"}}']]);
  });
  it('a refused choice fails with the agent’s reason', async () => {
    reply(400, { error: 'Desk: no speech model is on it' });
    await expect(putWork({ device: 'a' })).rejects.toThrow('Desk: no speech model is on it');
  });
});

describe('one place for it', () => {
  const read = (f: string) => readFileSync(new URL(`../src/components/${f}.svelte`, import.meta.url), 'utf8');
  it('Voice, Meetings and a PC’s page have no picker of their own', () => {
    for (const f of ['VoiceSettings', 'MeetingSettings', 'PcAccess']) expect(read(f), f).not.toMatch(/WorkSettings|WorkWhere|putWork|<ProcessingDevice/);
    expect(read('Settings').match(/<ProcessingDevice \{goal\} \/>/g)).toHaveLength(1);
    expect(read('PcAccess')).toContain("openSheet('settings', 'voice-work')");
  });
  it('is found by what people call it, on every computer', async () => {
    const { hereOf, placeOf, searchSettings, settingsItems } = await import('../src/lib/settings');
    for (const os of ['windows', 'darwin', 'linux']) {
      const h = { mac: os === 'darwin', Here: 'This PC', login: '', hello: '', os }, items = settingsItems(h);
      for (const q of ['processing device', 'heavy work', 'laptop', 'voice', 'dictation', 'meetings', 'claude', 'jobs', 'phone recordings', 'tailscale']) {
        expect(searchSettings(q, items).flatMap((x) => x.items.map((i) => i.anchor)), `${os}: ${q}`).toContain('voice-work');
      }
      expect(placeOf('voice-work', items, hereOf(h))).toEqual({ page: 'work', anchor: 'voice-work' });
    }
  });
  it('the per-kind choices are folded away, and a refusal shows on the page', () => {
    const s = read('ProcessingDevice');
    expect(s.indexOf('{#if adv}')).toBeGreaterThan(0);
    expect(s.indexOf('{#if adv}')).toBeLessThan(s.indexOf('{#each choicesOf('));
    expect(s).toMatch(/role="alert"><small class="grow err">\{err\.text\}/);
    expect(Object.keys(KIND_LABEL)).toEqual(KINDS);
  });
});

describe('with voice commands off', () => {
  it('the settings stay: dictation and meetings work without them', async () => {
    const { offAnchors, settingsItems } = await import('../src/lib/settings');
    const hidden = offAnchors(settingsItems({ mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', osName: 'Windows' }), new Set(['voice']));
    expect(hidden.has('voice-cmds')).toBe(true);
    expect(hidden.has('voice-work')).toBe(false);
    expect(hidden.has('voice-work-claude')).toBe(false);
  });
});
