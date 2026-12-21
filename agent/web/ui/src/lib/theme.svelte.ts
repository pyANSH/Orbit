// SPDX-License-Identifier: GPL-3.0-or-later
// Settings → Appearance (PROTOCOL 34): light / dark / system, and an accent palette — Orbit's monochrome, the
// system's accent colour (Windows / macOS), or a fixed one. Applied to <html> as data-mode and --accent vars.
import { api } from './api';

export type ThemeMode = 'system' | 'dark' | 'light';
export interface Theme { mode?: ThemeMode; palette?: string }

export const PALETTES: { id: string; label: string; color: string }[] = [
  { id: 'mono', label: 'Orbithread', color: '' },
  { id: 'system', label: 'System', color: '' },
  { id: 'blue', label: 'Blue', color: '#3b82f6' },
  { id: 'violet', label: 'Violet', color: '#8b5cf6' },
  { id: 'rose', label: 'Rose', color: '#f43f5e' },
  { id: 'amber', label: 'Amber', color: '#f59e0b' },
  { id: 'emerald', label: 'Emerald', color: '#10b981' },
  { id: 'teal', label: 'Teal', color: '#14b8a6' },
];

export const sysAccent = $state({ color: '' });

export function themeOf(c: unknown): Required<Theme> {
  const t = ((c as { theme?: Theme } | null)?.theme || {}) as Theme;
  return { mode: t.mode === 'dark' || t.mode === 'light' ? t.mode : 'system', palette: PALETTES.some((p) => p.id === t.palette) ? t.palette! : 'mono' };
}

/** The accent hex a palette shows ('' = Orbit's monochrome). */
export function paletteColor(id: string): string {
  if (id === 'system') return sysAccent.color;
  return PALETTES.find((p) => p.id === id)?.color || '';
}

/** Readable text on c: near-black on light accents, white on dark ones (WCAG relative luminance). */
export function onColor(c: string): string {
  const m = /^#([0-9a-f]{6})$/i.exec(c);
  if (!m) return '#ffffff';
  const n = parseInt(m[1], 16);
  const lin = (v: number) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
  const l = 0.2126 * lin(n >> 16) + 0.7152 * lin((n >> 8) & 255) + 0.0722 * lin(n & 255);
  return l > 0.4 ? '#09090b' : '#ffffff';
}

export function applyTheme(t: Required<Theme>) {
  const root = document.documentElement;
  if (t.mode === 'system') delete root.dataset.mode; else root.dataset.mode = t.mode;
  const c = paletteColor(t.palette);
  for (const [k, v] of Object.entries({ '--accent': c, '--accent-text': c && onColor(c), '--tint': c })) {
    if (v) root.style.setProperty(k, v); else root.style.removeProperty(k);
  }
  if (c) root.dataset.palette = t.palette; else delete root.dataset.palette;
}

/** Reads the OS accent (again when the window comes back: the user may have changed it meanwhile). */
export function watchSystemAccent() {
  const load = () => api('/api/app/accent', { raw: true }).then((r) => { sysAccent.color = typeof r?.system === 'string' ? r.system : ''; }).catch(() => {});
  load();
  addEventListener('focus', load);
  return () => removeEventListener('focus', load);
}
