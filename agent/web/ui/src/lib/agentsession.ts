// SPDX-License-Identifier: GPL-3.0-or-later
// One agent session's page (docs/PROTOCOL.md 62): its steps, code changes, output and replies, and what the user
// wrote to it. Pure logic and wording; the page is components/AgentSessionView.svelte.
import { api, enc, post } from './api';
import { normSession, type AgentSession, type Tone } from './agentmsg.svelte';

export type ItemKind = 'diff' | 'output' | 'reply';
export interface AgentItem { id: string; at: string; kind: ItemKind; tool: string; title: string; text: string; added: number; removed: number; created: boolean; failed: boolean; cut: number; hidden: '' | 'secret' | 'image' }
export type PromptState = 'waiting' | 'sent' | 'delivered' | 'failed' | 'cancelled';
export interface AgentPrompt { id: string; text: string; by: string; state: PromptState; how: 'live' | 'resume'; reason: string; running: boolean; created: string }
export interface AgentTalk { can: boolean; how: 'live' | 'resume'; code: string; text: string; ask: boolean }
export interface SessionView { session: AgentSession; ended: boolean; content: boolean; items: AgentItem[]; prompts: AgentPrompt[]; talk: AgentTalk }

export const MAX_PROMPT = 8000; // characters (agenttalk.go talkMaxText)
const PSTATES = ['waiting', 'sent', 'delivered', 'failed', 'cancelled'];
const str = (v: unknown, max = 40000) => (typeof v === 'string' ? v.slice(0, max) : '');
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0);
const obj = (v: unknown) => (v && typeof v === 'object' ? (v as Record<string, unknown>) : null);
const list = <T>(v: unknown, f: (o: Record<string, unknown>) => T | null): T[] => (Array.isArray(v) ? v : []).flatMap((x) => { const o = obj(x), r = o && f(o); return r ? [r] : []; });

// normView: GET /api/agent/sessions/{id} → a well-formed view, or null.
export function normView(v: unknown): SessionView | null {
  const o = obj(v), session = normSession(o?.session);
  if (!o || !session) return null;
  const t = obj(o.talk);
  return {
    session, ended: o.ended === true, content: o.content === true,
    items: list(o.items, (i): AgentItem | null => (i.kind !== 'diff' && i.kind !== 'output' && i.kind !== 'reply' ? null : {
      id: str(i.id, 40), at: str(i.at, 40), kind: i.kind, tool: str(i.tool, 80), title: str(i.title, 200), text: str(i.text), added: num(i.added), removed: num(i.removed),
      created: i.created === true, failed: i.failed === true, cut: num(i.cut), hidden: i.hidden === 'image' ? 'image' : i.hidden ? 'secret' : '',
    })),
    prompts: list(o.prompts, (p): AgentPrompt | null => (typeof p.id !== 'string' || !PSTATES.includes(p.state as string) ? null : {
      id: p.id, text: str(p.text), by: str(p.by, 80), state: p.state as PromptState, how: p.how === 'resume' ? 'resume' : 'live', reason: str(p.reason, 400), running: p.running === true, created: str(p.created, 40),
    })),
    talk: { can: t?.can === true, how: t?.how === 'resume' ? 'resume' : 'live', code: str(t?.code, 40), text: str(t?.text, 400), ask: t?.ask === true },
  };
}

// promptLabel: where a message is, in plain words. "Sent" is not "delivered": only the session's own word is.
export function promptLabel(p: AgentPrompt): { text: string; tone: Tone } {
  switch (p.state) {
    case 'waiting': return { text: 'Waiting', tone: 'wait' };
    case 'sent': return { text: p.how === 'resume' ? 'Starting' : 'Handed over, not confirmed yet', tone: 'info' };
    case 'delivered': return p.running ? { text: 'Delivered · working on it', tone: 'info' } : { text: 'Delivered', tone: 'ok' };
    case 'failed': return { text: 'Failed', tone: 'error' };
    default: return { text: 'Taken back', tone: 'muted' };
  }
}
// canStop: a message nobody took can be taken back, a run in the background stopped.
export const canStop = (p: AgentPrompt): '' | 'Take back' | 'Stop' => (p.state === 'waiting' ? 'Take back' : p.running ? 'Stop' : '');

export type DiffLine = { kind: 'add' | 'del' | 'hunk' | 'ctx'; text: string };
export const diffLines = (text: string): DiffLine[] =>
  (text ? text.split('\n') : []).map((l) => ({ kind: l.startsWith('@@') ? 'hunk' : l[0] === '+' ? 'add' : l[0] === '-' ? 'del' : 'ctx', text: l }));

export interface FileChange { file: string; added: number; removed: number; created: boolean; hidden: boolean; changes: AgentItem[] }
// filesChanged: the changes by file, the one changed last first.
export function filesChanged(items: AgentItem[]): FileChange[] {
  const m = new Map<string, FileChange>();
  for (const i of items) {
    if (i.kind !== 'diff') continue;
    const f = m.get(i.title) ?? { file: i.title, added: 0, removed: 0, created: false, hidden: false, changes: [] };
    m.delete(i.title);
    m.set(i.title, { ...f, added: f.added + i.added, removed: f.removed + i.removed, created: f.created || i.created, hidden: f.hidden || !!i.hidden, changes: [...f.changes, i] });
  }
  return [...m.values()].reverse();
}
export const hiddenText = (i: AgentItem) => (i.hidden === 'image' ? 'A picture. Not shown here.' : 'Not shown: this looks like it holds a secret.');
export const cutText = (n: number) => (n ? `${n.toLocaleString('en-US')} characters left out.` : '');

export const loadView = async (id: string) => normView(await api(`/api/agent/sessions/${enc(id)}`, { timeout: 8000, raw: true }));
export const sendPrompt = (session: string, text: string, resume: boolean) => post('/api/agent/prompts', { session, text, resume });
export const stopPrompt = (id: string) => api(`/api/agent/prompts/${enc(id)}`, { method: 'DELETE' });
