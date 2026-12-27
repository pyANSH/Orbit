// SPDX-License-Identifier: GPL-3.0-or-later
// fetch wrapper for the agent's JSON API. The dashboard session is an HttpOnly cookie (PROTOCOL 19.4), so requests
// carry no key. 401 "unauthorized" = the session is gone (only a new window from the tray helps); 423 = locked.

import { noteRefusal, refusalOf } from './access';

export class ApiError extends Error {
  status: number;
  network: boolean;
  timeout: boolean;
  cancelled: boolean;
  constructor(msg: string, o: { status?: number; network?: boolean; timeout?: boolean; cancelled?: boolean } = {}) {
    super(msg);
    this.status = o.status || 0;
    this.network = !!o.network;
    this.timeout = !!o.timeout;
    this.cancelled = !!o.cancelled;
  }
}

// The app sets these once (App.svelte): what a lost or locked session does to the whole window.
export const hooks = { lost: (_msg?: string) => {}, locked: () => {} };

export interface ApiOpts { method?: string; body?: unknown; timeout?: number; raw?: boolean; signal?: AbortSignal }

// api: JSON in, JSON out. raw = don't trigger the session hooks (boot and lock screen handle errors themselves).
export async function api<T = any>(path: string, { method = 'GET', body, timeout = 10000, raw = false, signal }: ApiOpts = {}): Promise<T> {
  const ctl = new AbortController(), t = setTimeout(() => ctl.abort(), timeout), stop = () => ctl.abort();
  signal?.addEventListener('abort', stop);
  let res: Response, data: any = null;
  try {
    res = await fetch(path, {
      method, cache: 'no-store', credentials: 'same-origin', signal: ctl.signal,
      headers: body !== undefined ? { 'Content-Type': body instanceof Blob ? body.type : 'application/json' } : undefined,
      body: body === undefined ? undefined : body instanceof Blob ? body : JSON.stringify(body), // a file goes as it is
    });
    data = await res.json().catch(() => null);
  } catch {
    const cancelled = !!signal?.aborted;
    throw new ApiError(cancelled ? 'Cancelled' : ctl.signal.aborted ? 'No answer in time' : 'Can’t reach Orbithread',
      { network: true, cancelled, timeout: !cancelled && ctl.signal.aborted });
  } finally {
    clearTimeout(t);
    signal?.removeEventListener('abort', stop);
  }
  if (!res.ok) {
    if (res.status === 403) noteRefusal(refusalOf(data)); // another Windows PC's permission: the toast offers to ask for it
    const err = new ApiError(typeof data?.error === 'string' ? data.error : `Orbithread couldn’t do that (${res.status}). Try again.`, { status: res.status });
    if (!raw && res.status === 401 && data?.error === 'unauthorized') hooks.lost();
    if (!raw && res.status === 423) hooks.locked();
    throw err;
  }
  return (data ?? {}) as T;
}

export const post = <T = any>(path: string, body: unknown = {}, o: ApiOpts = {}) => api<T>(path, { ...o, method: 'POST', body });
export const enc = encodeURIComponent;
