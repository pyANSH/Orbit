// SPDX-License-Identifier: GPL-3.0-or-later
// Agents on other machines (docs/PROTOCOL.md 46): servers, cloud VMs, laptops of the same tailnet whose AI agents
// reach the user through this PC. Settings → AI agents lists them, adds one (a one-time code and the
// command to run there) and removes them.
import { api } from './api';

export interface RemoteAgent { id: string; name: string; host: string; ring: boolean; notes: boolean; addedAt: string; lastUsed: string }
export interface RemoteCode { code: string; display: string; command: string; expiresAt: string; ring: boolean; notes: boolean }
export interface RemoteList { agents: RemoteAgent[]; code: RemoteCode | null; host: string; max: number }

const str = (v: unknown) => (typeof v === 'string' ? v : '');
const time = (v: unknown) => { const s = str(v); return s && !s.startsWith('0001-') && !Number.isNaN(Date.parse(s)) ? s : ''; };

export function normAgent(a: any): RemoteAgent | null {
  if (!a || typeof a !== 'object' || !str(a.id)) return null;
  return { id: a.id, name: str(a.name) || 'Agent machine', host: str(a.host), ring: a.ring === true, notes: a.notes === true,
    addedAt: time(a.addedAt), lastUsed: time(a.lastUsed) };
}

export function normCode(c: any): RemoteCode | null {
  if (!c || typeof c !== 'object' || !str(c.code) || !str(c.command)) return null;
  return { code: c.code, display: str(c.display) || c.code, command: c.command, expiresAt: time(c.expiresAt), ring: c.ring === true, notes: c.notes === true };
}

export function normRemote(r: any): RemoteList {
  const agents = Array.isArray(r?.agents) ? r.agents.map(normAgent).filter((a: RemoteAgent | null): a is RemoteAgent => !!a) : [];
  return { agents, code: normCode(r?.code), host: str(r?.host), max: typeof r?.max === 'number' && r.max > 0 ? r.max : 16 };
}

// what the machine may do, in a few words
export function scopeLine(a: { ring: boolean; notes: boolean }): string {
  return ['messages and questions', a.ring && 'may ring your phone', a.notes && 'Orbithread Notes'].filter(Boolean).join(' · ');
}

// the agent-side commands once a machine is paired
export const mcpCommand = (host: string) => `claude mcp add orbit -- orbit mcp --remote ${host}`;
export const hookCommand = (host: string) => `orbit hook install claude --remote ${host} --write`;

export const remoteAgents = {
  list: async () => normRemote(await api('/api/agents/remote')),
  code: async (ring: boolean, notes: boolean) => normCode(await api('/api/agents/remote/code', { method: 'POST', body: { ring, notes } })),
  dropCode: () => api('/api/agents/remote/code', { method: 'DELETE' }),
  patch: async (id: string, p: { ring?: boolean; notes?: boolean }) => normAgent(await api(`/api/agents/remote/${encodeURIComponent(id)}`, { method: 'PATCH', body: p })),
  remove: (id: string) => api(`/api/agents/remote/${encodeURIComponent(id)}`, { method: 'DELETE' }),
};
