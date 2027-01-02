// SPDX-License-Identifier: GPL-3.0-or-later
// The CRM's records while Notes is open (docs/NOTES.md 11), shared by its page and the record pages. A change shows at
// once and is saved with the hash that was read: one at a time per note, taken back when it fails. Nothing is loaded
// over a change that is still being saved; that load follows it.
import { untrack } from 'svelte';
import { ApiError } from '../lib/api';
import { choices, crm, findLinked, kindInfo, linkOf, linkTo, linker, number, prop, propName, recordsOf, text, day, type CrmRecord, type Kind } from '../lib/crm';
import { cellText, vault, vaultLive, type DB, type Entry, type Note } from '../lib/notes.svelte';
import { toast } from '../lib/ui.svelte';
import { provideLinks } from './links';

export type Value = string | number | null;
export type Tab = 'today' | 'deals' | 'people' | 'companies' | 'projects';

const withProps = (r: CrmRecord, props: Record<string, unknown>): CrmRecord => {
  const next = { ...r.props };
  for (const [k, v] of Object.entries(props)) { const key = propName(next, k) ?? k; if (v === null || v === undefined) delete next[key]; else next[key] = v; }
  return { ...r, props: next };
};

class CrmData {
  records = $state.raw<CrmRecord[]>([]);
  files = $state.raw<string[]>([]); // every note and file of the vault
  dbs = $state.raw<DB[]>([]);
  more = $state(false);
  err = $state('');
  loaded = $state(false);
  tab = $state<Tab>('today'); // what the page shows, also after a look at a record
  paths = $derived([...new Set([...this.files, ...this.records.map((r) => r.path)])]);
  resolve = $derived(linker(this.paths));
  byPath = $derived(new Map(this.records.map((r) => [r.path, r])));
  private pending = 0;
  private loading = 0;
  private missed = false;
  private seq = 0;
  private chains = new Map<string, Promise<unknown>>();

  use(entries: Entry[], dbs: DB[]) { this.files = entries.filter((e) => e.kind !== 'folder').map((e) => e.path); this.dbs = dbs; }

  async load() {
    if (this.pending) { this.missed = true; return; }
    const n = ++this.seq;
    this.loading++;
    try {
      const r = await crm.load();
      if (n === this.seq) { this.records = r.records; this.more = r.more; this.err = ''; }
    } catch (e) { if (n === this.seq) this.err = (e as Error).message; }
    finally { this.loading--; if (n === this.seq) this.loaded = true; }
  }
  // busy: a write; what was being loaded meanwhile is old, and is loaded again after it.
  private async busy<T>(fn: () => Promise<T>): Promise<T> {
    if (this.loading) this.missed = true;
    this.pending++; this.seq++;
    try { return await fn(); } catch (e) {
      if ([404, 409].includes((e as ApiError).status)) this.missed = true;
      throw e;
    } finally { this.pending--; if (!this.pending && this.missed) { this.missed = false; this.load(); } }
  }
  private patch(path: string, fn: (r: CrmRecord) => CrmRecord) { this.records = this.records.map((r) => (r.path === path ? fn(r) : r)); }
  private put(n: Note) { this.records = [...this.records.filter((r) => r.path !== n.path), ...recordsOf([n])]; }

  // save: changes properties of a record; throws when that fails. ifHash: the version the change was made from, when
  // that must not be the newest one read.
  save(path: string, props: Record<string, Value>, ifHash?: string): Promise<void> {
    const old = this.byPath.get(path), before = Object.fromEntries(Object.keys(props).map((k) => [k, old && prop(old, k)]));
    this.patch(path, (r) => withProps(r, props));
    const p = this.busy(async () => {
      await this.chains.get(path)?.catch(() => {});
      try {
        const n = await vault.props(path, props, ifHash ?? this.byPath.get(path)?.hash ?? old?.hash);
        this.patch(path, (r) => ({ ...r, hash: n.hash, mtime: n.mtime }));
      } catch (e) { this.patch(path, (r) => withProps(r, before)); throw e; }
    });
    this.chains.set(path, p);
    return p;
  }
  // saveForm: saves what a record's form changed since it opened on `was`. A value that changed elsewhere meanwhile
  // (and was loaded) is never written over unseen: then it throws a 409, as the agent would. → whether anything changed
  async saveForm(was: CrmRecord, values: Record<string, string>, start: Record<string, string>): Promise<boolean> {
    const changed = kindInfo(was.kind).fields.map((f) => f.name).filter((k) => (values[k] ?? '').trim() !== (start[k] ?? '').trim());
    const current = () => {
      const now = this.byPath.get(was.path);
      if (now && changed.some((k) => JSON.stringify(prop(now, k) ?? null) !== JSON.stringify(prop(was, k) ?? null))) throw new ApiError('It changed', { status: 409 });
      return now ?? was;
    };
    current(); // before a company or person is made for it
    const props = await this.propsOf(was.kind, values, start);
    if (!Object.keys(props).length) return false;
    await this.save(was.path, props, current().hash);
    return true;
  }
  // set: save, with a message when it fails. → saved
  async set(r: CrmRecord, props: Record<string, Value>): Promise<boolean> {
    try { await this.save(r.path, props); return true; } catch (e) { toast(whyNot(e, r.title), { error: true }); return false; }
  }
  create(kind: Kind, title: string, props: Record<string, Value>, body = ''): Promise<Note> {
    return this.busy(async () => { const n = await crm.create(kind, title, props, this.paths, body); this.put(n); return n; });
  }
  log(path: string, on: string, words: string): Promise<Note> {
    return this.busy(async () => { const n = await crm.log(path, on, words); this.put(n); return n; });
  }

  // type: makes an existing note a record: only its `type` is written. → null, or the other type it already has
  type(path: string, kind: Kind): Promise<string | null> {
    return this.busy(async () => {
      const n = await vault.note(path), has = cellText(prop(n, 'type')).trim();
      if (has) return has.toLowerCase() === kind ? null : has;
      this.put(await vault.props(path, { type: kind }, n.hash));
      return null;
    });
  }

  // valuesOf: a record's properties as a form shows them: links by the record's name, dates as the date field takes them.
  valuesOf(r: CrmRecord): Record<string, string> {
    const names = new Map(choices(this.records).map((c) => [c.record.path, c.label]));
    return Object.fromEntries(kindInfo(r.kind).fields.map((f) => {
      const v = prop(r, f.name), l = linkOf(v);
      if (f.link !== undefined && l) return [f.name, names.get(this.resolve(l.target, r.path) ?? '') ?? l.label];
      if (f.type === 'date') { const t = text(v).replace(' ', 'T'); return [f.name, !day(v) ? '' : /T\d\d:\d\d/.test(t) ? t.slice(0, 16) : t.slice(0, 10)]; }
      return [f.name, typeof v === 'number' ? String(v) : text(v)];
    }));
  }
  // propsOf: what a form changed, as properties: names become links, and a company or person that isn't there yet is
  // made first. Nothing is made when a field is wrong: then it throws.
  async propsOf(kind: Kind, values: Record<string, string>, start: Record<string, string> = {}): Promise<Record<string, Value>> {
    const out: Record<string, Value> = {}, make: { name: string; kind: Kind; title: string }[] = [];
    for (const f of kindInfo(kind).fields) {
      const v = (values[f.name] ?? '').trim();
      if (v === (start[f.name] ?? '').trim()) continue;
      out[f.name] = v || null;
      if (!v) continue;
      if (f.type === 'number') { const n = number(v); if (n === null) throw new ApiError(`${f.label}: a plain number, such as 1200`); out[f.name] = n; } else if (f.link !== undefined) {
        const r = findLinked(this.records, f.link, v);
        if (r) out[f.name] = linkTo(r.path, this.paths);
        else if (f.link === 'company' || f.link === 'person') make.push({ name: f.name, kind: f.link, title: v });
        else throw new ApiError(`${f.label}: pick one from the list`);
      }
    }
    for (const m of make) out[m.name] = linkTo((await this.create(m.kind, m.title, {})).path, this.paths);
    return out;
  }
}
export const data = new CrmData();

export const addType = (path: string, kind: Kind) => data.type(path, kind);

// whyNot: what to say when a change of a record wasn't saved.
export const whyNot = (e: unknown, title: string) => ((e as ApiError).status === 409
  ? `“${title}” changed somewhere else. The newest version is loaded, nothing was overwritten.` : `Couldn’t save “${title}”: ${(e as Error).message}`);

// useCrm: for a CRM page: loads the records now and on every change in the vault, and opens links as records.
export function useCrm(onopen: (p: string) => void) {
  let seen = -1;
  $effect(() => { const t = vaultLive.tick; if (t !== seen) { seen = t; untrack(() => { data.load(); }); } });
  const at = (target: string, from: string) => data.resolve(target, from);
  provideLinks({
    name: (t, from) => data.byPath.get(at(t, from) ?? '')?.title,
    open: (t, from) => { const p = at(t, from); if (p) onopen(data.byPath.has(p) ? `crm:${p}` : p); else toast(`There is no note called ${t}`); },
  });
}
