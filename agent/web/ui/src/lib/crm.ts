// SPDX-License-Identifier: GPL-3.0-or-later
// Orbit Notes: the CRM (docs/NOTES.md 11). A record is any note whose front matter says `type: person`, company, deal,
// project or follow-up, wherever it lies. This file has the rules the dashboard shares with Android (Crm.kt; both run
// lib/shared/crm-cases.json): links, follow-ups, pipeline, people not contacted lately, linked records, and the edits of
// a note's text. They are pure, `today` always comes in as YYYY-MM-DD. Only `crm` at the end talks to the agent.
import { ApiError, post } from './api';
import { addDays, bases } from './bases';
import { baseName, cleanName, freeName, parentOf, stem, vault, type DB, type Note } from './notes.svelte';

export type Kind = 'person' | 'company' | 'deal' | 'project' | 'follow-up';
export interface CrmRecord { path: string; title: string; kind: Kind; props: Record<string, unknown>; mtime: number; hash: string }
type Row = Pick<CrmRecord, 'path' | 'title' | 'props'> & Partial<Pick<CrmRecord, 'mtime' | 'hash'>>;
export type Resolve = (target: string, from: string) => string | null;

// A property of a kind. link: it holds a link to a record of that kind ('' = of any kind).
export interface CrmField { name: string; label: string; type: 'text' | 'phone' | 'email' | 'url' | 'date' | 'number' | 'select'; link?: Kind | ''; options?: string[]; default?: string }
export interface KindInfo { id: Kind; folder: string; label: string; many: string; icon: string; fields: CrmField[] }

const company: CrmField = { name: 'company', label: 'Company', type: 'text', link: 'company' };
const person: CrmField = { name: 'person', label: 'Person', type: 'text', link: 'person' };
const phone: CrmField = { name: 'phone', label: 'Phone', type: 'phone' }, email: CrmField = { name: 'email', label: 'Email', type: 'email' };
const last: CrmField = { name: 'last_contact', label: 'Last contact', type: 'date' };
export const KINDS: KindInfo[] = [
  { id: 'person', folder: 'CRM/People', label: 'Person', many: 'People', icon: 'users', fields: [company, { name: 'role', label: 'Role', type: 'text' }, phone, email, last] },
  { id: 'company', folder: 'CRM/Companies', label: 'Company', many: 'Companies', icon: 'briefcase', fields: [{ name: 'website', label: 'Website', type: 'url' }, phone, email, last] },
  { id: 'deal', folder: 'CRM/Deals', label: 'Deal', many: 'Deals', icon: 'dashboard', fields: [company, person,
    { name: 'stage', label: 'Stage', type: 'select', options: ['lead', 'talking', 'proposal', 'won', 'lost'], default: 'lead' },
    { name: 'value', label: 'Value', type: 'number' }, { name: 'close', label: 'Expected close', type: 'date' }, last] },
  { id: 'project', folder: 'CRM/Projects', label: 'Project', many: 'Projects', icon: 'list_checks', fields: [company, person, { name: 'deal', label: 'Deal', type: 'text', link: 'deal' },
    { name: 'status', label: 'Status', type: 'select', options: ['planned', 'active', 'paused', 'done'], default: 'planned' }, { name: 'due', label: 'Due', type: 'date' }] },
  { id: 'follow-up', folder: 'CRM/Follow-ups', label: 'Follow-up', many: 'Follow-ups', icon: 'clock', fields: [{ name: 'about', label: 'About', type: 'text', link: '' },
    { name: 'due', label: 'Due', type: 'date' }, { name: 'status', label: 'Status', type: 'select', options: ['open', 'done'], default: 'open' }] },
];
export const kindInfo = (k: Kind): KindInfo => KINDS.find((x) => x.id === k)!;
export const STALE_DAYS = 30;
export const LOGGED: Kind[] = ['person', 'company', 'deal']; // the kinds with a contact log
// The bases setup adds: one of them in the vault = the CRM is set up.
export const BASE_PATHS = KINDS.map((k) => `${k.folder}/${baseName(k.folder)}.base`);
export const isSetUp = (paths: Iterable<string>) => { const want = new Set(BASE_PATHS.map((p) => p.toLowerCase())); for (const p of paths) if (want.has(p.toLowerCase())) return true; return false; };

// ---- values ------------------------------------------------------------------------------------------------------

const order = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const fold = (a: string, b: string) => order(a.toLowerCase(), b.toLowerCase());
const byTitle = (a: Row, b: Row) => fold(a.title, b.title) || order(a.path, b.path);

// propName: the name a note has a property under (exact first, then in any case); undefined when it has none.
export function propName(props: Record<string, unknown>, name: string): string | undefined {
  if (name in props) return name;
  const n = name.toLowerCase();
  return Object.keys(props).find((k) => k.toLowerCase() === n);
}
export function prop(r: { props: Record<string, unknown> }, name: string): unknown { const k = propName(r.props, name); return k === undefined ? undefined : r.props[k]; }

export function text(v: unknown): string { return typeof v === 'string' ? v.trim() : typeof v === 'number' && Number.isInteger(v) ? String(v) : ''; }

// isDay: a real date YYYY-MM-DD.
export function isDay(s: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return false;
  const t = Date.parse(`${s}T00:00:00Z`);
  return !Number.isNaN(t) && new Date(t).toISOString().slice(0, 10) === s;
}
// day: the day of a date value ("2027-01-05", "2027-01-05T09:30"); '' when it is none.
export function day(v: unknown): string {
  const s = text(v), d = s.slice(0, 10), next = s[10];
  return isDay(d) && (next === undefined || next === 'T' || next === ' ') ? d : '';
}
export function number(v: unknown): number | null {
  if (typeof v === 'number') return Number.isFinite(v) ? v : null;
  return typeof v === 'string' && /^[+-]?\d+(\.\d+)?$/.test(v.trim()) ? Number(v) : null;
}
const round = (n: number) => Math.round((n + Number.EPSILON) * 100) / 100 || 0;
export const fmtValue = (n: number) => n.toLocaleString(undefined, { maximumFractionDigits: 2 });

// ---- records and links -------------------------------------------------------------------------------------------

const kindOf = (v: unknown): Kind | null => KINDS.find((k) => k.id === text(v).toLowerCase())?.id ?? null;
// recordKind: the kind of record a note is, or null.
export const recordKind = (n: { path: string; props: Record<string, unknown> }): Kind | null => (baseName(n.path).startsWith('_') ? null : kindOf(prop(n, 'type')));
// A sync conflict's copy shows under its own file name, so it can be told from the record it is a copy of.
const shownTitle = (r: Row) => (/ \(conflict [^()]*\)\.md$/i.test(r.path) ? stem(baseName(r.path)) : r.title);

// recordsOf: the records among notes, by path.
export function recordsOf(rows: Row[]): CrmRecord[] {
  const out: CrmRecord[] = [];
  for (const r of rows) { const kind = recordKind(r); if (kind) out.push({ path: r.path, title: shownTitle(r), kind, props: r.props, mtime: r.mtime ?? 0, hash: r.hash ?? '' }); }
  return out.sort((a, b) => order(a.path, b.path));
}

export interface WikiLink { target: string; label: string }
// linkOf: a value that is one wikilink and nothing else; label: what it says (its own label, else the target's name).
export function linkOf(v: unknown): WikiLink | null {
  const m = typeof v === 'string' ? /^\[\[([^[\]|#\n]*)(?:#[^[\]|\n]*)?(?:\|([^[\]\n]*))?\]\]$/.exec(v.trim()) : null;
  const target = m?.[1].trim();
  if (!m || !target) return null;
  return { target, label: m[2]?.trim() || target.replace(/\\/g, '/').replace(/\/+$/, '').split('/').pop()!.replace(/\.md$/i, '') };
}
const items = (v: unknown): unknown[] => (Array.isArray(v) ? v : v === null || v === undefined ? [] : [v]);
// linksIn: the links a property holds (a list: each item).
export const linksIn = (v: unknown): WikiLink[] => items(v).map(linkOf).filter((l) => l !== null);

// inVault: dir + target without . and .. steps; '' when that leaves the vault.
function inVault(dir: string, target: string): string {
  const out: string[] = [];
  for (const s of `${dir}/${target}`.split('/')) {
    if (s === '..') { if (!out.length) return ''; out.pop(); } else if (s && s !== '.') out.push(s);
  }
  return out.join('/');
}

// linker: finds the file a link's target means, as the agent does (vault.go resolve): next to the linking note, from the
// vault's root, then the shortest path that ends in it; each as written first, then with .md. Any case.
export function linker(paths: Iterable<string>): Resolve {
  const lower = new Map<string, string>(), named = new Map<string, string[]>();
  for (const p of paths) {
    const l = p.toLowerCase(), b = baseName(l);
    lower.set(l, p);
    const same = named.get(b);
    if (same) same.push(p); else named.set(b, [p]);
  }
  return (target, from) => {
    let t = target.replace(/\\/g, '/').trim();
    const near = /^\.\.?(\/|$)/.test(t);
    t = t.replace(/^\/+|\/+$/g, '');
    if (!t) return null;
    const tries = [t, `${t}.md`];
    for (const c of tries) {
      const p = lower.get(inVault(parentOf(from), c).toLowerCase()) ?? (near ? undefined : lower.get(c.toLowerCase()));
      if (p) return p;
    }
    if (near) return null;
    for (const c of tries) {
      const end = `/${c.toLowerCase()}`;
      const best = (named.get(baseName(c.toLowerCase())) || []).filter((p) => `/${p.toLowerCase()}`.endsWith(end)).sort((a, b) => a.length - b.length || order(a, b))[0];
      if (best) return best;
    }
    return null;
  };
}

// linkTo: the link to write for a note: its name, or its path when another note has the same name.
export function linkTo(path: string, paths: Iterable<string>): string {
  const b = baseName(path).toLowerCase(), name = baseName(path).replace(/\.md$/i, '');
  for (const p of paths) if (p !== path && baseName(p).toLowerCase() === b) return `[[${path.replace(/\.md$/i, '')}|${name}]]`;
  return `[[${name}]]`;
}

// fileName: a record's file name (without .md) for what was typed; "_x" would be no record.
const fileName = (typed: string) => cleanName(typed).replace(/^[_\s.]+/, '');

// freePath: the file of a new record: in its kind's folder, under a name no file of the whole vault has (" 2", " 3"…
// else), so the links to older notes keep their target. keep: the title to write into it, when the name got its number
// because of a note elsewhere (a deal named like its company), so that typing the name still finds it. null: no usable name.
export function freePath(kind: Kind, title: string, paths: Iterable<string>): { path: string; keep: string } | null {
  const name = fileName(title), folder = kindInfo(kind).folder, all = [...paths];
  if (!name) return null;
  const file = freeName('', `${name}.md`, all.map(baseName)), here = `${folder}/${name}.md`.toLowerCase();
  return { path: `${folder}/${file}`, keep: file === `${name}.md` || all.some((p) => p.toLowerCase() === here) ? '' : title.trim() };
}

// findRecord: the record of a kind ('' = any) that typed text names: its title or file name, any case; else the one
// whose name is the typed one as a file is named ("Acme Inc." is "Acme Inc.md").
export function findRecord(records: CrmRecord[], kind: Kind | '', typed: string): CrmRecord | undefined {
  const t = typed.trim().toLowerCase(), of = records.filter((r) => !kind || r.kind === kind);
  if (!t) return undefined;
  const clean = fileName(typed).toLowerCase(), named = (s: string) => !!clean && fileName(s).toLowerCase() === clean;
  return choices(of).find((c) => c.label.toLowerCase() === t)?.record ?? of.find((r) => r.title.toLowerCase() === t) ?? of.find((r) => stem(baseName(r.path)).toLowerCase() === t)
    ?? of.find((r) => named(r.title)) ?? of.find((r) => named(stem(baseName(r.path))));
}
// findLinked: findRecord for a link field; one that takes any record (About) never means another follow-up.
export const findLinked = (records: CrmRecord[], kind: Kind | '', typed: string): CrmRecord | undefined =>
  findRecord(kind ? records : records.filter((r) => r.kind !== 'follow-up'), kind, typed);
// choices: records to pick from by their title; titles used twice get their path.
export function choices(records: CrmRecord[]): { label: string; record: CrmRecord }[] {
  const n = new Map<string, number>();
  for (const r of records) n.set(r.title.toLowerCase(), (n.get(r.title.toLowerCase()) || 0) + 1);
  return [...records].sort(byTitle).map((record) => ({ record, label: n.get(record.title.toLowerCase())! > 1 ? `${record.title} · ${record.path}` : record.title }));
}

// ---- what the page shows -----------------------------------------------------------------------------------------

export const isDone = (r: CrmRecord) => text(prop(r, 'status')).toLowerCase() === 'done';
const dueKey = (r: CrmRecord) => text(prop(r, 'due')).replace(' ', 'T');
const byDue = (a: CrmRecord, b: CrmRecord) => order(dueKey(a), dueKey(b)) || byTitle(a, b);

export interface FollowUps { overdue: CrmRecord[]; today: CrmRecord[]; week: CrmRecord[]; later: CrmRecord[]; undated: CrmRecord[] }
// followUps: the open follow-ups by when they are due. A time never makes one of today overdue.
export function followUps(records: CrmRecord[], today: string): FollowUps {
  const out: FollowUps = { overdue: [], today: [], week: [], later: [], undated: [] }, week = addDays(today, 7);
  for (const r of records) {
    if (r.kind !== 'follow-up' || isDone(r)) continue;
    const d = day(prop(r, 'due'));
    out[!d ? 'undated' : d < today ? 'overdue' : d === today ? 'today' : d <= week ? 'week' : 'later'].push(r);
  }
  for (const l of Object.values(out)) l.sort(byDue);
  return out;
}
// movedDue: a follow-up's due date on another day, its time kept.
export const movedDue = (v: unknown, to: string) => (day(v) ? to + text(v).slice(10) : to);

export interface Totals { count: number; value: number; noValue: number }
export interface StageColumn extends Totals { stage: string; records: CrmRecord[] }
const totals = (l: CrmRecord[]): Totals => {
  const v = l.map((r) => number(prop(r, 'value')));
  return { count: l.length, value: round(v.reduce<number>((a, x) => a + (x ?? 0), 0)), noValue: v.filter((x) => x === null).length };
};
export const isClosed = (stage: string) => /^(won|lost)$/i.test(stage);
// pipeline: the deals by stage: the stages given, other stages in use, then the deals without one.
export function pipeline(records: CrmRecord[], stages: string[]): { columns: StageColumn[]; open: Totals } {
  const by = new Map<string, CrmRecord[]>(stages.map((s) => [s, []]));
  for (const r of records) {
    if (r.kind !== 'deal') continue;
    const t = text(prop(r, 'stage')), k = stages.find((s) => s.toLowerCase() === t.toLowerCase()) ?? t;
    const l = by.get(k);
    if (l) l.push(r); else by.set(k, [r]);
  }
  const more = [...by.keys()].filter((k) => k && !stages.includes(k)).sort((a, b) => fold(a, b) || order(a, b));
  const close = (r: CrmRecord) => day(prop(r, 'close')) || '~'; // no date: after every date
  const columns = [...new Set(stages), ...more, ...(by.has('') ? [''] : [])].map((stage) => {
    const l = by.get(stage)!.sort((a, b) => order(close(a), close(b)) || byTitle(a, b));
    return { stage, records: l, ...totals(l) };
  });
  return { columns, open: totals(columns.filter((c) => !isClosed(c.stage)).flatMap((c) => c.records)) };
}
// totalText: "3 deals, 1,200.5 · 1 without a value".
export const totalText = (t: Totals) => `${t.count} deal${t.count === 1 ? '' : 's'}, ${fmtValue(t.value)}${t.noValue ? ` · ${t.noValue} without a value` : ''}`;

// optionsOf: a select property's options as the kind's database has them, else the usual ones.
export function optionsOf(dbs: Pick<DB, 'path' | 'fields'>[], kind: Kind, name: string): string[] {
  const k = kindInfo(kind);
  const own = dbs.find((d) => d.path.toLowerCase() === k.folder.toLowerCase())?.fields.find((f) => f.name.toLowerCase() === name)?.options;
  return own?.length ? own : k.fields.find((f) => f.name === name)?.options || [];
}

// stale: people not contacted for more than 30 days, the longest first; never contacted: last.
export function stale(records: CrmRecord[], today: string): CrmRecord[] {
  const limit = addDays(today, -STALE_DAYS), at = (r: CrmRecord) => day(prop(r, 'last_contact')) || '~';
  return records.filter((r) => r.kind === 'person' && (at(r) === '~' || at(r) < limit)).sort((a, b) => order(at(a), at(b)) || byTitle(a, b));
}

export interface Linked { people: CrmRecord[]; companies: CrmRecord[]; deals: CrmRecord[]; projects: CrmRecord[]; followUps: CrmRecord[] }
// linked: the records with a property that links to this one.
export function linked(record: CrmRecord, records: CrmRecord[], resolve: Resolve): Linked {
  const hits = records.filter((r) => r.path !== record.path && Object.values(r.props).some((v) => linksIn(v).some((l) => resolve(l.target, r.path) === record.path)));
  const of = (k: Kind) => hits.filter((r) => r.kind === k).sort(byTitle), due = (r: CrmRecord) => (day(prop(r, 'due')) ? 0 : 1);
  const f = of('follow-up');
  return { people: of('person'), companies: of('company'), deals: of('deal'), projects: of('project'),
    followUps: [...f.filter((r) => !isDone(r)).sort((a, b) => due(a) - due(b) || byDue(a, b)), ...f.filter(isDone).sort((a, b) => due(a) - due(b) || order(dueKey(b), dueKey(a)) || byTitle(a, b))] };
}

export interface OtherNote { path: string; title: string; props: Record<string, unknown>; links: string[]; mtime: number }
// notesOf: the notes that are no records and link to this one, or name it in `with` (a recorded meeting's people: the
// record's title, file name or one of its aliases, whole, any case). Newest `date` first, then by when they changed.
export function notesOf(record: CrmRecord, notes: OtherNote[], resolve: Resolve): OtherNote[] {
  const names = new Set([record.title, stem(baseName(record.path)), ...items(prop(record, 'aliases')).map(text)].map((s) => s.trim().toLowerCase()).filter(Boolean));
  const here = (n: OtherNote) => n.links.some((l) => resolve(l, n.path) === record.path)
    || items(prop(n, 'with')).some((w) => { const l = linkOf(w); return l ? resolve(l.target, n.path) === record.path : names.has(text(w).toLowerCase()); });
  const at = (n: OtherNote) => day(prop(n, 'date'));
  return notes.filter((n) => n.path !== record.path && !recordKind(n) && here(n))
    .sort((a, b) => order(at(b), at(a)) || (at(a) ? 0 : b.mtime - a.mtime) || order(a.path, b.path));
}

// ---- a note's text ------------------------------------------------------------------------------------------------

const BOM = '\ufeff';
// needsQuote: text that YAML would read as something else (the agent's rule, markdown.go needsQuote).
function needsQuote(s: string): boolean {
  return !s || s.trim() !== s || /[\n\r\t"]/.test(s) || /^[[\]{}#&*!|>'%@`\-?,]/.test(s) || /: | #|:$/.test(s)
    || /^(~|null|Null|NULL|true|True|TRUE|false|False|FALSE)$/.test(s) || /^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/.test(s);
}
export const scalar = (v: string | number): string => (typeof v === 'number' ? String(v) : needsQuote(v) ? JSON.stringify(v) : v);

interface Doc { bom: string; nl: string; lines: string[]; end: number } // lines with their line ends; end: the front matter's closing line (-1: none)
const bare = (l: string) => l.replace(/\r*\n?$/, '');
function read(content: string): Doc {
  const bom = content.startsWith(BOM) ? BOM : '', lines = content.slice(bom.length).match(/[^\n]*\n|[^\n]+$/g) || [];
  const end = /^---\r?\n$/.test(lines[0] || '') ? lines.findIndex((l, i) => i > 0 && /^(---|\.\.\.)$/.test(bare(l))) : -1;
  return { bom, nl: lines[0]?.endsWith('\r\n') ? '\r\n' : '\n', lines, end };
}
// keyAt: the top-level property a front matter line starts: its name, and the name as written.
function keyAt(line: string): { name: string; raw: string } | null {
  const m = /^("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|(?!- )[^\s#'"][^\n]*?)\s*:(?=\s|$)/.exec(bare(line));
  if (!m) return null;
  const raw = m[1];
  let name = raw;
  if (raw[0] === '"') { try { name = JSON.parse(raw); } catch { name = raw.slice(1, -1); } } else if (raw[0] === "'") name = raw.slice(1, -1).replace(/''/g, "'");
  return { name, raw };
}
function keyLine(d: Doc, key: string): number {
  let any = -1;
  for (let i = 1; i < d.end; i++) {
    const n = keyAt(d.lines[i])?.name;
    if (n === key) return i;
    if (any < 0 && n?.toLowerCase() === key.toLowerCase()) any = i;
  }
  return any;
}

// setProp: a note's text with one property set; null or '' removes it. Only that property's lines change.
export function setProp(content: string, key: string, value: string | number | null): string {
  const d = read(content), gone = value === null || value === '';
  if (d.end < 0) return gone ? content : `${d.bom}---${d.nl}${key}: ${scalar(value)}${d.nl}---${d.nl}${d.lines.join('')}`;
  const at = keyLine(d, key);
  if (at < 0) { if (gone) return content; d.lines.splice(d.end, 0, `${key}: ${scalar(value)}${d.nl}`); } else {
    let to = at + 1; // the lines that go on with the value
    for (let i = to; i < d.end && /^(\s|-( |$)|$)/.test(bare(d.lines[i])); i++) if (bare(d.lines[i]).trim()) to = i + 1;
    d.lines.splice(at, to - at, ...(gone ? [] : [`${keyAt(d.lines[at])!.raw}: ${scalar(value)}${d.nl}`]));
  }
  return d.bom + d.lines.join('');
}

// textProp: a property's one-line value in a note's text, as text.
function textProp(d: Doc, key: string): string {
  const at = d.end < 0 ? -1 : keyLine(d, key);
  if (at < 0) return '';
  const v = bare(d.lines[at]).slice(keyAt(d.lines[at])!.raw.length).replace(/^\s*:/, '').trim();
  return /^"((?:[^"\\]|\\.)*)"|^'((?:[^']|'')*)'/.exec(v)?.slice(1).find((x) => x !== undefined) ?? v;
}

// newRecord: the text of a new record: its type and properties in the usual order, with their defaults.
export function newRecord(kind: Kind, props: Record<string, string | number | null | undefined>, body = ''): string {
  const lines = [`type: ${kind}`];
  for (const f of kindInfo(kind).fields) {
    let v = props[f.name];
    if (v === undefined || v === null || v === '') v = f.default;
    if (v !== undefined) lines.push(`${f.name}: ${scalar(v)}`);
  }
  return `---\n${lines.join('\n')}\n---\n${body ? `\n${body}\n` : ''}`;
}

// logSection: the "## Contact log" section, outside code blocks: the heading's line and the line after its last; and
// which lines are code. null: no section.
function logSection(d: Doc): { head: number; end: number; code: boolean[] } | null {
  const code: boolean[] = [];
  let fence = '', head = -1;
  for (let i = d.end + 1; i < d.lines.length; i++) {
    const l = bare(d.lines[i]), t = l.trim(), was = fence;
    if (!fence && /^(```|~~~)/.test(t)) fence = t.slice(0, 3); else if (fence && t.startsWith(fence)) fence = '';
    code[i] = !!(was || fence);
    if (code[i]) continue;
    if (head < 0) { if (/^## contact log\s*$/i.test(l)) head = i; } else if (/^##?(\s|$)/.test(l)) return { head, end: i, code };
  }
  return head < 0 ? null : { head, end: d.lines.length, code };
}

// logContact: a note's text with a contact added to its log (above the others), and last_contact moved up to that day.
export function logContact(content: string, on: string, words: string): string {
  const d = read(content), { nl, lines } = d, line = `- ${on} ${words.replace(/\s+/g, ' ').trim() || 'Contact'}${nl}`;
  const blank = (i: number) => i < lines.length && !bare(lines[i]).trim();
  const s = logSection(d);
  if (lines.length && !lines.at(-1)!.endsWith('\n')) lines[lines.length - 1] += nl;
  if (!s) {
    if (lines.length && !(blank(lines.length - 1) && lines.length - 1 > d.end)) lines.push(nl);
    lines.push(`## Contact log${nl}`, nl, line);
  } else {
    let at = s.head + 1;
    while (at < s.end && (s.code[at] || !/^[-*+] /.test(lines[at]))) at++;
    if (at < s.end) lines.splice(at, 0, line);
    else {
      at = s.head + 1;
      if (blank(at)) at++; else lines.splice(at++, 0, nl);
      lines.splice(at, 0, line, ...(at < lines.length && !blank(at) ? [nl] : []));
    }
  }
  const out = d.bom + lines.join('');
  return day(textProp(d, 'last_contact')) >= on ? out : setProp(out, 'last_contact', on);
}

export interface Contact { date: string; text: string }
// contactLog: the contacts in a note's log, newest first; those of one day as written.
export function contactLog(content: string): Contact[] {
  const d = read(content), s = logSection(d), out: Contact[] = [];
  if (s) for (let i = s.head + 1; i < s.end; i++) {
    const m = s.code[i] ? null : /^[-*+] (\d{4}-\d{2}-\d{2})(?: (.*))?$/.exec(bare(d.lines[i]));
    if (m && isDay(m[1])) out.push({ date: m[1], text: (m[2] || '').trim() });
  }
  return out.sort((a, b) => order(b.date, a.date));
}

// ---- the agent ------------------------------------------------------------------------------------------------------

const LIMIT = 5000;
const OLD = 'Update Orbithread on this PC to use the CRM.';
const old = (e: unknown): never => { throw (e as ApiError).status === 404 ? new ApiError(OLD, { status: 404 }) : e; };
const find = (or: string[], order: string[]) => bases.query({ base: { filters: { or }, views: [{ type: 'table', name: 'all', order }] }, limit: LIMIT });

export const crm = {
  load: async (): Promise<{ records: CrmRecord[]; more: boolean }> => {
    const r = await find(KINDS.map((k) => `type == "${k.id}"`), ['file.name']).catch(old);
    return { records: recordsOf(r.rows), more: r.total > r.rows.length };
  },
  setup: () => post<{ created: string[]; kept: string[] }>('/api/vault/crm/setup').catch(old),
  // notes: the other notes of a record (notesOf)
  notes: async (r: CrmRecord, resolve: Resolve): Promise<OtherNote[]> => {
    const q = await find(['file.hasProperty("with")', `file.hasLink(${JSON.stringify(r.path)})`], ['file.name', 'file.links']);
    return notesOf(r, q.rows.map((x) => ({ path: x.path, title: x.title, props: x.props, mtime: x.mtime, links: items(x.values['file.links']).map(String) })), resolve);
  },
  // create: a new record's note under a free name; never over a note that is there.
  create: async (kind: Kind, title: string, props: Record<string, string | number | null | undefined>, paths: Iterable<string>, body = ''): Promise<Note> => {
    const taken = [...paths], first = freePath(kind, title, taken);
    if (!first) throw new ApiError('Give it a name');
    const text = newRecord(kind, props, body.trim()), content = first.keep ? setProp(text, 'title', first.keep) : text;
    for (let i = 0; ; i++) {
      const p = freePath(kind, title, taken)!.path;
      try { return await vault.save(p, content, 'new'); } catch (e) {
        if ((e as ApiError).status !== 409 || i > 50) throw e;
        taken.push(p); // made meanwhile, or not in the list yet: the next name
      }
    }
  },
  // log: adds a contact to a note's log. Changed meanwhile: read again and added to that, once.
  log: async (path: string, on: string, words: string): Promise<Note> => {
    const add = async () => { const n = await vault.note(path); return vault.save(path, logContact(n.content, on, words), n.hash); };
    return add().catch((e) => { if ((e as ApiError).status !== 409) throw e; return add(); });
  },
};
