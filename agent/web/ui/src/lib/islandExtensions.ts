// SPDX-License-Identifier: GPL-3.0-or-later
import { api, enc, post } from './api';
import { validTime } from './quiet';

export interface ReminderSchedule {
  enabled: boolean;
  start: string;
  end: string;
  gapMinutes: number;
  limit: number;
}

export interface ExtensionManifest {
  version: 1;
  id: string;
  name: string;
  title: string;
  url: string;
  loginHosts?: string[];
  window?: { width: number; height: number };
}

export interface IslandExtension extends ExtensionManifest {
  instance: string;
  installed: true;
  enabled: boolean;
  schedule: ReminderSchedule;
}

export function scheduleProblem(s: ReminderSchedule): string {
  if (!validTime(s.start) || !validTime(s.end)) return 'Choose a start and end time.';
  if (s.start === s.end) return 'Choose different start and end times.';
  if (!Number.isInteger(s.limit) || s.limit < 1 || s.limit > 6) return 'Choose 1 to 6 reminders per day.';
  if (!Number.isInteger(s.gapMinutes) || s.gapMinutes < 15 || s.gapMinutes > 360) return 'Choose a gap of 15 to 360 whole minutes.';
  return '';
}

// Check the fields we display before asking for consent. The agent validates the manifest again on Add.
function label(value: unknown, limit: number) {
  return typeof value === 'string' && /[^\s\p{M}]/u.test(value) && [...value].length <= limit && !/[\p{C}\p{Default_Ignorable_Code_Point}\uFFFD]/u.test(value);
}

function host(value: unknown): value is string {
  if (typeof value !== 'string' || value.length > 253 || !value.includes('.')) return false;
  const parts = value.split('.');
  return parts.every(part => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(part))
    && /^[a-z]/i.test(parts.at(-1)!)
    && !/\.(local|localhost|localdomain|internal|lan|home|arpa|corp)$/i.test(value);
}

export async function readManifest(file: File): Promise<ExtensionManifest> {
  if (!/\.json$/i.test(file.name)) throw new Error('Choose a .json extension file.');
  if (file.size > 16 * 1024) throw new Error('Choose a file no larger than 16 KiB.');
  const text = await file.text();
  let m;
  try { m = JSON.parse(text); } catch { throw new Error('The file is not valid JSON.'); }

  if (m?.version !== 1 || Object.keys(m).some(k => !['version', 'id', 'name', 'title', 'url', 'loginHosts', 'window'].includes(k))) {
    throw new Error('Choose a version 1 Island extension manifest.');
  }
  if (typeof m.id !== 'string' || m.id.length > 64 || !/^[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*$/.test(m.id)) {
    throw new Error('The extension ID is invalid.');
  }
  if (!label(m.name, 40) || !label(m.title, 32)) throw new Error('Check the extension name and action label.');
  const destination = typeof m.url === 'string' && /^https:\/\/([^/]+)(?:\/[^?#\\]*)?$/i.exec(m.url);
  if (!destination || !host(destination[1]) || /[\s\p{Cc}\p{Cf}\p{Cs}\uFFFD]/u.test(m.url)) {
    throw new Error('Use an HTTPS website URL without credentials, a port, a query or a fragment.');
  }
  if (m.loginHosts !== undefined) {
    const hosts = m.loginHosts;
    if (!Array.isArray(hosts) || !hosts.length || hosts.length > 4 || !hosts.every(host)
      || new Set([destination[1], ...hosts].map(h => h.toLowerCase())).size !== hosts.length + 1) {
      throw new Error('Provide up to four distinct sign-in hosts, excluding the destination host.');
    }
  }
  const w = m.window;
  if (w !== undefined && (!w || !Number.isInteger(w.width) || !Number.isInteger(w.height) || Object.keys(w).length !== 2 ||
    w.width < 320 || w.width > 1200 || w.height < 280 || w.height > 960)) {
    throw new Error('Use a window width of 320 to 1200 and a height of 280 to 960.');
  }
  return m;
}

export interface ExtensionList { extensions: IslandExtension[] }
const base = '/api/island/extensions';
const path = (instance: string) => `${base}/${enc(instance)}`;
export const getExtensions = () => api<ExtensionList>(base);
export const addExtension = (manifest: ExtensionManifest) => post<ExtensionList>(base, manifest);
export const saveExtension = (instance: string, enabled: boolean, schedule: ReminderSchedule) =>
  api<ExtensionList>(path(instance), { method: 'PUT', body: { enabled, schedule } });
export const removeExtension = (instance: string) => api<ExtensionList>(path(instance), { method: 'DELETE' });
export async function openExtension(instance: string) { await post(`${path(instance)}/open`); }
