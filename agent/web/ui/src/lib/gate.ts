// SPDX-License-Identifier: GPL-3.0-or-later
// Permission-gated buttons (GatedButton.svelte): whether a button's permission is granted, and when it isn't, the
// reason and how to turn it on ("Needs the Microphone permission: Settings → Permissions → …"). Pure logic and
// wording; the live state (this computer's OS permissions, what another device refused) is gate.svelte.ts.
//
// Two kinds of permission gate a button on this dashboard:
//   os:   this computer's own privacy permissions (GET /api/os/perms: a Mac's Accessibility and Screen Recording,
//         Windows' microphone and notifications). Settings → Permissions lists them with a button to the OS page.
//   peer: what another device lets this computer do there (its Settings → Permissions → What each device may do,
//         agent/internal/auth/perms.go). This dashboard can't read another device's table, so a refusal it got
//         ("<this PC> isn't allowed power controls on this PC", server/gate.go permMessage) gates the button until
//         the refusal is old (DENIED_MS) or another action works there.

import { permText, type OSPerm } from './perms';

export type Gate = { ok: true } | { ok: false; reason: string; fix: string; macPermission?: Pick<OSPerm, 'id' | 'label'> };
export const OPEN: Gate = { ok: true };

// gateText: the tooltip and the accessible description of a gated button; '' when it isn't gated.
export const gateText = (g: Gate): string => (g.ok ? '' : `${g.reason}: ${g.fix}`);

// ---- os ----
// osGate: a button that needs this computer's OS permission id. Granted, unknown (the OS doesn't let Orbit read it),
// not listed (this OS has no such permission) or not loaded yet: not gated, the agent's own answer still speaks.
export function osGate(perms: OSPerm[] | null | undefined, id: string, o: { mac: boolean; osName?: string }): Gate {
  const p = perms?.find((x) => x.id === id);
  if (!p || p.granted || p.unknown) return OPEN;
  const os = o.osName || (o.mac ? 'macOS' : 'Windows');
  return { ok: false, ...(o.mac && { macPermission: p }), reason: `Needs the ${p.label} permission`, fix: `Settings → Permissions → ${os} permissions → ${p.label} → Open ${o.mac ? 'System Settings' : 'Settings'}` };
}

// ---- peer ----
// ACTION_PERM: the permission a device action needs on the device it runs on (server/actions.go actionPerm; a
// phone's actions follow the same names). Anything else is power; saved commands (custom:<id>) are commands.
const MEDIA = ['mute', 'volume_down', 'volume_up', 'play_pause', 'next', 'previous', 'pause_media', 'volume_set', 'mute_on', 'mute_off'];
export function actionPerm(action: string): string {
  if (action.startsWith('custom:')) return 'commands';
  if (MEDIA.includes(action)) return 'media';
  if (action === 'ring' || action === 'ring_stop') return 'ring';
  if (action === 'wake') return 'wake';
  if (action === 'screen') return 'screen_view';
  return 'power';
}

// refusal: whether an error is another device refusing this computer a permission (server/gate.go permMessage).
export const refusal = (message: string | undefined): boolean => !!message && /\bisn[’']t allowed\b.*\bon this (PC|Mac|computer|phone)\b/i.test(message);

// how long a refusal gates its buttons: long enough not to try again and again, short enough that a permission
// given on the other device is picked up without a reload (an action that works there clears it too)
export const DENIED_MS = 10 * 60_000;

// Denied: device id → permission → when it was refused (ms).
export type Denied = Record<string, Record<string, number>>;

// peerGate: a button that runs action on the device named name (id), given what was refused and when. here: this
// computer's name in the other device's list ("This PC" when unknown).
export function peerGate(denied: Denied, id: string, name: string, action: string, now: number, here = 'this PC'): Gate {
  const perm = actionPerm(action);
  const at = denied[id]?.[perm];
  if (!at || now - at > DENIED_MS) return OPEN;
  const label = permText(perm).label;
  return { ok: false, reason: `Needs the ${label} permission on ${name}`,
    fix: `on ${name}, open Settings → Permissions → What each device may do → ${here} → ${label} → Allow (or pick the Everything level)` };
}

// deny / forget: the table after a refusal, or after an action worked there (all its refusals go).
export const deny = (d: Denied, id: string, action: string, now: number): Denied => ({ ...d, [id]: { ...d[id], [actionPerm(action)]: now } });
export function forget(d: Denied, id: string): Denied {
  if (!d[id]) return d;
  const { [id]: _, ...rest } = d;
  return rest;
}

// gateOf: the first gate that's closed, else open (a button that needs several permissions).
export const gateOf = (...gs: Gate[]): Gate => gs.find((g) => !g.ok) || OPEN;
