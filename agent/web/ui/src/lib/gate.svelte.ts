// SPDX-License-Identifier: GPL-3.0-or-later
// The live state behind permission-gated buttons (lib/gate.ts, GatedButton.svelte): this computer's OS permissions
// (GET /api/os/perms, read once and again when the window comes back from the OS settings) and what other devices
// refused this computer (store.svelte.ts run reports each answer).
import { api, enc, post } from './api';
import { DENIED_MS, deny, forget, osGate, peerGate, refusal, type Denied, type Gate } from './gate';
import { normOSPerms, type OSPerm } from './perms';
import { host } from './session.svelte';
import { toast } from './ui.svelte';

export async function openMacPermission(id: string, label: string) {
  try {
    await post(`/api/os/perms/${enc(id)}/open`);
    toast(`Turn on Orbithread under ${label}, then come back here`);
  } catch (e) { toast((e as Error).message, { error: true }); }
}

export const gates = $state({ os: null as OSPerm[] | null, denied: {} as Denied, now: Date.now() });

let loading = false, watching = false;
export function loadOSPerms() {
  if (loading) return;
  loading = true;
  api('/api/os/perms').then((r) => (gates.os = normOSPerms(r.perms))).catch(() => (gates.os ??= [])).finally(() => (loading = false));
  if (watching || typeof window === 'undefined') return;
  watching = true;
  addEventListener('focus', () => { if (gates.os?.some((p) => !p.granted && !p.unknown)) loadOSPerms(); });
}

// osNeed: the gate of a button that needs this computer's OS permission id (loads them the first time).
export function osNeed(id: string): Gate {
  if (!gates.os) loadOSPerms();
  return osGate(gates.os, id, { mac: host.mac, osName: host.osName });
}

// actionNeed: the gate of a button that runs action on device d (this computer itself is never refused). here:
// this computer's name in d's list of devices.
export function actionNeed(d: { id: string; name?: string }, action: string, o: { self?: boolean; here?: string } = {}): Gate {
  if (o.self && host.mac && action === 'lock') return osNeed('accessibility');
  if (o.self || !action) return { ok: true };
  return peerGate(gates.denied, d.id, d.name || 'that device', action, gates.now, o.here || host.Here);
}

// actionAnswer: what run() heard from device id for action: a refusal gates its buttons, anything that worked
// clears the device's refusals.
export function actionAnswer(id: string, action: string, error?: string) {
  gates.now = Date.now();
  if (!error) gates.denied = forget(gates.denied, id);
  else if (refusal(error)) {
    gates.denied = deny(gates.denied, id, action, gates.now);
    setTimeout(() => (gates.now = Date.now()), DENIED_MS + 1000); // the refusal gets old: the button opens again
  }
}
