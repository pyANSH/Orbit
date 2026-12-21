// SPDX-License-Identifier: GPL-3.0-or-later
// Developer flow (docs/PROTOCOL.md 28): run a PC's saved commands with their output, open its shared localhost
// ports here, get told when a program on this PC finishes, and the "wake to coding" shortcut (code:…).
import { api, enc, hooks, post } from './api';

// ---- streams ----

export class StreamError extends Error {
  status: number;
  constructor(msg: string, status = 0) { super(msg); this.status = status; }
}

// stream: POST path and hand each decoded chunk to onChunk until the answer ends (or signal aborts it).
export async function stream(path: string, body: unknown, onChunk: (s: string) => void, signal?: AbortSignal, onHead?: (h: Headers) => void): Promise<void> {
  let res: Response;
  try {
    res = await fetch(path, {
      method: 'POST', cache: 'no-store', credentials: 'same-origin', signal,
      headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new StreamError(signal?.aborted ? 'Stopped' : 'Can’t reach Orbithread');
  }
  if (!res.ok) {
    const data = await res.json().catch(() => null);
    if (res.status === 401 && data?.error === 'unauthorized') hooks.lost();
    if (res.status === 423) hooks.locked();
    throw new StreamError(typeof data?.error === 'string' ? data.error : `Orbithread couldn’t do that (${res.status}). Try again.`, res.status);
  }
  onHead?.(res.headers);
  const rd = res.body?.getReader();
  if (!rd) { onChunk(await res.text()); return; }
  const dec = new TextDecoder();
  try {
    for (;;) {
      const { done, value } = await rd.read();
      if (done) break;
      onChunk(dec.decode(value, { stream: true }));
    }
    const tail = dec.decode();
    if (tail) onChunk(tail);
  } catch {
    if (!signal?.aborted) throw new StreamError('The connection was lost');
  }
}

// ---- commands with output (28.1) ----

export const MAX_OUT = 1 << 20; // what the sheet keeps, as the agent does

// splitFinal: a finished command stream → its output and the last line ({"exit":N} | {"started":true}), if any.
export function splitFinal(text: string): { out: string; end: { exit?: number; started?: boolean; stopped?: boolean } | null } {
  const t = text.endsWith('\n') ? text.slice(0, -1) : text;
  const i = t.lastIndexOf('\n'), last = t.slice(i + 1);
  if (/^\{"(exit|started)"/.test(last)) {
    try { return { out: i < 0 ? '' : t.slice(0, i + 1), end: JSON.parse(last) }; } catch { /* output that looks like it */ }
  }
  return { out: text, end: null };
}

// keepTail: at most max characters of s, cut at a line start.
export function keepTail(s: string, max = MAX_OUT): string {
  if (s.length <= max) return s;
  const cut = s.slice(s.length - max), nl = cut.indexOf('\n');
  return nl >= 0 && nl < 4096 ? cut.slice(nl + 1) : cut;
}

export interface Seg { t: string; c?: string; b?: boolean }
const SGR = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'];
// ansiSegments: text with basic SGR colours (30–37, 90–97, bold, resets) as styled pieces; every other escape
// sequence is dropped.
export function ansiSegments(text: string): Seg[] {
  const out: Seg[] = [];
  let c: string | undefined, b = false, last = 0;
  // eslint-disable-next-line no-control-regex
  const re = /\x1b\[([0-9;]*)([A-Za-z])|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]|\r(?!\n)/g;
  const push = (t: string) => {
    if (!t) return;
    const p = out[out.length - 1];
    if (p && p.c === c && !!p.b === b) p.t += t;
    else out.push({ t, ...(c ? { c } : {}), ...(b ? { b } : {}) });
  };
  for (let m = re.exec(text); m; m = re.exec(text)) {
    push(text.slice(last, m.index));
    last = re.lastIndex;
    if (m[2] !== 'm') continue;
    for (const n of (m[1] || '0').split(';').map(Number)) {
      if (n === 0) { c = undefined; b = false; }
      else if (n === 1) b = true;
      else if (n === 22) b = false;
      else if (n === 39) c = undefined;
      else if (n >= 30 && n <= 37) c = SGR[n - 30];
      else if (n >= 90 && n <= 97) c = 'bright-' + SGR[n - 90];
    }
  }
  push(text.slice(last));
  return out;
}

// runCommand streams dev's saved command; onJob gets the run's id (X-Orbit-Job) when it has one (output commands).
export const runCommand = (dev: string, name: string, onChunk: (s: string) => void, signal?: AbortSignal, onJob?: (id: string) => void) =>
  stream(`/api/devices/${enc(dev)}/commands/${enc(name)}/run`, undefined, onChunk, signal, (h) => { const j = h.get('X-Orbit-Job'); if (j && onJob) onJob(j); });
export const stopCommand = (dev: string, job: string) => post(`/api/devices/${enc(dev)}/commands/jobs/${enc(job)}/stop`);


// ---- watch a process (28.3) ----

export interface ProcWatch { id: string; name: string; since: string }
export const listProcs = () => api<{ procs: { name: string; count: number }[] }>('/api/procs');
export const procWatches = () => api<{ watches: ProcWatch[] }>('/api/procs/watch');
export const watchProc = (name: string) => post<ProcWatch>('/api/procs/watch', { name });
export const unwatchProc = (id: string) => api(`/api/procs/watch/${enc(id)}`, { method: 'DELETE' });

// ---- wake to coding (28.4) ----

export interface CodeStep { step?: 'wake' | 'wait' | 'launch' | 'screen'; sec?: number; command?: string; ok?: boolean; launched?: boolean; error?: string }

// codeText: a progress line in words, for the shortcut's second line.
export function codeText(s: CodeStep): string {
  switch (s.step) {
    case 'wake': return 'Waking…';
    case 'wait': return `Waiting for it · ${s.sec || 0} s`;
    case 'launch': return `Starting ${s.command || 'the app'}…`;
    case 'screen': return 'Opening the screen…';
  }
  return '';
}

// codeProgress: shortcut id → what it is doing now (Home shows it instead of the device line).
export const codeProgress = $state({} as Record<string, string>);

// runCode: wake dev if needed, start app there, then open (the screen viewer on the app). Throws with the reason.
export async function runCode(id: string, dev: string, app: string, open: () => void): Promise<void> {
  let buf = '', end: CodeStep | null = null;
  codeProgress[id] = 'Starting…';
  try {
    await stream(`/api/devices/${enc(dev)}/code`, { app }, (chunk) => {
      buf += chunk;
      for (let i = buf.indexOf('\n'); i >= 0; i = buf.indexOf('\n')) {
        const line = buf.slice(0, i);
        buf = buf.slice(i + 1);
        let st: CodeStep;
        try { st = JSON.parse(line); } catch { continue; }
        if (st.ok || st.error) end = st;
        else codeProgress[id] = codeText(st);
      }
    });
  } finally {
    delete codeProgress[id];
  }
  const e = end as CodeStep | null;
  if (!e) throw new Error('No answer from Orbithread');
  if (e.error) throw new Error(e.error);
  open();
}
