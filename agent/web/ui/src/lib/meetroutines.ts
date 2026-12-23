// SPDX-License-Identifier: GPL-3.0-or-later
// Meeting routines (PROTOCOL 66), for the Meetings page (components/Meetings.svelte, MeetingRoutines.svelte,
// MeetingAdd.svelte): a routine says "meetings like this → this project, these instructions, hand to a coding agent".
// After a meeting's notes (or a test session's report) are written, Orbit makes a hand-off (a job) for each routine
// that matches; a coding agent picks it up through Orbit's MCP tools and reports back. Here: the routines and jobs
// made safe, the two templates, what a meeting row says about its hand-off, and the calls (adding a recording,
// starting a test session, handing a meeting to a routine, cancelling a job). Pure where it can be, so tests can run
// it: test/meetroutines.test.ts.
import { api, ApiError, hooks, post } from './api';

export type RoutineWhen = 'test' | 'meetings' | 'imported' | 'all';
export type MeetingKind = 'meeting' | 'test';

// Routine is one of the config's meetingRoutines.
export interface Routine {
  id: string; name: string; on: boolean; when: RoutineWhen; titleHas: string; project: string; forge: string; instructions: string; autoHand: boolean;
}

// JobState is a hand-off's state (routine.json); working is what an agent may report while it works.
export type JobState = 'waiting' | 'taken' | 'working' | 'done' | 'partial' | 'failed' | 'cancelled';

// Job is one hand-off as GET /api/meeting/routines lists it: issues in its brief, of those fixed; dismissed: the user
// dismissed it (partial or failed) so it no longer needs them.
export interface Job { id: string; meeting: string; title: string; date: string; kind: string; routineName: string; state: JobState; project: string; issues: number;
  fixed: number; dismissed: boolean }

// MeetingRoutine is what a meeting row says about its hand-off (the meetings list's `routine`).
export interface MeetingRoutine { id: string; routineName: string; state: JobState; summary: string; links: string[]; fixed: number; total: number; dismissed: boolean }

export const WHEN: { id: RoutineWhen; label: string; hint: string }[] = [
  { id: 'test', label: 'Test sessions', hint: 'Test sessions, live or added from a recording' },
  { id: 'meetings', label: 'Meetings', hint: 'Meetings, not test sessions' },
  { id: 'imported', label: 'Added recordings', hint: 'Recordings you add, of either kind' },
  { id: 'all', label: 'All', hint: 'Every meeting and test session' },
];

const STATES: JobState[] = ['waiting', 'taken', 'working', 'done', 'partial', 'failed', 'cancelled'];
const str = (v: unknown) => (typeof v === 'string' ? v : '');
const num = (v: unknown) => (typeof v === 'number' && v > 0 ? Math.floor(v) : 0);
const strs = (v: unknown) => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string' && !!x) : []);
const obj = (v: unknown) => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null);
const stateOf = (v: unknown): JobState => (STATES.includes(v as JobState) ? (v as JobState) : 'waiting');

// routineOne is one routine made safe (null: not one).
export function routineOne(raw: unknown): Routine | null {
  const o = obj(raw);
  if (!o || typeof o.id !== 'string' || !o.id) return null;
  return {
    id: o.id, name: str(o.name), on: o.on !== false, when: WHEN.some((w) => w.id === o.when) ? (o.when as RoutineWhen) : 'all',
    titleHas: str(o.titleHas), project: str(o.project), forge: str(o.forge), instructions: str(o.instructions), autoHand: o.autoHand !== false,
  };
}

// jobOne is one hand-off made safe; issues is a count or the issues themselves.
export function jobOne(raw: unknown): Job | null {
  const o = obj(raw);
  if (!o || typeof o.id !== 'string' || !o.id) return null;
  return {
    id: o.id, meeting: str(o.meeting), title: str(o.title) || str(o.meeting), date: str(o.date), kind: str(o.kind), routineName: str(o.routineName),
    state: stateOf(o.state), project: str(o.project), issues: Array.isArray(o.issues) ? o.issues.length : num(o.issues), fixed: num(o.fixed), dismissed: o.dismissed === true,
  };
}

// Routines is GET /api/meeting/routines: the routines, the hand-offs, and the prompt for a scheduled coding agent
// (what Copy agent prompt copies; `orbit routine prompt` prints the same).
export interface Routines { routines: Routine[]; jobs: Job[]; agentPrompt: string }

// routinesOf: GET /api/meeting/routines made safe.
export function routinesOf(raw: unknown): Routines {
  const o = obj(raw) ?? {};
  return {
    agentPrompt: str(o.agentPrompt),
    routines: Array.isArray(o.routines) ? o.routines.map(routineOne).filter((r): r is Routine => !!r) : [],
    jobs: Array.isArray(o.jobs) ? o.jobs.map(jobOne).filter((j): j is Job => !!j) : [],
  };
}

// meetingRoutineOf is a meeting row's hand-off made safe (null: none).
export function meetingRoutineOf(raw: unknown): MeetingRoutine | null {
  const o = obj(raw);
  if (!o || typeof o.id !== 'string' || !o.id) return null;
  return { id: o.id, routineName: str(o.routineName), state: stateOf(o.state), summary: str(o.summary), links: strs(o.links).filter(isWebLink),
    fixed: num(o.fixed), total: num(o.total), dismissed: o.dismissed === true };
}

// isWebLink: only http(s) links become links on the page (an agent wrote them).
export const isWebLink = (s: string) => /^https?:\/\/[^\s]+$/i.test(s);

// linkLabel is a link's short name: "PR #12" for a pull request, else its host and path.
export function linkLabel(s: string): string {
  const pr = s.match(/\/pull(?:s)?\/(\d+)|\/merge_requests\/(\d+)/);
  if (pr) return `PR #${pr[1] ?? pr[2]}`;
  try { const u = new URL(s); return (u.host + u.pathname).replace(/\/$/, ''); } catch { return s; }
}

// ---- words ---------------------------------------------------------------------------------------------------------

// kindBadges are a meeting row's badges: Test for a test session, Imported for an added recording.
export const kindBadges = (m: { kind?: string; imported?: boolean }) => [m.kind === 'test' ? 'Test' : '', m.imported ? 'Imported' : ''].filter(Boolean);

// routineChip is what a hand-off's state says, the same on the meetings list, the meeting and the Routines dialog:
// Waiting, With agent, Done 4 of 5, Done 4 of 5 · needs you, Needs you; once dismissed, Partly done 4 of 5 or Failed.
export function routineChip(r: Pick<MeetingRoutine, 'state' | 'fixed' | 'total'> & { dismissed?: boolean }): { text: string; tone: '' | 'busy' | 'warn' | 'ok' } {
  const of = r.total ? ` ${r.fixed} of ${r.total}` : '';
  switch (r.state) {
    case 'waiting': return { text: 'Waiting', tone: '' };
    case 'taken': case 'working': return { text: 'With agent', tone: 'busy' };
    case 'done': return { text: `Done${of}`, tone: 'ok' };
    case 'partial':
      if (r.dismissed) return { text: `Partly done${of}`, tone: '' };
      return { text: of ? `Done${of} · needs you` : 'Needs you', tone: 'warn' };
    case 'failed': return r.dismissed ? { text: 'Failed', tone: '' } : { text: 'Needs you', tone: 'warn' };
    case 'cancelled': return { text: 'Cancelled', tone: '' };
  }
}

// jobChip is routineChip for a hand-off in the Routines dialog's list (its issues and fixed as the row's total and fixed).
export const jobChip = (j: Pick<Job, 'state' | 'issues' | 'fixed' | 'dismissed'>) => routineChip({ state: j.state, fixed: j.fixed, total: j.issues, dismissed: j.dismissed });

// cancellable: a hand-off nobody has finished yet.
export const cancellable = (s: JobState) => s === 'waiting' || s === 'taken' || s === 'working';

// Settle is the user's answer to a hand-off that ended partial or failed: Mark done, Send back to the agent (waiting
// again, its issues as they are), Dismiss (it no longer needs you).
export type Settle = 'done' | 'again' | 'dismiss';

// settleActs are the answers a hand-off offers (none unless it ended partial or failed; Dismiss only once).
export function settleActs(r: { state: JobState; dismissed?: boolean }): { do: Settle; label: string }[] {
  if (r.state !== 'partial' && r.state !== 'failed') return [];
  return [{ do: 'done', label: 'Mark done' }, { do: 'again', label: 'Send back to the agent' }, ...(r.dismissed ? [] : [{ do: 'dismiss' as const, label: 'Dismiss' }])];
}

// settleSaid is the toast after an answer.
export const settleSaid: Record<Settle, string> = { done: 'Marked done', again: 'Sent back. A scheduled agent picks it up.', dismiss: 'Dismissed' };

// whenWords is a routine's one line: "Test sessions · title has “shop” · /home/u/shop · hands over by itself".
export function whenWords(r: Routine): string {
  const parts = [WHEN.find((w) => w.id === r.when)?.label ?? 'All'];
  if (r.titleHas.trim()) parts.push(`title has “${r.titleHas.trim()}”`);
  parts.push(r.project.trim() || 'no project folder yet');
  if (!r.autoHand) parts.push('only when you hand it');
  return parts.join(' · ');
}

// ---- templates and checks ------------------------------------------------------------------------------------------

export const TEMPLATES: { id: string; name: string; when: RoutineWhen; hint: string; instructions: string }[] = [
  {
    id: 'fix-tests', name: 'Fix what testing found', when: 'test', hint: 'Each issue a tester spoke or marked becomes a fix in a pull request.',
    instructions: 'Fix the issues the tester found. Keep each fix small and in the style of the code around it, and add a test when the project ' +
      'has tests for that part. Don’t change how anything else looks or works. If an issue needs a product or design decision, or you can’t ' +
      'reproduce it, mark it needs-human and say what you need to know.',
  },
  {
    id: 'do-agreed', name: 'Do what the meeting agreed', when: 'meetings', hint: 'Only the code changes everyone clearly agreed on.',
    instructions: 'Do only what the meeting clearly agreed should change in the code. Ideas, open questions and things someone will “look into” ' +
      'are not agreed: leave them out. Write user stories for what you change. If nothing in the meeting was agreed for the code, change ' +
      'nothing and report that there was nothing to do.',
  },
];

// newRoutine is a new routine, from a template or blank; it is on and hands over by itself.
export function newRoutine(template = '', id = `r${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`): Routine {
  const t = TEMPLATES.find((x) => x.id === template);
  return { id, name: t?.name ?? '', on: true, when: t?.when ?? 'all', titleHas: '', project: '', forge: '', instructions: t?.instructions ?? '', autoHand: true };
}

// routineProblem is what keeps a routine from being saved ('' none).
export function routineProblem(r: Routine, all: Routine[] = []): string {
  if (!r.name.trim()) return 'Give the routine a name.';
  if (all.some((x) => x.id !== r.id && x.name.trim().toLowerCase() === r.name.trim().toLowerCase())) return 'Another routine has this name.';
  if (!r.project.trim()) return 'Add the project folder the agent works in.';
  if (!/^([a-zA-Z]:[\\/]|\\\\|\/|~)/.test(r.project.trim())) return 'The project folder needs a full path, like C:\\code\\shop or /home/you/shop.';
  return '';
}

// routineChoices are the routines Hand to in Add a recording and Start a test session offers: every one, those that
// are on first. A routine chosen there gets the hand-off on or off (PROTOCOL 66.5), and whatever its earlier
// hand-offs are doing: each recording makes its own.
export function routineChoices(all: Routine[]): { id: string; label: string }[] {
  return [...all.filter((r) => r.on), ...all.filter((r) => !r.on)].map((r) => ({ id: r.id, label: (r.name || 'Untitled routine') + (r.on ? '' : ' (off)') }));
}

// routineFor is the routine picked to begin with: for a test, the first one on for test sessions, else the first one
// on for everything; none for a meeting.
export function routineFor(all: Routine[], kind: MeetingKind): string {
  if (kind !== 'test') return '';
  const on = all.filter((r) => r.on);
  return (on.find((r) => r.when === 'test') ?? on.find((r) => r.when === 'all'))?.id ?? '';
}

// tidy trims a routine's text fields before it is saved.
export const tidy = (r: Routine): Routine => ({ ...r, name: r.name.trim(), titleHas: r.titleHas.trim(), project: r.project.trim(), forge: r.forge.trim(), instructions: r.instructions.trim() });

// ---- recordings ----------------------------------------------------------------------------------------------------

// RECORDING_TYPES are the files Add a recording takes (audio, or video of someone testing).
export const RECORDING_TYPES = ['wav', 'mp3', 'm4a', 'aac', 'ogg', 'opus', 'flac', 'webm', 'mp4', 'mov', 'mkv'];
export const RECORDING_ACCEPT = RECORDING_TYPES.map((t) => `.${t}`).join(',') + ',audio/*,video/*';

// recordingOk: a file Add a recording takes, by its name.
export const recordingOk = (name: string) => RECORDING_TYPES.includes(name.split('.').pop()?.toLowerCase() ?? '');

// titleFromFile is a recording's title from its file name: no extension, _ and runs of spaces as one space.
export const titleFromFile = (name: string) => name.replace(/\.[^.]+$/, '').replace(/[_]+/g, ' ').replace(/\s+/g, ' ').trim() || 'Recording';

// ---- calls ---------------------------------------------------------------------------------------------------------

export const getRoutines = () => api<unknown>('/api/meeting/routines').then(routinesOf);
export const putRoutines = (routines: Routine[]) => api<unknown>('/api/meeting/routines', { method: 'PUT', body: { routines: routines.map(tidy) } }).then(routinesOf);
export const handTo = (meeting: string, routine: string) => post<unknown>('/api/meeting/routines/hand', { meeting, routine });
export const cancelJob = (id: string) => post<unknown>('/api/meeting/jobs/cancel', { id });
export const settleJob = (id: string, how: Settle) => post<unknown>('/api/meeting/jobs/settle', { id, do: how });
export const startTest = (o: { routine?: string; title?: string; app?: TestWindow | null }) =>
  post<unknown>('/api/voice/meeting/test', {
    ...(o.routine ? { routine: o.routine } : {}),
    ...(o.title?.trim() ? { title: o.title.trim() } : {}),
    ...(o.app ? { app: { id: o.app.id, app: o.app.app, title: o.app.title } } : {}),
  });

// TestWindow is an open window a test session can capture (GET /api/voice/meeting/test/windows, PROTOCOL 66.2); tool:
// a coding tool's, a terminal's or the Claude app's, which the session skips unless it's the one picked.
export interface TestWindow { id: string; title: string; app: string; min: boolean; tool: boolean }

// testWindowsOf reads the windows' list, the apps likely under test first (not minimised, not a tool's), else front to back.
export function testWindowsOf(j: unknown): TestWindow[] {
  const raw = (j as { windows?: unknown } | null)?.windows;
  if (!Array.isArray(raw)) return [];
  const out: TestWindow[] = [];
  for (const w of raw) {
    const o = w as Record<string, unknown>;
    if (typeof o?.id !== 'string' || !o.id) continue;
    out.push({ id: o.id, title: typeof o.title === 'string' ? o.title : '', app: typeof o.app === 'string' ? o.app : '', min: o.min === true, tool: o.tool === true });
  }
  const rank = (w: TestWindow) => (w.tool ? 2 : 0) + (w.min ? 1 : 0);
  return out.map((w, i) => ({ w, i })).sort((a, b) => rank(a.w) - rank(b.w) || a.i - b.i).map((x) => x.w);
}

// testWindowLabel is a window's line in the picker: its app, then its title when that says more.
export const testWindowLabel = (w: TestWindow) =>
  (w.app && w.title && w.title !== w.app ? `${w.app}: ${w.title}` : w.title || w.app) + (w.min ? ' (minimised)' : '');

export const getTestWindows = () => api<unknown>('/api/voice/meeting/test/windows').then(testWindowsOf);

// importRecording sends a recording (multipart: file, title, kind, routine, modified) with upload progress; Orbit answers its
// meeting's id at once and reads it in the background (the row shows how far).
export function importRecording(file: File, o: { title: string; kind: MeetingKind; routine: string; onp?: (part: number) => void; signal?: AbortSignal }): Promise<{ id: string }> {
  return new Promise((resolve, reject) => {
    if (o.signal?.aborted) return reject(new ApiError('Cancelled', { cancelled: true }));
    const fd = new FormData();
    fd.append('file', file, file.name);
    fd.append('title', o.title.trim() || titleFromFile(file.name));
    fd.append('kind', o.kind);
    fd.append('routine', o.routine);
    if (file.lastModified > 0) fd.append('modified', String(file.lastModified)); // the meeting's date: the file's own
    const x = new XMLHttpRequest();
    const stop = () => x.abort();
    o.signal?.addEventListener('abort', stop);
    const done = () => o.signal?.removeEventListener('abort', stop);
    x.open('POST', '/api/voice/meeting/import');
    x.upload.onprogress = (e) => { if (e.lengthComputable && e.total) o.onp?.(e.loaded / e.total); };
    x.onload = () => {
      done();
      let j: any = null;
      try { j = JSON.parse(x.responseText); } catch { /* not JSON */ }
      if (x.status === 401 && j?.error === 'unauthorized') hooks.lost();
      if (x.status >= 200 && x.status < 300) resolve({ id: str(j?.id) });
      else reject(new ApiError(typeof j?.error === 'string' ? j.error : x.status === 404 ? 'This Orbithread can’t add recordings yet. Update it.'
        : x.status === 413 ? 'The file is too big.' : `Couldn’t add the recording (${x.status}). Try again.`, { status: x.status }));
    };
    x.onerror = () => { done(); reject(new ApiError('Can’t reach Orbithread', { network: true })); };
    x.onabort = () => { done(); reject(new ApiError('Cancelled', { cancelled: true })); };
    x.send(fd);
  });
}
