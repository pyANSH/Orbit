// SPDX-License-Identifier: GPL-3.0-or-later
// Live calls: one open two-way call between an AI agent and the user, which lasts while the agent works. The PC owns
// the call; this window shows what the phone shows, from the live "livecall" event (the newest lines only) and, when
// lines are missing in between, GET /api/agent/live/{id}. Lines are merged by their number, so nothing shows twice.
// The dashboard takes part by typing; it never uses a microphone. The pure parts (the first half) are tested.
import { api, enc, post, type ApiError } from './api';
import { hexId } from './core';

export type LiveState = 'ringing' | 'live' | 'text' | 'ended'; // live = by voice
export type LiveEnd = '' | 'user' | 'agent' | 'missed' | 'expired' | 'gone' | 'off';
export interface LiveLine {
  seq: number; from: 'agent' | 'user'; text: string; options: string[]; by: string;
  spoken: boolean; interrupted: boolean; heard: boolean; // heard: the agent has this line of the user's
  at: string;
}
export interface LiveDoing { state: 'working' | 'needs' | 'idle' | 'done'; tool: string; text: string }
export interface LiveCallView {
  id: string; agent: string; topic: string; reason: string; device: string; project: string; branch: string; app: string;
  state: LiveState; endReason: LiveEnd; quiet: boolean; // quiet: it came without ringing
  voiceBy: string; voiceName: string; // the device that holds the voice
  started: string; joined: string; ended: string;
  rev: number; first: number; last: number; lines: LiveLine[];
  doing: LiveDoing | null;
  pending: { id: string; title: string } | null; // a permission question of this agent: answered on its own page, never by words here
  msg: string; // the agent message that carried the opening
}

// ---- pure ------------------------------------------------------------------------------------------------------

const STATES = ['ringing', 'live', 'text', 'ended'], ENDS = ['user', 'agent', 'missed', 'expired', 'gone', 'off'], DOING = ['working', 'needs', 'idle', 'done'];
export const MAX_LINE = 4000; // the PC refuses longer ones
const MAX_KEPT = 500;
const str = (v: unknown, max = 500) => (typeof v === 'string' ? v.slice(0, max) : '');
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0);
const time = (v: unknown) => (typeof v === 'string' && !v.startsWith('0001-') && !isNaN(Date.parse(v)) ? v : ''); // Go's zero time = none

function normLine(v: unknown): LiveLine | null {
  const l = v as Record<string, unknown> | null;
  if (!l || typeof l !== 'object' || !num(l.seq) || (l.from !== 'agent' && l.from !== 'user')) return null;
  return {
    seq: num(l.seq), from: l.from, text: str(l.text, MAX_LINE), by: str(l.by, 80),
    options: l.from === 'agent' && Array.isArray(l.options) ? [...new Set(l.options.filter((o): o is string => typeof o === 'string' && !!o.trim()))].slice(0, 6) : [],
    spoken: l.spoken === true, interrupted: l.interrupted === true, heard: l.heard === true, at: time(l.at),
  };
}

// normCall: a call as the PC sends it → a well-formed one, or null when it isn't one.
export function normCall(v: unknown): LiveCallView | null {
  const c = v as Record<string, any> | null;
  if (!c || typeof c !== 'object' || typeof c.id !== 'string' || !c.id || !STATES.includes(c.state)) return null;
  const lines = (Array.isArray(c.lines) ? c.lines : []).map(normLine).filter((l: LiveLine | null): l is LiveLine => !!l).sort((a: LiveLine, b: LiveLine) => a.seq - b.seq);
  return {
    id: c.id, agent: str(c.agent, 80) || 'An agent', topic: str(c.topic, 300), reason: str(c.reason), device: str(c.device, 80), project: str(c.project, 80), branch: str(c.branch, 200), app: str(c.app, 80),
    state: c.state, endReason: ENDS.includes(c.endReason) ? c.endReason : '', quiet: c.quiet === true, voiceBy: str(c.voiceBy, 200), voiceName: str(c.voiceName, 80),
    started: time(c.started), joined: time(c.joined), ended: time(c.ended), rev: num(c.rev),
    first: num(c.first) || lines[0]?.seq || 0, last: Math.max(num(c.last), lines.at(-1)?.seq || 0), lines,
    doing: DOING.includes(c.doing?.state) ? { state: c.doing.state, tool: str(c.doing.tool, 80), text: str(c.doing.text, 300) } : null,
    pending: typeof c.pending?.id === 'string' && c.pending.id ? { id: c.pending.id, title: str(c.pending.title, 300) } : null,
    msg: str(c.msg, 200),
  };
}

export const callOpen = (c: LiveCallView | null | undefined): c is LiveCallView => !!c && c.state !== 'ended';

// mergeCall: what is known and a view that just arrived → what to show. An older view of the same call (a lower rev)
// changes nothing but may fill in lines that were missing; an older call never replaces a newer one. gap: lines
// between the two are missing, so the whole call has to be read.
export function mergeCall(was: LiveCallView | null, next: LiveCallView): { call: LiveCallView; gap: boolean } {
  if (!was || was.id !== next.id) {
    if (was && was.started && next.started && Date.parse(next.started) < Date.parse(was.started)) return { call: was, gap: false };
    return { call: next, gap: next.first > 1 };
  }
  const [older, newer] = next.rev < was.rev ? [next, was] : [was, next];
  const by = new Map(older.lines.map((l) => [l.seq, l]));
  for (const l of newer.lines) by.set(l.seq, l);
  const lines = [...by.values()].sort((a, b) => a.seq - b.seq).slice(-MAX_KEPT);
  return {
    call: { ...newer, lines, first: lines[0]?.seq || 0, last: Math.max(was.last, next.last) },
    gap: next.first > was.last + 1,
  };
}

// stateLine: the call's state in words.
export function stateLine(c: LiveCallView): string {
  if (c.state === 'ringing') return c.quiet ? 'Wants to talk, without ringing' : 'Ringing your phone';
  if (c.state === 'live') return c.voiceName ? `Talking on ${c.voiceName}` : 'Talking on your phone';
  if (c.state === 'text') return 'Text chat';
  const why: Record<LiveEnd, string> = {
    user: 'you hung up', agent: `${c.agent} hung up`, missed: 'nobody answered', expired: 'nobody said anything for a long time',
    gone: `${c.agent} isn’t running anymore`, off: 'live calls were turned off', '': '',
  };
  return why[c.endReason] ? `Ended: ${why[c.endReason]}` : 'Ended';
}

// doingLine: what the agent does now ('' when the PC doesn't know).
export function doingLine(d: LiveDoing | null): string {
  if (!d) return '';
  if (d.state === 'working') return ['Working', d.tool, d.text].filter(Boolean).join(' · ');
  return d.state === 'needs' ? 'Waits for you' : d.state === 'done' ? 'Finished its turn' : 'Listening';
}

// openOptions: the answers the agent's newest line offers, until the user has said something after it.
export function openOptions(c: LiveCallView): { seq: number; options: string[] } | null {
  const l = c.lines.at(-1);
  return callOpen(c) && l?.from === 'agent' && l.options.length ? { seq: l.seq, options: l.options } : null;
}

// afterSent: the text box once `sent` has gone: what was typed meanwhile stays.
export const afterSent = (now: string, sent: string) => (now === sent ? '' : now.startsWith(sent) ? now.slice(sent.length).trimStart() : now);

// Cids: one random id per line. Sending the same line again after a failure reuses its id, so the PC adds it once even
// when the first try did arrive. key: where the line comes from (the text box, or one button).
export class Cids {
  private readonly ids = new Map<string, { text: string; cid: string }>();
  take(key: string, text: string): string {
    const old = this.ids.get(key);
    if (old?.text === text) return old.cid;
    const cid = hexId(32);
    this.ids.set(key, { text, cid });
    return cid;
  }
  sent(key: string) { this.ids.delete(key); }
}

// ---- state -----------------------------------------------------------------------------------------------------

export const livecall = $state({
  v: null as LiveCallView | null,
  endedAt: 0, // when this window saw the call end (ms): its card stays a moment to say why; 0 = not seen, or put away
});
const cids = new Cids();
let heard = 0, gapId = '', gapTo = 0, gapTries = 0, gapTimer: ReturnType<typeof setTimeout> | undefined;

function apply(next: LiveCallView, whole = false) {
  const was = livecall.v, { call, gap } = mergeCall(was, next);
  heard++;
  if (call === was) return;
  if (call.id !== was?.id) { livecall.endedAt = 0; gapId = ''; clearTimeout(gapTimer); }
  else if (callOpen(was) && !callOpen(call)) livecall.endedAt = Date.now();
  livecall.v = call;
  if (whole) { if (gapId === call.id && next.last + 1 >= gapTo) { gapId = ''; clearTimeout(gapTimer); } }
  else if (gap) {
    gapTo = gapId === call.id ? Math.max(gapTo, next.first) : next.first;
    if (gapId !== call.id) { gapId = call.id; gapTries = 0; void fillGap(call.id); }
  }
}

// fillGap reads the whole call; while that fails, or came before the newest gap, it tries again, less and less often.
async function fillGap(id: string) {
  if (gapId !== id) return;
  const e = await loadCall(id);
  if (gapId !== id) return;
  if (e?.status === 404 || ++gapTries >= 6) { gapId = ''; return; }
  clearTimeout(gapTimer);
  gapTimer = setTimeout(() => fillGap(id), 1000 * 2 ** gapTries);
}

/** The live "livecall" event. */
export function onLiveCallEvent(data: unknown) {
  const c = normCall(data);
  if (c) apply(c);
}

/** loadCall: one call with all its lines → the error, if it couldn't be read. */
export async function loadCall(id: string): Promise<ApiError | null> {
  try {
    const c = normCall(await api(`/api/agent/live/${enc(id)}`, { timeout: 8000, raw: true }));
    if (c) apply(c, true);
    return null;
  } catch (e) { return e as ApiError; }
}

/** loadLive: the open call, on hello and after a reconnect. An older Orbithread has none. */
export async function loadLive() {
  const before = heard;
  try {
    const c = normCall((await api('/api/agent/live', { timeout: 8000, raw: true }))?.call);
    if (c) apply(c);
    else if (before === heard) clearLive(); // an event that came meanwhile knows better
  } catch (e) {
    if ([403, 404].includes((e as ApiError).status) && before === heard) clearLive();
  }
}
function clearLive() { livecall.v = null; livecall.endedAt = 0; gapId = ''; clearTimeout(gapTimer); }

// A view in an answer is merged like an event: what came over the stream in the meantime stays.
const took = (r: unknown) => { const c = normCall(r); if (c) apply(c); };
/** joinCall: take the call here, as text: the phones stop ringing. */
export const joinCall = async (id: string) => took(await post(`/api/agent/live/${enc(id)}/join`, { mode: 'text' }));
/** endCall: hang up, or decline while it rings. */
export const endCall = async (id: string) => took(await post(`/api/agent/live/${enc(id)}/end`));

/** sendLine: the user's words. No answer at all is tried once more by itself, with the same id. */
export async function sendLine(id: string, text: string, key = 'text') {
  const k = `${id} ${key}`, body = { cid: cids.take(k, text), text };
  const send = () => post(`/api/agent/live/${enc(id)}/lines`, body);
  try { await send(); }
  catch (e) { if (!(e as ApiError).network) throw e; await send(); }
  cids.sent(k);
}
