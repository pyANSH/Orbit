// SPDX-License-Identifier: GPL-3.0-or-later
// Settings → Voice commands (docs/PROTOCOL.md 49): "Orbit, pause", heard by an offline speech model on this PC, from
// one chosen microphone. The model is downloaded once; training learns how this user's "Orbit" is heard.
import { api, post } from './api';
import type { MeetAuto } from './meetauto';
import { placeName, wslOf, type ClaudeWhere, type ClaudeWSL } from './claudewhere';
import { mcpAskOf, type MCPAsk } from './claudeagent';

export interface VoiceCommand { intent: string; label: string; phrases: string[] }
export interface VoiceHeard { heard: string; intent: string; result: string; ok: boolean; at: string }
export interface VoiceStatus {
  supported: boolean; installed: boolean; installing: boolean; progress?: number; listening: boolean;
  micMissing?: boolean; error?: string; last?: VoiceHeard; recent?: VoiceHeard[];
  gaming?: boolean; // off for gaming mode until it ends
  saver?: boolean; // paused by Orbit power saver until it's off (PROTOCOL 18)
}
export interface VoiceCustom { phrase: string; target: string; label?: string; learned?: boolean }
export interface VoiceTarget { id: string; label: string }
// VoiceClaude is "Orbit, ask Claude …" (PROTOCOL 49.7): questions to Claude Code on this PC, read-only. dir empty
// means home; found and version say whether Claude Code is installed. speak reads answers aloud at speakRate
// (SPEAK_RATE.min..max, 0 normal) with speakEngine: Windows' voice speakVoice (empty: the default one; voices are
// this PC's), or the natural voice naturalVoice (one of natural.voices), a download of its own.
export interface SpeakVoice { id: string; name: string; lang: string }
export type SpeakEngine = 'windows' | 'natural';
export interface NaturalVoice {
  installed: boolean; installing: boolean; progress?: number; error?: string; downloadBytes: number; voices: SpeakVoice[];
}
export interface VoiceClaude {
  enabled: boolean; dir: string; home: string; followUp: boolean; model: string; found: boolean; version?: string;
  speak: boolean; speakVoice: string; speakRate: number; voices: SpeakVoice[];
  speakEngine: SpeakEngine; naturalVoice: string; natural: NaturalVoice;
  // where Claude Code runs (PROTOCOL 49.13, lib/claudewhere.ts): '' this computer, 'wsl' inside WSL in distro ('' the
  // default one) and wslDir ('' = wslHome); found and version are the chosen place's. Missing from an older agent.
  where?: ClaudeWhere; distro?: string; wslDir?: string; wslHome?: string; wsl?: ClaudeWSL;
  mcpAsk?: MCPAsk; // the MCP servers outside meetings (PROTOCOL 49.17, lib/claudeagent.ts); missing from an older agent
}
export const SPEAK_RATE = { min: -5, max: 5 };
// SpeechModel is the id of the speech model for everything voice reads (PROTOCOL 49.1): 'light' alone, or one of the
// catalogue's others too (each a download of its own) for what runs and for meetings. SpeechModelView is one model of
// the catalogue: what it is and costs (from the agent, never from this page) and its state on this PC; loaded: it's
// in memory now; note: it's chosen, but the light one reads everything (not installed, or couldn't be loaded).
export type SpeechModel = string;
// VoiceLanguage is what questions for Claude are said in (PROTOCOL 49.15); hindi.models are the speech models that can
// read Hindi, hindi.voice the voice that reads answers in Hindi ('' = none: they're shown, not read).
export type VoiceLanguage = 'en' | 'hi-en';
export interface SpeechModelView {
  id: SpeechModel; name: string; kind: string; line: string; licence: string; downloadBytes: number; memoryBytes: number;
  installed: boolean; installing: boolean; progress?: number; error?: string; chosen: boolean; loaded: boolean; note?: string;
}
// VoiceMeeting is listening to a meeting (PROTOCOL 49.8): never on after a restart. autoMode: what a call does
// (meetauto.ts; auto: it isn't off; call is the app whose call started it); hotkey: the quick launcher's hotkey (hotkeyName, '' when none is set) asks
// for an answer during one. reading is the model reading the meeting now (note: why the light one does although
// another one is chosen); sound: the PC's sound is heard too, not only the microphone.
// Recording (PROTOCOL 49.9): record (off by default), ask (wait for Start recording on the island), consent (the
// message to copy; '' = consentDefault), keepDays (-1 never deleted), instructions (the owner's own, for Claude in
// meetings), folder (where recordings go); recording is this meeting's (recordingFolder: where it goes). shots is
// what its screenshots are of (Windows); shotsKept, shotsFolder and shotsNote are this recording's: how many were
// kept, the shots/ folder they are in, and why none are being taken now (or which window stands in). catch: what the
// reader skips in a recorded meeting is read from the saved sound after it, before the notes (on by default);
// readers: how many stretches are read side by side after meetings (0: decided from this PC: readersAuto).
export type Recording = 'asking' | 'on' | 'skipped' | 'failed';
export type MeetShots = 'window' | 'screen' | 'off';
export interface VoiceMeeting {
  supported: boolean; auto: boolean; autoMode?: MeetAuto; hotkey: boolean; hotkeyName: string; on: boolean; call?: string; reading?: SpeechModel;
  sound: boolean; note?: string; since?: string; lines: number; dropped: number;
  record: boolean; ask: boolean; consent: string; consentDefault: string; keepDays: number; instructions: string; folder: string;
  recording?: Recording; recordingError?: string; recordingFolder?: string;
  paused?: boolean; pausedSince?: string; // paused from the island or here (PROTOCOL 49.12)
  shots?: MeetShots; shotsKept?: number; shotsFolder?: string; shotsNote?: string;
  catch?: boolean; readers?: number; readersAuto?: number;
}
export interface VoiceSettings {
  enabled: boolean; mic?: string; micName?: string; aliases: string[]; allowSleep?: boolean; mid: boolean; off: string[];
  model: SpeechModel; models: SpeechModelView[];
  language: VoiceLanguage; hindi: { models: SpeechModel[]; voice: string };
  custom: VoiceCustom[]; targets: VoiceTarget[]; claude: VoiceClaude; meeting: VoiceMeeting;
  status: VoiceStatus; commands: VoiceCommand[]; prompts: string[]; downloadBytes: number;
  listen?: VoiceListen; // how it listens (PROTOCOL 49.22); an older Orbit leaves it out: live
  // every language spoken to Orbit (ids of languageChoices, 1 to LANGUAGES_MAX); missing from an older agent
  languages?: string[]; languageChoices?: { id: string; name: string }[];
  launcher?: string; // what the quick launcher's shortcut opens: 'voice', else (left out) the search box (49.20)
}
export type VoicePatch = Partial<Pick<VoiceSettings, 'enabled' | 'mic' | 'micName' | 'allowSleep' | 'mid' | 'off' | 'aliases' | 'model' | 'language' | 'languages' | 'listen'>>
  & { custom?: { phrase: string; target: string }[]; claude?: Partial<Pick<VoiceClaude, 'enabled' | 'dir' | 'followUp' | 'model' | 'speak' | 'speakVoice' | 'speakRate' | 'speakEngine' | 'naturalVoice' | 'where' | 'distro' | 'wslDir' | 'mcpAsk'>>;
    meeting?: Partial<Pick<VoiceMeeting, 'auto' | 'autoMode' | 'hotkey' | 'record' | 'ask' | 'consent' | 'keepDays' | 'instructions' | 'shots' | 'catch' | 'readers'>> };
export const LANGUAGES_MAX = 8;
export interface Mic { id: string; name: string; main?: boolean } // main: the one this computer uses by default
export interface Sample { prompt: string; heard: string[]; intent: string }

// fill makes the lists safe to use even if the agent leaves one out.
const fill = (v: VoiceSettings): VoiceSettings =>
  ({ ...v, mid: v.mid ?? true, model: v.model ?? 'light', aliases: v.aliases ?? [], off: v.off ?? [], commands: v.commands ?? [], prompts: v.prompts ?? [],
    custom: v.custom ?? [], targets: v.targets ?? [],
    claude: { enabled: false, dir: '', home: '', followUp: true, model: '', found: false, speak: true, speakVoice: '', speakRate: 0,
      speakEngine: 'windows', naturalVoice: 'F1',
      ...(v.claude as Partial<VoiceClaude> | undefined), voices: v.claude?.voices ?? [],
      natural: { installed: false, installing: false, downloadBytes: 0, ...(v.claude?.natural as Partial<NaturalVoice> | undefined), voices: v.claude?.natural?.voices ?? [] },
      where: v.claude?.where === 'wsl' ? 'wsl' : '', distro: v.claude?.distro ?? '', wslDir: v.claude?.wslDir ?? '', wslHome: v.claude?.wslHome ?? '', wsl: wslOf(v.claude?.wsl),
      mcpAsk: mcpAskOf(v.claude?.mcpAsk) },
    models: v.models ?? [],
    language: v.language ?? 'en', hindi: { models: v.hindi?.models ?? [], voice: v.hindi?.voice ?? '' },
    meeting: { supported: false, auto: true, hotkey: true, hotkeyName: '', on: false, sound: false, lines: 0, dropped: 0,
      record: false, ask: true, consent: '', consentDefault: '', keepDays: 30, instructions: '', folder: '',
      ...(v.meeting as Partial<VoiceMeeting> | undefined) } });
export const getVoice = () => api<VoiceSettings>('/api/voice').then(fill);
export const putVoice = (p: VoicePatch) => api<VoiceSettings>('/api/voice', { method: 'PUT', body: p }).then(fill);
export const installVoice = () => post<VoiceSettings>('/api/voice/install').then(fill);
export const uninstallVoice = () => api<VoiceSettings>('/api/voice/install', { method: 'DELETE', timeout: 15000 }).then(fill);
// sampleVoice records one sentence (up to ~7 s of listening); heard are the model's readings of it, the best first.
export const sampleVoice = (prompt: string, mic?: string) =>
  post<{ heard: string[]; intent: string }>('/api/voice/sample', { prompt, mic }, { timeout: 15000 });
// sayVoice reads a short test sentence aloud with the saved engine, voice and speed.
export const sayVoice = () => post<{ ok: boolean }>('/api/voice/claude/say');
export const installNatural = () => post<VoiceSettings>('/api/voice/natural/install').then(fill);
export const uninstallNatural = () => api<VoiceSettings>('/api/voice/natural/install', { method: 'DELETE', timeout: 15000 }).then(fill);
// A speech model's own download (not the light one's: that's installVoice), one at a time; deleting one keeps the others.
export const installModel = (id: SpeechModel) => post<VoiceSettings>(`/api/voice/models/${encodeURIComponent(id)}/install`).then(fill);
export const uninstallModel = (id: SpeechModel) =>
  api<VoiceSettings>(`/api/voice/models/${encodeURIComponent(id)}/install`, { method: 'DELETE', timeout: 15000 }).then(fill);
// A meeting: start or stop listening; ask Claude what to say (the answer shows on the island).
export const setMeeting = (on: boolean) => post<VoiceSettings>('/api/voice/meeting', { on }).then(fill);
export const answerMeeting = () => post<{ ok: boolean }>('/api/voice/meeting/answer');
// Recording this meeting: start (as Start recording on the island), or skip (what was recorded is deleted).
export const recordMeeting = (on: boolean) => post<VoiceSettings>('/api/voice/meeting/record', { on }).then(fill);
// Pausing this meeting (and its recording): nothing is heard until it's resumed.
export const pauseMeeting = (on: boolean) => post<VoiceSettings>(`/api/voice/meeting/${on ? 'pause' : 'resume'}`).then(fill);
export const learnVoice = (samples: Sample[]) =>
  post<{ aliases: string[] }>('/api/voice/learn', { samples: samples.map(({ prompt, heard }) => ({ prompt, heard })) });

// mics are this PC's microphones (GET /api/audio's capture endpoints), by name.
export async function getMics(): Promise<Mic[]> {
  const r = await api<{ groups: { name: string; devices: { id: string; name: string; flow: string; default?: boolean; defaultComm?: boolean }[] }[] }>('/api/audio');
  const out: Mic[] = [];
  for (const g of r.groups ?? []) for (const d of g.devices) if (d.flow === 'capture') out.push({ id: d.id, name: d.name || g.name, ...(d.default ? { main: true } : {}) });
  return out.sort((a, b) => a.name.localeCompare(b.name));
}
// mainMic: the microphone "Automatic" takes: this computer's default one, or the only one there is.
export const mainMic = (mics: Mic[]): Mic | null => mics.find((m) => m.main) ?? (mics.length === 1 ? mics[0] : null);

// promptIntent is the command a training sentence asks for ("Hey Orbit, next track" → "next").
export function promptIntent(prompt: string, commands: VoiceCommand[]): string {
  const words = prompt.toLowerCase().replace(/[^a-z' ]/g, ' ').split(/\s+/).filter(Boolean);
  const i = words.indexOf('orbit');
  const rest = words.slice(i + 1).join(' ');
  let best = '', len = 0;
  for (const c of commands) for (const p of c.phrases) if (rest === p && p.length > len) { best = c.intent; len = p.length; }
  return best;
}

// statusLine is the one line under the switch.
// How voice listens (PROTOCOL 49.22): for "Orbit, …" all the time, or only when a shortcut asks.
export type VoiceListen = 'live' | 'demand';
export const LISTEN: { id: VoiceListen; label: string; line: string }[] = [
  { id: 'live', label: 'Live', line: 'Always listening for “Orbit, …”' },
  { id: 'demand', label: 'On demand', line: 'Only listens when you press a shortcut' },
];
export const listenOf = (v: VoiceSettings | null): VoiceListen => (v?.listen === 'demand' ? 'demand' : 'live');

// listenHint is the line under "Listening": the choice's sentence and, On demand with no shortcut that listens (the
// quick launcher's set to voice, the Ask Claude shortcut), what to set up.
export function listenHint(v: VoiceSettings, askKey: boolean): { text: string; tone: '' | 'err' } {
  const mode = listenOf(v), line = LISTEN.find((l) => l.id === mode)!.line + '.';
  if (mode === 'live' || v.launcher === 'voice' || (askKey && v.claude.enabled)) return { text: line, tone: '' };
  return { text: `${line} No shortcut listens yet: on the Keyboard shortcuts page, let Quick search’s shortcut open Voice, or pick an Ask Claude shortcut.`, tone: 'err' };
}

export function statusLine(v: VoiceSettings | null): { text: string; tone: '' | 'ok' | 'err' } {
  if (!v) return { text: '', tone: '' };
  const s = v.status;
  if (s.installing) return { text: `Downloading the speech model… ${Math.round((s.progress ?? 0) * 100)}%`, tone: '' };
  if (s.error) return { text: s.error, tone: 'err' };
  if (!s.installed) return { text: `Needs a one-time ${mb(v.downloadBytes)} download. Recognition then runs offline.`, tone: '' };
  if (!v.enabled) return { text: 'Off', tone: '' };
  if (s.gaming) return { text: 'Off in gaming mode. Orbithread listens again when it ends.', tone: '' };
  if (s.saver) return { text: 'Paused by Orbithread power saver. Orbithread listens again when it’s off.', tone: '' }; // PROTOCOL 18
  if (s.micMissing) return { text: `${v.micName || 'The microphone'} isn’t connected. Orbithread listens again when it is.`, tone: 'err' };
  if (s.listening) return { text: `Listening on ${v.micName || 'the microphone'}`, tone: 'ok' };
  if (listenOf(v) === 'demand') return { text: `On demand: ${v.micName || 'the microphone'} is used only when you press a shortcut`, tone: 'ok' };
  return { text: 'Starting…', tone: '' };
}

// claudeLine is the line under "Ask Claude": whether Claude Code is there, and what to do if it isn't. In WSL it
// names the distribution.
export function claudeLine(c: VoiceClaude): { text: string; tone: '' | 'ok' | 'err' } {
  const wsl = c.where === 'wsl' ? placeName(c, '') : '';
  if (!c.found && wsl) {
    return { text: `Claude Code isn’t installed in ${wsl}. Install it there, sign in once in a WSL terminal (run claude), then come back.`, tone: c.enabled ? 'err' : '' };
  }
  if (!c.found) {
    return { text: 'Claude Code isn’t installed on this PC. Install it, sign in once in a terminal (run claude), then come back.', tone: c.enabled ? 'err' : '' };
  }
  const ver = (c.version ?? '').replace(/\s*\(Claude Code\)\s*$/, '');
  return { text: `Claude Code ${ver}`.trim() + (wsl ? ` in ${wsl}` : '') + (c.enabled ? ' · on' : ''), tone: c.enabled ? 'ok' : '' };
}

// naturalLine is the line under the natural voice while it isn't ready: downloading, failed, or what it costs.
export function naturalLine(n: NaturalVoice): { text: string; tone: '' | 'err' } {
  if (n.installing) return { text: `Downloading the natural voice… ${Math.round((n.progress ?? 0) * 100)}%`, tone: '' };
  if (n.error) return { text: n.error, tone: 'err' };
  return { text: `A one-time ${mb(n.downloadBytes)} download.`, tone: '' };
}

// meetLine is the line under "Listen to this meeting".
export function meetLine(m: VoiceMeeting): { text: string; tone: '' | 'ok' } {
  if (!m.on) return { text: 'Off', tone: '' };
  if (m.paused) return { text: 'Paused: nothing is heard until you resume', tone: '' };
  const what = m.sound ? 'Me and PC sound' : 'microphone only (PC sound not available)';
  return { text: m.call ? `Listening to the ${m.call} call: ${what}` : `Listening: ${what}`, tone: 'ok' };
}

// recordLine is the line under "Listen to this meeting" about recording it ('' while it isn't recorded).
export function recordLine(m: VoiceMeeting): { text: string; tone: '' | 'ok' | 'err' } {
  if (!m.on) return { text: '', tone: '' };
  switch (m.recording) {
    case 'asking': return { text: 'Not recording yet: press Start recording on the island, or here.', tone: '' };
    case 'on': return { text: ['Recording', ...shotsParts(m)].join(' · '), tone: 'ok' };
    case 'failed': return { text: `Recording stopped: ${m.recordingError || 'it couldn’t be written'}`, tone: 'err' };
    case 'skipped': return { text: 'Not recording this meeting', tone: '' };
  }
  return { text: '', tone: '' };
}

// shotsParts is what recordLine says about the screenshots: how many are in shots/, and why none are being taken
// now (or which window stands in). Nothing while they're off.
function shotsParts(m: VoiceMeeting): string[] {
  if (!m.shots || m.shots === 'off') return [];
  const n = m.shotsKept ?? 0;
  const parts = [n ? `${n} screenshot${n === 1 ? '' : 's'} in shots/` : 'no screenshots yet'];
  if (m.shotsNote) parts.push(m.shotsNote);
  return parts;
}

// SHOTS are the choices for what a recording's screenshots are of (Windows; every 10 seconds, kept when it changed).
export const SHOTS: { id: MeetShots; label: string }[] = [
  { id: 'window', label: 'Meeting window' }, { id: 'screen', label: 'Whole screen' }, { id: 'off', label: 'Off' },
];

// shotsHint is the hint under Screenshots.
export function shotsHint(s: MeetShots | undefined): string {
  if (s === 'off') return 'No screenshots are taken.';
  const where = 'kept when it changed, in the recording’s shots/ folder (at most 240).';
  if (s === 'screen') return `Every 10 seconds, the whole screen the meeting window is on (or the main one), ${where} ` +
    'Everything on that screen is in them, other apps too. None while the screen is locked.';
  return `Every 10 seconds, the meeting window only, ${where} If Orbithread can’t tell which window it is, the island asks.`;
}

// KEEP_DAYS are the choices for how long a recording's audio and screenshots stay.
export const KEEP_DAYS: { days: number; label: string }[] = [
  { days: 7, label: '7 days' }, { days: 30, label: '30 days' }, { days: 90, label: '90 days' }, { days: -1, label: 'Never' },
];

// The recording settings' hints (PROTOCOL 49.9).
export const RECORD_HINT = 'Also saves the audio, screenshots of the meeting window and the transcript in Orbithread Notes, ' +
  'then notes written by Claude. Off by default.';
// recordHint is RECORD_HINT for the computer: a Mac takes no screenshots of the meeting window.
export const recordHint = (mac: boolean) =>
  mac ? 'Also saves the audio and the transcript in Orbithread Notes, then notes written by Claude. Off by default.' : RECORD_HINT;
// systemVoice names the voices the system itself has (config speakEngine 'windows'): Windows’ own, or the Mac’s.
export const systemVoice = (mac: boolean) => (mac ? 'Mac voice' : 'Windows voice');
export const SYNC_WARNING = 'If your notes folder is in Google Drive, iCloud or another synced folder, that app uploads ' +
  'the recordings, not Orbithread. Orbithread Notes also copies them to your other PCs.';
export const INSTRUCTIONS_MAX = 4000;
export const CONSENT_MAX = 500;

// hotkeyHint is the hint under "The Orbit hotkey answers during a meeting", with the hotkey's name.
export const hotkeyHint = (m: VoiceMeeting) =>
  `While a meeting is on, ${m.hotkeyName || 'the Orbithread hotkey'} shows what to say. Press it twice to open the launcher.`;

// modelState is a speech model's state on this PC: Not downloaded · Downloading 42% · Downloaded · In use, or why it
// isn't (its download failed; it's chosen but the light one reads).
export function modelState(m: SpeechModelView): { text: string; tone: '' | 'ok' | 'err' } {
  if (m.installing) return { text: `Downloading ${Math.round((m.progress ?? 0) * 100)}%`, tone: '' };
  if (m.error) return { text: m.error, tone: 'err' };
  if (m.chosen && m.note) return { text: `${m.note}.`, tone: 'err' };
  if (!m.installed) return { text: 'Not downloaded', tone: '' };
  return m.chosen ? { text: 'In use', tone: 'ok' } : { text: 'Downloaded', tone: '' };
}

// modelCost is what a speech model takes: its download, and its memory while it's in use (loaded while voice is on).
export const modelCost = (m: SpeechModelView) => `${size(m.downloadBytes)} download · about ${size(m.memoryBytes)} of memory in use`;

// size is a number of bytes in MB, or in GB from 1 GB.
export const size = (n: number) => n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : mb(n);

// NATURAL_RAM is what the natural voice holds while it's loaded (measured on Windows: about 240 MB), from "ask
// Claude" until the conversation ends.
export const NATURAL_RAM = '240 MB';

// rateLabel says a reading speed in words.
export function rateLabel(r: number): string {
  if (r === 0) return 'Normal';
  const n = Math.abs(r), dir = r > 0 ? 'faster' : 'slower';
  return n >= SPEAK_RATE.max ? `Much ${dir}` : n > 2 ? `${dir[0].toUpperCase()}${dir.slice(1)}` : `A little ${dir}`;
}

// COST is what voice commands use while on, measured on Windows (i7-13700KF): the speech model adds 250–350 MB of
// working set; the voice detector that runs all the time takes well under 1% of a core, and reading speech 20–40 ms
// per second of it on two cores, only while someone speaks. A slower laptop needs a few times that.
export const COST = { ram: '300 MB', cpu: 'A little CPU all the time, and a short burst each time someone speaks' };

export const mb = (n: number) => `${Math.round(n / (1 << 20))} MB`;

// quoted is a command as said: “Orbit, pause”.
export const quoted = (c: VoiceCommand) => `“Orbit, ${c.phrases[0]}”`;
