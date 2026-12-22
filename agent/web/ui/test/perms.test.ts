// SPDX-License-Identifier: GPL-3.0-or-later
// Settings → Permissions: wording for every permission, rows per device kind, summaries, OS permissions.
import { describe, expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import { I } from '../src/lib/icons';
import { DECISIONS, PERM_TEXT, decisionOf, normOSPerms, permNames, permRows, permSummary, permText } from '../src/lib/perms';

// the agent's list (agent/internal/auth/perms.go AllPerms), read from the Go source so a new permission gets words
const goSrc = readFileSync(new URL('../../../internal/auth/perms.go', import.meta.url), 'utf8');
const authSrc = readFileSync(new URL('../../../internal/auth/auth.go', import.meta.url), 'utf8');
const constOf = (name: string) => new RegExp(`${name}\\s*=\\s*"([a-z_]+)"`).exec(authSrc)?.[1];
const ALL = /var AllPerms = \[\]string\{([^}]*)\}/.exec(goSrc)![1].split(',').map((s) => constOf(s.trim())).filter(Boolean) as string[];

describe('permissions', () => {
  test('every AllPerms permission has a label, a hint and a known icon, in the same order', () => {
    expect(ALL.length).toBeGreaterThanOrEqual(16);
    expect(Object.keys(PERM_TEXT)).toEqual(ALL);
    for (const p of ALL) {
      const t = permText(p, 'this Mac');
      expect(t.label.length, p).toBeGreaterThan(2);
      expect(t.label.length, p).toBeLessThanOrEqual(33);
      expect(t.hint, p).not.toMatch(/\{here\}/);
      expect(Object.hasOwn(I, t.icon), `${p}: ${t.icon}`).toBe(true);
    }
    expect(permText('power', 'this Mac').hint).toContain('this Mac');
  });
  test('an unknown permission still shows, by its name', () => {
    expect(permText('teleport_v2')).toMatchObject({ label: 'Teleport v2', icon: 'shield' });
  });
  test('names: the agent list first, else the device table, else all known; junk dropped', () => {
    expect(permNames(['power', 'files', 'power', 3, 'Bad Name'])).toEqual(['power', 'files']);
    expect(permNames([], { ring: 'allow', media: 'ask' })).toEqual(['ring', 'media']);
    expect(permNames(null, null)).toEqual(Object.keys(PERM_TEXT));
  });
  test('rows: decisions as stored, unset is empty; the other kind’s permissions go last', () => {
    const phone = permRows(ALL, { power: 'allow', relay: 'deny', mic: 'ask', files: 'maybe' }, { pc: false });
    expect(phone.find((r) => r.name === 'power')!.value).toBe('allow');
    expect(phone.find((r) => r.name === 'files')!.value).toBe('');
    const other = phone.filter((r) => r.other).map((r) => r.name);
    expect(other).toEqual(['relay', 'heavy_work', 'agent_jobs']);
    // saved commands start programs from a phone too, so phones list that permission with the rest
    expect(phone.find((r) => r.name === 'commands')!.other).toBe(false);
    expect(phone.slice(-other.length).map((r) => r.name)).toEqual(other);
    const pc = permRows(ALL, {}, { pc: true });
    expect(pc.filter((r) => r.other).map((r) => r.name)).toEqual(['listen', 'run_saved']);
    expect(pc).toHaveLength(ALL.length);
  });
  test('mic covers the camera too: a phone’s microphone or camera, a PC’s camera', () => {
    const row = (pc: boolean) => permRows(ALL, { mic: 'ask' }, { pc, here: 'this Mac' }).find((r) => r.name === 'mic')!;
    expect(row(false)).toMatchObject({ value: 'ask', other: false, text: { label: 'Its microphone or camera, here' } });
    expect(row(true)).toMatchObject({ value: 'ask', other: false, text: { label: 'Its camera, here' } });
    for (const pc of [true, false]) {
      expect(row(pc).text.hint).toMatch(/webcam.*this Mac|this Mac.*webcam/);
      expect(row(pc).text.hint).not.toMatch(/\{here\}/);
    }
  });
  test('writing to AI agents is a permission of its own, for phones and PCs', () => {
    for (const pc of [true, false]) expect(permRows(['agent_prompt'], { agent_prompt: 'deny' }, { pc })[0]).toMatchObject({ value: 'deny', other: false, text: { label: 'Write to AI agents' } });
  });
  test('summary and decisions', () => {
    const rows = permRows(['power', 'media', 'files', 'ring'], { power: 'allow', media: 'allow', files: 'deny', ring: 'ask' }, { pc: false });
    expect(permSummary(rows)).toBe('2 allowed · 1 ask · 1 denied');
    expect(permSummary(permRows(['power'], {}, { pc: true }))).toBe('Defaults');
    expect(DECISIONS).toEqual(['allow', 'ask', 'deny']);
    expect(decisionOf('ask')).toBe('ask');
    expect(decisionOf('ASK')).toBe('');
  });
  test('OS permissions: well-formed entries only, granted only when true', () => {
    expect(normOSPerms([{ id: 'screen', label: 'Screen', granted: 'yes' }, { id: 1 }, null, { id: 'accessibility', label: 'Accessibility', why: 'x', granted: true }]))
      .toEqual([{ id: 'screen', label: 'Screen', why: '', granted: false, unknown: false, optional: false },
        { id: 'accessibility', label: 'Accessibility', why: 'x', granted: true, unknown: false, optional: false }]);
    expect(normOSPerms(undefined)).toEqual([]);
    // macOS Local Network: the OS can't be asked; Bluetooth: only extras need it
    expect(normOSPerms([{ id: 'localnet', label: 'Local Network', unknown: true, optional: true }, { id: 'bluetooth', label: 'Bluetooth', optional: 'yes' }]))
      .toEqual([{ id: 'localnet', label: 'Local Network', why: '', granted: false, unknown: true, optional: true },
        { id: 'bluetooth', label: 'Bluetooth', why: '', granted: false, unknown: false, optional: false }]);
  });
});
