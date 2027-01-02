// SPDX-License-Identifier: GPL-3.0-or-later
// How much of an agent's plan is left (GET /api/deck limits; agent/internal/server/deck.go): the agent asks Claude
// Code for each account (else its status line tells, `orbit statusline`), Codex writes it in its own files. Shown on Settings → AI agents. Pure
// except getLimits; covered by test/limits.test.ts.
import { api, ApiError } from './api';

export type LimitWindow = { id: string; label: string; used: number; resetsAt: number }; // used: percent; resetsAt: epoch seconds
export type AgentLimits = { agent: string; name: string; at: number; windows: LimitWindow[] };

export function limitsOf(r: any): AgentLimits[] {
  return (Array.isArray(r?.limits) ? r.limits : []).map((l: any) => ({
    agent: String(l?.agent || ''), name: String(l?.name || l?.agent || ''), at: Number(l?.at) || 0,
    windows: (Array.isArray(l?.windows) ? l.windows : []).filter((w: any) => Number.isFinite(w?.used) && Number.isFinite(w?.resetsAt))
      .map((w: any) => ({ id: String(w.id || w.label), label: String(w.label || w.id), used: Math.min(100, Math.max(0, Math.round(w.used))), resetsAt: w.resetsAt })),
  })).filter((l: AgentLimits) => l.name && l.windows.length);
}
// getLimits: null when this Orbit has no such endpoint (an older one).
export async function getLimits(): Promise<AgentLimits[] | null> {
  try { return limitsOf(await api('/api/deck')); } catch (e) { if (e instanceof ApiError && e.status === 404) return null; throw e; }
}

// resetText: when a window starts over: "in 45 min", "in 3 h 10 min", "Thu 14:00".
export function resetText(at: number, now: number): string {
  const min = Math.max(0, Math.ceil((at * 1000 - now) / 60000));
  if (min < 60) return `in ${min} min`;
  if (min < 24 * 60) return `in ${Math.floor(min / 60)} h${min % 60 ? ` ${min % 60} min` : ''}`;
  return new Date(at * 1000).toLocaleString([], { weekday: 'short', hour: 'numeric', minute: '2-digit' });
}
// limitTone: how full a window is.
export const limitTone = (used: number): '' | 'warn' | 'bad' => (used >= 95 ? 'bad' : used >= 80 ? 'warn' : '');

// statusCommand: what turns Claude's numbers on, to run where Claude Code is: in a terminal of this computer.
export const statusCommand = (win: boolean, mac = false) =>
  (win ? 'Orbit.exe statusline install --write --settings "$env:USERPROFILE\\.claude\\settings.json"' : (mac ? '/Applications/Orbit.app/Contents/MacOS/Orbit' : 'orbit') + ' statusline install --write'); // a Mac app isn't on PATH
