// SPDX-License-Identifier: GPL-3.0-or-later
// The Meetings page (components/Meetings.svelte, PROTOCOL 49.9): every meeting, newest first and by day, from GET
// /api/voice/meeting/list, with what is happening now (the meeting on, from GET /api/voice) and what each row says.
// It is there only where meetings are (Windows, Mac) and while the Meetings feature is on. The data stays in Orbit
// Notes (Meetings/ and its database); this is another way in. Pure, so tests can run it: test/meetings.test.ts.
import { api } from './api';
import { featureIds } from './features';
import { leftWords, readingOne, type Reading } from './meetnotes';
import { meetAuto } from './meetauto';
import { meetingRoutineOf, type MeetingRoutine } from './meetroutines';
import type { VoiceMeeting } from './voice';

// Meeting is one of the list's meetings (see server/voice_meeting_list.go): id is what the meeting routes take;
// note and folder are vault paths ('' none, or not in the vault); recorded: Orbit recorded it (false: a row of the
// Meetings database alone, as an import leaves it); secs: its length (0 unknown); sound: its audio files' names, kept
// until soundUntil ('' kept); kept: a Read again that stopped part way. kind: a meeting or a test session; imported: an
// added recording; routine: its hand-off to a meeting routine (lib/meetroutines.ts), null none.
export interface Meeting {
  id: string; recorded: boolean; note: string; folder: string; start: string; secs: number; title: string; call: string;
  with: string[]; summary: string; notes: boolean; transcript: boolean; shots: number; pictures: string[]; sound: string[];
  soundUntil: string; recording: boolean; writing: boolean; failed: string; reading: Reading | null; kept: { done: number; total: number } | null;
  kind: 'meeting' | 'test'; imported: boolean; routine: MeetingRoutine | null;
}
export interface MeetingList { meetings: Meeting[]; total: number; more: boolean; model: { id: string; name: string } }

const str = (v: unknown) => (typeof v === 'string' ? v : '');
const num = (v: unknown) => (typeof v === 'number' && v > 0 ? Math.floor(v) : 0);
const strs = (v: unknown) => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string' && !!x) : []);

// meetingOne is one meeting made safe (null: not one).
export function meetingOne(raw: unknown): Meeting | null {
  if (!raw || typeof raw !== 'object') return null;
  const o = raw as Record<string, unknown>;
  if (typeof o.id !== 'string' || !o.id) return null;
  const k = o.kept && typeof o.kept === 'object' ? (o.kept as Record<string, unknown>) : null;
  return {
    id: o.id, recorded: o.recorded === true, note: str(o.note), folder: str(o.folder), start: str(o.start), secs: num(o.secs),
    title: str(o.title) || o.id, call: str(o.call), with: strs(o.with), summary: str(o.summary), notes: o.notes === true,
    transcript: o.transcript === true, shots: num(o.shots), pictures: strs(o.pictures), sound: strs(o.sound), soundUntil: str(o.soundUntil),
    recording: o.recording === true, writing: o.writing === true, failed: str(o.failed), reading: readingOne(o.reading),
    kept: k && num(k.total) ? { done: num(k.done), total: num(k.total) } : null,
    kind: o.kind === 'test' ? 'test' : 'meeting', imported: o.imported === true, routine: meetingRoutineOf(o.routine),
  };
}

// meetingListOf: the list made safe (an older agent has no such route: none).
export function meetingListOf(raw: unknown): MeetingList {
  const o = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
  const meetings = Array.isArray(o.meetings) ? o.meetings.map(meetingOne).filter((m): m is Meeting => !!m) : [];
  const md = o.model && typeof o.model === 'object' ? (o.model as Record<string, unknown>) : {};
  return { meetings, total: typeof o.total === 'number' ? o.total : meetings.length, more: o.more === true, model: { id: str(md.id), name: str(md.name) } };
}

export const getMeetings = (limit = 300) => api<unknown>(`/api/voice/meeting/list?limit=${limit}`).then(meetingListOf);
export const getMeeting = (id: string) => api<unknown>(`/api/voice/meeting/list?id=${encodeURIComponent(id)}`)
  .then((r) => meetingListOf(r).meetings[0] ?? null);

// meetingsHere: the page exists on this computer (a computer that has Meetings in lib/shared/features.json, with
// Meetings on in Features).
export const meetingsHere = (os: string, on: boolean) => on && featureIds(os).has('meetings');

// ---- words ---------------------------------------------------------------------------------------------------------

const date = (s: string) => { const d = new Date(s); return isNaN(d.getTime()) ? null : d; };
const dayKey = (d: Date) => `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;

// dayLabel is a day's heading: Today, Yesterday, else "Monday 7 December" ("… 2025" in another year).
export function dayLabel(d: Date, now = new Date()): string {
  if (dayKey(d) === dayKey(now)) return 'Today';
  const y = new Date(now); y.setDate(y.getDate() - 1);
  if (dayKey(d) === dayKey(y)) return 'Yesterday';
  return d.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long', ...(d.getFullYear() !== now.getFullYear() ? { year: 'numeric' } : {}) });
}

// byDay groups the list (already newest first) under their day's heading.
export function byDay(list: Meeting[], now = new Date()): { day: string; items: Meeting[] }[] {
  const out: { day: string; items: Meeting[] }[] = [];
  for (const m of list) {
    const d = date(m.start);
    const day = d ? dayLabel(d, now) : 'Earlier';
    if (out.at(-1)?.day === day) out.at(-1)!.items.push(m);
    else out.push({ day, items: [m] });
  }
  return out;
}

// clock is a time of day ("14:05", in this computer's way).
export const clock = (s: string) => { const d = date(s); return d ? d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) : ''; };

// longDate is a meeting's date in full ("Wednesday 9 December 2026, 14:05").
export const longDate = (s: string) => {
  const d = date(s);
  return d ? `${d.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' })}, ${clock(s)}` : '';
};

// lengthWords is how long: "under a minute", "41 min", "1 h 2 min" ('' unknown).
export function lengthWords(secs: number): string {
  if (secs <= 0) return '';
  if (secs < 60) return 'under a minute';
  const m = Math.round(secs / 60);
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h${m % 60 ? ` ${m % 60} min` : ''}`;
}

// firstLine is the summary's first sentence or line, for a row.
export function firstLine(s: string): string {
  const t = s.trim().split('\n')[0].trim();
  const i = t.search(/[.!?](\s|$)/);
  return i > 0 ? t.slice(0, i + 1) : t;
}

// withWords is who it was with: "Sam and Priya", "Sam, Priya and 2 others".
export function withWords(names: string[]): string {
  if (names.length <= 1) return names[0] ?? '';
  if (names.length <= 3) return `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`;
  return `${names.slice(0, 2).join(', ')} and ${names.length - 2} others`;
}

// matches: the meeting has every word of q in its title, who it was with, its call, its summary, its kind or its routine.
export function matches(m: Meeting, q: string): boolean {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const hay = [m.title, m.call, m.summary, ...m.with, m.id, m.kind === 'test' ? 'test session' : '', m.imported ? 'imported recording' : '',
    m.routine?.routineName ?? ''].join('\n').toLowerCase();
  return words.every((w) => hay.includes(w));
}

// RowState is the one thing a row says about what is happening to it, and the button that goes with it.
export interface RowState { text: string; tone: '' | 'busy' | 'warn' | 'live'; act?: 'notes' | 'continue' | 'stop' | 'now' | 'again' }

// waitWords is "Waiting for ‘Pricing review’ to be read first" from the pass's words, with the meeting's title in
// place of its folder's name when it's in the list.
function waitWords(r: Reading, list: Meeting[]): string {
  const w = r.words.replace(/^Reading (again|what was skipped):\s*/, '');
  if (!w || w === r.words) return 'Waiting its turn';
  const out = w.replace(/‘([^’]+)’/, (all, id: string) => { const m = list.find((x) => x.id === id); return m ? `‘${m.title}’` : all; });
  return out[0].toUpperCase() + out.slice(1);
}

// rowState is what a row says ('' when nothing is happening and nothing is missing).
export function rowState(m: Meeting, list: Meeting[] = []): RowState | null {
  if (m.recording) return { text: 'Recording now', tone: 'live' };
  const r = m.reading;
  if (r && !r.ended) {
    if (r.waiting) return { text: waitWords(r, list), tone: 'busy', act: r.again ? 'stop' : 'now' };
    return { text: `Reading… ${r.done} of ${r.total}${leftWords(r.left)}`, tone: 'busy', act: r.again ? 'stop' : 'now' };
  }
  if (m.writing) return { text: 'Claude is writing the notes…', tone: 'busy' };
  if (m.kept) return { text: `Read again stopped at ${m.kept.done} of ${m.kept.total}`, tone: 'warn', act: m.sound.length ? 'continue' : undefined };
  if (!m.recorded || m.notes) return null;
  if (m.transcript) return { text: m.failed ? `No notes yet: ${m.failed}` : 'No notes yet', tone: 'warn', act: 'notes' };
  return { text: 'No transcript yet', tone: 'warn', act: m.sound.length ? 'again' : undefined };
}

// setLine is what is set, in one quiet line: "Starts by itself on calls · records sound · notes by Claude" (each part
// only when true; '' when none is).
export function setLine(m: Pick<VoiceMeeting, 'auto' | 'autoMode' | 'record'>, claude: boolean): string {
  const parts: string[] = [];
  if (meetAuto(m) === 'start') parts.push('starts by itself on calls');
  else if (meetAuto(m) === 'ask') parts.push('asks when a call starts');
  if (m.record) parts.push('records sound');
  if (m.record && claude) parts.push('notes by Claude');
  const s = parts.join(' · ');
  return s ? s[0].toUpperCase() + s.slice(1) : '';
}

// nowWords is the meeting on: who or which call, how long so far, whether it records ("Teams call · 12 min ·
// Recording"; paused: "Paused").
export function nowWords(m: VoiceMeeting, now = Date.now()): { title: string; line: string } {
  const title = m.call ? `${m.call} call` : 'Meeting';
  const since = m.since ? Date.parse(m.since) : NaN;
  const parts: string[] = [];
  if (Number.isFinite(since)) parts.push(lengthWords(Math.max(1, (now - since) / 1000)) || 'just started');
  if (m.paused) parts.push('Paused');
  else if (m.recording === 'on') parts.push('Recording');
  else if (m.recording === 'asking') parts.push('Not recording yet');
  else if (m.recording === 'failed') parts.push('Recording stopped');
  else parts.push('Listening, not recording');
  return { title, line: parts.join(' · ') };
}

// soundDate is the day the sound is deleted ("Its sound is deleted on 8 January"); '' kept.
export function soundDate(s: string, now = new Date()): string {
  const d = date(s);
  if (!d) return '';
  return d.toLocaleDateString(undefined, { day: 'numeric', month: 'long', ...(d.getFullYear() !== now.getFullYear() ? { year: 'numeric' } : {}) });
}

// whichMeeting is the meeting an "open" points at: its id, its notes' or folder's vault path, or a file in its folder
// (the island's Open gives the notes' or the transcript's path). '' none.
export function whichMeeting(list: Meeting[], arg: string): string {
  if (!arg) return '';
  for (const m of list) {
    if (m.id === arg || (m.note && m.note === arg) || (m.folder && (m.folder === arg || arg.startsWith(`${m.folder}/`)))) return m.id;
  }
  return '';
}

// isMeetingPath: a vault path that is a meeting's (in Meetings/), so "open" goes to the Meetings page.
export const isMeetingPath = (p: string) => /^Meetings\/[^/]/.test(p);
