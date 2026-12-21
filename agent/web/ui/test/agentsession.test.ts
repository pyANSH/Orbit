// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, test } from 'vitest';
import { canStop, diffLines, filesChanged, normView, promptLabel, type AgentPrompt } from '../src/lib/agentsession';

const session = { id: 'orbit-mcp:s1', agent: 'Claude Code', project: 'site', state: 'ended', updated: '2026-12-01T10:00:00Z' };
const prompt = (o: Partial<AgentPrompt>): AgentPrompt => ({ id: 'p', text: 'x', by: 'Pixel', state: 'waiting', how: 'live', reason: '', running: false, created: '', ...o });

describe('a session’s page (PROTOCOL 62)', () => {
  test('normView: junk dropped, nothing assumed allowed', () => {
    expect(normView(null)).toBeNull();
    expect(normView({ session: {} })).toBeNull();
    const v = normView({ session, items: [{ kind: 'diff', id: 'a', added: -1, hidden: 'secret' }, { kind: 'x' }, null], prompts: [{ id: 'p', state: 'odd' }, { id: 'q', state: 'sent' }] })!;
    expect(v.session.state).toBe('ended');
    expect(v.items).toHaveLength(1);
    expect(v.items[0]).toMatchObject({ added: 0, hidden: 'secret', text: '' });
    expect(v.prompts.map((p) => p.id)).toEqual(['q']);
    expect(v.talk.can).toBe(false);
    expect(v.content).toBe(false);
  });
  test('a message handed over isn’t called delivered', () => {
    expect(promptLabel(prompt({ state: 'waiting' })).text).toBe('Waiting');
    expect(promptLabel(prompt({ state: 'sent' })).text).toContain('not confirmed');
    expect(promptLabel(prompt({ state: 'delivered' }))).toEqual({ text: 'Delivered', tone: 'ok' });
    expect(promptLabel(prompt({ state: 'failed' })).tone).toBe('error');
  });
  test('taking back and stopping', () => {
    expect(canStop(prompt({}))).toBe('Take back');
    expect(canStop(prompt({ state: 'delivered', how: 'resume', running: true }))).toBe('Stop');
    expect(canStop(prompt({ state: 'delivered' }))).toBe('');
  });
  test('diffs and files', () => {
    expect(diffLines('@@ -1 +1 @@\n a\n-b\n+c').map((l) => l.kind)).toEqual(['hunk', 'ctx', 'del', 'add']);
    const v = normView({ session, items: [{ kind: 'diff', id: '1', title: 'a', added: 1 }, { kind: 'diff', id: '2', title: 'b', removed: 2 }, { kind: 'output', id: '3', title: 'ls' }, { kind: 'diff', id: '4', title: 'a', added: 2 }] })!;
    expect(filesChanged(v.items).map((f) => [f.file, f.added, f.removed, f.changes.length])).toEqual([['a', 3, 0, 2], ['b', 0, 2, 1]]);
  });
});
