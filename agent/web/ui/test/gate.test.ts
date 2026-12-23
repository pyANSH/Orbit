// SPDX-License-Identifier: GPL-3.0-or-later
// Permission-gated buttons (lib/gate.ts): when a button is disabled, and the reason and fix its tooltip gives.
import { describe, expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import { DENIED_MS, OPEN, actionPerm, deny, forget, gateOf, gateText, osGate, peerGate, refusal } from '../src/lib/gate';
import type { OSPerm } from '../src/lib/perms';

const mic: OSPerm = { id: 'mic', label: 'Microphone access for desktop apps', why: '', granted: false };
const WIN = { mac: false }, MAC = { mac: true };

describe('os permissions', () => {
  test('not granted: closed, with the reason and where to turn it on', () => {
    const g = osGate([mic], 'mic', WIN);
    expect(g.ok).toBe(false);
    expect(gateText(g)).toBe('Needs the Microphone access for desktop apps permission: Settings → Permissions → Windows permissions → Microphone access for desktop apps → Open Settings');
    const ax = { id: 'accessibility', label: 'Accessibility', why: '', granted: false };
    expect(gateText(osGate([ax], 'accessibility', MAC))).toBe('Needs the Accessibility permission: Settings → Permissions → macOS permissions → Accessibility → Open System Settings');
  });
  test('granted, unknown, not on this OS or not loaded: open', () => {
    expect(osGate([{ ...mic, granted: true }], 'mic', WIN)).toEqual(OPEN);
    expect(osGate([{ ...mic, unknown: true }], 'mic', WIN)).toEqual(OPEN);
    expect(osGate([mic], 'screen', WIN)).toEqual(OPEN);
    expect(osGate(null, 'mic', WIN)).toEqual(OPEN);
    expect(gateText(OPEN)).toBe('');
  });
});

describe('what another device refused', () => {
  test('each action needs the permission the agent checks (server/actions.go actionPerm)', () => {
    expect(['lock', 'sleep', 'shutdown', 'restart', 'keep_awake_on'].map(actionPerm)).toEqual(['power', 'power', 'power', 'power', 'power']);
    expect(['mute_on', 'volume_set', 'play_pause', 'next'].map(actionPerm)).toEqual(['media', 'media', 'media', 'media']);
    expect([actionPerm('ring'), actionPerm('ring_stop'), actionPerm('wake'), actionPerm('screen'), actionPerm('custom:abc')]).toEqual(['ring', 'ring', 'wake', 'screen_view', 'commands']);
    // the Go table, so a new case there is noticed here
    const go = readFileSync(new URL('../../../internal/server/actions.go', import.meta.url), 'utf8');
    const body = go.slice(go.indexOf('func actionPerm('), go.indexOf('func (s *Server) action('));
    expect([...body.matchAll(/return auth\.(Perm\w+)/g)].map((m) => m[1])).toEqual(['PermCommands', 'PermMedia', 'PermRing', 'PermWake', 'PermScreenView', 'PermPower']);
  });
  test('a refusal is the agent’s "isn’t allowed … on this PC"', () => {
    expect(refusal('Desk isn’t allowed power controls on this PC')).toBe(true);
    expect(refusal("Desk isn't allowed ringing on this Mac")).toBe(true);
    expect(refusal('Can’t reach Orbit')).toBe(false);
    expect(refusal(undefined)).toBe(false);
  });
  test('a refused permission closes the buttons that need it, on that device, for a while', () => {
    const t = 1_000_000;
    const d = deny({}, 'pc2', 'lock', t);
    const g = peerGate(d, 'pc2', 'Laptop', 'sleep', t + 1000, 'Desk');
    expect(g.ok).toBe(false);
    expect(gateText(g)).toBe('Needs the Lock, sleep & shut down permission on Laptop: on Laptop, open Settings → Permissions → What each device may do → Desk → Lock, sleep & shut down → Allow (or pick the Everything level)');
    expect(peerGate(d, 'pc2', 'Laptop', 'ring', t + 1000)).toEqual(OPEN); // another permission
    expect(peerGate(d, 'pc3', 'Other', 'lock', t + 1000)).toEqual(OPEN); // another device
    expect(peerGate(d, 'pc2', 'Laptop', 'lock', t + DENIED_MS + 1)).toEqual(OPEN); // old
    expect(peerGate(forget(d, 'pc2'), 'pc2', 'Laptop', 'lock', t + 1000)).toEqual(OPEN); // something worked there
    expect(forget({}, 'pc2')).toEqual({});
  });
  test('gateOf: the first closed gate', () => {
    const closed = osGate([mic], 'mic', WIN);
    expect(gateOf(OPEN, closed)).toBe(closed);
    expect(gateOf(OPEN, OPEN)).toEqual(OPEN);
  });
});

// GatedButton.svelte: disabled the accessible way, with a tooltip that works although the button is disabled
describe('the gated button', () => {
  const src = readFileSync(new URL('../src/components/GatedButton.svelte', import.meta.url), 'utf8');
  test('aria-disabled and described by its tooltip, which hangs off a wrapper', () => {
    expect(src).toContain('aria-disabled="true"');
    expect(src).toContain('aria-describedby="gt-{uid}"');
    expect(src).toMatch(/<span class="tip" id="gt-\{uid\}" role="tooltip">/);
    expect(src).toMatch(/\.gated:hover \.tip, \.gated:focus-within \.tip/);
  });
});
