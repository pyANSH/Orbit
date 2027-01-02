// SPDX-License-Identifier: GPL-3.0-or-later
// File transfers (PROTOCOL 43): the dashboard's uploads go to this PC in resumable parts (a dropped connection or a
// restart of Orbit goes on from the bytes already there), then POST /api/transfers/send hands them to the device —
// at once, or queued while it is offline. GET /api/transfers lists what is being received, what waits for a device
// and what other devices are fetching from here; each row has Cancel.
import { api, enc, hooks, post } from './api';
import { fromDrop, fromFileList, topFolder } from './vaultImport.svelte';
import { saver } from './saver.svelte';
import { slowMs } from './saver';
import { toast } from './ui.svelte';

export const MAX_FILE = 8 * 1024 ** 3; // the agent's maxFile
export const MAX_FOLDER_FILES = 10000;
export const CHUNK = 16 * 1024 ** 2; // one PUT; a drop costs at most this much again

export interface InTransfer { id: string; dir: 'in'; from: string; fromId: string; name: string; folder?: string; size: number; done: number; state: 'receiving' | 'paused'; error?: string; next?: string }
export interface Queued { id: string; to: string; toName: string; name: string; count: number; size: number; created: string; sending: boolean }
export interface OutFile { id: string; to: string; name: string; size: number; done: number; active: boolean }
export interface Upload { key: number; to: string; toName: string; label: string; total: number; done: number; files: number; cur: number; ctl: AbortController }

export const xfer = $state({ error: '', incoming: [] as InTransfer[], queue: [] as Queued[], outgoing: [] as OutFile[], uploads: [] as Upload[] });

export interface SendItem { file: File; path: string } // path: "Trip/day 1/a.jpg" inside a folder, else the name

// plan: what a list of picked or dropped files becomes — one folder send (they all share a top folder) or loose
// files; files over 8 GB and folders past 10,000 files are refused up front.
export function plan(items: SendItem[]): { folder: string; items: { file: File; rel: string }[]; refused: string[] } {
  const refused: string[] = [];
  const folder = items.length ? topFolder(items) : '';
  const ok: { file: File; rel: string }[] = [];
  for (const it of items) {
    if (it.file.size > MAX_FILE) { refused.push(`${it.path} is larger than 8 GB`); continue; }
    // a backslash in a name (macOS, Linux) becomes '_': receivers refuse backslashes in a folder path
    ok.push({ file: it.file, rel: folder ? it.path.slice(folder.length + 1).replaceAll('\\', '_') : '' });
  }
  if (folder && ok.length > MAX_FOLDER_FILES) return { folder, items: [], refused: [`${folder} has more than ${MAX_FOLDER_FILES} files: zip it first`] };
  return { folder, items: ok, refused };
}

// nextRange: the bytes of one PUT from offset.
export const nextRange = (offset: number, size: number, chunk = CHUNK) => ({ start: offset, end: Math.min(size, offset + chunk) });

// backoff before retry n (1, 2, 4 … 15 s).
export const backoff = (n: number) => Math.min(15000, 1000 * 2 ** Math.max(0, n - 1));

function putPart(id: string, file: File, start: number, end: number, signal: AbortSignal, onp: (sent: number) => void): Promise<{ status: number; body: any }> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open('PUT', `/api/uploads/${enc(id)}?offset=${start}`);
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => onp(e.loaded);
    x.onload = () => {
      let j: any = null;
      try { j = JSON.parse(x.responseText); } catch { /* not JSON */ }
      if (x.status === 401 && j?.error === 'unauthorized') hooks.lost();
      resolve({ status: x.status, body: j });
    };
    x.onerror = () => reject(new Error('Can’t reach Orbithread'));
    x.onabort = () => reject(new DOMException('Cancelled', 'AbortError'));
    signal.addEventListener('abort', () => x.abort(), { once: true });
    x.send(file.slice(start, end));
  });
}

const sleep = (ms: number, signal: AbortSignal) => new Promise<void>((ok, no) => {
  const t = setTimeout(ok, ms);
  signal.addEventListener('abort', () => { clearTimeout(t); no(new DOMException('Cancelled', 'AbortError')); }, { once: true });
});

// uploadResumable sends one file to this PC in parts; onp gets the bytes there so far. → {fileId, name, size}
export async function uploadResumable(file: File, signal: AbortSignal, onp: (done: number) => void): Promise<{ fileId: string; name: string; size: number }> {
  const up = await post<{ uploadId: string; offset: number; size: number }>('/api/uploads', { name: file.name, size: file.size }, { signal });
  const id = up.uploadId;
  let off = up.offset || 0, fails = 0;
  try {
    while (off < file.size) {
      const { start, end } = nextRange(off, file.size);
      let r: { status: number; body: any };
      try {
        r = await putPart(id, file, start, end, signal, (s) => onp(start + s));
      } catch (e) {
        if ((e as Error).name === 'AbortError') throw e;
        r = { status: 0, body: null };
      }
      if (r.status === 200 && typeof r.body?.offset === 'number') { off = r.body.offset; fails = 0; onp(off); continue; }
      if (r.status === 409 && typeof r.body?.offset === 'number') { off = r.body.offset; continue; } // the PC has another offset
      if (r.status === 413 || r.status === 507 || r.status === 429 || r.status === 404) throw new Error(r.body?.error || `Upload failed (${r.status})`);
      // dropped (Orbit restarting, a stall): ask where it stands, then go on from there
      if (++fails > 8) throw new Error(r.body?.error || 'Can’t reach Orbithread');
      await sleep(backoff(fails), signal);
      try {
        const st = await api<{ offset: number }>(`/api/uploads/${enc(id)}`, { signal, timeout: 10000 });
        off = st.offset;
      } catch (e) { if ((e as Error).name === 'AbortError' || signal.aborted) throw e; }
    }
    for (let n = 1; ; n++) {
      try { return await post(`/api/uploads/${enc(id)}/done`, {}, { signal, timeout: 300000 }); }
      catch (e) { if (signal.aborted || n >= 4) throw e; await sleep(backoff(n), signal); }
    }
  } catch (e) {
    if (signal.aborted) api(`/api/uploads/${enc(id)}`, { method: 'DELETE' }).catch(() => {});
    throw e;
  }
}

let seq = 0;

// sendItems uploads the files (in parts) and hands them to device `to`: sent now, or waiting for it while offline.
export async function sendItems(to: string, toName: string, items: SendItem[], os?: string) {
  const p = plan(items);
  for (const r of p.refused) toast(r, { error: true });
  if (!p.items.length) return;
  const total = p.items.reduce((n, it) => n + it.file.size, 0);
  const label = p.folder || (p.items.length === 1 ? p.items[0].file.name : `${p.items.length} files`);
  const u: Upload = { key: ++seq, to, toName, label, total, done: 0, files: p.items.length, cur: 0, ctl: new AbortController() };
  xfer.uploads.push(u);
  const row = () => xfer.uploads.find((x) => x.key === u.key);
  const files: { fileId: string; rel?: string }[] = [];
  try {
    let before = 0;
    for (const it of p.items) {
      const r = await uploadResumable(it.file, u.ctl.signal, (d) => { const x = row(); if (x) x.done = before + d; });
      before += it.file.size;
      const x = row();
      if (x) x.cur++;
      files.push({ fileId: r.fileId, ...(p.folder ? { rel: it.rel } : {}) });
    }
    const r = await post<{ sent?: number; queued?: boolean }>('/api/transfers/send', { to, folder: p.folder, files });
    toast(r.queued && os === 'ios' ? 'Waiting for iPhone. Open Orbithread on it.' : r.queued ? `Waiting for ${toName} · ${label} goes when it’s back` : `Sent ${label} to ${toName}`);
  } catch (e) {
    if ((e as Error).name !== 'AbortError' && !u.ctl.signal.aborted) toast((e as Error).message, { error: true });
    else toast(`Stopped sending ${label}`);
  } finally {
    xfer.uploads = xfer.uploads.filter((x) => x.key !== u.key);
    refreshTransfers();
  }
}

// sendFileList: an <input type=file> pick (webkitdirectory gives a folder's paths).
export const sendFileList = (to: string, toName: string, files: FileList | File[] | null | undefined, os?: string) =>
  sendItems(to, toName, fromFileList(files ? [...files] : []).map((i) => ({ file: i.file, path: i.path })), os);

// sendDrop: dropped files and folders. The entries are taken before the first await.
export async function sendDrop(to: string, toName: string, dt: DataTransfer | null, os?: string) {
  const items = await fromDrop(dt);
  return sendItems(to, toName, items.map((i) => ({ file: i.file, path: i.path })), os);
}

// ---- the list ------------------------------------------------------------------------------------------------

let timer = 0, inflight = false;

export async function refreshTransfers() {
  if (inflight) return;
  inflight = true;
  try {
    const r = await api<{ incoming: InTransfer[]; queue: Queued[]; outgoing: OutFile[] }>('/api/transfers', { timeout: 8000 });
    xfer.incoming = r.incoming || [];
    xfer.queue = r.queue || [];
    xfer.outgoing = r.outgoing || [];
    xfer.error = '';
  } catch (e) { xfer.error = (e as Error).message; } finally { inflight = false; }
}

export const busy = () => xfer.uploads.length > 0 || xfer.incoming.some((t) => t.state === 'receiving') || xfer.outgoing.some((o) => o.active) || xfer.queue.some((q) => q.sending);

// watchTransfers polls while the page shows: every 2 s while something moves, else every 15 s. → stop
export function watchTransfers(): () => void {
  let stop = false;
  const tick = async () => {
    if (stop) return;
    if (document.visibilityState === 'visible') await refreshTransfers();
    timer = window.setTimeout(tick, slowMs(busy() ? 2000 : 15000, saver.on));
  };
  tick();
  return () => { stop = true; clearTimeout(timer); };
}

export async function cancelTransfer(id: string) {
  try { await api(`/api/transfers/${enc(id)}`, { method: 'DELETE' }); } catch (e) { toast((e as Error).message, { error: true }); }
  refreshTransfers();
}

export function cancelUpload(key: number) {
  xfer.uploads.find((u) => u.key === key)?.ctl.abort();
}

export const pct = (done: number, size: number) => (size > 0 ? Math.min(100, Math.floor((done / size) * 100)) : 0);
