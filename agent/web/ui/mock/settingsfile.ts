// SPDX-License-Identifier: GPL-3.0-or-later
// The settings file (Settings → Settings file): GET|PUT /api/settings/file, GET /api/settings/prompt.
const LEAVE = /^(id|kind|lan|lanAuto|bluetooth|lock|hotkeys|hostname|name|selfId|lanPrompt|onboarded|setupBar|fullAccess|phones?|devices|labs)$/; // what this mock keeps out

export function settingsFileMock(config: () => Record<string, unknown>) {
  const settings = () => Object.fromEntries(Object.entries(config()).filter(([k]) => !LEAVE.test(k)));
  return (p: string, m: string, b: any, dryRun: boolean): [number, unknown] | null => {
    if (p === '/api/settings/prompt') return [200, { prompt: 'These are the settings of Orbithread, as JSON. Change only what I ask for, keep the rest as it is, and answer with the whole document.\n\nWhat do you want to change?' }];
    if (p !== '/api/settings/file') return null;
    if (m !== 'PUT') return [200, { orbit: 'settings', version: 1, settings: settings() }];
    if (b?.orbit !== 'settings' || typeof b.settings !== 'object') return [400, { error: 'This isn’t an Orbithread settings file' }];
    const now = settings(), changes: unknown[] = [], skipped: unknown[] = [];
    for (const [key, to] of Object.entries(b.settings)) {
      if (LEAVE.test(key)) skipped.push({ key, why: 'This can only be changed in Orbithread' });
      else if (!(key in now)) skipped.push({ key, why: 'Orbithread has no such setting' });
      else if (JSON.stringify(now[key]) !== JSON.stringify(to)) { changes.push({ key, from: now[key], to }); if (!dryRun) config()[key] = to; }
    }
    return [200, { ok: true, changes, skipped }];
  };
}
