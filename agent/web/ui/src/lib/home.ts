// SPDX-License-Identifier: GPL-3.0-or-later
// Home (feature "home", PROTOCOL 54): smart lights, plugs and sensors (Tuya, on the home network or through the
// cloud; Philips Hue bridges; the user's Home Assistant), inverters, IP cameras (ONVIF and RTSP) that record clips when something moves, scenes, and Google Drive backup of the
// clips. The shapes GET /api/home serves (agent/internal/server/home.go), the words and icons the Home page uses, and
// the small API wrappers at the end. Pure except those wrappers: covered by test/home.test.ts.
import { api, enc, post } from './api';

// ---- what the agent sends ----

export type DeviceKind = 'light' | 'plug' | 'switch' | 'fan' | 'ac' | 'cover' | 'lock' | 'scene' | 'inverter' | 'sensor' | 'reading' | 'other';
// An inverter or UPS's readouts (PROTOCOL 54.10); a field is missing when its data points don't say.
export interface InverterState {
  mode?: 'mains' | 'battery' | 'bypass' | string; onBattery?: boolean; battery?: number; loadW?: number; loadPct?: number; inputV?: number; outputV?: number;
  charging?: boolean; charge?: string;
}
export interface HomeDP { id: number | string; code: string; type: string; mode?: string; min?: number; max?: number; scale?: number; step?: number; unit?: string; range?: string[] }
export interface HSV { h: number; s: number; v: number }
// What a light can do (PROTOCOL 54.11): a white mode (white LEDs; warmth when temp), a colour mode (colour LEDs), or both.
export interface LightCaps { dim?: boolean; white?: boolean; temp?: boolean; colour?: boolean; kelvinMin?: number; kelvinMax?: number }
export type LightMode = 'white' | 'colour';
export interface DeviceState {
  id: string; online: boolean; on?: boolean; brightness?: number; temp?: number; color?: HSV; mode?: string; power?: number; light?: LightCaps;
  sensor?: 'motion' | 'still' | 'open' | 'closed' | 'alarm' | 'normal' | string; battery?: number; values?: Record<string, unknown>;
  via?: 'local' | 'cloud' | 'ha' | string; at?: string; error?: string;
  position?: number; locked?: boolean; target?: number; current?: number; text?: string; inverter?: InverterState;
}
export interface HomeDevice {
  id: string; name: string; category?: string; product?: string; kind: DeviceKind | string; ip?: string; version?: string; cloud?: boolean;
  hidden?: boolean; armed?: boolean; dps?: HomeDP[]; hasKey?: boolean; state?: DeviceState;
  source?: '' | 'hue' | 'ha' | string; bridge?: string; ref?: string; readOnly?: boolean;
  protected?: boolean; // turning it off asks first (PROTOCOL 54.13)
}
export interface StreamInfo { codec: string; width: number; height: number }
export interface CameraMotion { watching: boolean; motion: boolean; last?: string; since?: string; error?: string }
export interface HomeCamera {
  id: string; name: string; model?: string; host?: string; user?: string; hasPassword?: boolean; armed: boolean; ptz: boolean; snapshot: boolean;
  record: 'main' | 'sub' | string; hidden?: boolean; live: StreamInfo; main: StreamInfo; motion: CameraMotion;
}
// What a device is told to do: a scene step, a routine's home_device action, POST …/control.
export interface Command {
  on?: boolean; toggle?: boolean; brightness?: number; temp?: number; color?: HSV; mode?: string; values?: Record<string, unknown>;
  position?: number; locked?: boolean; target?: number;
  confirm?: boolean; // POST …/control only: the user agreed to turn off a protected device (PROTOCOL 54.13)
}
export interface SceneStep { device: string; set: Command }
export interface HomeScene { id?: string; name: string; steps: SceneStep[] }
export interface Recording { preSec: number; postSec: number; maxSec: number; keepDays: number; maxGB: number; folder?: string }
export interface DriveView {
  on?: boolean; clientId?: string; account?: string; folderId?: string; keepDays?: number; hasSecret: boolean; signedIn: boolean; waiting: boolean;
  uploading?: string | boolean; pending: number; error?: string;
}
export interface ScreenOff { on?: boolean; camera?: string; minutes: number }
export interface HueBridge { id: string; name: string; host: string; model?: string; linked: boolean }
export interface FoundBridge { id?: string; host: string; name?: string; via: 'mdns' | 'cloud' | string }
export interface HAView { url: string; hasToken: boolean; connected: boolean; error?: string; since?: string }
export interface HomeView {
  on: boolean; running: boolean; pc?: string; error?: string;
  tuya?: { region: string; accessId: string; hasSecret: boolean };
  devices: HomeDevice[]; cameras: HomeCamera[]; scenes: HomeScene[];
  recording?: Recording; drive?: DriveView; screenOff?: ScreenOff;
  clipsAt?: string; driveFolder?: string; // where clips are saved; a Google Drive for desktop folder beside the vault
  clips: number; regions?: string[]; versions?: string[]; sensors?: { everySec: number; active: boolean };
  hue?: HueBridge[]; homeAssistant?: HAView;
}
export interface Clip {
  id: string; camera: string; name: string; start: string; seconds: number; bytes: number; codec: string; width?: number; height?: number;
  live?: boolean; uploaded?: boolean; driveId?: string;
}
export interface FoundCamera { host: string; device?: string; name?: string }

// ---- devices in words ----

export const KIND_ORDER: string[] = ['inverter', 'light', 'plug', 'switch', 'fan', 'ac', 'cover', 'lock', 'scene', 'sensor', 'reading', 'other'];
const KIND: Record<string, [string, string, string]> = { // kind → [group label, one device, icon]
  light: ['Lights', 'Light', 'sun'], plug: ['Plugs', 'Plug', 'plug'], switch: ['Switches', 'Switch', 'toggle'], fan: ['Fans', 'Fan', 'refresh'],
  ac: ['Air conditioners', 'Air conditioner', 'leaf'], cover: ['Blinds and covers', 'Cover', 'menu'], lock: ['Locks', 'Lock', 'lock'],
  scene: ['Hue and Home Assistant scenes', 'Scene', 'sparkles'], inverter: ['Inverters', 'Inverter', 'battery'],
  sensor: ['Sensors', 'Sensor', 'radar'], reading: ['Readings', 'Reading', 'gauge'], other: ['Other devices', 'Device', 'other'],
};
const kindKey = (k: string) => (KIND[k] ? k : 'other');
export const kindLabel = (k: string) => KIND[kindKey(k)][0];
export const kindName = (k: string) => KIND[kindKey(k)][1];
export const kindIcon = (k: string) => KIND[kindKey(k)][2];

// groupDevices: the devices by kind in KIND_ORDER (an unknown kind counts as other), each group by name.
export function groupDevices(list: HomeDevice[]): { kind: string; label: string; devices: HomeDevice[] }[] {
  const by = new Map<string, HomeDevice[]>();
  for (const d of list) { const k = kindKey(d.kind); by.set(k, [...(by.get(k) || []), d]); }
  return KIND_ORDER.filter((k) => by.has(k)).map((k) => ({ kind: k, label: kindLabel(k), devices: by.get(k)!.slice().sort((a, b) => a.name.localeCompare(b.name)) }));
}

// quickGroups: what the header's Home popover lists: groupDevices without the devices hidden from the phones.
export const quickGroups = (list: HomeDevice[]) => groupDevices(list.filter((d) => !d.hidden));

const SENSOR: Record<string, string> = { motion: 'Motion', still: 'No motion', open: 'Open', closed: 'Closed', alarm: 'Alarm', normal: 'Normal' };
export const sensorText = (s?: string) => (s ? SENSOR[s] || s : '');

// sourceLabel: where a device comes from, for its line: "Hue", "Home Assistant", "" (Tuya).
export const sourceLabel = (d: HomeDevice) => (d.source === 'hue' ? 'Hue' : d.source === 'ha' ? 'Home Assistant' : '');

const n1 = (v: number) => Math.round(v * 10) / 10;

// inverterLines: an inverter's readouts as label/value pairs, in the order the card shows them.
export function inverterLines(inv?: InverterState): [string, string][] {
  if (!inv) return [];
  const out: [string, string][] = [];
  if (inv.mode) out.push(['Power', inv.mode === 'battery' ? 'On battery (power cut)' : inv.mode === 'bypass' ? 'Bypass' : 'Mains']);
  if (typeof inv.battery === 'number') out.push(['Battery', `${Math.round(inv.battery)}%`]);
  if (typeof inv.charging === 'boolean' || inv.charge) out.push(['Charging', inv.charge ? `${inv.charging ? 'Yes' : 'No'} · ${inv.charge}` : inv.charging ? 'Yes' : 'No']);
  const load = [typeof inv.loadW === 'number' ? `${n1(inv.loadW)} W` : '', typeof inv.loadPct === 'number' ? `${Math.round(inv.loadPct)}%` : ''].filter(Boolean);
  if (load.length) out.push(['Load', load.join(' · ')]);
  if (typeof inv.inputV === 'number') out.push(['Input', `${n1(inv.inputV)} V`]);
  if (typeof inv.outputV === 'number') out.push(['Output', `${n1(inv.outputV)} V`]);
  return out;
}

// deviceLine: the second line under a device's name: "On · 80% · 12 W", "Off", "Open · battery 60%", "Offline".
export function deviceLine(d: HomeDevice): string {
  const s = d.state;
  if (!s) return d.cloud && !d.ip ? 'Through the cloud' : 'No state yet';
  if (!s.online) return s.error ? `Offline · ${s.error}` : 'Offline';
  const parts: string[] = [];
  const k = kindKey(d.kind);
  if (k === 'inverter') {
    const inv = s.inverter;
    if (inv?.mode) parts.push(inv.mode === 'battery' ? 'On battery' : inv.mode === 'bypass' ? 'Bypass' : 'Mains');
    if (typeof inv?.battery === 'number') parts.push(`battery ${Math.round(inv.battery)}%`);
    if (typeof inv?.loadW === 'number') parts.push(`${n1(inv.loadW)} W`);
    else if (typeof inv?.loadPct === 'number') parts.push(`load ${Math.round(inv.loadPct)}%`);
    if (inv?.charging) parts.push('charging');
  } else if (k === 'ac' && (typeof s.target === 'number' || typeof s.current === 'number')) {
    parts.push(s.on === false ? 'Off' : s.mode ? haWords(s.mode) : 'On');
    if (typeof s.target === 'number' && s.on !== false) parts.push(`set ${n1(s.target)}°`);
    if (typeof s.current === 'number') parts.push(`now ${n1(s.current)}°`);
  } else if (k === 'cover') {
    if (typeof s.position === 'number') parts.push(s.position <= 0 ? 'Closed' : s.position >= 100 ? 'Open' : `${Math.round(s.position)}% open`);
    else if (s.text) parts.push(s.text);
  } else if (k === 'lock') {
    if (typeof s.locked === 'boolean') parts.push(s.locked ? 'Locked' : 'Unlocked');
    else if (s.text) parts.push(s.text);
  } else if (k === 'scene') {
    parts.push(s.text || 'Tap Run to use it');
  } else if (k === 'reading' || (k === 'other' && s.text)) {
    if (s.text) parts.push(s.text);
  } else if (k === 'sensor') {
    if (s.sensor) parts.push(sensorText(s.sensor));
    if (typeof s.battery === 'number') parts.push(`battery ${Math.round(s.battery)}%`);
    if (!s.sensor && s.text) parts.push(s.text);
    if (d.armed === false) parts.push('not armed');
  } else {
    if (typeof s.on === 'boolean') parts.push(s.on ? 'On' : 'Off');
    if (s.on && typeof s.brightness === 'number') parts.push(`${Math.round(s.brightness)}%`);
    if (s.on && k === 'light') { const w = lightWords(d); if (w) parts.push(w); }
    if (typeof s.power === 'number') parts.push(`${Math.round(s.power * 10) / 10} W`);
  }
  if (s.via === 'cloud') parts.push('cloud');
  const src = sourceLabel(d);
  if (src) parts.push(src);
  return parts.join(' · ') || 'Online';
}

// ---- lights: white, colour or both ----

// warmthWord: a warmth 0 (warm) – 100 (cool) in a word.
export const warmthWord = (t: number) => (t < 34 ? 'warm' : t > 66 ? 'cool' : 'neutral');

// lightCaps: what a light can do: the agent's own word, or, from an agent that doesn't say, what its state shows.
// null: not a light (nor anything with a brightness, warmth or colour).
export function lightCaps(d: HomeDevice): LightCaps | null {
  const s = d.state;
  if (s?.light) return s.light;
  if (!s || (d.kind !== 'light' && typeof s.brightness !== 'number' && typeof s.temp !== 'number' && !s.color)) return null;
  const dim = typeof s.brightness === 'number', temp = typeof s.temp === 'number', colour = !!s.color;
  return { dim, white: temp || (dim && !colour), temp, colour };
}

// lightMode: the mode a light is in, as far as its controls go: '' when it has both and is in neither (a scene, music).
function lightModeOf(c: LightCaps, mode?: string): LightMode | '' {
  if (c.white && !c.colour) return 'white';
  if (c.colour && !c.white) return 'colour';
  return mode === 'white' || mode === 'colour' ? mode : '';
}

export interface LightView { modes: boolean; mode: LightMode | ''; brightness: boolean; warmth: boolean; colour: boolean }
// lightView: which controls a light shows: the White / Colour switch when it has both; brightness in either mode;
// warmth only in white mode and only when it has one; the colour only in colour mode. null: no light controls.
export function lightView(d: HomeDevice): LightView | null {
  const c = lightCaps(d);
  if (!c || (!c.white && !c.colour)) return null;
  const mode = lightModeOf(c, d.state?.mode);
  return { modes: !!(c.white && c.colour), mode, brightness: !!c.dim && mode !== '', warmth: mode === 'white' && !!c.temp, colour: mode === 'colour' };
}

// lightWords: the mode for a light's line: "warm white", "colour", "scene"; nothing for a light with one mode and no
// warmth (there is nothing to tell).
function lightWords(d: HomeDevice): string {
  const c = lightCaps(d), s = d.state;
  if (!c || !s) return '';
  const mode = lightModeOf(c, s.mode);
  if (mode === 'white') return c.temp && typeof s.temp === 'number' ? `${warmthWord(s.temp)} white` : c.colour ? 'white' : '';
  if (mode === 'colour') return c.white ? 'colour' : '';
  return s.mode ? haWords(s.mode).toLowerCase() : '';
}

// What the light controls send. Brightness goes as it is: the agent puts it on the LEDs of the mode the light is in.
export const modeCommand = (mode: LightMode): Command => ({ mode });
export const brightnessCommand = (pct: number): Command => ({ brightness: clamp(Math.round(pct), 1, 100) });
export const warmthCommand = (t: number): Command => ({ temp: clamp(Math.round(t), 0, 100) });
// colourCommand: a colour from the picker, at the brightness the light is at (the picker's own lightness is ignored).
export function colourCommand(hex: string, d: HomeDevice): Command | null {
  const c = hexToHsv(hex);
  if (!c) return null;
  const v = d.state?.brightness;
  return { color: { h: c.h, s: c.s, v: typeof v === 'number' ? clamp(Math.round(v), 1, 100) : 100 } };
}
// LightDraft: changes made with a light's controls and not yet sent; Apply sends them as one command (lightApply).
export interface LightDraft { mode?: LightMode; brightness?: number; temp?: number; colour?: string }
export const draftEmpty = (x: LightDraft) => x.mode === undefined && x.brightness === undefined && x.temp === undefined && x.colour === undefined;
// lightApply: one command for a draft, in the mode it ends in: white sends brightness and warmth; colour sends the colour
// at the drafted brightness (or brightness alone, on the colour the light has). null when there is nothing to send.
export function lightApply(d: HomeDevice, x: LightDraft): Command | null {
  const v = lightView(d);
  if (!v || draftEmpty(x)) return null;
  const mode = x.mode ?? v.mode;
  const c: Command = {};
  if (x.mode && x.mode !== v.mode) c.mode = x.mode;
  if (mode === 'colour') {
    const hsv = x.colour !== undefined ? hexToHsv(x.colour) : null;
    if (hsv) c.color = { h: hsv.h, s: hsv.s, v: clamp(Math.round(x.brightness ?? d.state?.brightness ?? 100), 1, 100) };
    else if (x.brightness !== undefined) c.brightness = clamp(Math.round(x.brightness), 1, 100);
  } else {
    if (x.brightness !== undefined) c.brightness = clamp(Math.round(x.brightness), 1, 100);
    if (x.temp !== undefined && mode === 'white') c.temp = clamp(Math.round(x.temp), 0, 100);
  }
  return Object.keys(c).length ? c : null;
}
// swatchHex: a colour as the picker shows it: its hue and saturation at full value.
export const swatchHex = (c?: HSV) => (c ? hsvToHex({ h: c.h, s: c.s, v: 100 }) : '#ffffff');

// haWords: "heat_cool" → "Heat cool".
export const haWords = (s: string) => { const t = s.replace(/_/g, ' '); return t ? t[0].toUpperCase() + t.slice(1) : ''; };

// switchable: a device a scene step or routine can switch on and off (not sensors, readings or read-only ones).
export const switchable = (d: HomeDevice) => !d.readOnly && !['sensor', 'reading', 'inverter', 'lock'].includes(kindKey(d.kind));

// ---- protected devices (PROTOCOL 54.13) ----
// needsConfirm: c would turn off the protected d without the user's say, so the dashboard warns first and then sends
// c with confirm. The agent refuses an unconfirmed one with 409 and "protected" (protectedRefusal).
export const needsConfirm = (d: HomeDevice, c: Command) =>
  !!d.protected && !d.readOnly && !c.confirm && (c.on === false || (!!c.toggle && d.state?.on === true));
export const protectedRefusal = (e: unknown) =>
  !!e && typeof e === 'object' && (e as { status?: number }).status === 409 && /is protected/.test(String((e as Error).message));
export const protectedAsk = (d: HomeDevice) => `${d.name || 'This device'} is protected. Turn it off anyway?`;

// commandText: a step's change in words: "on", "off", "on at 40%", "toggle", "warm white".
export function commandText(c: Command): string {
  const parts: string[] = [];
  if (c.toggle) parts.push('toggle');
  else if (c.on === false) return 'off';
  else if (c.on === true || typeof c.brightness === 'number') parts.push('on');
  if (typeof c.brightness === 'number') parts.push(`at ${Math.round(c.brightness)}%`);
  if (typeof c.temp === 'number') parts.push(warmthWord(c.temp));
  if (c.color) parts.push('colour');
  if (c.mode) parts.push(c.mode);
  if (typeof c.position === 'number') parts.push(`to ${Math.round(c.position)}% open`);
  if (typeof c.locked === 'boolean') parts.push(c.locked ? 'lock' : 'unlock');
  if (typeof c.target === 'number') parts.push(`at ${c.target}°`);
  return parts.join(' ') || 'no change';
}
export const stepText = (s: SceneStep, devices: HomeDevice[]) => `${devices.find((d) => d.id === s.device)?.name || 'A removed device'} ${commandText(s.set)}`;

// cleanCommand: what a scene step or a routine sends: only on, brightness (0–100, when on) and temp; nothing else.
export function cleanCommand(c: Command): Command {
  const out: Command = {};
  if (c.toggle) out.toggle = true;
  else if (typeof c.on === 'boolean') out.on = c.on;
  if (out.on !== false && typeof c.brightness === 'number' && Number.isFinite(c.brightness)) out.brightness = clamp(Math.round(c.brightness), 0, 100);
  if (out.on !== false && typeof c.temp === 'number' && Number.isFinite(c.temp)) out.temp = clamp(Math.round(c.temp), 0, 100);
  return out;
}
const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v));

// sceneProblem: what to fix before saving a scene, or ''.
export function sceneProblem(s: HomeScene): string {
  if (!s.name.trim()) return 'Give the scene a name';
  if (!s.steps.length) return 'Add at least one device';
  if (s.steps.some((x) => !x.device)) return 'Pick a device for every step';
  return '';
}

// A local key is exactly 16 characters (Tuya's).
export const validLocalKey = (k: string) => k.length === 16;

// ---- regions ----
const REGION: Record<string, string> = {
  in: 'India', cn: 'China', us: 'Western America', 'us-e': 'Eastern America', eu: 'Central Europe', 'eu-w': 'Western Europe', sg: 'Singapore',
};
export const regionLabel = (r: string) => REGION[r] || r;

// ---- clips, sizes, durations ----

// bytesText: "512 B", "3.4 MB", "1.2 GB".
export function bytesText(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '';
  if (n < 1024) return `${Math.round(n)} B`;
  const u = ['KB', 'MB', 'GB', 'TB'];
  let v = n / 1024, i = 0;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v < 10 ? Math.round(v * 10) / 10 : Math.round(v)} ${u[i]}`;
}

// secsText: a length: "8 s", "1 min 5 s", "2 min", "1 h 3 min".
export function secsText(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '';
  const s = Math.round(sec);
  if (s < 60) return `${s} s`;
  if (s < 3600) { const m = Math.floor(s / 60), r = s % 60; return r ? `${m} min ${r} s` : `${m} min`; }
  const h = Math.floor(s / 3600), m = Math.round((s % 3600) / 60);
  return m ? `${h} h ${m} min` : `${h} h`;
}

// clipWhen: when a clip started, in this PC's time: "10:15" today, "Yesterday 22:04", "Fri 12 Dec 09:30".
export function clipWhen(iso: string, now = Date.now()): string {
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return '';
  const hm = `${String(t.getHours()).padStart(2, '0')}:${String(t.getMinutes()).padStart(2, '0')}`;
  const day = new Date(now), y = new Date(now - 864e5);
  if (t.toDateString() === day.toDateString()) return hm;
  if (t.toDateString() === y.toDateString()) return `Yesterday ${hm}`;
  return `${t.toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short' })} ${hm}`;
}

// sortClips: newest first (the agent sends them so already; a merged or cached list may not be).
export const sortClips = (list: Clip[]) => list.slice().sort((a, b) => Date.parse(b.start) - Date.parse(a.start));

// isHevc: an H.265 clip or stream, which WebView2 plays only with the PC's hardware HEVC support.
export const isHevc = (codec?: string) => /^(hvc1|hev1|h265|hevc)/i.test(codec || '');

// clipUrl: a clip’s URL ("cam/name" ids keep their slash; each part is escaped). download = as a file.
export function clipUrl(id: string, download = false): string {
  return `/api/home/clips/${id.split('/').map(enc).join('/')}.mp4${download ? '?download=1' : ''}`;
}
// clipApi: a clip without ".mp4", for DELETE.
export const clipApi = (id: string) => `/api/home/clips/${id.split('/').map(enc).join('/')}`;

// streamText: "640×360 · H.264", "2560×1440 · H.265".
export function streamText(s?: StreamInfo): string {
  if (!s || !s.width) return '';
  const c = isHevc(s.codec) ? 'H.265' : /^avc/i.test(s.codec) ? 'H.264' : s.codec;
  return `${s.width}×${s.height}${c ? ` · ${c}` : ''}`;
}

// motionText: a camera's motion line: "Motion now", "Last motion 10:15", "Watching", "Not watching: why".
export function motionText(m: CameraMotion | undefined, now = Date.now()): string {
  if (!m) return '';
  if (m.error) return `Motion: ${m.error}`;
  if (!m.watching) return 'Not watching for motion';
  if (m.motion) return 'Motion now';
  return m.last ? `Last motion ${clipWhen(m.last, now)}` : 'Watching for motion';
}

// snapshotName: the file a live-view snapshot downloads as: "Front door 2026-12-13 10-15-04.jpg".
export function snapshotName(camera: string, t: Date): string {
  const p = (n: number) => String(n).padStart(2, '0');
  const safe = (camera || 'Camera').replace(/[\\/:*?"<>|]+/g, ' ').replace(/\s+/g, ' ').trim() || 'Camera';
  return `${safe} ${t.getFullYear()}-${p(t.getMonth() + 1)}-${p(t.getDate())} ${p(t.getHours())}-${p(t.getMinutes())}-${p(t.getSeconds())}.jpg`;
}

// ptzBody: what a held arrow of the PTZ pad sends (half speed); stop when let go.
export type PtzDir = 'up' | 'down' | 'left' | 'right';
export function ptzBody(dir: PtzDir | null): { pan?: number; tilt?: number; stop?: boolean } {
  switch (dir) {
    case 'up': return { pan: 0, tilt: 0.5 };
    case 'down': return { pan: 0, tilt: -0.5 };
    case 'left': return { pan: -0.5, tilt: 0 };
    case 'right': return { pan: 0.5, tilt: 0 };
  }
  return { stop: true };
}

// ---- settings ranges (the agent's, home.go) ----
type RecNum = Exclude<keyof Recording, 'folder'>;
export const REC_LIMITS: Record<RecNum, [number, number, string, string]> = {
  preSec: [0, 30, 'Before the motion', 's'], postSec: [5, 300, 'After the motion stops', 's'], maxSec: [30, 1800, 'Longest clip', 's'],
  keepDays: [0, 365, 'Keep clips for', 'days'], maxGB: [0, 2000, 'Most space for clips', 'GB'],
};
export const REC_KEYS = Object.keys(REC_LIMITS) as RecNum[];
export const DRIVE_DAYS: [number, number] = [0, 3650];
export const SCREEN_MIN: [number, number] = [1, 120];

// numIn: a whole number in [lo, hi], or null.
export function numIn(v: unknown, [lo, hi]: readonly [number, number, ...unknown[]]): number | null {
  const s = String(v ?? '').trim();
  if (!/^-?\d+$/.test(s)) return null;
  const n = Number(s);
  return n >= lo && n <= hi ? n : null;
}

// driveLine: Google Drive's state in a line.
export function driveLine(d?: DriveView): string {
  if (!d) return '';
  if (d.waiting) return 'Finish signing in in your browser';
  if (!d.signedIn) return d.clientId && d.hasSecret ? 'Not signed in' : 'Not set up';
  const parts = [d.account ? `Signed in as ${d.account}` : 'Signed in'];
  if (!d.on) parts.push('uploads off');
  else if (d.uploading) parts.push('uploading');
  if (d.pending) parts.push(`${d.pending} waiting`);
  return parts.join(' · ');
}

// ---- the API ----
export const getHome = () => api<HomeView>('/api/home');
export const putHomeSettings = (patch: { recording?: Partial<Recording>; drive?: Record<string, unknown>; screenOff?: Partial<ScreenOff> }) =>
  api<HomeView>('/api/home/settings', { method: 'PUT', body: patch });
export const putTuya = (b: { region: string; accessId: string; accessSecret: string }) => api<HomeView>('/api/home/tuya', { method: 'PUT', body: b, timeout: 30000 });
export const syncTuya = () => post<HomeView>('/api/home/tuya/sync', {}, { timeout: 120000 });
export const addDevice = (b: { id: string; name: string; ip: string; version: string; localKey: string; category: string }) => post<HomeView>('/api/home/devices', b);
export const putDevice = (id: string, b: Record<string, unknown>) => api<HomeView>(`/api/home/devices/${enc(id)}`, { method: 'PUT', body: b });
export const deleteDevice = (id: string) => api<HomeView>(`/api/home/devices/${enc(id)}`, { method: 'DELETE' });
export const controlDevice = (id: string, c: Command) => post<DeviceState>(`/api/home/devices/${enc(id)}/control`, c, { timeout: 15000 });
export const discoverCameras = () => api<{ cameras: FoundCamera[] }>('/api/home/cameras/discover', { timeout: 10000 });
export const addCamera = (b: { host: string; user: string; password: string; name?: string }) => post<HomeView>('/api/home/cameras', b, { timeout: 60000 });
export const putCamera = (id: string, b: Record<string, unknown>) => api<HomeView>(`/api/home/cameras/${enc(id)}`, { method: 'PUT', body: b, timeout: 30000 });
export const deleteCamera = (id: string) => api<HomeView>(`/api/home/cameras/${enc(id)}`, { method: 'DELETE' });
export const armCamera = (id: string, on: boolean) => post<{ ok: boolean; armed: boolean }>(`/api/home/cameras/${enc(id)}/arm`, { on });
export const ptz = (id: string, dir: PtzDir | null) => post<{ ok: boolean }>(`/api/home/cameras/${enc(id)}/ptz`, ptzBody(dir), { timeout: 5000 });
export const putScenes = (scenes: HomeScene[]) => api<HomeView>('/api/home/scenes', { method: 'PUT', body: { scenes } });
export const runScene = (id: string) => post<{ ok: boolean; done: number; total: number; message?: string }>(`/api/home/scenes/${enc(id)}/run`, {}, { timeout: 30000 });
export const driveSignin = () => post<{ url: string; opened: boolean }>('/api/home/drive/signin', {});
export const driveSignout = () => post<HomeView>('/api/home/drive/signout', {});
export const discoverHue = (cloud: boolean) => api<{ bridges: FoundBridge[] }>(`/api/home/hue/discover${cloud ? '?cloud=1' : ''}`, { timeout: 15000 });
export const linkHue = (host: string) => post<HomeView>('/api/home/hue', { host }, { timeout: 40000 });
export const syncHue = (id: string) => post<HomeView>(`/api/home/hue/${enc(id)}/sync`, {}, { timeout: 40000 });
export const forgetHue = (id: string) => api<HomeView>(`/api/home/hue/${enc(id)}`, { method: 'DELETE' });
export const putHA = (b: { url: string; token: string }) => api<HomeView>('/api/home/ha', { method: 'PUT', body: b, timeout: 50000 });
export const syncHA = () => post<HomeView>('/api/home/ha/sync', {}, { timeout: 50000 });
export const getClips = (camera = '') => api<{ clips: Clip[] }>(`/api/home/clips${camera ? `?camera=${enc(camera)}` : ''}`);
export const deleteClip = (id: string) => api<{ ok: boolean }>(clipApi(id), { method: 'DELETE' });

// ---- colour (the colour picker speaks "#rrggbb"; Tuya speaks h 0–360, s and v 0–100) ----
export function hsvToHex({ h, s, v }: HSV): string {
  const S = clamp(s, 0, 100) / 100, V = clamp(v, 0, 100) / 100, H = (((h % 360) + 360) % 360) / 60;
  const c = V * S, x = c * (1 - Math.abs((H % 2) - 1)), m = V - c;
  const [r, g, b] = H < 1 ? [c, x, 0] : H < 2 ? [x, c, 0] : H < 3 ? [0, c, x] : H < 4 ? [0, x, c] : H < 5 ? [x, 0, c] : [c, 0, x];
  return `#${[r, g, b].map((n) => Math.round((n + m) * 255).toString(16).padStart(2, '0')).join('')}`;
}
export function hexToHsv(hex: string): HSV | null {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex.trim());
  if (!m) return null;
  const n = parseInt(m[1], 16), r = (n >> 16) / 255, g = ((n >> 8) & 255) / 255, b = (n & 255) / 255;
  const mx = Math.max(r, g, b), mn = Math.min(r, g, b), d = mx - mn;
  let h = 0;
  if (d) h = mx === r ? 60 * (((g - b) / d) % 6) : mx === g ? 60 * ((b - r) / d + 2) : 60 * ((r - g) / d + 4);
  return { h: Math.round((h + 360) % 360), s: Math.round(mx ? (d / mx) * 100 : 0), v: Math.round(mx * 100) };
}

// The Tuya categories "Add by hand" offers (the agent maps them to a kind).
export const CATEGORIES: [string, string][] = [['dj', 'Light'], ['cz', 'Plug'], ['kg', 'Switch'], ['fs', 'Fan'], ['kt', 'Air conditioner'], ['pir', 'Motion sensor'], ['mcs', 'Door sensor'], ['', 'Other']];
