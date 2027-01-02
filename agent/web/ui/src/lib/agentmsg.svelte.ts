// SPDX-License-Identifier: GPL-3.0-or-later
// Agent messages (docs/NOTES.md 6): what AI agents send beyond notifications — full-page alerts, questions the
// agent waits on, completion reports, and "call me" (urgent: the phones ring). This is the inbox (GET
// /api/agent/messages, kept fresh by the live "agentmsg" event) and the queue of messages shown full page
// (components/AgentPage.svelte). The pure parts — queue order, countdown, state labels, filters — are tested.
import { clearAnswer } from './drafts';
import { api, enc, post } from './api';
import { callOpen, livecall } from './livecall.svelte';
import { normQuiet } from './quiet';
import type { Quiet } from './types';

export type AgentKind = 'alert' | 'question' | 'report';
export type AgentLevel = 'info' | 'success' | 'warn' | 'error';
export type AgentCall = '' | 'call' | 'priority';
export type AgentState = 'open' | 'answered' | 'dismissed' | 'expired' | 'done';
export interface AgentMsg {
  id: string; kind: AgentKind; agent: string; title: string; body?: string; level?: AgentLevel | ''; options?: string[]; allowText?: boolean; urgent?: boolean;
  call?: AgentCall; callReason?: string; // a question escalated into a call ("priority" breaks through Do Not Disturb)
  state: AgentState; answer?: string; answeredBy?: string; answeredAt?: string; expires?: string; note?: string; device: string; created: string; read: boolean;
  quiet?: boolean; // it came in the quiet hours, during a pause or from a muted agent: in the inbox only
  tool?: string; // a permission request from an agent's hook (PROTOCOL 42.2): the tool
  session?: string; // the live session it came from, when Orbit knows (PROTOCOL 42)
  open?: AgentOpen; // the agent's chat in its app, to go back to (PROTOCOL 42.6): "Open in T3 Code"
  // A form (PROTOCOL 67): several questions answered together. details is the agent's own text (body is written for
  // apps without forms); answers: one per question once answered ('' = not answered, from an app without forms).
  questions?: AgentQuestion[]; details?: string; answers?: string[];
  live?: string; // it opened this live call (lib/livecall.svelte.ts): shown as the call, not as a question with an answer form
}
export interface AgentQuestion { question: string; details?: string; options: string[]; allowText: boolean }
// AgentOpen: what the PC opens for "Open in T3 Code". The PC builds the link itself; the dashboard only shows the label.
export interface AgentOpen { kind: string; label: string; web?: string }
// OPEN_KINDS: the apps the PC can open (its own table, PROTOCOL 42.6), with their default label.
const OPEN_KINDS: Record<string, string> = { t3code: 'Open in T3 Code' };
// normOpen: a message's "open" → a well-formed one, or undefined (unknown kind; a web link that isn't https).
export function normOpen(v: unknown): AgentOpen | undefined {
  const o = v as Record<string, unknown> | null;
  if (!o || typeof o !== 'object' || typeof o.kind !== 'string' || !OPEN_KINDS[o.kind]) return undefined;
  const label = typeof o.label === 'string' && o.label.trim() ? o.label.trim().slice(0, 60) : OPEN_KINDS[o.kind];
  const web = typeof o.web === 'string' && /^https:\/\/[^\s]+$/.test(o.web) && o.web.length <= 600 ? o.web : '';
  return { kind: o.kind, label, ...(web ? { web } : {}) };
}
export type AgentFilter = 'all' | 'question' | 'report' | 'alert';
export const AGENT_FILTERS: { id: AgentFilter; label: string }[] = [{ id: 'all', label: 'All' }, { id: 'question', label: 'Questions' }, { id: 'report', label: 'Reports' }, { id: 'alert', label: 'Alerts' }];

// ---- pure ------------------------------------------------------------------------------------------------------

const KINDS = ['alert', 'question', 'report'], STATES = ['open', 'answered', 'dismissed', 'expired', 'done'], LEVELS = ['info', 'success', 'warn', 'error'];
const str = (v: unknown, max = 200000) => (typeof v === 'string' ? v.slice(0, max) : '');
const time = (v: unknown) => (typeof v === 'string' && !v.startsWith('0001-') && !isNaN(Date.parse(v)) ? v : ''); // Go's zero time = none
export const ms = (iso: string | undefined) => (iso ? Date.parse(iso) || 0 : 0);

// normQuestions: a form's questions → well-formed ones (at most 8), or undefined for an ordinary question.
export function normQuestions(v: unknown): AgentQuestion[] | undefined {
  if (!Array.isArray(v)) return undefined;
  const out = v.slice(0, 8).flatMap((x): AgentQuestion[] => {
    const q = x as Record<string, unknown> | null;
    if (!q || typeof q !== 'object' || !str(q.question, 300).trim()) return [];
    const options = Array.isArray(q.options) ? q.options.filter((o): o is string => typeof o === 'string' && !!o.trim()).slice(0, 6) : [];
    return [{ question: str(q.question, 300), ...(str(q.details, 2000) ? { details: str(q.details, 2000) } : {}), options, allowText: q.allowText === true || !options.length }];
  });
  return out.length ? out : undefined;
}

// normMsg: one message as the agent sends it → a well-formed AgentMsg, or null when it isn't one.
export function normMsg(v: unknown): AgentMsg | null {
  const m = v as Record<string, unknown> | null;
  if (!m || typeof m !== 'object' || typeof m.id !== 'string' || !m.id || !KINDS.includes(m.kind as string)) return null;
  const kind = m.kind as AgentKind;
  const options = Array.isArray(m.options) ? m.options.filter((o): o is string => typeof o === 'string' && !!o.trim()).slice(0, 6) : [];
  return {
    id: m.id, kind, agent: str(m.agent, 80) || 'An agent', title: str(m.title, 200) || (kind === 'question' ? 'A question' : kind === 'report' ? 'Report' : 'Alert'), body: str(m.body),
    level: LEVELS.includes(m.level as string) ? (m.level as AgentLevel) : '', options, allowText: kind === 'question' && (m.allowText === true || !options.length), urgent: m.urgent === true && kind !== 'report',
    call: kind === 'question' && (m.call === 'call' || m.call === 'priority') ? m.call : '', callReason: str(m.callReason, 500),
    state: STATES.includes(m.state as string) ? (m.state as AgentState) : kind === 'question' ? 'open' : 'done',
    answer: str(m.answer), answeredBy: str(m.answeredBy, 80), answeredAt: time(m.answeredAt), expires: time(m.expires), note: str(m.note, 500), device: str(m.device, 80), created: time(m.created) || new Date(0).toISOString(), read: m.read === true,
    quiet: m.quiet === true,
    ...(str(m.tool, 80) ? { tool: str(m.tool, 80) } : {}),
    ...(str(m.session, 200) ? { session: str(m.session, 200) } : {}),
    ...(normOpen(m.open) ? { open: normOpen(m.open) } : {}),
    ...(kind === 'question' && str(m.live, 200) ? { live: str(m.live, 200) } : {}),
    ...(kind === 'question' && normQuestions(m.questions) ? { questions: normQuestions(m.questions), details: str(m.details), answers: Array.isArray(m.answers) ? m.answers.map((a) => str(a, 4000)) : [] } : {}),
  };
}

// formReady: every question of a form has an answer (a button picked, or text typed where it's allowed).
export function formReady(qs: AgentQuestion[], answers: string[]): boolean {
  return qs.length > 0 && qs.every((q, i) => { const a = (answers[i] || '').trim(); return !!a && (q.allowText || q.options.includes(a)); });
}
export const normList = (v: unknown): AgentMsg[] => sortNewest((Array.isArray(v) ? v : []).map(normMsg).filter((m): m is AgentMsg => !!m));
export const sortNewest = (l: AgentMsg[]) => [...l].sort((a, b) => ms(b.created) - ms(a.created) || (a.id < b.id ? 1 : -1));

// stateOf: the state as it is right now — an open question past its time has expired, whatever the last event said.
export function stateOf(m: AgentMsg, now: number): AgentState {
  return m.state === 'open' && m.expires && ms(m.expires) <= now ? 'expired' : m.state;
}
export const waiting = (m: AgentMsg, now: number) => m.kind === 'question' && stateOf(m, now) === 'open';

// callOf: the call that is on right now ('' once the question is answered, dismissed or expired).
export const callOf = (m: AgentMsg, now: number): AgentCall => (m.call && waiting(m, now) ? m.call : '');
// callLine: what the page says while the phones ring.
// RING_SECONDS: how long a phone rings for an agent's call (the phone's own limit).
export const RING_SECONDS = 30;

export function callLine(m: AgentMsg, now: number): { title: string; text: string; priority: boolean } | null {
  const c = callOf(m, now);
  if (c === 'priority') return { title: 'Priority call', text: `It breaks through Do Not Disturb: your phones ring for ${RING_SECONDS} seconds, starting softly.`, priority: true };
  if (c === 'call') return { title: 'Calling your phones', text: `They ring for ${RING_SECONDS} seconds.`, priority: false };
  if (m.urgent && (m.kind === 'question' ? waiting(m, now) : !m.read)) return { title: 'Your phones are ringing', text: `They stop when you ${m.kind === 'question' ? 'answer or dismiss this' : 'dismiss this'}.`, priority: false };
  return null;
}

// upsert: a message from a live event into the list (newest first, each id once, 300 kept like the agent).
export function upsert(list: AgentMsg[], m: AgentMsg): AgentMsg[] {
  return sortNewest([m, ...list.filter((x) => x.id !== m.id)]).slice(0, 300);
}

// wantsPage: does a message that just arrived (or changed) come up full page? New alerts and open questions do;
// reports, answers and what was already read don't. was = the message as known before (undefined: new).
export function wantsPage(m: AgentMsg, was: AgentMsg | undefined, now: number): boolean {
  if (was && m.call && !was.call && waiting(m, now)) return true; // an unanswered question just became a call
  if (m.kind === 'report' || was || m.quiet) return false; // quiet: it waits in the inbox
  return m.kind === 'question' ? waiting(m, now) : !m.read;
}

// duringCall: what may take the screen by itself while a live call is open. Someone may be typing in the call, and the
// page puts the focus on its first answer: the next Enter would allow a permission request nobody read. So those
// wait on the call's card, the board and the Inbox, and so do questions that aren't urgent.
export const duringCall = (m: AgentMsg): boolean => !!m.live || m.kind !== 'question' || (!m.tool && !!m.urgent);

// pageOrder: the order full-page messages are shown in. What was opened by hand comes first (pinned), then the
// urgent ones, then questions by how soon they expire, then the rest oldest first. Ids of messages that are gone are dropped.
export function pageOrder(ids: string[], list: AgentMsg[], now: number, pinned = ''): string[] {
  const by = new Map(list.map((m) => [m.id, m]));
  const rank = (m: AgentMsg) => (m.id === pinned ? 0 : callOf(m, now) === 'priority' ? 1 : m.urgent && (m.kind !== 'question' || waiting(m, now)) ? 1.5 : waiting(m, now) ? 2 : 3);
  const key = (m: AgentMsg) => (waiting(m, now) && m.expires ? ms(m.expires) : ms(m.created));
  return [...new Set(ids)].map((id) => by.get(id)).filter((m): m is AgentMsg => !!m).sort((a, b) => rank(a) - rank(b) || key(a) - key(b) || (a.id < b.id ? -1 : 1)).map((m) => m.id);
}

// countdown: the time left, short ("9:42", "1 h 05 min", "2 d 3 h"); '' when there is no expiry or it has passed.
export function countdown(expires: string | undefined, now: number): string {
  const left = Math.ceil((ms(expires) - now) / 1000);
  if (!expires || !ms(expires) || left <= 0) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  if (left < 3600) return `${Math.floor(left / 60)}:${pad(left % 60)}`;
  if (left < 86400) return `${Math.floor(left / 3600)} h ${pad(Math.floor((left % 3600) / 60))} min`;
  return `${Math.floor(left / 86400)} d ${Math.floor((left % 86400) / 3600)} h`;
}
// hurry: under a minute left.
export const hurry = (expires: string | undefined, now: number) => { const l = ms(expires) - now; return !!expires && l > 0 && l < 60000; };

export type Tone = 'wait' | 'ok' | 'muted' | 'warn' | 'error' | 'info';
const cut = (s: string, n: number) => (s.length > n ? `${s.slice(0, n - 1).trimEnd()}…` : s);
// stateLabel: the chip on an inbox row.
export function stateLabel(m: AgentMsg, now: number): { text: string; tone: Tone } {
  const s = stateOf(m, now);
  if (m.live) return s === 'open' ? { text: 'Live call', tone: 'wait' } : { text: s === 'expired' ? 'Live call · missed' : s === 'dismissed' ? 'Live call · declined' : 'Live call', tone: 'muted' };
  if (m.kind === 'question') {
    if (s === 'open' && m.call === 'priority') return { text: 'Priority call', tone: 'error' };
    if (s === 'open' && m.call === 'call') return { text: 'Calling you', tone: 'wait' };
    if (s === 'open') return { text: 'Waiting for you', tone: 'wait' };
    if (s === 'answered') return { text: `Answered: “${cut((m.answer || '').replace(/\s+/g, ' '), 40)}”`, tone: 'ok' };
    const called = m.call === 'priority' ? 'Priority call' : m.call ? 'Called' : '';
    if (s === 'expired' && m.tool) return { text: 'In the terminal', tone: 'muted' }; // the agent asked there, or its hook is gone
    if (s === 'expired') return { text: called ? `${called} · missed` : 'Expired', tone: called === 'Priority call' ? 'error' : 'muted' };
    return { text: called ? `${called} · dismissed` : 'Dismissed', tone: 'muted' };
  }
  if (m.kind === 'report') return m.level === 'error' ? { text: 'Failed', tone: 'error' } : m.level === 'warn' ? { text: 'Needs a look', tone: 'warn' } : m.level === 'success' ? { text: 'Done', tone: 'ok' } : { text: 'Report', tone: 'info' };
  return m.urgent ? { text: 'Urgent', tone: 'error' } : m.level === 'error' ? { text: 'Error', tone: 'error' } : m.level === 'warn' ? { text: 'Warning', tone: 'warn' } : m.level === 'success' ? { text: 'Good news', tone: 'ok' } : { text: 'Alert', tone: 'info' };
}

// kindIcon: the icon of a message, by kind and level.
export function kindIcon(m: Pick<AgentMsg, 'kind' | 'level' | 'urgent' | 'call' | 'live'>): string {
  if (m.urgent || m.call || m.live) return 'call';
  if (m.kind === 'question') return 'help';
  if (m.kind === 'report') return m.level === 'error' ? 'alert' : m.level === 'warn' ? 'alert' : 'list_checks';
  return m.level === 'success' ? 'check_circle' : m.level === 'error' || m.level === 'warn' ? 'alert' : 'bell';
}
export const levelOf = (m: Pick<AgentMsg, 'level' | 'urgent' | 'kind'>): AgentLevel => m.level || 'info';

export const filterMsgs = (list: AgentMsg[], f: AgentFilter) => (f === 'all' ? list : list.filter((m) => m.kind === f));
export const unreadCount = (list: AgentMsg[]) => list.filter((m) => !m.read).length;
// waitingCount: open questions; a live call has a card of its own.
export const waitingCount = (list: AgentMsg[], now: number) => list.filter((m) => !m.live && waiting(m, now)).length;

// optionKey: which answer a key picks ("1"…"6"), -1 for any other key.
export function optionKey(key: string, options: string[] = []): number {
  const n = /^[1-9]$/.test(key) ? Number(key) - 1 : -1;
  return n >= 0 && n < options.length ? n : -1;
}

// when: "just now", "5 min ago", "Tue 14:02", "3 Nov".
export function when(iso: string | undefined, now: number): string {
  const t = ms(iso);
  if (!t) return '';
  const d = Math.max(0, now - t) / 1000;
  if (d < 60) return 'just now';
  if (d < 3600) return `${Math.floor(d / 60)} min ago`;
  if (d < 86400) return `${Math.floor(d / 3600)} h ago`;
  const dt = new Date(t);
  return d < 6 * 86400 ? dt.toLocaleString('en', { weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false }) : dt.toLocaleDateString('en', { day: 'numeric', month: 'short' });
}

// ---- state -----------------------------------------------------------------------------------------------------

export const agents = $state({
  list: [] as AgentMsg[], unread: 0, loaded: false, error: '',
  queue: [] as string[], // messages shown full page, in the order they asked for it (pageOrder sorts them)
  pinned: '', // the one opened by hand: shown first
  now: Date.now(),
});
export const byMsgId = (id: string) => agents.list.find((m) => m.id === id);

export const agentsError = () => agents.error;

export async function loadAgentMsgs() {
  try {
    const r = await api('/api/agent/messages', { timeout: 8000, raw: true });
    agents.list = normList(r.messages);
    agents.unread = typeof r.unread === 'number' ? r.unread : unreadCount(agents.list);
    agents.error = ''; agents.loaded = true; agents.now = Date.now();
    agents.queue = agents.queue.filter((id) => byMsgId(id));
  } catch (e) { agents.error = (e as Error).message; }
}

// onAgentEvent: the live "agentmsg" event — one message (new, answered, dismissed) or nothing (bulk change: refetch).
export function onAgentEvent(data: unknown) {
  const m = normMsg(data);
  if (!m) { loadAgentMsgs(); return; }
  const was = byMsgId(m.id);
  agents.now = Date.now();
  agents.list = upsert(agents.list, m);
  agents.unread = unreadCount(agents.list);
  if (wantsPage(m, was, agents.now) && (!callOpen(livecall.v) || duringCall(m)) && !agents.queue.includes(m.id)) agents.queue = [...agents.queue, m.id];
}

// showMsg: a message full page (from the inbox, or the "agent:<id>" intent of a toast or the island).
export async function showMsg(id: string) {
  if (!byMsgId(id)) await loadAgentMsgs();
  const m = byMsgId(id);
  if (!m) return false;
  agents.pinned = id;
  if (!agents.queue.includes(id)) agents.queue = [...agents.queue, id];
  if (!m.read && !waiting(m, Date.now())) markRead([id]);
  return true;
}
// leavePage: off the full page (it stays in the inbox as it is).
export function leavePage(id: string) {
  agents.queue = agents.queue.filter((x) => x !== id);
  if (agents.pinned === id) agents.pinned = '';
}
export const leaveAll = () => { agents.queue = []; agents.pinned = ''; };

const put = (m: AgentMsg | null) => { if (m) { agents.list = upsert(agents.list, m); agents.unread = unreadCount(agents.list); } return m; };
export const answerMsg = async (id: string, answer: string) => {
  const m = normMsg(await post(`/api/agent/messages/${enc(id)}/answer`, { answer }));
  clearAnswer(id);
  put(m);
};
// answerForm: a form's answers, one per question, sent together.
export const answerForm = async (id: string, answers: string[]) => {
  const m = normMsg(await post(`/api/agent/messages/${enc(id)}/answer`, { answers: answers.map((a) => a.trim()) }));
  clearAnswer(id);
  return put(m);
};
// openInApp: the PC opens the agent's chat in its app (wakes the screen; a locked PC opens it after sign-in). → the line to show.
export async function openInApp(id: string): Promise<string> {
  const r = await post(`/api/agent/messages/${enc(id)}/open`, {});
  return typeof r?.text === 'string' && r.text ? r.text : 'Opened';
}
export const dismissMsg = async (id: string) => {
  const m = normMsg(await post(`/api/agent/messages/${enc(id)}/dismiss`));
  clearAnswer(id);
  put(m);
};
export async function markRead(ids?: string[]) {
  const before = agents.list;
  agents.list = agents.list.map((m) => (!ids || ids.includes(m.id) ? { ...m, read: true } : m));
  agents.unread = unreadCount(agents.list);
  try { await post('/api/agent/messages/read', ids ? { ids } : {}); } catch (e) { agents.list = before; agents.unread = unreadCount(before); throw e; }
}
export async function deleteMsg(id: string) {
  const before = agents.list;
  agents.list = agents.list.filter((m) => m.id !== id);
  agents.unread = unreadCount(agents.list);
  leavePage(id);
  try { await api(`/api/agent/messages/${enc(id)}`, { method: 'DELETE' }); clearAnswer(id); } catch (e) { agents.list = before; agents.unread = unreadCount(before); throw e; }
}

// deleteAllMsgs: every message but the open questions (the agent keeps those too).
export async function deleteAllMsgs() {
  const before = agents.list;
  agents.list = before.filter((m) => waiting(m, Date.now()));
  agents.unread = unreadCount(agents.list);
  for (const m of before) if (!agents.list.includes(m)) leavePage(m.id);
  try { await api('/api/agent/messages', { method: 'DELETE' }); } catch (e) { agents.list = before; agents.unread = unreadCount(before); throw e; }
}

// ---- live sessions (docs/PROTOCOL.md 42): agents Orbit heard from through hooks or MCP — "Running now" ----
export type SessionState = 'idle' | 'working' | 'needs' | 'done' | 'ended'; // ended: it can be continued (PROTOCOL 62)
// A step: a tool that ran (its one line: the command, the file) or what the user asked (PROTOCOL 42.4).
export interface SessionStep { at: string; kind: 'tool' | 'prompt'; tool: string; text: string }
export interface AgentSession { id: string; agent: string; project: string; state: SessionState; detail: string; source: 'hook' | 'mcp'; started: string; updated: string; steps: SessionStep[] }
const SSTATES = ['idle', 'working', 'needs', 'done', 'ended'];
// normSteps: a session's steps as Orbit sends them (oldest first) → well-formed ones, at most 20.
export function normSteps(v: unknown): SessionStep[] {
  return (Array.isArray(v) ? v : []).flatMap((x): SessionStep[] => {
    const s = x as Record<string, unknown> | null;
    if (!s || typeof s !== 'object' || (s.kind !== 'tool' && s.kind !== 'prompt')) return [];
    const step = { at: time(s.at), kind: s.kind, tool: str(s.tool, 80), text: str(s.text, 160) } as SessionStep;
    return step.kind === 'prompt' && !step.text ? [] : [step];
  }).slice(-20);
}
// stepLine: one step as the timeline shows it.
export function stepLine(s: SessionStep): string {
  if (s.kind === 'prompt') return `You: ${s.text}`;
  return s.text ? `${s.tool || 'Tool'} · ${s.text}` : s.tool || 'Tool';
}
// normSession: one session as Orbit sends it → a well-formed AgentSession, or null.
export function normSession(v: unknown): AgentSession | null {
  const s = v as Record<string, unknown> | null;
  if (!s || typeof s !== 'object' || typeof s.id !== 'string' || !s.id) return null;
  return {
    id: s.id, agent: str(s.agent, 80) || 'An agent', project: str(s.project, 80), state: SSTATES.includes(s.state as string) ? (s.state as SessionState) : 'working',
    detail: str(s.detail, 200), source: s.source === 'mcp' ? 'mcp' : 'hook', started: time(s.started), updated: time(s.updated) || new Date(0).toISOString(),
    steps: normSteps(s.steps),
  };
}
// sortSessions: needs you first, then working, ready, done; the latest first within each.
const SRANK: Record<SessionState, number> = { needs: 0, working: 1, idle: 2, done: 3, ended: 4 };
export const normSessions = (v: unknown): AgentSession[] => (Array.isArray(v) ? v : []).map(normSession).filter((s): s is AgentSession => !!s)
  .sort((a, b) => SRANK[a.state] - SRANK[b.state] || ms(b.updated) - ms(a.updated) || (a.id < b.id ? -1 : 1));
// sessionLabel: the chip on a "Running now" row.
export function sessionLabel(s: AgentSession): { text: string; tone: Tone } {
  switch (s.state) {
    case 'needs': return { text: 'Needs you', tone: 'wait' };
    case 'working': return { text: 'Working', tone: 'info' };
    case 'idle': return { text: 'Ready', tone: 'muted' };
    case 'ended': return { text: 'Ended', tone: 'muted' };
    default: return { text: 'Done', tone: 'ok' };
  }
}
export const needsCount = (l: AgentSession[]) => l.filter((s) => s.state === 'needs').length;

export const sessions = $state({ list: [] as AgentSession[], ended: [] as AgentSession[], loaded: false, error: '' });
// talkNews: the session whose page has news (the live "agenttalk" event, PROTOCOL 62): its open page reads it again.
export const talkNews = $state({ id: '', n: 0 });
export function onTalkEvent(data: unknown) {
  const id = (data as { session?: unknown } | null)?.session;
  if (typeof id === 'string') { talkNews.id = id; talkNews.n++; }
}
export async function loadSessions() {
  try {
    const r = await api('/api/agent/sessions', { timeout: 8000, raw: true });
    sessions.list = normSessions(r.sessions); sessions.ended = normSessions(r.ended); sessions.loaded = true; sessions.error = '';
  } catch (e) { sessions.error = (e as Error).message; }
}
// onSessionsEvent: the live "agentsessions" event carries the whole list, without the steps (they stay on the PC):
// a row keeps the steps it had, and the list is read again shortly for the new ones.
let stepsTimer: ReturnType<typeof setTimeout> | undefined;
export function onSessionsEvent(data: unknown) {
  sessions.list = keepSteps(normSessions(data), sessions.list); sessions.loaded = true; sessions.error = '';
  clearTimeout(stepsTimer);
  stepsTimer = setTimeout(loadSessions, 600);
}
// keepSteps: a session without steps (from the live event) keeps the steps it had.
export const keepSteps = (next: AgentSession[], prev: AgentSession[]): AgentSession[] =>
  next.map((s) => (s.steps.length ? s : { ...s, steps: prev.find((p) => p.id === s.id)?.steps ?? [] }));
export async function forgetSession(id: string) {
  const before = sessions.list, ended = sessions.ended;
  sessions.list = before.filter((s) => s.id !== id);
  sessions.ended = ended.filter((s) => s.id !== id);
  try { await api(`/api/agent/sessions/${enc(id)}`, { method: 'DELETE' }); } catch (e) { sessions.list = before; sessions.ended = ended; throw e; }
}

// ---- the Morning card (docs/PROTOCOL.md 63): what agents did in the quiet hours, once a day ----
export type MorningKind = 'waiting' | 'failed' | 'missed' | 'finished';
export interface MorningOpen { kind: string; env: string; thread: string; label: string }
export interface MorningLine { kind: MorningKind; id: string; session: string; agent: string; title: string; project: string; at: string; open?: MorningOpen }
export interface Morning { title: string; at: string; lines: MorningLine[] }
export const MORNING_KINDS: Record<MorningKind, { label: string; icon: string; tone: Tone }> = {
  waiting: { label: 'Waits for you', icon: 'help', tone: 'wait' }, failed: { label: 'Failed', icon: 'alert', tone: 'error' },
  missed: { label: 'Not answered in time', icon: 'clock', tone: 'muted' }, finished: { label: 'Finished', icon: 'check_circle', tone: 'ok' },
};
// normMorning: GET /api/agent/morning → the card, or null when there is none (or an older Orbit answers).
export function normMorning(r: any): Morning | null {
  const lines = (Array.isArray(r?.lines) ? r.lines : []).flatMap((l: any): MorningLine[] => {
    const id = str(l?.id, 200), session = str(l?.session, 200);
    if (!Object.hasOwn(MORNING_KINDS, str(l?.kind)) || (!id && !session)) return [];
    const o = l.open, open = !id && normOpen(o) && str(o.thread) ? { kind: o.kind, env: str(o.env, 200), thread: str(o.thread, 200), label: normOpen(o)!.label } : undefined;
    return [{ kind: l.kind, id, session, agent: str(l.agent, 80) || 'An agent', title: str(l.title, 200), project: str(l.project, 80), at: time(l.at), ...(open ? { open } : {}) }];
  });
  return lines.length ? { title: str(r.title, 200), at: time(r.at), lines } : null;
}
export const morning = $state<{ v: Morning | null }>({ v: null });
// loadMorning: the inbox shows the card, so it is seen: it leaves the island and the phones.
export async function loadMorning() {
  try {
    morning.v = normMorning(await api('/api/agent/morning', { timeout: 8000, raw: true }));
    if (morning.v) await post('/api/agent/morning/seen', {});
  } catch { /* an older Orbit: no card */ }
}
export async function closeMorning() {
  const before = morning.v;
  morning.v = null;
  try { await post('/api/agent/morning/seen', { close: true }); } catch (e) { morning.v = before; throw e; }
}
// openMorningLine: the line's message full page, or its session's chat in its app. → what to say, if anything.
export async function openMorningLine(l: MorningLine): Promise<string> {
  if (l.id) return (await showMsg(l.id)) ? '' : 'This message was deleted';
  if (!l.open) return '';
  const r = await post('/api/agent/open', { kind: l.open.kind, env: l.open.env, thread: l.open.thread });
  return str(r?.text, 200) || 'Opened';
}

// ---- settings (Settings → AI agents) ----
export type Questions = 'auto' | 'orbit'; // kept for the settings API; Orbit always asks the questions now
// How often agents may call, all of them together (docs/NOTES.md 6; the numbers are the agent's, agentcalls.go)
export type Pace = 'rarely' | 'normal' | 'often';
export const PACES: { id: Pace; label: string; burst: number; burstMins: number; hour: number; day: number }[] = [
  { id: 'rarely', label: 'Rarely', burst: 1, burstMins: 15, hour: 2, day: 6 },
  { id: 'normal', label: 'Normal', burst: 2, burstMins: 10, hour: 4, day: 15 },
  { id: 'often', label: 'Often', burst: 3, burstMins: 10, hour: 8, day: 30 },
];
// paceLine: the chosen pace's numbers in a line, as the row says them
export function paceLine(p: Pace): string {
  const x = PACES.find((q) => q.id === p) || PACES[1];
  return `At most ${x.burst} ${x.burst === 1 ? 'call' : 'calls'} in ${x.burstMins} minutes, ${x.hour} an hour and ${x.day} a day, from all agents together.`;
}
export interface AgentSettings {
  calls: boolean; priority: boolean; bypass: boolean; // calls ring as priority calls unless priority is off; bypass = alarm mode
  pace: Pace;
  questions: Questions;
  quiet: Quiet; muted: string[]; fullPage: boolean; // when agents stay quiet, who always does, alerts and calls over everything
  finishedOnly: boolean; // agents' hooks show only that they finished: permission requests and questions stay in their own app
  quietPriority: boolean; // priority calls still ring in quiet hours, a pause and gaming mode
  readNotifications: boolean; // Orbit's MCP may read phone notifications, cleaned (docs/PROTOCOL.md 40); off by default
  gaming: Gaming; // gaming mode: agents stay quiet, only priority calls ring
  quietNow: boolean; quietUntil?: string; gamingNow: boolean; // read-only: what is on right now
  known: string[]; // read-only: the agents that wrote, newest first
  ladder: Record<string, Ladder>; // how far each urgency may go: "" = every agent, else one agent's (it wins)
  talk: boolean; // you can write to Claude Code sessions, from here and from devices you allow (PROTOCOL 62); off by default
  content: boolean; // … and see their code changes, output and replies; off by default
  presencePush: boolean; // agents hear when the user leaves the PC and comes back
  digestAt: string; // the daily digest: "HH:MM" or "off"
  morning: boolean; // the Morning card after quiet hours (docs/PROTOCOL.md 63)
  live?: boolean; // agents may open live calls; undefined: an older Orbit without them
}
export type Step = 'island' | 'notify' | 'ring';
export type Ladder = { low?: Step; normal?: Step; urgent?: Step };
export const STEPS: { id: Step; label: string }[] = [
  { id: 'island', label: 'Island only' }, { id: 'notify', label: 'Up to a notification' }, { id: 'ring', label: 'Up to a ring' },
];
export const URGENCIES: { id: keyof Ladder; label: string; what: string }[] = [
  { id: 'low', label: 'Low', what: 'news and reports' }, { id: 'normal', label: 'Normal', what: 'questions and warnings' }, { id: 'urgent', label: 'Urgent', what: 'calls' },
];
const step = (v: unknown): Step | undefined => (v === 'island' || v === 'notify' || v === 'ring' ? v : undefined);
export function normLadder(r: any): Record<string, Ladder> {
  const out: Record<string, Ladder> = { '': {} };
  if (r && typeof r === 'object') for (const [k, l] of Object.entries(r as Record<string, any>)) {
    const v: Ladder = {};
    for (const u of ['low', 'normal', 'urgent'] as const) { const s = step(l?.[u]); if (s) v[u] = s; }
    out[k] = v;
  }
  return out;
}
export type Gaming = { auto: boolean; on: boolean; until?: string };
export type GamingPatch = { auto?: boolean; on?: boolean; hours?: number };
export type AgentSettingsPatch = Partial<Pick<AgentSettings, 'calls' | 'priority' | 'bypass' | 'pace' | 'questions' | 'quiet' | 'muted' | 'fullPage' | 'finishedOnly' | 'quietPriority' | 'readNotifications' | 'talk' | 'content' | 'ladder' | 'presencePush' | 'digestAt' | 'morning' | 'live'>> & { gaming?: GamingPatch };
const names = (v: unknown) => (Array.isArray(v) ? v.filter((n): n is string => typeof n === 'string' && !!n.trim()) : []);
// normSettings: an older Orbit sends only the call members: no quiet time, nobody muted, no gaming mode.
export const normSettings = (r: any): AgentSettings => ({
  calls: r?.calls === true, priority: r?.priority === true, bypass: r?.bypass === true, questions: r?.questions === 'orbit' ? 'orbit' : 'auto',
  pace: r?.pace === 'rarely' || r?.pace === 'often' ? r.pace : 'normal',
  quiet: normQuiet(r?.quiet), muted: names(r?.muted), fullPage: r?.fullPage === true, finishedOnly: r?.finishedOnly === true, quietPriority: r?.quietPriority !== false,
  readNotifications: r?.readNotifications === true, talk: r?.talk === true, content: r?.content === true,
  gaming: { auto: r?.gaming?.auto === true, on: r?.gaming?.on === true, until: time(r?.gaming?.until) || undefined },
  quietNow: r?.quietNow === true, quietUntil: time(r?.quietUntil) || undefined, gamingNow: r?.gamingNow === true, known: names(r?.known),
  ladder: normLadder(r?.ladder), presencePush: r?.presencePush !== false,
  digestAt: r?.digestAt === 'off' || /^\d\d:\d\d$/.test(r?.digestAt ?? '') ? r.digestAt : '08:00', morning: r?.morning !== false,
  ...(typeof r?.live === 'boolean' ? { live: r.live } : {}),
});
export const agentSettings = async () => normSettings(await api('/api/agent/settings', { timeout: 8000 }));
export const putAgentSettings = async (s: AgentSettingsPatch) => normSettings(await api('/api/agent/settings', { method: 'PUT', body: s }));

// ---- the AI agent connection (docs/PROTOCOL.md 40): Orbit's MCP server, allowed once, revocable ----
export type AgentLink = { connected: boolean; addedAt?: string; pending?: { request: string; at: string }; command?: string }; // command: how to add Orbit's MCP server on this computer
export const normLink = (r: any): AgentLink => {
  const out: AgentLink = { connected: r?.connected === true };
  if (out.connected && time(r?.addedAt)) out.addedAt = r.addedAt;
  if (typeof r?.pending?.request === 'string' && r.pending.request) out.pending = { request: r.pending.request, at: time(r.pending.at) };
  if (typeof r?.command === 'string' && r.command.startsWith('claude mcp add ') && r.command.length <= 600) out.command = r.command;
  return out;
};
export const agentLink = $state<{ v: AgentLink }>({ v: { connected: false } });
export async function loadAgentLink() {
  try { agentLink.v = normLink(await api('/api/agentlink', { timeout: 8000 })); } catch { /* an older agent */ }
}
/** The live stream: hello.agentLink and the "agentlink" event. */
export function onAgentLinkEvent(type: string, data: any) {
  if (type === 'agentlink') agentLink.v = normLink(data);
  else if (type === 'hello' && data && 'agentLink' in data) agentLink.v = normLink(data.agentLink);
}
export async function answerAgentLink(request: string, allow: boolean) {
  await post(`/api/agentlink/pending/${enc(request)}`, { allow });
  await loadAgentLink();
}
export async function revokeAgentLink() {
  await api('/api/agentlink', { method: 'DELETE' });
  await loadAgentLink();
}

// ---- presence (docs/PRESENCE.md): is the user at this PC; the desk benchmark ----
export type Presence = { atPC: boolean; confident: boolean; reason: string; idleSec: number; calibrated: boolean };
export type DeskPrint = { mean: number; sd: number; min: number; max: number; n: number; bt: boolean; at: string };
export const presence = async (): Promise<{ presence: Presence; desk: Record<string, DeskPrint> }> =>
  api('/api/presence', { timeout: 15000 });
/** Shows "Put your phone next to your PC" on the island and measures for ~20 s. */
export const calibratePresence = async (): Promise<{ saved: Record<string, { name: string; dbm: number; band: number; bluetooth: boolean }> }> =>
  api('/api/presence/calibrate', { method: 'POST', body: {}, timeout: 60000 });
