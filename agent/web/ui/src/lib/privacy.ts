// SPDX-License-Identifier: GPL-3.0-or-later
// Privacy mode and Pause Orbit (GET|PUT /api/privacy, PUT|DELETE /api/pause, event "privacy"): the view and the
// words for it. Pure, so tests can run it; the live state is in privacy.svelte.ts.
//   Privacy mode: phone notifications, texts, one-time codes and clipboard previews don't pop up on this PC or show
//   on the island, and aren't sent to the dashboard. "auto" turns it on by itself while this screen is shared.
//   Pause: Orbit is off for a while (no notifications, calls or sync; paired devices can't reach this PC).
//   Off: the same pause until the person turns Orbit on again ("Turn Orbit off", PROTOCOL 48.2); it lasts over a
//   restart and has no end, so pausedUntil is null.

import type { Media } from './types';

// Keep transport capabilities, timing and output controls when a title or album picture is private.
export function visibleMedia(media: Media, masked: boolean): Media {
  if (!masked) return media;
  const {title, app, artist, album, art, ...controls} = media;
  return {...controls,title:'Now playing'};
}

export interface PrivacyView {
  on: boolean; // in effect now
  manual: boolean; // turned on by hand
  auto: boolean; // turns on by itself while this screen is shared
  sharing: boolean; // this screen is shared now
  sharingWith: string; // "" or "Zoom", "Microsoft Teams", "a phone through Orbit"…
  paused: boolean;
  pausedUntil: string | null; // RFC 3339; null while off
  off: boolean; // off until turned on (paused is true too)
}

export const PAUSE_HOURS = [1, 6, 8] as const;

const isObj = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);

// normPrivacy: a view from the agent, or null when it isn't one (an older Orbit).
export function normPrivacy(v: unknown): PrivacyView | null {
  if (!isObj(v) || typeof v.on !== 'boolean') return null;
  const until = typeof v.pausedUntil === 'string' && !Number.isNaN(Date.parse(v.pausedUntil)) ? v.pausedUntil : null;
  return {
    on: v.on, manual: v.manual === true, auto: v.auto !== false, sharing: v.sharing === true,
    sharingWith: typeof v.sharingWith === 'string' ? v.sharingWith.trim().slice(0, 80) : '',
    paused: v.paused === true || v.off === true, pausedUntil: v.paused === true && v.off !== true ? until : null, off: v.off === true,
  };
}

// clock: "6:40 PM" today, "Tue 6:40 PM" on another day.
export function clock(iso: string | null, now = Date.now()): string {
  if (!iso) return '';
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return '';
  const hm = t.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  return t.toDateString() === new Date(now).toDateString() ? hm : `${t.toLocaleDateString([], { weekday: 'short' })} ${hm}`;
}

// pausedText: "Paused until 6:40 PM", "Paused" when the end isn't known, "Orbit is off" until turned on.
export function pausedText(v: PrivacyView | null, now = Date.now()): string {
  if (!v?.paused) return '';
  if (v.off) return 'Orbithread is off';
  const c = clock(v.pausedUntil, now);
  return c ? `Paused until ${c}` : 'Paused';
}

// privacyLine: the short status under the switch, the Home shortcut and the header chip.
export function privacyLine(v: PrivacyView | null): string {
  if (!v) return '';
  if (!v.on) return v.auto ? 'Off · turns on when you share your screen' : 'Off';
  if (!v.manual && v.sharing) return v.sharingWith ? `On · sharing with ${v.sharingWith}` : 'On · you’re sharing your screen';
  return 'On';
}

export const hoursLabel = (h: number) => `${h} hour${h === 1 ? '' : 's'}`;
