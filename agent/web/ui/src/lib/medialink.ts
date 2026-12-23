// SPDX-License-Identifier: GPL-3.0-or-later
// Phone ↔ PC media (docs/PROTOCOL.md 29): what this PC's dashboard shows on a paired phone's view — the four link
// kinds (mic, listen, speakers, camera), their waiting / on / error states (a small state machine fed by the user's
// clicks and by polling GET /api/devices/{id}/link), the phone's camera as this PC's webcam (29.8), its rotation, and
// "Screenshots from phones".
// Pure; covered by test/medialink.test.ts. The camera viewer parses its stream with screen/stream.ts videoParser.
import type { VConfig } from '../screen/stream';
import { WEBCAM_NAME, webcamPick } from './webcam';

export type LinkKind = 'mic' | 'listen' | 'speakers' | 'camera';
export const LINK_KINDS: LinkKind[] = ['mic', 'listen', 'speakers', 'camera'];
const isKind = (k: unknown): k is LinkKind => typeof k === 'string' && (LINK_KINDS as string[]).includes(k);

// ---- the server's view (29.3) ----
// webcam (camera only): it is this PC's webcam now.
export interface LinkInfo { on: boolean; waiting: boolean; since?: string; error?: string; low?: boolean; webcam?: boolean }
// WebcamInfo: whether this PC can show a phone's camera to its apps; hint: what to install first (supported, not ready).
export interface WebcamInfo { supported: boolean; ready: boolean; name: string; hint: string }
export interface LinkState { cable: string; loopback: boolean; webcam: WebcamInfo; links: Partial<Record<LinkKind, LinkInfo>> }

function webcamInfoOf(v: unknown): WebcamInfo {
  const o = v && typeof v === 'object' ? (v as Record<string, unknown>) : {};
  const s = (x: unknown, n: number) => (typeof x === 'string' ? x.slice(0, n) : '');
  const supported = o.supported === true;
  return { supported, ready: supported && o.ready === true, name: s(o.name, 100) || WEBCAM_NAME, hint: s(o.hint, 300) };
}

// linkStateOf: GET /api/devices/{id}/link, checked (it describes another device's choices).
export function linkStateOf(v: unknown): LinkState {
  const o = v && typeof v === 'object' ? (v as Record<string, any>) : {};
  const links: LinkState['links'] = {};
  const raw = o.links && typeof o.links === 'object' && !Array.isArray(o.links) ? o.links : {};
  for (const k of Object.keys(raw)) {
    const l = raw[k];
    if (!isKind(k) || !l || typeof l !== 'object') continue;
    links[k] = {
      on: l.on === true, waiting: l.waiting === true && l.on !== true,
      ...(typeof l.since === 'string' && l.since ? { since: l.since } : {}),
      ...(typeof l.error === 'string' && l.error ? { error: l.error.slice(0, 300) } : {}),
      ...(l.low === true ? { low: true } : {}),
      ...(k === 'camera' && l.webcam === true ? { webcam: true } : {}),
    };
  }
  return { cable: typeof o.cable === 'string' ? o.cable.slice(0, 100) : '', loopback: o.loopback === true, webcam: webcamInfoOf(o.webcam), links };
}

// ---- the dashboard's state per kind: the user's clicks + what the server says ----
export type Phase = 'off' | 'starting' | 'waiting' | 'on' | 'stopping' | 'error';
export interface LinkUi { phase: Phase; error?: string; since?: string; low?: boolean }
export type LinkEv =
  | { t: 'start' } // the user asked (POST in flight)
  | { t: 'started' } // POST → {"waiting":true}
  | { t: 'failed'; error: string } // POST / DELETE failed
  | { t: 'stop' } // DELETE in flight
  | { t: 'stopped' } // DELETE done
  | { t: 'dismiss' } // the user closed an error
  | { t: 'server'; info: LinkInfo | undefined; phone: string; kind?: LinkKind }; // a poll
export const LINK_OFF: LinkUi = { phase: 'off' };

// linkStep: the next state. While a request is in flight the poll can't override it; a link that stops waiting
// without starting (ticket ran out, the phone refused without saying why) turns into an error so the user sees it —
// except the camera, whose viewer says why itself (and stops it when closed while still waiting).
export function linkStep(cur: LinkUi, ev: LinkEv): LinkUi {
  switch (ev.t) {
    case 'start': return { phase: 'starting', low: cur.low };
    case 'started': return cur.phase === 'starting' ? { phase: 'waiting', low: cur.low } : cur;
    case 'failed': return { phase: 'error', error: ev.error || 'Something went wrong', low: cur.low };
    case 'stop': return { phase: 'stopping', low: cur.low };
    case 'stopped': return { phase: 'off', low: cur.low };
    case 'dismiss': return cur.phase === 'error' ? { phase: 'off', low: cur.low } : cur;
    case 'server': {
      if (cur.phase === 'starting' || cur.phase === 'stopping') return cur;
      const i = ev.info;
      if (i?.on) return { phase: 'on', since: i.since, low: i.low ?? cur.low };
      if (i?.waiting) return { phase: 'waiting', low: i.low ?? cur.low };
      if (i?.error) return { phase: 'error', error: i.error, low: cur.low };
      if (cur.phase === 'waiting' && ev.kind !== 'camera') return { phase: 'error', error: `${ev.phone || 'The phone'} didn’t start it`, low: cur.low };
      if (cur.phase === 'error') return cur; // shown until the user retries or closes it
      return { phase: 'off', low: cur.low };
    }
  }
}

// pollEvery: ms until the next GET …/link: quick while the phone is being asked, slower while a link runs (to see the
// phone's own Stop), slow otherwise (links the phone or the island started).
export function pollEvery(states: LinkUi[]): number {
  if (states.some((s) => s.phase === 'starting' || s.phase === 'waiting')) return 1500;
  if (states.some((s) => s.phase === 'on' || s.phase === 'stopping')) return 4000;
  return 15000;
}
export const busy = (s: LinkUi) => s.phase === 'starting' || s.phase === 'stopping';
export const active = (s: LinkUi) => s.phase === 'on' || s.phase === 'waiting';

// linkBody: POST /api/devices/{id}/link (29.3). start with webcam: the camera starts as this PC's webcam; op webcam: the
// running camera becomes it, or no longer is.
export function linkBody(kind: LinkKind, op: 'start' | 'switch' | 'torch' | 'webcam', o: { low?: boolean; facing?: 'front' | 'back'; on?: boolean; webcam?: boolean } = {}) {
  const b: Record<string, unknown> = { kind, op };
  if (op === 'start' && kind === 'listen' && o.low) b.low = true;
  if (op === 'start' && kind === 'camera' && o.webcam) b.webcam = true;
  if ((op === 'switch' || (op === 'start' && kind === 'camera')) && o.facing) b.facing = o.facing;
  if (op === 'torch' || op === 'webcam') b.on = !!o.on;
  return b;
}

// ---- the phone's camera as this PC's webcam (29.8) ----
// WebcamAsk: what this dashboard last asked of a phone's camera: '' = nothing (or only to see it), 'asked' = to be the
// webcam, 'on' = it has been the webcam since.
export type WebcamAsk = '' | 'asked' | 'on';
export interface WebcamUi { phase: 'off' | 'waiting' | 'on' | 'error'; error?: string }
// webcamUi: the webcam's row and the camera's row above it. A camera started to be the webcam says why it didn't run
// (or ended) on the webcam's row: "Try again" on the camera's row only opens its window.
export function webcamUi(cam: LinkUi, link: LinkInfo | undefined, asked: WebcamAsk): { camera: LinkUi; webcam: WebcamUi } {
  if (cam.phase === 'on') {
    if (link?.webcam) return { camera: cam, webcam: { phase: 'on' } };
    if (link?.error) return { camera: cam, webcam: { phase: 'error', error: link.error } };
    return { camera: cam, webcam: { phase: asked === 'asked' ? 'waiting' : 'off' } };
  }
  if (asked === 'asked' && (cam.phase === 'starting' || cam.phase === 'waiting')) return { camera: cam, webcam: { phase: 'waiting' } };
  if (asked && cam.phase === 'error') return { camera: { phase: 'off', low: cam.low }, webcam: { phase: 'error', error: cam.error } };
  return { camera: cam, webcam: { phase: 'off' } };
}
// keepsCamera: closing the camera's window leaves it on: it is the webcam, or the phone is being asked for that.
export const keepsCamera = (link: LinkInfo | undefined, asked: WebcamAsk) => !!link && (link.webcam === true || (link.waiting && asked === 'asked'));

// ---- wording ----
// cableHint: the virtual cable's install hint (29.2), for this PC's name: VB-CABLE, or BlackHole on a Mac.
export const cableHint = (pc: string, mac = false) => mac
  ? `Install BlackHole on ${pc || 'this Mac'} (free, existential.audio/blackhole), then pick “BlackHole 2ch” as the microphone in your call app`
  : `Install VB-CABLE on ${pc || 'this PC'} (free, vb-audio.com/Cable), then pick “CABLE Output” as the microphone in your call app`;
export const CABLE_URL = 'https://vb-audio.com/Cable/';
export const BLACKHOLE_URL = 'https://existential.audio/blackhole/';
// cableMic: the microphone apps pick while the phone's mic plays into the cable.
const cableMic = (mac: boolean) => (mac ? '“BlackHole 2ch”' : '“CABLE Output”');

export interface LinkText { label: string; icon: string; sub: string; on: string }
// linkText: a row's label and lines, for the phone's and this PC's names.
export function linkText(kind: LinkKind, phone: string, pc: string, mac = false): LinkText {
  const p = phone || 'the phone', h = pc || 'this PC';
  switch (kind) {
    case 'mic': return { label: `Use ${p} as ${h}’s mic`, icon: 'mic', sub: `For calls and recordings here: apps pick ${cableMic(mac)} as their microphone`, on: `${p}’s mic is ${h}’s ${cableMic(mac)}` };
    case 'listen': return { label: `Play ${h}’s audio on ${p}`, icon: 'headphones', sub: `What ${h} plays, on ${p}’s speaker or headphones`, on: `${h}’s audio plays on ${p}` };
    case 'speakers': return { label: `Play ${p}’s audio here`, icon: 'speaker', sub: `${p}’s sound on ${h}’s speakers (Android 10+; the phone asks once)`, on: `${p}’s audio plays on ${h}` };
    default: return { label: `Open ${p}’s camera`, icon: 'camera', sub: 'In a window here', on: `${p}’s camera is open` };
  }
}
// webcamText: the label and line of the row that makes the phone's camera this PC's webcam.
export function webcamText(u: WebcamUi, w: WebcamInfo, phone: string, here: string): { label: string; sub: string } {
  const label = `Use ${phone || 'the phone'} as ${here || 'this PC'}’s webcam`;
  switch (u.phase) {
    case 'on': return { label, sub: webcamPick(w.name) };
    case 'waiting': return { label, sub: 'Starts when the camera does' };
    case 'error': return { label, sub: u.error || 'Something went wrong' };
    default: return { label, sub: w.ready ? `For calls here: apps pick “${w.name}” as their camera` : w.hint || `Needs OBS Studio on ${here || 'this PC'}` };
  }
}
export const OBS_URL = 'https://obsproject.com/';
// waitText: what a waiting row says.
export const waitText = (kind: LinkKind, phone: string) =>
  kind === 'listen' ? `Starting on ${phone}…` : kind === 'speakers' ? `Waiting for ${phone} · allow sharing its audio there` : `Waiting for ${phone} · allow it on the phone`;
// unavailable: why a kind can't start on this PC ('' = it can).
export function unavailable(kind: LinkKind, st: Pick<LinkState, 'cable' | 'loopback'> | null, pc: string, mac = false): string {
  if (!st) return '';
  if (kind === 'mic' && !st.cable) return cableHint(pc, mac);
  if (kind === 'listen' && !st.loopback) return `${pc || 'This PC'} can’t capture what it plays`;
  return '';
}

// ---- camera (29.2): the config record's extra fields, rotation ----
export type Rotation = 0 | 90 | 180 | 270;
export interface CamConfig extends VConfig { facing: 'front' | 'back'; torch: boolean; torchAvailable: boolean; rotation: Rotation }
export function normRotation(v: unknown): Rotation {
  const n = ((Math.round(Number(v) / 90) * 90) % 360 + 360) % 360;
  return Number.isFinite(n) ? (n as Rotation) : 0;
}
// camConfig: a type 1 record (already parsed by videoParser) with the camera's fields checked.
export function camConfig(cf: VConfig): CamConfig {
  const c = cf as VConfig & Record<string, unknown>;
  return { ...c, facing: c.facing === 'front' ? 'front' : 'back', torch: c.torch === true, torchAvailable: c.torchAvailable === true, rotation: normRotation(c.rotation) };
}
// rotatedSize: the upright picture's size for a w×h frame turned rot degrees clockwise.
export const rotatedSize = (w: number, h: number, rot: Rotation) => (rot === 90 || rot === 270 ? { w: h, h: w } : { w, h });
// rotationTransform: the canvas transform [a, b, c, d, e, f] that draws a w×h frame at (0,0) turned rot clockwise
// into a canvas of rotatedSize(w, h, rot).
export function rotationTransform(rot: Rotation, w: number, h: number): [number, number, number, number, number, number] {
  switch (rot) {
    case 90: return [0, 1, -1, 0, h, 0];
    case 180: return [-1, 0, 0, -1, w, h];
    case 270: return [0, -1, 1, 0, 0, w];
    default: return [1, 0, 0, 1, 0, 0];
  }
}
export const otherFacing = (f: 'front' | 'back'): 'front' | 'back' => (f === 'front' ? 'back' : 'front');

// snapshotName: a PNG file name for a camera snapshot, safe on Windows.
export function snapshotName(phone: string, at: Date): string {
  const p = (n: number) => String(n).padStart(2, '0');
  const stamp = `${at.getFullYear()}-${p(at.getMonth() + 1)}-${p(at.getDate())} ${p(at.getHours())}-${p(at.getMinutes())}-${p(at.getSeconds())}`;
  // bidi / zero-width controls out too: "Pixel\u202egnp.exe" must not display as a different extension
  // eslint-disable-next-line no-control-regex
  const name = String(phone || 'Phone').replace(/[\x00-\x1f\x7f<>:"/\\|?*\u200b-\u200f\u202a-\u202e\u2066-\u2069\ufeff]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, 60).replace(/[. ]+$/, '') || 'Phone';
  return `${name} camera ${stamp}.png`;
}

// ---- Files and photos → Save files to (GET|PUT /api/files/folder; an older agent: /api/phone/screenshots) ----
export interface FolderPrefs { folder: string; defaultFolder: string }
export function folderPrefsOf(v: unknown): FolderPrefs {
  const o = v && typeof v === 'object' ? (v as Record<string, any>) : {};
  const s = (x: unknown) => (typeof x === 'string' ? x.slice(0, 1000) : '');
  return { folder: s(o.folder), defaultFolder: s(o.defaultFolder) };
}
// isDefaultFolder: the folder in use is the default one ("" or the same path).
export const isDefaultFolder = (p: FolderPrefs) => !p.folder || (!!p.defaultFolder && p.folder.toLowerCase() === p.defaultFolder.toLowerCase());
// absPath: an absolute Windows (C:\… or \\server\share) or POSIX path.
export const absPath = (s: string) => /^(?:[a-zA-Z]:[\\/]|\\\\[^\\]+\\[^\\]+|\/)/.test(s.trim());
