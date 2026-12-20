// SPDX-License-Identifier: GPL-3.0-or-later
// The Ask Claude chat (PROTOCOL 49.14; components/ClaudeAnswer.svelte): the running conversation with Claude Code as
// Orbit saw it (spoken, Quick search and typed here), the earlier ones, and the line that continues one in a
// terminal. The agent keeps the turns in memory only; earlier conversations keep their id, title, time and place.
// Pure apart from the requests; covered by test/claudechat.test.ts.
import { api, post } from './api';
import { when } from './agentmsg.svelte';

export type ChatWhere = 'pc' | 'wsl';
export type TurnState = 'asking' | 'done' | 'stopped' | 'error';
export interface ChatTurn { id: number; q: string; a: string; state: TurnState; status: string; error: string; at: number; voice: boolean }
export interface PastChat { session: string; title: string; at: number; meeting: boolean; where: ChatWhere; dir: string; resume: string }
export interface ChatView {
  on: boolean; busy: boolean; meeting: boolean; session: string; where: ChatWhere; dir: string; web: boolean; resume: string;
  turns: ChatTurn[]; past: PastChat[];
  mcp: string[]; // the MCP servers the plain conversation may use (PROTOCOL 49.17), by name; missing from an older agent
}

export const CHAT_MAX = 2000; // a question's most characters (the agent refuses more)
export const TURNS_MAX = 100;
export const PAST_MAX = 20;
export const POLL = { busy: 400, idle: 3000 }; // ms between reads while an answer is written, and otherwise

const STATES = new Set<TurnState>(['asking', 'done', 'stopped', 'error']);
const str = (v: unknown) => (typeof v === 'string' ? v : '');
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
const where = (v: unknown): ChatWhere => (v === 'wsl' ? 'wsl' : 'pc');
const obj = (v: unknown): Record<string, unknown> => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

// parseChat: GET /api/voice/claude/chat made safe to show: every field there with its type, unknown states read as
// done, turns without a question and past ones without an id dropped, the lists cut to what the agent promises.
export function parseChat(raw: unknown): ChatView {
  const r = obj(raw);
  const turns = (Array.isArray(r.turns) ? r.turns : []).map(obj).filter((t) => str(t.q) !== '' && typeof t.id === 'number').map((t): ChatTurn => ({
    id: num(t.id), q: str(t.q), a: str(t.a), state: STATES.has(t.state as TurnState) ? (t.state as TurnState) : 'done',
    status: str(t.status), error: str(t.error), at: num(t.at), voice: t.voice === true,
  }));
  const past = (Array.isArray(r.past) ? r.past : []).map(obj).filter((p) => str(p.session) !== '').map((p): PastChat => ({
    session: str(p.session), title: str(p.title), at: num(p.at), meeting: p.meeting === true, where: where(p.where), dir: str(p.dir), resume: str(p.resume),
  }));
  return {
    on: r.on === true, busy: r.busy === true, meeting: r.meeting === true, session: str(r.session), where: where(r.where), dir: str(r.dir),
    web: r.web === true, resume: str(r.resume), turns: turns.slice(-TURNS_MAX), past: past.slice(0, PAST_MAX),
    mcp: (Array.isArray(r.mcp) ? r.mcp : []).filter((n): n is string => typeof n === 'string' && n !== ''),
  };
}

// shortId: the conversation id as the header shows it (a uuid's first part); the whole one is on hover and in Copy.
export const shortId = (id: string) => (id.length > 8 ? id.slice(0, 8) : id);

// pollMs: how long until the next read. Quick while an answer is written, or a question was just sent and the agent
// hasn't said it's busy yet; slow otherwise.
export const pollMs = (busy: boolean, sent: boolean) => (busy || sent ? POLL.busy : POLL.idle);

// turnLine: the words under a turn's answer: what Claude is doing while it's asked, or why the answer ended early.
export function turnLine(t: ChatTurn): { text: string; tone: '' | 'err' } {
  if (t.state === 'asking') return { text: t.status || (t.a ? '' : 'Thinking…'), tone: '' };
  if (t.state === 'stopped') return { text: t.a ? 'Stopped' : 'Stopped before Claude answered', tone: '' };
  if (t.state === 'error') return { text: t.error || 'Claude couldn’t answer this one.', tone: 'err' };
  return { text: '', tone: '' };
}

// askBody: what POST …/chat sends for the text in the box, or null when there's nothing to send or too much.
export function askBody(text: string): { q: string } | null {
  const q = text.trim();
  return q && q.length <= CHAT_MAX ? { q } : null;
}

// mcpLine: the quiet line saying how many MCP servers Claude may use here ('' for none).
export const mcpLine = (n: number) => (n === 1 ? 'Can use 1 MCP server' : n > 1 ? `Can use ${n} MCP servers` : '');

// counter: the quiet count near the limit ('' until then).
export const counter = (len: number) => (len >= CHAT_MAX - 200 ? `${len} / ${CHAT_MAX}` : '');

// placeLabel / pasteWhere: where a conversation runs, and where its command is pasted (here: "this PC", "this Mac").
export const placeLabel = (w: ChatWhere, here: string) => (w === 'wsl' ? 'In WSL' : `On ${here}`);
export const pasteWhere = (w: ChatWhere, here: string) => (w === 'wsl' ? 'Paste it in your WSL terminal' : `Paste it in a terminal on ${here}`);

// pastWhen: an earlier conversation's time ("12 min ago", "Tue 14:05", "3 Dec").
export const pastWhen = (at: number, now: number) => (at > 0 ? when(new Date(at).toISOString(), now) : '');

// The requests (all local to this PC, like the other /api/voice routes).
const CHAT = '/api/voice/claude/chat';
export const getChat = (signal?: AbortSignal) => api<unknown>(CHAT, { timeout: 6000, signal }).then(parseChat);
export const askChat = (q: string) => post<{ ok: boolean; turn?: number }>(CHAT, { q });
export const stopChat = () => post<{ ok: boolean }>(`${CHAT}/stop`);
export const newChat = () => post<{ ok: boolean }>(`${CHAT}/new`);
export const continueChat = (session: string) => post<{ ok: boolean }>(`${CHAT}/continue`, { session });
export const terminalChat = (session: string) => post<{ ok: boolean }>(`${CHAT}/terminal`, { session });
