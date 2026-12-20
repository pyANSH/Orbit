// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { normMsg, normOpen } from '../src/lib/agentmsg.svelte';

describe('agent messages: Open in T3 Code (PROTOCOL 42.6)', () => {
  it('keeps a known kind with its label and an https web link', () => {
    const o = { kind: 't3code', env: 'e1', thread: 't1', label: 'Open in T3 Code', web: 'https://app.t3.codes/threads/e1/t1' };
    expect(normOpen(o)).toEqual({ kind: 't3code', label: 'Open in T3 Code', web: 'https://app.t3.codes/threads/e1/t1' });
    expect(normMsg({ id: 'a', kind: 'alert', title: 'Done', open: o })!.open?.label).toBe('Open in T3 Code');
    expect(normOpen({ kind: 't3code' })).toEqual({ kind: 't3code', label: 'Open in T3 Code' }); // the default label
  });
  it('drops unknown kinds and links that aren’t https', () => {
    for (const bad of [null, 'x', {}, { kind: 'cursor' }, { kind: 'url', web: 'https://x' }, { kind: 7 }]) expect(normOpen(bad)).toBeUndefined();
    expect(normOpen({ kind: 't3code', web: 'javascript:alert(1)' })).toEqual({ kind: 't3code', label: 'Open in T3 Code' });
    expect(normOpen({ kind: 't3code', web: 'http://app.t3.codes/x' })?.web).toBeUndefined();
    expect('open' in normMsg({ id: 'a', kind: 'alert', title: 'x', open: { kind: 'vscode' } })!).toBe(false);
  });
});
