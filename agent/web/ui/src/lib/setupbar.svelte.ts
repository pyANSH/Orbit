// SPDX-License-Identifier: GPL-3.0-or-later
// The board’s "Set up Orbit" bar, live (docs/ONBOARDING.md 5; the steps and counts are lib/setupbar.ts). The agent keeps
// where it is (config "setupBar", GET and PUT /api/config), read when the board opens. open: the count chip opened it (it
// shows then even when done or put away); at: the step shown, from 0 to the last feature, then "Finishing up".
import { api } from './api';
import { session } from './session.svelte';
import { NO_BAR, barOf, decide, firstOpen, type SetupBar } from './setupbar';
import type { ShownHere } from './featuregroups';

export const bar = $state({ loaded: false, state: NO_BAR as SetupBar, open: false, at: 0 });

let loading: Promise<void> | null = null;
// loadBar: once per page load; the bar starts at the first feature not decided yet. The boot JSON has it already
// (the agent's "setupBar", absent while nothing was decided), so the bar shows at the board’s first paint; GET /api/config
// then brings what another window changed since.
export function loadBar(steps: () => ShownHere[]) {
  if (!bar.loaded && session.boot) {
    bar.state = barOf(session.boot.setupBar);
    bar.at = firstOpen(steps(), bar.state.seen);
    bar.loaded = true;
  }
  loading ??= api<{ setupBar?: unknown }>('/api/config').then((c) => {
    const next = barOf(c?.setupBar);
    if (bar.loaded && JSON.stringify(next) === JSON.stringify(bar.state)) return; // as the boot said: keep the step shown
    bar.state = next;
    bar.at = firstOpen(steps(), next.seen);
    bar.loaded = true;
  }).catch(() => { loading = null; });
}

// save: only once the stored state was read (boot JSON or GET /api/config): before that bar.state is NO_BAR, and
// saving it would wipe what the PC kept (done, later, seen). Every action below goes through here first.
function save(next: SetupBar): boolean {
  if (!bar.loaded) return false;
  bar.state = next;
  api('/api/config', { method: 'PUT', body: { setupBar: next } }).catch(() => {});
  return true;
}

// openBar: the count chip: back where it left off (the first feature not decided), and no longer put away.
export function openBar(steps: ShownHere[]) {
  if (!bar.loaded) return;
  bar.at = firstOpen(steps, bar.state.seen);
  bar.open = true;
  if (bar.state.later) save({ ...bar.state, later: false });
}
// laterBar: Later: put away until the chip opens it.
export function laterBar() {
  if (save({ ...bar.state, later: true })) bar.open = false;
}
// doneBar: Done on the last step: closed for good.
export function doneBar() {
  if (save({ ...bar.state, done: true, later: false })) bar.open = false;
}
// decided: a step was decided (turned on, kept, set up or not wanted): remembered, then the next step.
export function decided(id: string, steps: ShownHere[]) {
  if (save(decide(bar.state, id))) bar.at = Math.min(bar.at + 1, steps.length);
}
export const backBar = () => { bar.at = Math.max(0, bar.at - 1); };
