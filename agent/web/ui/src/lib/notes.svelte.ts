// SPDX-License-Identifier: GPL-3.0-or-later
// Orbit Notes (docs/NOTES.md): the vault API, the live "vault" event and the pure helpers the Notes sheet uses.
import { ApiError, api, enc, hooks, post } from './api';
import type { ChecklistInfo } from './checklist';
import { fileKind } from './fileview';
import type { BookInfo, Mark, NewMark } from './folderbook';
import type { Host } from './host';
import { toast } from './ui.svelte';

export type Kind = 'note' | 'file' | 'folder';
export interface Entry { path: string; kind: Kind; size?: number; mtime?: number; title?: string; tags?: string[]; checklist?: ChecklistInfo } // checklist: lib/checklist.ts
export interface Link { target: string; path?: string }
export interface Ref { path: string; title: string }
export interface Note {
  path: string; title: string; content: string; props: Record<string, unknown>; propOrder: string[]; tags: string[];
  links: Link[]; backlinks: Ref[]; hash: string; size: number; mtime: number;
}
export interface Hit { path: string; kind: 'note' | 'file'; title: string; score: number; snippet?: string; tags?: string[]; mtime: number }
export type FieldType = 'text' | 'number' | 'date' | 'checkbox' | 'select' | 'multi' | 'url';
export const FIELD_TYPES: { id: FieldType; label: string }[] = [
  { id: 'text', label: 'Text' }, { id: 'number', label: 'Number' }, { id: 'date', label: 'Date' }, { id: 'checkbox', label: 'Checkbox' },
  { id: 'select', label: 'Select' }, { id: 'multi', label: 'Multi-select' }, { id: 'url', label: 'URL' },
];
export interface Field { name: string; type: FieldType; options?: string[]; default?: string }
export interface DB { path: string; name: string; description?: string; fields: Field[]; rows: number }
export interface Row { path: string; title: string; props: Record<string, unknown>; mtime: number; hash: string }
export interface Filter { field: string; op: string; value?: unknown }
export interface SortBy { field: string; desc?: boolean }
export interface Peer { id: string; name: string; lastSync?: string | number; lastError?: string; pending?: number; shared?: boolean }
export interface VaultInfo { root: string; id: string; notes: number; files: number; folders: number; bytes: number; sync: { on: boolean; peers: Peer[] } }
export interface VaultSettings { dir: string; defaultDir: string; sync: boolean; drive?: string; inDrive?: boolean; checklistDays?: number; dirWarning?: string }
export interface Relocated { dir: string; copied: number; same: number; conflicts: number; failed: number }

// Live updates: the event stream's "vault" event bumps tick; views refetch what they show.
export const vaultLive = $state({ tick: 0 });
export function onVaultEvent(type: string) { if (type === 'vault') vaultLive.tick++; }

const q = (p: string) => `?path=${enc(p)}`;
export const vault = {
  info: () => api<VaultInfo>('/api/vault'),
  tree: async () => (await api<{ entries: Entry[] }>('/api/vault/tree')).entries || [],
  checklists: async () => (await api<{ checklists: Entry[] }>('/api/vault/checklists')).checklists || [], // live, newest first
  note: (p: string) => api<Note>(`/api/vault/note${q(p)}`),
  save: (p: string, content: string, ifHash = '') => api<Note>(`/api/vault/note${q(p)}`, { method: 'PUT', body: { content, ifHash } }),
  append: (p: string, text: string) => post<Note>(`/api/vault/append${q(p)}`, { text }),
  props: (p: string, props: Record<string, unknown>, ifHash = '') => api<Note>(`/api/vault/props${q(p)}`, { method: 'PATCH', body: { props, ifHash } }),
  mkdir: (p: string) => post(`/api/vault/folder${q(p)}`),
  move: (from: string, to: string) => post('/api/vault/move', { from, to }),
  del: (p: string) => api(`/api/vault/entry${q(p)}`, { method: 'DELETE' }),
  search: async (query: string, limit = 30) => (await api<{ hits: Hit[] }>(`/api/vault/search?q=${enc(query)}&limit=${limit}`)).hits || [],
  tags: async () => (await api<{ tags: { tag: string; count: number }[] }>('/api/vault/tags')).tags || [],
  recent: async (limit = 12) => (await api<{ hits: Hit[] }>(`/api/vault/recent?limit=${limit}`)).hits || [],
  dbs: async () => (await api<{ dbs: DB[] }>('/api/vault/dbs')).dbs || [],
  createDb: (path: string, name: string, fields: Field[], description = '') => post<DB>('/api/vault/dbs', { path, name, fields, description }),
  query: (path: string, o: { where?: Filter[]; sort?: SortBy[]; limit?: number; text?: string } = {}) =>
    post<{ db?: DB; rows: Row[] }>('/api/vault/query', { path, ...o }),
  addRow: (db: string, title: string, props: Record<string, unknown> = {}, body = '') => post<Note>('/api/vault/rows', { db, title, props, body }),
  books: async () => (await api<{ books: BookInfo[] }>('/api/vault/books')).books || [],
  makeBook: (path: string, o: { title?: string; description?: string; order?: string[] } = {}) => post<BookInfo>('/api/vault/books', { path, ...o }),
  marks: async (path: string) => (await api<{ marks: Mark[] }>(`/api/vault/marks${q(path)}`)).marks || [],
  setMarks: async (book: string, set: NewMark[], del: string[] = []) => (await post<{ marks: Mark[] }>('/api/vault/marks', { book, set, del })).marks || [],
  settings: () => api<VaultSettings>('/api/vault/settings'),
  putSettings: (s: { dir?: string; sync?: boolean; checklistDays?: number }) => api<VaultSettings>('/api/vault/settings', { method: 'PUT', body: s }),
  syncNow: () => post('/api/vault/sync'),
  relocate: (b: { dir?: string; drive?: boolean }) => post<Relocated>('/api/vault/relocate', b, { timeout: 600000 }),
};

export const fileUrl = (p: string, download = false) => `/api/vault/file${q(p)}${download ? '&download=1' : ''}`;

// xhrSend: a raw body with upload progress (fetch has none) and cancel. → the JSON answer
export function xhrSend<T>(url: string, body: Blob, o: { name?: string; onp?: (loaded: number) => void; signal?: AbortSignal; ok: (j: any) => boolean }): Promise<T> {
  return new Promise((resolve, reject) => {
    if (o.signal?.aborted) return reject(new ApiError('Cancelled', { cancelled: true }));
    const x = new XMLHttpRequest();
    const stop = () => x.abort();
    o.signal?.addEventListener('abort', stop);
    const done = () => o.signal?.removeEventListener('abort', stop);
    x.open('POST', url);
    if (o.name) x.setRequestHeader('X-Orbit-Name', enc(o.name));
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => o.onp?.(e.loaded);
    x.onload = () => {
      done();
      let j: any = null;
      try { j = JSON.parse(x.responseText); } catch { /* not JSON */ }
      if (x.status === 401 && j?.error === 'unauthorized') hooks.lost();
      if (x.status >= 200 && x.status < 300 && o.ok(j)) resolve(j);
      else reject(new ApiError(j?.error || (x.status === 413 ? 'Too big for the vault (512 MB at most)' : `Upload failed (${x.status})`), { status: x.status }));
    };
    x.onerror = () => { done(); reject(new ApiError('Can’t reach Orbithread', { network: true })); };
    x.onabort = () => { done(); reject(new ApiError('Cancelled', { cancelled: true })); };
    x.send(body);
  });
}

// The vault's root as an upload folder: "" means the default (Files), so the root is "/".
export const uploadFolder = (folder: string) => folder || '/';

// upload: one file into folder (at a free name), with progress in bytes. name may be a relative path
// ("Trip/day 1.md"): its folders are kept. → the new entry
export function uploadTo(folder: string, file: Blob, o: { name?: string; onp?: (loaded: number) => void; signal?: AbortSignal } = {}): Promise<Entry> {
  return xhrSend<Entry>(`/api/vault/upload?folder=${enc(uploadFolder(folder))}`, file, { name: o.name || (file as File).name || 'file', onp: o.onp, signal: o.signal, ok: (j) => !!j?.path });
}

export interface ImportResult { folder: string; imported: number; skipped: { path: string; reason: string }[] }
// importZip: a .zip (a Notion or Obsidian export) unpacked under folder ("" = Imported/<time>).
export function importZip(folder: string, zip: Blob, o: { onp?: (loaded: number) => void; signal?: AbortSignal } = {}): Promise<ImportResult> {
  return xhrSend<ImportResult>(`/api/vault/import${folder ? `?folder=${enc(folder)}` : ''}`, zip, { onp: o.onp, signal: o.signal, ok: (j) => typeof j?.folder === 'string' });
}

// ---- pure helpers ------------------------------------------------------------------------------------------

export const baseName = (p: string) => p.slice(p.lastIndexOf('/') + 1);
export const parentOf = (p: string) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
export const joinPath = (dir: string, name: string) => (dir ? `${dir}/${name}` : name);
// hiddenFile: a file Orbit keeps in a folder of notes: a database's fields, a book's bookmarks (docs/NOTES.md 2, 10)
export const hiddenFile = (p: string) => /^(_database|_book( \(conflict .*\).*)?)\.json$/i.test(baseName(p));
export const stem = (name: string) => name.replace(/\.[^./]+$/, '');
export const extOf = (p: string) => (/\.([^./]+)$/.exec(p)?.[1] || '').toLowerCase();
export const isPdf = (p: string) => extOf(p) === 'pdf';
export const isMedia = (p: string) => fileKind(p) === 'sound' || fileKind(p) === 'video';
export const isVideo = (p: string) => fileKind(p) === 'video';

export function fmtSize(n = 0): string {
  if (n < 1024) return `${n} B`;
  const u = ['KB', 'MB', 'GB'];
  let v = n / 1024, i = 0;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v < 10 ? v.toFixed(1) : Math.round(v)} ${u[i]}`;
}

export function fmtWhen(ms: number | undefined, now = Date.now()): string {
  if (!ms) return '';
  const d = Math.max(0, now - ms) / 1000;
  if (d < 60) return 'just now';
  if (d < 3600) return `${Math.floor(d / 60)} min ago`;
  if (d < 86400) return `${Math.floor(d / 3600)} h ago`;
  if (d < 7 * 86400) return `${Math.floor(d / 86400)} d ago`;
  return new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: new Date(ms).getFullYear() === new Date(now).getFullYear() ? undefined : 'numeric' });
}

// A name people type → a usable file name (what the agent accepts: no <>:"/\|?*, no leading dot).
export function cleanName(s: string): string {
  return s.replace(/[<>:"/\\|?*#^[\]\u0000-\u001f]/g, ' ').replace(/\s+/g, ' ').trim().replace(/^[.\s]+|[.\s]+$/g, '').slice(0, 100);
}

// noteFile: a title → "<title>.md" (kept when it already ends in .md).
export const noteFile = (title: string) => { const n = cleanName(title) || 'Untitled'; return /\.md$/i.test(n) ? n : `${n}.md`; };

// freeName: name, or "name 2.ext", "name 3.ext"… not in taken (paths compared case-insensitively).
export function freeName(dir: string, name: string, taken: Iterable<string>): string {
  const set = new Set([...taken].map((t) => t.toLowerCase()));
  const ext = /\.[^./]+$/.exec(name)?.[0] || '', s = name.slice(0, name.length - ext.length);
  for (let i = 1; i < 10000; i++) {
    const p = joinPath(dir, i === 1 ? name : `${s} ${i}${ext}`);
    if (!set.has(p.toLowerCase())) return p;
  }
  return joinPath(dir, name);
}

export interface TreeNode { entry: Entry; name: string; children: TreeNode[] }

// buildTree: the flat entry list → nested folders (folders first, then by name). Missing parent folders are made up.
export function buildTree(entries: Entry[]): TreeNode[] {
  const root: TreeNode[] = [];
  const dirs = new Map<string, TreeNode>();
  const dir = (p: string): TreeNode[] => {
    if (!p) return root;
    let n = dirs.get(p.toLowerCase());
    if (!n) {
      n = { entry: { path: p, kind: 'folder' }, name: baseName(p), children: [] };
      dirs.set(p.toLowerCase(), n);
      dir(parentOf(p)).push(n);
    }
    return n.children;
  };
  for (const e of [...entries].sort((a, b) => a.path.length - b.path.length)) {
    if (e.kind === 'folder') { const kids = dir(e.path); const n = dirs.get(e.path.toLowerCase())!; n.entry = e; void kids; continue; }
    if (hiddenFile(e.path)) continue; // a database's schema shows as the database
    dir(parentOf(e.path)).push({ entry: e, name: baseName(e.path), children: [] });
  }
  const sort = (l: TreeNode[]) => {
    l.sort((a, b) => (a.entry.kind === 'folder') !== (b.entry.kind === 'folder') ? (a.entry.kind === 'folder' ? -1 : 1) : a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' }));
    for (const n of l) sort(n.children);
    return l;
  };
  return sort(root);
}

// label of an entry in lists: a note's title (its file name without .md), else the file name.
export const labelOf = (e: Entry) => (e.kind === 'note' ? e.title || stem(baseName(e.path)) : baseName(e.path));

// ---- databases ---------------------------------------------------------------------------------------------

// cellText: a property value as text for a table cell.
export function cellText(v: unknown): string {
  if (v === null || v === undefined) return '';
  if (Array.isArray(v)) return v.map(cellText).join(', ');
  if (typeof v === 'boolean') return v ? '✓' : '';
  if (typeof v === 'object') return JSON.stringify(v);
  return String(v);
}

// parseCell: what someone typed into a cell → the value for a field type ("" clears it: null).
export function parseCell(type: FieldType, s: string | boolean): unknown {
  if (typeof s === 'boolean') return s;
  const t = s.trim();
  if (!t) return null;
  switch (type) {
    case 'number': { const n = Number(t); return Number.isFinite(n) ? n : t; }
    case 'checkbox': return /^(true|yes|1|✓|x)$/i.test(t);
    case 'multi': return t.split(',').map((x) => x.trim()).filter(Boolean);
    default: return t;
  }
}

// sortRows: client-side re-sort (clicking a column), the same order the agent uses (numbers numerically, nil last).
export function sortRows(rows: Row[], field: string, desc: boolean): Row[] {
  const val = (r: Row): unknown => (field === 'title' ? r.title : field === 'mtime' ? r.mtime : r.props[field]);
  const cmp = (a: unknown, b: unknown): number => {
    const na = a === null || a === undefined || a === '', nb = b === null || b === undefined || b === '';
    if (na || nb) return na === nb ? 0 : na ? 1 : -1;
    if (typeof a === 'number' && typeof b === 'number') return a - b;
    return cellText(a).localeCompare(cellText(b), undefined, { numeric: true, sensitivity: 'base' });
  };
  return [...rows].sort((a, b) => {
    const c = cmp(val(a), val(b));
    if (c === 0) return a.path.localeCompare(b.path);
    const empty = (r: Row) => { const v = val(r); return v === null || v === undefined || v === ''; };
    if (empty(a) || empty(b)) return c; // empties stay last either way
    return desc ? -c : c;
  });
}

// props panel: the properties worth showing (not title/tags, which the page shows already), in file order.
export function shownProps(n: Pick<Note, 'props' | 'propOrder'>): [string, unknown][] {
  const order = n.propOrder?.length ? n.propOrder : Object.keys(n.props || {});
  return order.filter((k) => !['title', 'tags', 'tag'].includes(k) && k in (n.props || {})).map((k) => [k, n.props[k]]);
}

// ---- sidebar: the visible tree, counts, search highlights ---------------------------------------------------------

export interface FlatNode { node: TreeNode; depth: number; parent: string }

// flattenTree: the rows the sidebar shows, top to bottom (children only of open folders).
export function flattenTree(nodes: TreeNode[], open: Record<string, boolean>, depth = 0, parent = '', out: FlatNode[] = []): FlatNode[] {
  for (const n of nodes) {
    out.push({ node: n, depth, parent });
    if (n.entry.kind === 'folder' && open[n.entry.path]) flattenTree(n.children, open, depth + 1, n.entry.path, out);
  }
  return out;
}

// countItems: the notes and files under a folder, at any depth.
export function countItems(n: TreeNode): number {
  let c = 0;
  for (const k of n.children) c += k.entry.kind === 'folder' ? countItems(k) : 1;
  return c;
}

// treeKey: where a key moves the focus in the tree. → the row to focus (index into rows) and/or a folder to
// open or close; null = not a tree key.
export function treeKey(rows: FlatNode[], i: number, key: string, open: Record<string, boolean>): { focus?: number; toggle?: { path: string; on: boolean } } | null {
  const cur = rows[i];
  if (!cur) return null;
  const dir = cur.node.entry.kind === 'folder', isOpen = dir && !!open[cur.node.entry.path];
  switch (key) {
    case 'ArrowDown': return { focus: Math.min(rows.length - 1, i + 1) };
    case 'ArrowUp': return { focus: Math.max(0, i - 1) };
    case 'Home': return { focus: 0 };
    case 'End': return { focus: rows.length - 1 };
    case 'ArrowRight':
      if (!dir) return {};
      if (!isOpen) return { toggle: { path: cur.node.entry.path, on: true } };
      return cur.node.children.length ? { focus: i + 1 } : {};
    case 'ArrowLeft': {
      if (isOpen) return { toggle: { path: cur.node.entry.path, on: false } };
      const p = rows.findIndex((r) => r.node.entry.path === cur.parent);
      return p >= 0 ? { focus: p } : {};
    }
    default: return null;
  }
}

// searchTerms: the words of a search query worth highlighting (not -excluded words, tags or folder filters).
export function searchTerms(query: string): string[] {
  const out: string[] = [];
  for (const m of query.matchAll(/(-?)"([^"]+)"|(\S+)/g)) {
    if (m[2] !== undefined) { if (!m[1] && m[2].trim()) out.push(m[2].trim()); continue; }
    const w = m[3];
    if (/^(-|#|tag:|in:|path:)/i.test(w)) continue;
    const t = w.replace(/^["']+|["']+$/g, '');
    if (t) out.push(t);
  }
  return out;
}

export interface Seg { t: string; hit: boolean }
// highlight: text cut into plain and matching pieces for a query (words match at the start of a word, any case).
export function highlight(text: string, query: string): Seg[] {
  const terms = searchTerms(query).sort((a, b) => b.length - a.length);
  if (!text || !terms.length) return text ? [{ t: text, hit: false }] : [];
  const re = new RegExp(`(?<![\\p{L}\\p{N}])(?:${terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')})`, 'giu');
  const out: Seg[] = [];
  let last = 0;
  for (const m of text.matchAll(re)) {
    if (!m[0]) continue;
    if (m.index > last) out.push({ t: text.slice(last, m.index), hit: false });
    out.push({ t: m[0], hit: true });
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push({ t: text.slice(last), hit: false });
  return out;
}

// ---- sync status ---------------------------------------------------------------------------------------------

export type SyncTone = 'ok' | 'busy' | 'warn' | 'err' | 'off';
export interface SyncStatus { tone: SyncTone; text: string; detail: string }
const peerTime = (p: Peer) => (typeof p.lastSync === 'number' ? p.lastSync : p.lastSync ? Date.parse(p.lastSync) || 0 : 0);
const pcs = (n: number) => `${n} PC${n === 1 ? '' : 's'}`;

// syncStatus: GET /api/vault → the pill in the sidebar ("Synced with 2 PCs · just now", or what's wrong).
export function syncStatus(info: Pick<VaultInfo, 'sync'> | null | undefined, now = Date.now()): SyncStatus | null {
  if (!info) return null;
  const peers = info.sync?.peers || [];
  if (!info.sync?.on) return { tone: 'off', text: 'Sync is off', detail: 'Notes stay on this PC. Turn sync on in Settings → Notes.' };
  if (!peers.length) return { tone: 'off', text: 'Only on this PC', detail: 'Pair another PC running Orbithread to keep the same notes there.' };
  const bad = peers.filter((p) => p.lastError), good = peers.filter((p) => !p.lastError);
  const pending = peers.reduce((n, p) => n + (p.pending || 0), 0);
  const lines = peers.map((p) => `${p.name}: ${p.lastError || (peerTime(p) ? `synced ${fmtWhen(peerTime(p), now)}` : 'not synced yet')}${p.pending ? ` · ${p.pending} to go` : ''}`).join('\n');
  if (bad.length === peers.length) return { tone: 'err', text: bad.length === 1 ? `Can’t sync with ${bad[0].name}` : `Can’t sync with ${pcs(bad.length)}`, detail: lines };
  if (pending) return { tone: 'busy', text: `Syncing ${pending} file${pending === 1 ? '' : 's'}…`, detail: lines };
  const last = Math.max(0, ...good.map(peerTime));
  const when = last ? ` · ${fmtWhen(last, now)}` : '';
  if (bad.length) return { tone: 'warn', text: `Synced with ${good.length} of ${pcs(peers.length)}${when}`, detail: lines };
  if (!last) return { tone: 'busy', text: `Waiting for ${pcs(peers.length)}…`, detail: lines };
  return { tone: 'ok', text: `Synced with ${pcs(good.length)}${when}`, detail: lines };
}

// ---- database chips and dates -----------------------------------------------------------------------------------

const HUES = [215, 35, 280, 185, 350, 20, 250, 95];
// chipHue: the color of a select option: its place in the field's options (else a hash of its name), with the
// usual meanings kept (done = green, todo = neutral). -1 = neutral.
export function chipHue(value: string, options: string[] = []): number {
  const v = value.trim().toLowerCase();
  if (/^(done|complete|completed|shipped|closed|yes|read|finished)$/.test(v)) return 150;
  if (/^(todo|to do|to-do|backlog|not started|none|no|open|unread)$/.test(v)) return -1;
  let i = options.findIndex((o) => o.trim().toLowerCase() === v);
  if (i < 0) { i = 0; for (const c of v) i = (i * 31 + c.codePointAt(0)!) >>> 0; }
  return HUES[i % HUES.length];
}

// fmtDate: a date field's value ("2026-11-14" or "2026-11-14T09:30") for people; anything else as it is. The year
// shows when it isn't this one, or always (year: on paper, which outlives the year).
export function fmtDate(v: unknown, now = new Date(), year = false): string {
  const s = cellText(v);
  const m = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2}))?/.exec(s);
  if (!m) return s;
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4] || 0), Number(m[5] || 0));
  if (isNaN(d.getTime())) return s;
  const day = d.toLocaleDateString('en', { day: 'numeric', month: 'short', year: !year && d.getFullYear() === now.getFullYear() ? undefined : 'numeric' });
  return m[4] ? `${day}, ${m[4]}:${m[5]}` : day;
}

// propText: a property's value as the reading view shows it: a date (only a date, or a date and time) as fmtDate
// shows it, anything else as its text.
export function propText(v: unknown, year = false): string {
  return typeof v === 'string' && /^\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2})?$/.test(v.trim()) ? fmtDate(v.trim(), new Date(), year) : cellText(v);
}

// isOverdue: a date before today.
export function isOverdue(v: unknown, now = new Date()): boolean {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(cellText(v));
  if (!m) return false;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${m[1]}-${m[2]}-${m[3]}` < `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

export const FIELD_ICON: Record<FieldType, string> = { text: 'type', number: 'hash', date: 'calendar', checkbox: 'check_square', select: 'select', multi: 'list', url: 'link' };

// fileIcon: the icon for an entry in lists.
export function fileIcon(e: Pick<Entry, 'kind' | 'path'>): string {
  if (e.kind === 'folder') return 'folder';
  if (e.kind === 'note') return 'note';
  const x = extOf(e.path);
  if (x === 'base') return 'dashboard'; // an Obsidian base (lib/bases.ts)
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'avif', 'bmp', 'svg'].includes(x)) return 'image';
  if (isVideo(e.path)) return 'film';
  if (isMedia(e.path)) return 'music';
  if (['zip', '7z', 'rar', 'gz', 'tar'].includes(x)) return 'archive';
  return 'file';
}

// ---- a note as a file on this computer (a note's "…" menu) ----
export const revealName = (h: Pick<Host, 'os'>) => (h.os === 'darwin' ? 'Finder' : h.os === 'linux' ? 'Files' : 'File Explorer');
export const canReveal = $state({ ok: false, asked: false }); // ok: this Orbit has /api/vault/reveal
// askReveal: once per window: an Orbit with the route refuses an empty path in its own words, one without says 404.
export async function askReveal() {
  if (canReveal.asked) return;
  canReveal.asked = true;
  try { await post('/api/vault/reveal', { path: '' }); canReveal.ok = true; } catch (e) {
    const er = e as ApiError;
    canReveal.ok = er.status === 400 || er.status === 422;
    if (er.network || er.timeout) canReveal.asked = false;
  }
}
export const reveal = (path: string) => post('/api/vault/reveal', { path }).catch((e) => toast((e as Error).message, { error: true }));
// absPath: the vault's folder and a path in it, in the way of that folder's system (C:\\Notes\\a.md, /home/me/Notes/a.md).
export function absPath(root: string, path: string): string {
  const win = /^[a-z]:|^\\\\/i.test(root) || (root.includes('\\') && !root.startsWith('/')), sep = win ? '\\' : '/';
  return root.replace(/[\\/]+$/, '') + sep + (win ? path.replace(/\//g, '\\') : path);
}
export async function copyPath(path: string) {
  try {
    await navigator.clipboard.writeText(absPath((await vault.info()).root, path));
    toast('Path copied');
  } catch (e) { toast((e as ApiError).status ? (e as Error).message : 'Couldn’t copy', { error: true }); }
}
