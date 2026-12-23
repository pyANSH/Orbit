// SPDX-License-Identifier: GPL-3.0-or-later
// How this PC controls each of the owner's Android phones (CTRL-CONTRACT 1, 3): through the Orbit app on the phone
// ("Control from your PC", an Android setting Orbit's app adds) or through Wireless debugging (adb, PROTOCOL 24). One
// choice per phone, kept on this PC; it covers both Phone screen and Shared mouse and keyboard. The agent serves
// GET|PUT /api/phonecontrol; this file reads its answer and holds the words. Pure, so tests can run it; the live state
// is lib/phonecontrol.svelte.ts, the choice components/PhoneControl.svelte.

export type Via = 'app' | 'adb';
export type AppState = 'ready' | 'off' | 'update' | 'offline';
export type AdbState = 'ready' | 'setup' | 'offline';
export interface PhoneCtl { id: string; name: string; via: Via; default: boolean; app: AppState; adb: AdbState }

const APP_STATES: AppState[] = ['ready', 'off', 'update', 'offline'];
const ADB_STATES: AdbState[] = ['ready', 'setup', 'offline'];
export const isVia = (v: unknown): v is Via => v === 'app' || v === 'adb';

// normPhoneControl: GET (or PUT) /api/phonecontrol as the dashboard uses it, whatever came. An unknown state reads as
// offline (nothing to do but wait), an unknown way as Wireless debugging (what an older agent does).
export function normPhoneControl(v: unknown): PhoneCtl[] {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>;
  return (Array.isArray(o.phones) ? o.phones : []).filter((p: any) => p && typeof p.id === 'string' && p.id).map((p: any) => ({
    id: p.id, name: typeof p.name === 'string' && p.name ? p.name : 'Phone',
    via: isVia(p.via) ? p.via : 'adb', default: p.default === true,
    app: APP_STATES.includes(p.app) ? p.app : 'offline', adb: ADB_STATES.includes(p.adb) ? p.adb : 'offline',
  }));
}

// withVia: the list with one phone's choice changed (drawn at once, before the agent answers).
export const withVia = (list: PhoneCtl[], id: string, via: Via): PhoneCtl[] => list.map((p) => (p.id === id ? { ...p, via, default: false } : p));

// ---- words ----

export const VIA_NAME: Record<Via, string> = { app: 'Orbithread app', adb: 'Wireless debugging' };

// short: under each way in the choice. line: what to do, under the choice, for the way in force when it isn't ready.
// more: a second line to it.
export const APP_WORDS: Record<AppState, { short: string; line: string; more?: string }> = {
  ready: { short: 'Ready', line: 'Ready' },
  off: { short: 'Off on the phone', line: 'On the phone, turn on Control from your PC',
    more: 'The phone shows a notification that opens it the first time this PC tries to control it.' },
  update: { short: 'Needs an update', line: 'Update Orbithread on this phone' },
  offline: { short: 'Offline', line: 'The phone is offline. It works again once it’s back.' },
};
export const ADB_WORDS: Record<AdbState, { short: string; line: string; more?: string }> = {
  ready: { short: 'Ready', line: 'Ready' },
  setup: { short: 'Not set up', line: 'This PC isn’t paired with the phone yet', more: 'Pair them once, with Wireless debugging in the phone’s Developer options.' },
  offline: { short: 'Offline', line: 'The phone is offline. It works again once it’s back.' },
};

// stateOf: the state of one way for a phone, and its words.
export const stateOf = (p: PhoneCtl, via: Via = p.via) => (via === 'app' ? { ready: p.app === 'ready', ...APP_WORDS[p.app] } : { ready: p.adb === 'ready', ...ADB_WORDS[p.adb] });

// twoWays: offer the choice only for a phone that is connected through Wireless debugging; every other phone is
// controlled through the Orbit app, and its Developer options can add the second way (PhoneControl.svelte).
export const twoWays = (p?: PhoneCtl) => !!p && (p.via === 'adb' || p.adb === 'ready');

// DIFF: the one line on what differs between the two ways.
export const DIFF = 'The Orbithread app needs only one switch on the phone. On Android 14 and later the phone asks each time its screen shows here (tap Start on the phone), and its sound stays on the phone. Wireless debugging asks nothing and brings the phone’s sound too, but needs pairing once.';

// Phone screen's viewer, the Orbit app way (CTRL-CONTRACT 5)
export const APP_WAITING = 'Waiting for the phone… If it asks, tap Start on the phone.';
export const APP_NO_SOUND = 'The phone’s sound comes to this PC only through Wireless debugging';
