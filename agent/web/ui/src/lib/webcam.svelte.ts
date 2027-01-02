// SPDX-License-Identifier: GPL-3.0-or-later
// This PC's camera as another PC's webcam, live (lib/webcam.ts, PROTOCOL 29.8): one state per PC, shared by its device
// view and its screen viewer, so a start that waits for the other PC's person shows in both and outlives either.
import { untrack } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';
import { api, enc, post, type ApiError } from './api';
import type { WebcamAsk } from './medialink';
import { pref } from './prefs';
import { PC_CAM_OFF, chosenCam, pcCamBusy, pcCamInfoOf, pcCamPoll, pcCamStep, type PcCam, type PcCamEv } from './webcam';

// phone id → what this dashboard last asked of its camera (medialink.ts webcamUi): the phone's view asks, the camera's
// window needs to know when it closes.
export const webcamAsked = new SvelteMap<string, WebcamAsk>();

const cams = new SvelteMap<string, PcCam>();
export const pcCam = (id: string): PcCam => cams.get(id) ?? PC_CAM_OFF;
const step = (id: string, ev: PcCamEv) => { cams.set(id, pcCamStep(pcCam(id), ev)); };
const url = (id: string) => `/api/devices/${enc(id)}/webcam`;

const START_WAIT = 110_000; // the other PC's question, then the camera (server/webcam_send.go startCamera)
const watched = new Map<string, { n: number; timer: number; ctl: AbortController; checked?: () => void }>();
let acts = 0; // counts requests: an answer to a poll from before one says nothing about now

async function poll(id: string, list: boolean, signal: AbortSignal) {
  const at = acts;
  try {
    const info = pcCamInfoOf(await api(`${url(id)}${list ? '?list=1' : ''}`, { signal }));
    if (at === acts) step(id, { t: 'server', info });
  } catch { /* the next poll tries again; an older agent has no such page: never shown */ }
}
function schedule(id: string, after: number, list = false) {
  const w = watched.get(id);
  if (!w) return;
  clearTimeout(w.timer);
  w.timer = window.setTimeout(async () => {
    await poll(id, list, w.ctl.signal);
    if (watched.get(id) !== w) return;
    w.checked?.();
    w.checked = undefined;
    const c = pcCam(id);
    schedule(id, pcCamPoll(c), list && !c.cameras); // the cameras are listed once per opening, not on every poll
  }, after);
}
// watchPcCam: keeps PC id's state fresh until the returned function is called.
export function watchPcCam(id: string, checked?: () => void, resuming = false): () => void {
  const w = watched.get(id) ?? { n: 0, timer: 0, ctl: new AbortController() };
  if (++w.n === 1 && !resuming) untrack(() => { if (pcCam(id).phase === 'error') step(id, { t: 'stopped' }); }); // an old failure
  if (checked) w.checked = checked;
  watched.set(id, w);
  schedule(id, 0, true);
  return () => { if (--w.n === 0) { clearTimeout(w.timer); w.ctl.abort(); watched.delete(id); } };
}

// setPcCam: this PC's camera on PC id (name: for messages) on or off. On while it runs: with the camera picked now.
export async function setPcCam(id: string, name: string, on: boolean) {
  if (pcCamBusy(pcCam(id))) return;
  acts++;
  step(id, { t: on ? 'start' : 'stop' });
  try {
    if (on) {
      const camera = chosenCam(pref<unknown>('pcCam', ''), pcCam(id).cameras);
      const r = await post(url(id), camera ? { camera } : {}, { timeout: START_WAIT });
      step(id, { t: 'started', camera: typeof r.camera === 'string' ? r.camera.slice(0, 200) : '' });
    } else {
      await api(url(id), { method: 'DELETE' });
      step(id, { t: 'stopped' });
    }
  } catch (e) {
    step(id, { t: 'failed', error: (e as ApiError).timeout ? `${name} didn’t answer in time` : (e as Error).message });
  }
  acts++;
  schedule(id, pcCamPoll(pcCam(id)));
}
