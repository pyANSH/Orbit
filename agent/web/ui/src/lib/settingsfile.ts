// SPDX-License-Identifier: GPL-3.0-or-later
// The settings file (Settings → Settings file): every setting as one JSON document, also the ones without a row.
// GET /api/settings/file gives it; PUT applies one (?dryRun=1 only says what it would change); GET
// /api/settings/prompt gives instructions for an AI agent that edits it. The agent decides what is in it: never keys,
// paired devices, permissions, networks or anything that runs a program.
import { api } from './api';

export interface SettingsDoc { orbit: 'settings'; version: number; settings: Record<string, unknown> }
export interface SettingsChange { key: string; from: unknown; to: unknown }
export interface SettingsSkip { key: string; why: string }
export interface SettingsPlan { changes: SettingsChange[]; skipped: SettingsSkip[] }

const obj = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);

// parseDoc reads a file or pasted text; throws what is wrong in plain words.
export function parseDoc(text: string): SettingsDoc {
  let v: unknown;
  // an AI agent often answers with the document in a Markdown fence
  const body = text.trim().replace(/^```[a-z]*\s*\n/i, '').replace(/\n```$/, '');
  if (!body) throw new Error('Paste the settings, or pick a file');
  try { v = JSON.parse(body); } catch { throw new Error('This isn’t valid JSON'); }
  if (!obj(v) || v.orbit !== 'settings' || !obj(v.settings)) throw new Error('This isn’t an Orbithread settings file');
  return { orbit: 'settings', version: Number(v.version) || 1, settings: v.settings };
}

export function planOf(r: unknown): SettingsPlan {
  const o = obj(r) ? r : {};
  const list = (v: unknown) => (Array.isArray(v) ? v.filter(obj) : []);
  return {
    changes: list(o.changes).filter((c) => typeof c.key === 'string').map((c) => ({ key: String(c.key), from: c.from, to: c.to })),
    skipped: list(o.skipped).filter((c) => typeof c.key === 'string').map((c) => ({ key: String(c.key), why: String(c.why || '') })),
  };
}

// show: a value as the preview shows it, short.
export function show(v: unknown): string {
  if (v === undefined || v === null || v === '') return 'not set';
  if (v === true) return 'on';
  if (v === false) return 'off';
  const s = typeof v === 'string' ? v : JSON.stringify(v);
  return s.length > 80 ? `${s.slice(0, 79)}…` : s;
}

export const getDoc = () => api<SettingsDoc>('/api/settings/file');
export const previewDoc = (d: SettingsDoc) => api('/api/settings/file?dryRun=1', { method: 'PUT', body: d }).then(planOf);
export const applyDoc = (d: SettingsDoc) => api('/api/settings/file', { method: 'PUT', body: d }).then(planOf);
export const getPrompt = () => api<{ prompt: string }>('/api/settings/prompt').then((r) => String(r?.prompt || ''));
