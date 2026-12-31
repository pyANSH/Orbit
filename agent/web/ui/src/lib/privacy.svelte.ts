// SPDX-License-Identifier: GPL-3.0-or-later
// Shared by the bar, widgets, settings and palette. Each live connection needs a current snapshot
// because privacy changes while hidden are not replayed in the stream's hello.
import { api, type ApiError } from './api';
import { hoursLabel, normPrivacy, type PrivacyView } from './privacy';
import { toast } from './ui.svelte';

// ask: the question turning Orbit off raised during a meeting (PUT /api/pause answers 409 with "meeting"), shown
// where Pause is until answered.
export const priv = $state({ v: null as PrivacyView | null, busy: false, ask: '' });

// onPrivacyEvent: one stream event (store.svelte.ts handle()). "hello" may carry it as "privacy".
export function onPrivacyEvent(type: string, data: unknown) {
  if (type === 'privacy') { const v = normPrivacy(data); if (v) priv.v = v; }
  else if (type === 'hello' && data && typeof data === 'object') { const v = normPrivacy((data as Record<string, unknown>).privacy); if (v) priv.v = v; }
}

let loading: Promise<void> | null = null;
// Forget the old answer before restoring visibility. An earlier request must never uncover this window.
export function forgetPrivacy() { loading = null; priv.v = null; }
export function loadPrivacy(force = false): Promise<void> {
  if (loading && !force) return loading;
  const before = priv.v;
  const request = api('/api/privacy', { timeout: 8000 }).then((r) => {
    const v = normPrivacy(r);
    if (v && loading === request && priv.v === before) priv.v = v;
  }).catch(() => { if (loading === request) loading = null; });
  return loading = request;
}

async function send(path: string, method: string, body: unknown, msg: (v: PrivacyView) => string): Promise<boolean> {
  if (priv.busy) return false;
  priv.busy = true;
  try {
    const v = normPrivacy(await api(path, { method, body }));
    if (v) priv.v = v;
    if (v) toast(msg(v));
    return true;
  } catch (e) { toast((e as Error).message, { error: true }); return false; }
  finally { priv.busy = false; }
}

export const setPrivacy = (on: boolean) =>
  send('/api/privacy', 'PUT', { on }, (v) => (!v.on ? 'Privacy mode off' : on ? 'Privacy mode on' : 'Privacy mode stays on while you share your screen'));
export const togglePrivacy = () => setPrivacy(!priv.v?.on);
export const setPrivacyAuto = (auto: boolean) =>
  send('/api/privacy', 'PUT', { auto }, () => (auto ? 'Privacy mode turns on when you share your screen' : 'Privacy mode won’t turn on by itself'));
export const pause = (hours: number) => send('/api/pause', 'PUT', { hours }, () => `Orbithread paused for ${hoursLabel(hours)}`);
export const resume = () => send('/api/pause', 'DELETE', undefined, () => 'Orbithread is back on');

// turnOff: "Turn Orbit off" (until turned on). During a meeting the agent asks first: the question waits in priv.ask
// and turnOff(true) stops the meeting too. Answers whether Orbit is off now.
export async function turnOff(stop = false): Promise<boolean> {
  if (priv.busy) return false;
  priv.busy = true;
  try {
    const v = normPrivacy(await api('/api/pause', { method: 'PUT', body: stop ? { off: true, stop: true } : { off: true } }));
    if (v) priv.v = v;
    priv.ask = '';
    toast('Orbithread is off');
    return true;
  } catch (e) {
    if ((e as ApiError).status === 409) priv.ask = (e as Error).message;
    else toast((e as Error).message, { error: true });
    return false;
  } finally { priv.busy = false; }
}
export const turnOn = () => send('/api/pause', 'DELETE', undefined, () => 'Orbithread is on');
