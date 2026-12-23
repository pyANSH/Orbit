// SPDX-License-Identifier: GPL-3.0-or-later
// This PC's camera as the webcam of another of your PCs (docs/PROTOCOL.md 29.8): the person sits here, the call runs
// there. GET|POST|DELETE /api/devices/{pc}/webcam, checked; its states, and the wording. Pure; covered by
// test/webcam.test.ts. Live: lib/webcam.svelte.ts. The other way (a phone's camera as this PC's webcam): medialink.ts.
import { isPC, isSelf, unpaired } from './devices';
import type { Device } from './types';

// WEBCAM_NAME: the camera call apps pick (OBS Studio's virtual camera).
export const WEBCAM_NAME = 'OBS Virtual Camera';
export const webcamPick = (name = WEBCAM_NAME) => `Pick “${name}” as the camera in your call app`;

export interface Cam { id: string; name: string }
export interface PcCamInfo { on: boolean; camera: string; error: string; supported: boolean; cameras: Cam[] | null }

// pcCamInfoOf: GET /api/devices/{pc}/webcam, checked. cameras: null unless asked for (?list=1).
export function pcCamInfoOf(v: unknown): PcCamInfo {
  const o = v && typeof v === 'object' ? (v as Record<string, any>) : {};
  const s = (x: unknown, n: number) => (typeof x === 'string' ? x.slice(0, n) : '');
  const on = o.on === true;
  return {
    on, camera: on ? s(o.camera, 200) : '', error: on ? '' : s(o.error, 300), supported: o.supported === true,
    cameras: Array.isArray(o.cameras)
      ? o.cameras.filter((c: any) => c && typeof c.id === 'string' && c.id).map((c: any) => ({ id: c.id, name: s(c.name, 200) || 'Camera' })) : null,
  };
}

// ---- the state per PC: the user's clicks + what the server says ----
export type PcCamPhase = 'off' | 'starting' | 'on' | 'stopping' | 'error';
export interface PcCam { phase: PcCamPhase; camera: string; error: string; supported: boolean; cameras: Cam[] | null }
export const PC_CAM_OFF: PcCam = { phase: 'off', camera: '', error: '', supported: false, cameras: null };
export type PcCamEv =
  | { t: 'start' } // POST in flight: the other PC may be asking its person
  | { t: 'started'; camera: string }
  | { t: 'stop' } // DELETE in flight
  | { t: 'stopped' }
  | { t: 'failed'; error: string }
  | { t: 'server'; info: PcCamInfo }; // a poll

// pcCamStep: the next state. A poll can't override a request in flight; an error stays until the next try.
export function pcCamStep(cur: PcCam, ev: PcCamEv): PcCam {
  switch (ev.t) {
    case 'start': return { ...cur, phase: 'starting', error: '' };
    case 'started': return { ...cur, phase: 'on', camera: ev.camera, error: '' };
    case 'stop': return { ...cur, phase: 'stopping', error: '' };
    case 'stopped': return { ...cur, phase: 'off', camera: '', error: '' };
    case 'failed': return { ...cur, phase: 'error', camera: '', error: ev.error || 'Something went wrong' };
    case 'server': {
      const i = ev.info, next = { ...cur, supported: i.supported, cameras: i.cameras ?? cur.cameras };
      if (cur.phase === 'starting' || cur.phase === 'stopping') return next;
      if (i.on) return { ...next, phase: 'on', camera: i.camera, error: '' };
      if (i.error) return { ...next, phase: 'error', camera: '', error: i.error };
      return cur.phase === 'error' ? next : { ...next, phase: 'off', camera: '' };
    }
  }
}

export const pcCamBusy = (c: PcCam) => c.phase === 'starting' || c.phase === 'stopping';
// pcCamPoll: ms until the next GET: quicker while the camera is on (the other PC can end it).
export const pcCamPoll = (c: PcCam) => (c.phase === 'on' ? 4000 : 15000);
// pcCamFor: another PC of yours running Orbithread, paired with this one.
export const pcCamFor = (d: Device | null | undefined, selfId: string) => !!d && isPC(d, selfId) && !isSelf(d, selfId) && !unpaired(d);
// pcCamShown: this PC can send a camera and has one (not known yet: not shown).
export const pcCamShown = (c: PcCam) => c.supported && (c.phase !== 'off' || !!c.cameras?.length);
// chosenCam: the camera picked last if it is still here, else '' (the first).
export const chosenCam = (saved: unknown, cams: Cam[] | null) => (typeof saved === 'string' && cams?.some((c) => c.id === saved) ? saved : '');

// ---- wording ---- (name: the other PC, here: "this PC")
export const pcCamLabel = (name: string, here: string) => `Use ${here}’s camera on ${name}`;
export const pcCamWait = (name: string) => `Allow it on ${name} if it asks`;
export const pcCamPick = (name: string) => `In your call app on ${name}, pick “${WEBCAM_NAME}”`;
// pcCamMic: how the microphone gets there; it names the switch in Settings (ShareMouse.svelte) by its label.
export const pcCamMic = (name: string, here: string) => `Your microphone goes there while “Play ${name}’s sound on ${here}” is on`;
export function pcCamText(c: PcCam, name: string, here: string): string {
  switch (c.phase) {
    case 'starting': return pcCamWait(name);
    case 'stopping': return 'Stopping…';
    case 'on': return `${pcCamPick(name)}. ${pcCamMic(name, here)}.`;
    case 'error': return c.error;
    default: return `For a call that runs on ${name}: apps there pick “${WEBCAM_NAME}”`;
  }
}
// pcCamSaid: what the screen viewer, whose button has no line of text, says when the state changes ('' = nothing).
export function pcCamSaid(was: PcCamPhase, c: PcCam, name: string): string {
  if (was === c.phase) return '';
  if (c.phase === 'starting') return pcCamWait(name);
  if (was === 'starting' && c.phase === 'on') return pcCamPick(name);
  if (c.phase === 'error') return was === 'off' ? '' : c.error; // off → error: it ended before the viewer opened
  return '';
}
