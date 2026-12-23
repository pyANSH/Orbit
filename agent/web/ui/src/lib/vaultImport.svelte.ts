// SPDX-License-Identifier: GPL-3.0-or-later
// Orbit Notes bulk import (docs/NOTES.md 3): folders and files dropped or picked → one upload per file with its
// relative path (folders are kept), and .zip exports (Notion, Obsidian) → /import. One job at a time, shown by
// notes/ImportPanel.svelte. The pure parts (walking dropped folders, what to skip, the progress reducer) are tested.
import { ApiError } from './api';
import { importZip, uploadTo } from './notes.svelte';

export interface ImportItem { file: File; path: string } // path: relative, "/"-separated ("Trip/day 1.md")
export interface Skipped { path: string; reason: string }

// The part of the browser's FileSystemEntry API that walking needs (drag and drop of folders).
export interface FsEntry {
  isFile: boolean; isDirectory: boolean; name: string;
  file?: (ok: (f: File) => void, err?: (e: unknown) => void) => void;
  createReader?: () => { readEntries: (ok: (e: FsEntry[]) => void, err?: (e: unknown) => void) => void };
}

export const MAX_FILE = 512 * 1024 * 1024;
const JUNK = /^(thumbs\.db|desktop\.ini|\.ds_store)$/i;

// cleanRel: a relative path as the vault wants it: "/" separators, no empty, "." or ".." parts.
export function cleanRel(p: string): string {
  return p.replace(/\\/g, '/').split('/').map((s) => s.trim()).filter((s) => s && s !== '.' && s !== '..').join('/');
}

// skipReason: why a path isn't imported (the vault never lists hidden names), or '' when it is.
export function skipReason(path: string, size = 0): string {
  const parts = path.split('/');
  if (!parts.length || !parts[parts.length - 1]) return 'no name';
  if (JUNK.test(parts[parts.length - 1])) return 'system file';
  if (parts.some((s) => s.startsWith('.'))) return 'hidden';
  if (size > MAX_FILE) return 'bigger than 512 MB';
  return '';
}

// split: what to upload and what to leave out (with why).
export function planImport(items: ImportItem[]): { items: ImportItem[]; skipped: Skipped[] } {
  const out: ImportItem[] = [], skipped: Skipped[] = [], seen = new Set<string>();
  for (const it of items) {
    const path = cleanRel(it.path);
    const why = skipReason(path, it.file.size);
    if (why) { if (why !== 'system file') skipped.push({ path: path || it.path, reason: why }); continue; }
    if (seen.has(path.toLowerCase())) continue;
    seen.add(path.toLowerCase());
    out.push({ file: it.file, path });
  }
  out.sort((a, b) => a.path.localeCompare(b.path, undefined, { numeric: true, sensitivity: 'base' }));
  return { items: out, skipped };
}

// fromFileList: files from an <input> (webkitdirectory gives each its path inside the picked folder).
export function fromFileList(files: Iterable<File> | null | undefined): ImportItem[] {
  return [...(files || [])].map((f) => ({ file: f, path: (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name }));
}

// walkEntries: dropped files and folders → every file inside, with its path from the drop ("Trip/day 1.md").
// A folder's reader hands out its entries in batches: it is read until it comes back empty.
export async function walkEntries(entries: (FsEntry | null | undefined)[], limit = 20000): Promise<ImportItem[]> {
  const out: ImportItem[] = [];
  const fileOf = (e: FsEntry) => new Promise<File | null>((ok) => { if (!e.file) return ok(null); e.file(ok, () => ok(null)); });
  const kids = async (e: FsEntry): Promise<FsEntry[]> => {
    const r = e.createReader?.();
    if (!r) return [];
    const all: FsEntry[] = [];
    for (;;) {
      const batch = await new Promise<FsEntry[]>((ok) => r.readEntries(ok, () => ok([])));
      if (!batch.length) return all;
      all.push(...batch);
    }
  };
  const walk = async (e: FsEntry, dir: string) => {
    if (out.length >= limit) return;
    const p = dir ? `${dir}/${e.name}` : e.name;
    if (e.isFile) { const f = await fileOf(e); if (f) out.push({ file: f, path: p }); return; }
    if (!e.isDirectory || e.name.startsWith('.')) return; // .git, .obsidian…: not worth reading
    for (const k of await kids(e)) await walk(k, p);
  };
  for (const e of entries) if (e) await walk(e, '');
  return out;
}

// fromDrop: what was dropped. The entries must be taken before the first await (the DataTransfer empties after).
export function fromDrop(dt: DataTransfer | null): Promise<ImportItem[]> {
  if (!dt) return Promise.resolve([]);
  const items = [...(dt.items || [])].filter((i) => i.kind === 'file');
  const entries = items.map((i) => (typeof i.webkitGetAsEntry === 'function' ? (i.webkitGetAsEntry() as unknown as FsEntry | null) : null));
  if (entries.some(Boolean)) return walkEntries(entries);
  return Promise.resolve(fromFileList(dt.files));
}

export const hasFiles = (dt: DataTransfer | null) => !!dt && [...(dt.types || [])].includes('Files');
export const isZip = (f: { name: string }) => /\.zip$/i.test(f.name);

// topFolder: the one folder everything is in ("Trip"), or '' when the items don't share one.
export function topFolder(items: { path: string }[]): string {
  let top: string | null = null;
  for (const it of items) {
    const i = it.path.indexOf('/');
    if (i < 0) return '';
    const t = it.path.slice(0, i);
    if (top === null) top = t; else if (top !== t) return '';
  }
  return top || '';
}

// ---- progress --------------------------------------------------------------------------------------------------

export interface Job {
  kind: 'files' | 'zip';
  label: string; // "Trip" · "3 files" · "Export.zip"
  folder: string; // where it goes (shown, and opened afterwards)
  phase: 'running' | 'unpacking' | 'done' | 'cancelled' | 'failed';
  total: number; done: number; // files
  totalBytes: number; doneBytes: number; // bytes of finished files
  active: Record<string, number>; // files on their way → bytes sent
  current: string;
  failed: Skipped[]; skipped: Skipped[];
  imported: number; // files that landed
  error: string; // a zip that failed as a whole
}

export type Ev =
  | { t: 'start'; path: string }
  | { t: 'progress'; path: string; loaded: number }
  | { t: 'ok'; path: string; size: number }
  | { t: 'fail'; path: string; size: number; reason: string }
  | { t: 'unpacking' }
  | { t: 'zipped'; folder: string; imported: number; skipped: Skipped[] }
  | { t: 'error'; reason: string }
  | { t: 'cancel' }
  | { t: 'finish' };

export function newJob(kind: Job['kind'], label: string, folder: string, total: number, totalBytes: number, skipped: Skipped[] = []): Job {
  return { kind, label, folder, phase: 'running', total, done: 0, totalBytes, doneBytes: 0, active: {}, current: '', failed: [], skipped, imported: 0, error: '' };
}

// step: the job after an event. Events that arrive after it ended (a late progress tick) change nothing.
export function step(j: Job, e: Ev): Job {
  const over = j.phase === 'done' || j.phase === 'cancelled' || j.phase === 'failed';
  if (over) return j;
  const without = (path: string) => { const a = { ...j.active }; delete a[path]; return a; };
  switch (e.t) {
    case 'start': return { ...j, current: e.path, active: { ...j.active, [e.path]: 0 } };
    case 'progress': return e.path in j.active ? { ...j, active: { ...j.active, [e.path]: Math.max(j.active[e.path], e.loaded) } } : j;
    case 'ok': return { ...j, active: without(e.path), done: j.done + 1, imported: j.imported + 1, doneBytes: j.doneBytes + e.size };
    case 'fail': return { ...j, active: without(e.path), done: j.done + 1, doneBytes: j.doneBytes + e.size, failed: [...j.failed, { path: e.path, reason: e.reason }] };
    case 'unpacking': return { ...j, phase: 'unpacking', active: {}, doneBytes: j.totalBytes };
    case 'zipped': return { ...j, phase: 'done', folder: e.folder, imported: e.imported, skipped: [...j.skipped, ...e.skipped], done: j.total, active: {}, doneBytes: j.totalBytes, current: '' };
    case 'error': return { ...j, phase: 'failed', error: e.reason, active: {}, current: '' };
    case 'cancel': return { ...j, phase: 'cancelled', active: {}, current: '' };
    case 'finish': return { ...j, phase: 'done', active: {}, current: '' };
  }
}

export const sentBytes = (j: Job) => Math.min(j.totalBytes, j.doneBytes + Object.values(j.active).reduce((a, b) => a + b, 0));
// fraction: 0…1 by bytes (by files when everything is empty).
export function fraction(j: Job): number {
  if (j.phase === 'done') return 1;
  if (j.totalBytes > 0) return Math.min(1, sentBytes(j) / j.totalBytes);
  return j.total ? Math.min(1, j.done / j.total) : 0;
}

// summary: the one line after a job ended.
export function summary(j: Job): string {
  const n = (c: number, w: string) => `${c} ${w}${c === 1 ? '' : 's'}`;
  if (j.phase === 'failed') return j.error || 'The import failed';
  const parts = [`${n(j.imported, 'file')} imported`];
  if (j.failed.length) parts.push(`${j.failed.length} failed`);
  if (j.skipped.length) parts.push(`${j.skipped.length} skipped`);
  if (j.phase === 'cancelled') { const left = j.total - j.done; parts.push(left > 0 ? `cancelled with ${left} to go` : 'cancelled'); }
  return parts.join(' · ');
}

// ---- the running job (one at a time) ----------------------------------------------------------------------------

export const importer = $state<{ job: Job | null }>({ job: null });
let ctl: AbortController | null = null;
const send = (e: Ev) => { if (importer.job) importer.job = step(importer.job, e); };
export const importBusy = () => importer.job?.phase === 'running' || importer.job?.phase === 'unpacking';
export function cancelImport() { ctl?.abort(); send({ t: 'cancel' }); }
export function dismissImport() { if (!importBusy()) importer.job = null; }

// importFiles: uploads every item under folder ('' = the vault's root), three at a time. → the finished job
export async function importFiles(list: ImportItem[], folder: string, o: { label?: string; onchange?: () => void } = {}): Promise<Job | null> {
  if (importBusy()) return null;
  const { items, skipped } = planImport(list);
  if (!items.length && !skipped.length) return null;
  const top = topFolder(items);
  const label = o.label || top || (items.length === 1 ? items[0].path : `${items.length} files`);
  const where = top ? (folder ? `${folder}/${top}` : top) : folder;
  importer.job = newJob('files', label, where, items.length, items.reduce((n, i) => n + i.file.size, 0), skipped);
  const my = (ctl = new AbortController());
  let next = 0, sinceRefresh = 0;
  const worker = async () => {
    while (!my.signal.aborted) {
      const it = items[next++];
      if (!it) return;
      send({ t: 'start', path: it.path });
      try {
        await uploadTo(folder, it.file, { name: it.path, signal: my.signal, onp: (loaded) => send({ t: 'progress', path: it.path, loaded }) });
        send({ t: 'ok', path: it.path, size: it.file.size });
      } catch (e) {
        if ((e as ApiError).cancelled) return;
        send({ t: 'fail', path: it.path, size: it.file.size, reason: (e as Error).message });
        if ((e as ApiError).network && importer.job && importer.job.failed.length >= 3 && importer.job.imported === 0) { my.abort(); send({ t: 'error', reason: 'Can’t reach Orbithread' }); return; }
      }
      if (++sinceRefresh >= 25) { sinceRefresh = 0; o.onchange?.(); }
    }
  };
  await Promise.all([worker(), worker(), worker()]);
  send({ t: 'finish' });
  if (ctl === my) ctl = null;
  o.onchange?.();
  return importer.job;
}

// importArchive: a .zip sent to /import; the agent unpacks it (Notion ids cleaned up, .obsidian skipped).
export async function importArchive(zip: File, folder: string, o: { onchange?: () => void } = {}): Promise<Job | null> {
  if (importBusy()) return null;
  importer.job = newJob('zip', zip.name, folder, 1, zip.size);
  if (zip.size > MAX_FILE) { send({ t: 'error', reason: `${zip.name} is bigger than 512 MB. Unzip it and import the folder instead.` }); return importer.job; }
  const my = (ctl = new AbortController());
  send({ t: 'start', path: zip.name });
  try {
    const r = await importZip(folder, zip, { signal: my.signal, onp: (loaded) => { send({ t: 'progress', path: zip.name, loaded }); if (loaded >= zip.size) send({ t: 'unpacking' }); } });
    send({ t: 'zipped', folder: r.folder, imported: r.imported || 0, skipped: r.skipped || [] });
  } catch (e) {
    if (!(e as ApiError).cancelled) send({ t: 'error', reason: (e as ApiError).status === 404 ? 'Update Orbithread on this PC to import .zip files.' : (e as Error).message });
  }
  if (ctl === my) ctl = null;
  o.onchange?.();
  return importer.job;
}
