// SPDX-License-Identifier: GPL-3.0-or-later
// The CRM's rules (docs/NOTES.md 11): every case of lib/shared/crm-cases.json, which Android's Crm.kt runs too, and
// what only the dashboard has: names typed in forms, saving, the notes of a record.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { choices, contactLog, crm, findRecord, followUps, freePath, isSetUp, linkOf, linkTo, linked, linker, linksIn, logContact, movedDue, newRecord, notesOf, optionsOf, pipeline, recordsOf, setProp, stale, totalText,
  type CrmRecord, type Kind, type OtherNote } from '../src/lib/crm';
import { data } from '../src/notes/crmdata.svelte';

interface Cases {
  today: string; stages: string[]; notes: { path: string; title: string; content: string; props: Record<string, unknown> }[]; records: { path: string; kind: Kind; title: string }[];
  resolve: { target: string; from: string; path: string | null }[]; linkTo: { path: string; link: string }[]; followUps: Record<string, string[]>;
  pipeline: { columns: { stage: string; count: number; value: number; noValue: number }[]; open: { count: number; value: number; noValue: number } };
  stale: string[]; linked: ({ path: string } & Record<'people' | 'companies' | 'deals' | 'projects' | 'followUps', string[]>)[];
  setProp: { name: string; in: string; key: string; value: string | number | null; out: string }[]; newRecord: { kind: Kind; props: Record<string, string | number>; body: string; out: string }[];
  logContact: { name: string; in: string; day: string; text: string; out: string }[]; contactLog: { name: string; in: string; entries: { date: string; text: string }[] }[];
  create: { name: string; kind: Kind; title: string; taken: string[]; path: string | null; keep: string }[];
  findRecords: { path: string; kind: Kind; title: string }[]; find: { typed: string; path: string | null }[];
}
const C = JSON.parse(readFileSync(new URL('../src/lib/shared/crm-cases.json', import.meta.url), 'utf8')) as Cases;
const paths = C.notes.map((n) => n.path), resolve = linker(paths);
const records = recordsOf([...C.notes].reverse()); // whatever order the notes come in
const at = (l: CrmRecord[]) => l.map((r) => r.path);

describe('crm: shared cases', () => {
  it('has cases of every kind', () => {
    for (const k of ['notes', 'records', 'resolve', 'linkTo', 'stale', 'linked', 'setProp', 'newRecord', 'logContact', 'contactLog'] as const) expect(C[k].length, k).toBeGreaterThan(0);
  });
  it('finds the records', () => expect(records.map(({ path, kind, title }) => ({ path, kind, title }))).toEqual(C.records));
  it.each(C.resolve)('resolves "$target" from $from', (c) => expect(resolve(c.target, c.from)).toBe(c.path));
  it.each(C.linkTo)('links to $path', (c) => { expect(linkTo(c.path, paths)).toBe(c.link); expect(resolve(linkOf(c.link)!.target, 'Notes/Plain.md')).toBe(c.path); });
  it('groups the follow-ups', () => expect(Object.fromEntries(Object.entries(followUps(records, C.today)).map(([k, l]) => [k, at(l)]))).toEqual(C.followUps));
  it('adds up the pipeline', () => {
    const p = pipeline(records, C.stages);
    expect(p.columns.map(({ stage, count, value, noValue }) => ({ stage, count, value, noValue }))).toEqual(C.pipeline.columns);
    expect(p.open).toEqual(C.pipeline.open);
  });
  it('lists the people not contacted lately', () => expect(at(stale(records, C.today))).toEqual(C.stale));
  it.each(C.linked)('links $path', ({ path, ...want }) => {
    const l = linked(records.find((r) => r.path === path)!, records, resolve);
    expect(Object.fromEntries(Object.entries(l).map(([k, x]) => [k, at(x)]))).toEqual(want);
  });
  it.each(C.setProp)('sets a property: $name', (c) => expect(setProp(c.in, c.key, c.value)).toBe(c.out));
  it.each(C.newRecord)('writes a new $kind', (c) => expect(newRecord(c.kind, c.props, c.body)).toBe(c.out));
  it.each(C.logContact)('logs a contact: $name', (c) => expect(logContact(c.in, c.day, c.text)).toBe(c.out));
  it.each(C.contactLog)('reads the log: $name', (c) => expect(contactLog(c.in)).toEqual(c.entries));
  it.each(C.create)('names a new record: $name', (c) => expect(freePath(c.kind, c.title, c.taken)).toEqual(c.path && { path: c.path, keep: c.keep }));
  const found = C.findRecords.map((r) => rec(r.path, { type: r.kind }, r.title));
  it.each(C.find)('finds "$typed"', (c) => expect(findRecord(found, 'company', c.typed)?.path ?? null).toBe(c.path));
});

const rec = (path: string, props: Record<string, unknown>, title = path.split('/').pop()!.replace(/\.md$/, '')) => recordsOf([{ path, title, props, mtime: 0, hash: 'h' }])[0];

describe('crm: the page', () => {
  it('sorts a column by close date, deals without one last', () => {
    const d = [rec('b.md', { type: 'deal', stage: 'lead' }), rec('c.md', { type: 'deal', stage: 'lead', close: '2027-03-01' }), rec('a.md', { type: 'deal', stage: 'lead', close: '2027-02-01' })];
    expect(at(pipeline(d, ['lead']).columns[0].records)).toEqual(['a.md', 'c.md', 'b.md']);
    expect(totalText({ count: 1, value: 0, noValue: 0 })).toBe('1 deal, 0');
    expect(totalText({ count: 2, value: 12.5, noValue: 1 })).toMatch(/^2 deals, 12.5 · 1 without a value$/);
  });
  it('sums without the rounding errors of decimals', () => {
    const d = [0.1, 0.2, 1.005].map((value, i) => rec(`${i}.md`, { type: 'deal', stage: 'lead', value }));
    expect(pipeline(d, ['lead']).open.value).toBe(1.31);
  });
  it('moves a follow-up and keeps its time', () => {
    expect(movedDue('2027-01-04T18:00', '2027-01-05')).toBe('2027-01-05T18:00');
    expect(movedDue('2027-01-04', '2027-01-05')).toBe('2027-01-05');
    expect(movedDue('soon', '2027-01-05')).toBe('2027-01-05');
    expect(movedDue(undefined, '2027-01-05')).toBe('2027-01-05');
  });
  it('is set up once one of its bases is there', () => {
    expect(isSetUp(['CRM/People/Ada.md', 'Tasks.base'])).toBe(false);
    expect(isSetUp(['crm/deals/deals.base'])).toBe(true);
  });
  it('takes stages from the database, else the usual ones', () => {
    expect(optionsOf([], 'deal', 'stage')).toEqual(['lead', 'talking', 'proposal', 'won', 'lost']);
    expect(optionsOf([{ path: 'crm/Deals', fields: [{ name: 'Stage', type: 'select', options: ['new', 'won'] }] }], 'deal', 'stage')).toEqual(['new', 'won']);
    expect(optionsOf([{ path: 'CRM/Deals', fields: [{ name: 'stage', type: 'select', options: [] }] }], 'deal', 'stage')).toHaveLength(5);
  });
  it('shows a conflict copy under its own name', () => {
    expect(rec('CRM/People/Ada (conflict 2027-01-02 Laptop).md', { type: 'person' }, 'Ada').title).toBe('Ada (conflict 2027-01-02 Laptop)');
  });
  it('finds the record a typed name means', () => {
    const l = [rec('CRM/Companies/Acme.md', { type: 'company' }), rec('Old/Acme.md', { type: 'company' }), rec('x/file.md', { type: 'company' }, 'Cal.com'), rec('CRM/People/Zed.md', { type: 'person' })];
    expect(choices(l).map((c) => c.label)).toEqual(['Acme · CRM/Companies/Acme.md', 'Acme · Old/Acme.md', 'Cal.com', 'Zed']);
    expect(findRecord(l, 'company', 'Acme · Old/Acme.md')?.path).toBe('Old/Acme.md');
    expect(findRecord(l, 'company', ' cal.COM ')?.path).toBe('x/file.md');
    expect(findRecord(l, 'company', 'FILE')?.path).toBe('x/file.md');
    expect(findRecord(l, 'company', 'Zed')).toBeUndefined();
    expect(findRecord(l, '', 'Zed')?.path).toBe('CRM/People/Zed.md');
    expect(findRecord(l, '', ' ')).toBeUndefined();
  });
  it('reads links with their label', () => {
    expect(linkOf('[[CRM/Companies/Acme]]')).toEqual({ target: 'CRM/Companies/Acme', label: 'Acme' });
    expect(linkOf(' [[Acme|the shop]] ')).toEqual({ target: 'Acme', label: 'the shop' });
    expect(linkOf('[[Acme.md#Billing]]')).toEqual({ target: 'Acme.md', label: 'Acme' });
    for (const s of ['see [[Acme]]', '[[Acme]] [[B]]', '[[#here]]', '[[]]', 'Acme', 3, null]) expect(linkOf(s)).toBeNull();
    expect(linksIn(['[[A]]', 'b', '[[C]]']).map((l) => l.target)).toEqual(['A', 'C']);
  });
});

describe('crm: notes of a record', () => {
  const sam = rec('CRM/People/Sam Lee.md', { type: 'person', aliases: ['Sammy', 'S. Lee'] });
  const note = (path: string, props: Record<string, unknown>, links: string[] = [], mtime = 0): OtherNote => ({ path, title: path.replace(/\.md$/, ''), props, links, mtime });
  const of = (...n: OtherNote[]) => notesOf(sam, n, linker([sam.path, ...n.map((x) => x.path)])).map((n) => n.path);
  it.each([
    ['the full name', ['Ann', 'Sam Lee'], true], ['an alias', ['sammy'], true], ['another case', ['SAM LEE '], true], ['a part of the name', ['Sam'], false], ['a longer name', ['Sam Leeds'], false],
    ['a link', ['[[Sam Lee|Sam]]'], true], ['a link elsewhere', ['[[Ann]]'], false], ['one text', 'Sam Lee', true], ['nothing', undefined, false], ['a number', 3, false],
  ])('with: %s', (_, w, yes) => expect(of(note('m.md', w === undefined ? {} : { with: w }))).toEqual(yes ? ['m.md'] : []));
  it('takes one alias as text, and the title beside the file name', () => {
    const r = rec('x/file.md', { type: 'company', Aliases: 'The Shop' }, 'Acme');
    for (const w of ['the shop', 'acme', 'File']) expect(notesOf(r, [note('m.md', { With: w })], () => null)).toHaveLength(1);
  });
  it('takes notes that link here, and leaves records out', () => {
    expect(of(note('a.md', {}, ['Sam Lee']), note('b.md', {}, ['Ann']), note('c.md', { type: 'deal', with: 'Sam Lee' }, ['Sam Lee']), note('d.md', { type: 'meeting' }, ['CRM/People/Sam Lee']))).toEqual(['a.md', 'd.md']);
  });
  it('puts the newest first, those without a date after them', () => {
    const w = { with: 'Sam Lee' };
    expect(of(note('old.md', { ...w, date: '2026-01-01' }, [], 9), note('u1.md', w, [], 1), note('new.md', { ...w, date: '2026-12-01T10:00' }), note('u2.md', { ...w, date: 'soon' }, [], 2), note('b.md', { ...w, date: '2026-01-01' })))
      .toEqual(['new.md', 'b.md', 'old.md', 'u2.md', 'u1.md']);
  });
});

describe('crm: saving', () => {
  afterEach(() => vi.unstubAllGlobals());
  // server: answers each call in turn; → the calls made
  function server(...answers: [number, unknown][]) {
    const calls: { url: string; method: string; body: any }[] = [];
    vi.stubGlobal('fetch', async (url: string, o: RequestInit) => {
      calls.push({ url: decodeURIComponent(url), method: o.method!, body: o.body ? JSON.parse(String(o.body)) : undefined });
      const [status, json] = answers.shift()!;
      return new Response(JSON.stringify(json), { status });
    });
    return calls;
  }
  it('asks for every record in one query', async () => {
    const calls = server([200, { rows: [{ path: 'a.md', title: 'a', props: { type: 'Person' }, mtime: 1, hash: 'h' }, { path: '_t.md', title: '_t', props: { type: 'person' }, mtime: 1, hash: 'h' }], total: 3 }]);
    expect(await crm.load()).toEqual({ records: [{ path: 'a.md', title: 'a', kind: 'person', props: { type: 'Person' }, mtime: 1, hash: 'h' }], more: true });
    expect(calls[0].body.base.filters.or).toEqual(['type == "person"', 'type == "company"', 'type == "deal"', 'type == "project"', 'type == "follow-up"']);
    expect(calls[0].body.limit).toBe(5000);
  });
  it('says so when the agent is too old', async () => {
    server([404, { error: 'not found' }], [404, {}], [500, { error: 'disk full' }]);
    await expect(crm.load()).rejects.toThrow('Update Orbithread on this PC to use the CRM.');
    await expect(crm.setup()).rejects.toThrow('Update Orbithread on this PC to use the CRM.');
    await expect(crm.setup()).rejects.toThrow('disk full');
  });
  it('never makes a record over a note: the next free name', async () => {
    const calls = server([409, {}], [200, { path: 'x' }]);
    await crm.create('person', '_Ada: Brook', { phone: '+15550100' }, ['crm/people/ada brook.md'], ' Hi ');
    expect(calls.map((c) => [c.url, c.body.ifHash])).toEqual([['/api/vault/note?path=CRM/People/Ada Brook 2.md', 'new'], ['/api/vault/note?path=CRM/People/Ada Brook 3.md', 'new']]);
    expect(calls[1].body.content).toBe('---\ntype: person\nphone: "+15550100"\n---\n\nHi\n');
    await expect(crm.create('person', ' :: ', {}, [])).rejects.toThrow('Give it a name');
  });
  it('adds a contact to the newest text once more, then gives up', async () => {
    const calls = server([200, { content: 'A\n', hash: '1' }], [409, {}], [200, { content: 'B\n', hash: '2' }], [200, {}]);
    await crm.log('a.md', '2027-01-04', 'Called.');
    expect(calls[3].body).toEqual({ ifHash: '2', content: '---\nlast_contact: 2027-01-04\n---\nB\n\n## Contact log\n\n- 2027-01-04 Called.\n' });
    const again = server([200, { content: '', hash: '1' }], [409, {}], [200, { content: '', hash: '2' }], [409, { error: 'it changed' }]);
    await expect(crm.log('a.md', '2027-01-04', 'x')).rejects.toMatchObject({ status: 409 });
    expect(again).toHaveLength(4);
  });
});

describe('crm: records made from the page', () => {
  afterEach(() => { vi.unstubAllGlobals(); data.records = []; data.files = []; });
  // disk: an agent that keeps the notes written to it; → them, and the property changes it was sent
  function disk() {
    const notes = new Map<string, string>(), patches: any[] = [];
    vi.stubGlobal('fetch', async (url: string, o: RequestInit) => {
      const path = new URL(url, 'http://x').searchParams.get('path')!, body = o.body ? JSON.parse(String(o.body)) : undefined;
      if (o.method === 'PATCH') { patches.push(body); return new Response(JSON.stringify({ hash: 'h3', mtime: 2 })); }
      notes.set(path, body.content);
      const props = Object.fromEntries([...body.content.matchAll(/^(\w+): "?(.*?)"?$/gm)].map((m) => [m[1], m[2]]));
      return new Response(JSON.stringify({ path, title: props.title ?? path.split('/').pop()!.replace(/\.md$/, ''), props, mtime: 1, hash: 'h' }));
    });
    return { notes, patches };
  }
  it('keeps a company its people when a deal is named after it', async () => {
    disk();
    data.records = [rec('CRM/Companies/Acme.md', { type: 'company' }), rec('CRM/People/Ada.md', { type: 'person', company: '[[Acme]]' })];
    const deal = await data.create('deal', 'Acme', await data.propsOf('deal', { company: 'Acme' }));
    expect(deal.path).toBe('CRM/Deals/Acme 2.md');
    const l = linked(data.byPath.get('CRM/Companies/Acme.md')!, data.records, data.resolve);
    expect([at(l.people), at(l.deals)]).toEqual([['CRM/People/Ada.md'], ['CRM/Deals/Acme 2.md']]);
    expect(findRecord(data.records, 'deal', 'Acme')?.path).toBe(deal.path);
  });
  it.each(['Acme Inc.', 'AC/DC Ltd'])('makes the company "%s" once', async (name) => {
    const d = disk();
    const first = await data.propsOf('person', { company: name }), again = await data.propsOf('person', { company: name });
    expect(again).toEqual(first);
    expect(d.notes.size).toBe(1);
  });
  it('never takes another follow-up for About', async () => {
    disk();
    data.records = [rec('CRM/Follow-ups/Ada.md', { type: 'follow-up' }), rec('CRM/People/Ada.md', { type: 'person' })];
    expect(await data.propsOf('follow-up', { about: 'Ada' })).toEqual({ about: '[[CRM/People/Ada|Ada]]' });
  });
  it('finds a numbered company by the name it was typed with', async () => {
    const d = disk();
    data.records = [rec('CRM/Deals/Acme.md', { type: 'deal' })];
    const first = await data.propsOf('person', { company: 'Acme' }), again = await data.propsOf('person', { company: 'Acme' });
    expect(again).toEqual(first);
    expect([...d.notes]).toEqual([['CRM/Companies/Acme 2.md', '---\ntype: company\ntitle: Acme\n---\n']]);
  });
  it('never saves a form over a newer value that was loaded while it was open', async () => {
    const d = disk();
    const old = rec('CRM/People/Ada.md', { type: 'person', phone: '111 1' });
    data.records = [old];
    const start = data.valuesOf(old), typed = { ...start, phone: '333 3' };
    data.records = [{ ...old, props: { type: 'person', phone: '222 2' }, hash: 'h2' }]; // what load() does on a vault event
    await expect(data.saveForm(old, typed, start)).rejects.toMatchObject({ status: 409 });
    await expect(data.saveForm(old, { ...start, company: 'New Co', phone: '333 3' }, start)).rejects.toMatchObject({ status: 409 });
    expect([d.patches.length, d.notes.size]).toEqual([0, 0]);
    // seen now: saved with the hash of what was shown; a change of another field alone does not stop it
    expect(await data.saveForm(data.records[0], typed, data.valuesOf(data.records[0]))).toBe(true);
    expect(await data.saveForm(old, { ...start, role: 'Buyer' }, start)).toBe(true);
    expect(d.patches).toEqual([{ ifHash: 'h2', props: { phone: '333 3' } }, { ifHash: 'h3', props: { role: 'Buyer' } }]);
  });
});
