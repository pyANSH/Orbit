// SPDX-License-Identifier: GPL-3.0-or-later
// The music screen (PROTOCOL 58): while this PC plays music, a visualizer, what's playing and a mood theme. The agent
// does the work (server/music.go, internal/music): 16 spectrum bands ~30 times a second, the beat, the tempo and the
// mood. This file is the pure part the control screen draws with; lib/music.svelte.ts holds the live stream.
import { api } from './api';

export const MOODS = ['calm', 'sad', 'upbeat', 'energetic'] as const;
export type Mood = (typeof MOODS)[number];
export const MOOD_NAMES: Record<Mood, string> = { calm: 'Calm', sad: 'Melancholy', upbeat: 'Upbeat', energetic: 'Energetic' };

// A tap on the music mode gives the controls back for this long (s).
export const MUSIC_AWAY_S = 20;

export const ROLES = ['visualizer', 'nowplaying'] as const;
export type Role = (typeof ROLES)[number];

export interface MusicState {
  playing: boolean; title?: string; artist?: string; app?: string; art?: string;
  mood?: string; guess?: string; tempo?: number; roles?: Record<string, Role[]>; control?: Role[];
}
export interface Frame { b: number[]; l: number; p: number; beat?: boolean }

// the desktop clock (PROTOCOL 58.6): the control page in a window on the desktop, one per display
export interface DeskStat { shown: boolean; windows: number; monitors: string[]; layer?: string; hidden: number; paused?: string; rebuilds: number; error?: string }
export interface DeskView {
  supported: boolean; enabled: boolean; monitor: string; place: string; size: string;
  displays: { id: string; x: number; y: number; w: number; h: number; primary: boolean }[]; status: DeskStat;
}

export const getDesk = () => api<DeskView>('/api/app/deskclock');
export const putDesk = (p: Partial<{ enabled: boolean; monitor: string; place: string; size: string }>) =>
  api<DeskView>('/api/app/deskclock', { method: 'PUT', body: p });

export const PLACES = ['top-left', 'top-right', 'bottom-left', 'bottom-right', 'full'] as const;
export const PLACE_NAMES: Record<string, string> = {
  'top-left': 'Top left', 'top-right': 'Top right', 'bottom-left': 'Bottom left', 'bottom-right': 'Bottom right', full: 'The whole desktop',
};
export const SIZES = ['small', 'medium', 'large'] as const;
export const SIZE_NAMES: Record<string, string> = { small: 'Small', medium: 'Medium', large: 'Large' };

// ---- themes: one per mood ----

export interface MoodTheme { bg: string; panel: string; text: string; muted: string; a: string; b: string; bounce: number; weight: number; motion: 'drift' | 'sway' | 'bounce' | 'pulse' }
export const MOOD_THEMES: Record<Mood | '', MoodTheme> = {
  '': { bg: '#0b0d12', panel: '#161a22', text: '#f2f4f8', muted: '#8a93a6', a: '#7aa2ff', b: '#a78bfa', bounce: 0.3, weight: 600, motion: 'sway' },
  calm: { bg: '#0a1a1c', panel: '#12262a', text: '#e6f4f1', muted: '#7fa39c', a: '#7fd6c2', b: '#a7e3f0', bounce: 0.15, weight: 300, motion: 'drift' },
  sad: { bg: '#0c0f1e', panel: '#161a30', text: '#dce0f5', muted: '#7a80a8', a: '#8c9bff', b: '#5d6bc4', bounce: 0.1, weight: 300, motion: 'drift' },
  upbeat: { bg: '#1c0e16', panel: '#2a1420', text: '#fff1e8', muted: '#c49a8e', a: '#ff8a5b', b: '#ffd166', bounce: 0.6, weight: 700, motion: 'bounce' },
  energetic: { bg: '#08040f', panel: '#150c22', text: '#ffffff', muted: '#9a88b8', a: '#ff2e88', b: '#00e5ff', bounce: 1, weight: 800, motion: 'pulse' },
};
export const moodTheme = (m?: string): MoodTheme => MOOD_THEMES[(MOODS as readonly string[]).includes(m || '') ? (m as Mood) : ''];

// CSS custom properties for a mood; the page cross-fades them (transition on the properties).
export function moodVars(m?: string): Record<string, string> {
  const t = moodTheme(m);
  return { '--m-bg': t.bg, '--m-panel': t.panel, '--m-text': t.text, '--m-muted': t.muted, '--m-a': t.a, '--m-b': t.b, '--m-weight': String(t.weight) };
}

// ---- roles: what this screen shows (none given: everything) ----

export function shows(roles: Role[] | undefined | null): Record<Role, boolean> {
  const all = !roles || roles.length === 0;
  return { visualizer: all || roles!.includes('visualizer'), nowplaying: all || roles!.includes('nowplaying') };
}

// ---- the visualizer ----

// Bars to draw: the 16 bands mirrored so the bass stands in the middle (32 values 0..1), lifted a little on the beat.
export function bars(f: Frame | null, bounce: number): number[] {
  if (!f || !f.b?.length) return Array(32).fill(0);
  const n = f.b.length, out: number[] = [];
  const lift = 0.9 + 0.25 * (f.p || 0) * bounce;
  for (let i = 0; i < 2 * n; i++) {
    const k = i < n ? n - 1 - i : i - n;
    out.push(Math.min(1, ((f.b[k] || 0) / 255) * lift));
  }
  return out;
}

// Eases the bars toward a new frame: quick up, slower down, so they move like a meter instead of flickering.
export function easeBars(prev: number[], next: number[], up = 0.6, down = 0.18): number[] {
  return next.map((v, i) => { const p = prev[i] ?? 0; return p + (v - p) * (v > p ? up : down); });
}
