// SPDX-License-Identifier: GPL-3.0-or-later
// The board’s "Set up Orbit" bar (docs/ONBOARDING.md 5) and the feature counts on the board. After first-run setup the bar walks
// every shown feature this computer has (lib/featuregroups.ts), in the groups' order, one at a time: turn it on (one
// that sets up first: "Set up", which opens its page), keep it, or "I don't want it"; then "Finishing up Orbit" and
// Done. The agent keeps where it is (config "setupBar": done, later, seen: the features already decided), so it
// survives restarts and every window follows. The counts: "10 of 14 features on" for this computer, and for another
// PC from what its status says is on there (GET /api/status "features", PROTOCOL 48.5); a phone doesn't say, so it
// gets none. Pure, so tests can run it; the live state is setupbar.svelte.ts.
import { groupsHere, isOn, setsUp, shownHere, type ShownHere } from './featuregroups';

export interface SetupBar { done: boolean; later: boolean; seen: string[] }
export const NO_BAR: SetupBar = { done: false, later: false, seen: [] };

// barOf: config "setupBar" as the agent keeps it (absent on a PC that never had the bar: nothing decided yet).
export function barOf(v: unknown): SetupBar {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>;
  const seen = Array.isArray(o.seen) ? [...new Set(o.seen.filter((x): x is string => typeof x === 'string' && x !== ''))] : [];
  return { done: o.done === true, later: o.later === true, seen };
}

// barSteps: the features the bar walks, every shown feature here in the groups' order (Everyday first).
export const barSteps = (os: string): ShownHere[] => groupsHere(os).flatMap((g) => g.features);

// firstOpen: the first step not decided yet; steps.length when every one is (the bar's last step, "Finishing up").
export function firstOpen(steps: ShownHere[], seen: string[]): number {
  const i = steps.findIndex((f) => !seen.includes(f.id));
  return i < 0 ? steps.length : i;
}

// barShows: the bar opens by itself once setup is finished, until it was done or put away (Later). The count chip
// opens it again either way (open).
export const setupExpanded = (seen:string[], expanded?:boolean) => expanded ?? seen.length === 0;
export const barShows = (onboarded: boolean, bar: SetupBar, loaded: boolean) => onboarded && loaded && !bar.done && !bar.later;

// decide: the bar after a step was decided (that feature seen once).
export const decide = (bar: SetupBar, id: string): SetupBar => (bar.seen.includes(id) ? bar : { ...bar, seen: [...bar.seen, id] });

// stepKind: what a step offers. 'on': it's on (Keep it / I don't want it); 'setup': off and set up on its page
// (Set up); 'off': off (Turn on).
export type StepKind = 'on' | 'setup' | 'off';
export const stepKind = (f: ShownHere, off: Set<string>): StepKind => (isOn(f, off) ? 'on' : setsUp(f) ? 'setup' : 'off');

// ---- the counts ----
export interface Count { on: number; of: number }

// countHere: this computer's shown features that are on, of all it has.
export function countHere(os: string, off: Set<string>): Count {
  const fs = shownHere(os);
  return { on: fs.filter((f) => isOn(f, off)).length, of: fs.length };
}

const PC_OS = ['windows', 'darwin', 'linux']; // the computers' "os" (a phone's words are its own)

// countOf: another PC's, from its status "features" ({on, off}: the switches on and off there); null when it doesn't
// say (a phone, an older PC). Only the shown features that PC has count: any of their parts in its list.
export function countOf(d: { os?: string; features?: { on?: unknown; off?: unknown } | null }): Count | null {
  const ids = (v: unknown) => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : null);
  const on = ids(d.features?.on), off = ids(d.features?.off);
  const os = d.os || '';
  if (!on || !off || !PC_OS.includes(os)) return null;
  const has = new Set([...on, ...off]), onSet = new Set(on);
  const fs = shownHere(os).filter((f) => f.parts.some((x) => has.has(x)));
  if (!fs.length) return null;
  return { on: fs.filter((f) => f.parts.some((x) => onSet.has(x))).length, of: fs.length };
}

// countLine: "10 of 14 features on".
export const countLine = (c: Count) => `${c.on} of ${c.of} feature${c.of === 1 ? '' : 's'} on`;

// someOff: the count is worth showing only while a feature is off ("14 of 14 features on" says nothing).
export const someOff = (c: Count | null) => !!c && c.on < c.of;
