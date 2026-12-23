// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { hookCommand, mcpCommand, normAgent, normCode, normRemote, scopeLine } from '../src/lib/remoteagents';

describe('agents on other machines (PROTOCOL 46)', () => {
  it('normalizes GET /api/agents/remote', () => {
    const l = normRemote({ agents: [{ id: 'ra-0123456789ab', name: 'buildbox', host: '100.64.7.7', ring: true, addedAt: '2026-12-01T10:00:00Z', lastUsed: '0001-01-01T00:00:00Z' }, { name: 'no id' }, null],
      code: { code: 'K7QW2M9X', display: 'K7QW-2M9X', command: 'orbit agent-pair desk K7QW-2M9X', expiresAt: '2026-12-03T22:10:00Z', notes: true }, host: 'desk', max: 16 });
    expect(l.agents).toHaveLength(1);
    expect(l.agents[0]).toEqual({ id: 'ra-0123456789ab', name: 'buildbox', host: '100.64.7.7', ring: true, notes: false, addedAt: '2026-12-01T10:00:00Z', lastUsed: '' });
    expect(l.code?.display).toBe('K7QW-2M9X');
    expect(normRemote(null)).toEqual({ agents: [], code: null, host: '', max: 16 });
    expect(normCode({ code: 'X' })).toBeNull();
    expect(normAgent({ id: 'ra-1', name: '' })?.name).toBe('Agent machine');
  });
  it('says what a machine may do and how to set it up', () => {
    expect(scopeLine({ ring: false, notes: false })).toBe('messages and questions');
    expect(scopeLine({ ring: true, notes: true })).toBe('messages and questions · may ring your phone · Orbithread Notes');
    expect(mcpCommand('desk')).toBe('claude mcp add orbit -- orbit mcp --remote desk');
    expect(hookCommand('desk')).toBe('orbit hook install claude --remote desk --write');
  });
});
