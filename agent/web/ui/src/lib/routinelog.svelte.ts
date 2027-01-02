// SPDX-License-Identifier: GPL-3.0-or-later
// The smart triggers (PROTOCOL 26) and what they did lately, read once for the board: the Automations widget lists them and
// the glance (lib/glance.ts) says "Goodnight just ran". A run pushes nothing, so the log is read every 30 s while the
// window shows, when it comes back, when Smart triggers closes and just after a coming-up routine's time.
import { api } from './api';
import type { Rule, RuleRun } from './rules';

const POLL_MS = 30000;
export const routineLog = $state({ error: false, rules: null as Rule[] | null, runs: [] as RuleRun[], awaySince: '' });

let inflight = false, watchers = 0, timer = 0;
export async function loadRoutines() {
  if (inflight) return;
  inflight = true;
  try {
    const [r, l] = await Promise.all([api('/api/rules'), api('/api/rules/log')]);
    routineLog.error = false;
    routineLog.rules = Array.isArray(r?.rules) ? r.rules : [];
    routineLog.runs = Array.isArray(l?.runs) ? l.runs : [];
    routineLog.awaySince = typeof l?.awaySince === 'string' ? l.awaySince : '';
  } catch { routineLog.error = true; } finally { inflight = false; }
}

const vis = () => { if (document.visibilityState === 'visible') loadRoutines(); };
/** watchRoutines: keeps the log fresh while someone shows it; returns the stop function. */
export function watchRoutines(): () => void {
  if (watchers++ === 0) {
    loadRoutines();
    timer = window.setInterval(vis, POLL_MS);
    document.addEventListener('visibilitychange', vis);
  }
  return () => {
    if (--watchers > 0) return;
    clearInterval(timer);
    document.removeEventListener('visibilitychange', vis);
  };
}
