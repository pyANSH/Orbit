// SPDX-License-Identifier: GPL-3.0-or-later
// What people see of the features (Settings → Features, a feature's page, the sidebar and first-run setup): fewer,
// bigger features, each made of one or more of the agent's switches ("its parts", the ids of shared/features.json
// "features", lib/features.ts). The agent, PUT /api/features and its gating keep every part as it was (phones and
// older PCs depend on them); a shown feature is only how they are presented here. Both tables are in the shared file
// so every device shows the same features in the same groups: "shownFeatures" (id, words, parts, the main parts) and
// "featureGroups" (id, words, the shown features in order). test/featuregroups.test.ts and the agent's
// features_test.go hold them: every part in exactly one shown feature (or in "alwaysOn": parts that
// simply work and aren't offered as a feature anywhere), every shown feature in exactly one group.
//
// A shown feature is on while any of its parts this computer has is on. Its switch turns on its main parts here (when
// none of its main parts is here, the parts here that need no setup) and turns off every part. A feature none of whose
// parts can be switched on at once (Voice: each part sets itself up) says "Set up" and opens its page instead.
// NOTES are the plain facts about what turning a part on involves, only those the code and docs say. Pure, so tests
// can run it; the switches are features.svelte.ts.
import data from './shared/features.json';
import { FEATURE_ICON, FEATURE_UI, featuresHere, platformOf, type FeatureWords, type Platform } from './features';

export interface ShownFeature {
  id: string; name?: string; line?: string; parts: string[]; main: string[];
  win?: FeatureWords; mac?: FeatureWords; linux?: FeatureWords; android?: FeatureWords; ios?: FeatureWords;
}
export interface FeatureGroup { id: string; name: string; line: string; icon: string; features: string[] }

const file = data as { alwaysOn: string[]; shownFeatures: ShownFeature[]; featureGroups: Omit<FeatureGroup, 'icon'>[] };
export const SHOWN: ShownFeature[] = file.shownFeatures;
// ALWAYS_ON: the parts no page offers (the downloads watcher): their switch keeps its value and its API.
export const ALWAYS_ON: string[] = file.alwaysOn;

// The dashboard's own icons (lib/icons.ts): the phones draw their own.
const GROUP_ICON: Record<string, string> = { everyday: 'sparkles', phone: 'phone', screens: 'monitor', desk: 'app_window', notes: 'note', voice: 'mic', dev: 'terminal', home: 'home' };
const SHOWN_ICON: Record<string, string> = { media: 'music', screen: 'monitor', automation: 'list_checks' };

// Dashboard order. Everyday is on from the start and "Always useful" in setup.
export const FEATURE_GROUPS: FeatureGroup[] = file.featureGroups.map((g) => ({ ...g, icon: GROUP_ICON[g.id] || 'other' }));
export const EVERYDAY = 'everyday';

// shownOf: the shown feature a part (or a shown feature's own id) belongs to; an unknown id is its own.
export const shownOf = (id: string) => (SHOWN.find((s) => s.id === id) || SHOWN.find((s) => s.parts.includes(id)))?.id || id;
// partsOf: a shown feature's parts (every device's); a part or an unknown id is its only part.
export const partsOf = (id: string) => SHOWN.find((s) => s.id === id)?.parts || [id];

// WHOLE: the features of several parts that are one thing to people: their page has the one switch at its top and no
// switch per part. A part left off by itself (a phone or an older Orbit can) is named there with a way to turn it on.
export const WHOLE = new Set(['automation', 'clipboard', 'files', 'find', 'media', 'notifications', 'screen', 'voice']);
// missingOf: the main parts of a feature that is on which are off by themselves.
export const missingOf = (f: ShownHere, off: Set<string>) => (isOn(f, off) ? f.main.filter((x) => off.has(x)) : []);

export interface ShownHere { id: string; name: string; line: string; icon: string; parts: string[]; main: string[] }
export type GroupFeature = ShownHere;
export interface GroupHere extends Omit<FeatureGroup, 'features'> { features: ShownHere[] }

// shownHere: the shown features this computer has (any of its parts here), in the table's order, in this computer's
// words. A shown feature of one part with no words of its own uses its part's. main: what its switch turns on here.
export function shownHere(os: string): ShownHere[] {
  const p: Platform = platformOf(os);
  const here = new Map(featuresHere(os).map((f) => [f.id, f]));
  return SHOWN.flatMap((s) => {
    const parts = s.parts.filter((x) => here.has(x));
    if (!parts.length) return [];
    const own = here.get(s.parts[0]);
    const name = s[p]?.name || s.name || own?.name || here.get(parts[0])!.name;
    const line = s[p]?.line || s.line || own?.line || here.get(parts[0])!.line;
    const main = s.main.filter((x) => here.has(x));
    return [{ id: s.id, name, line, icon: SHOWN_ICON[s.id] || FEATURE_ICON[s.id] || FEATURE_ICON[parts[0]] || 'other', parts,
      main: main.length ? main : parts.filter((x) => !FEATURE_UI[x]?.setup) }];
  });
}
export const shownById = (os: string, id: string) => shownHere(os).find((s) => s.id === id);

// partWords: a part's name and line on its feature's page (its own words in the shared list). A part named like its
// feature gets a name of what it does, so the page doesn't say the same thing twice.
const PART_NAME: Record<string, string> = { find: 'Ring a lost device' };
export function partWords(id: string, os: string): { name: string; line: string } {
  const f = featuresHere(os).find((x) => x.id === id);
  return { name: PART_NAME[id] || f?.name || id, line: f?.line || '' };
}

// isOn: a shown feature is on while any of its parts here is on.
export const isOn = (f: ShownHere, off: Set<string>) => f.parts.some((x) => !off.has(x));
// setsUp: its switch can't turn anything on at once, so turning it on opens its page (each part sets itself up there).
export const setsUp = (f: ShownHere) => !f.main.length;

// shownChanges: the part switches a shown feature's switch makes: on, its main parts that are off; off, every part
// that is on (so one Undo, the same list the other way, restores exactly what was on).
export function shownChanges(f: ShownHere, off: Set<string>, on: boolean): { id: string; on: boolean }[] {
  return (on ? f.main.filter((x) => off.has(x)) : f.parts.filter((x) => !off.has(x))).map((id) => ({ id, on }));
}

// What turning a part on involves, in plain words (shown on its feature's card in "Add a feature"). on: only on these
// computers. A part that sets up first (FEATURE_UI.setup) also says so (setupNote).
export interface FeatureNote { text: string; on?: Platform[] }
export const NOTES: Record<string, FeatureNote[]> = {
  calls: [{ text: 'Needs a permission on your phone' }], // docs/ONBOARDING.md: asked on the phone when Calls & SMS is turned on
  notifications: [{ text: 'Needs a permission on your phone' }], // notification access, asked on the phone
  calendar: [{ text: 'Needs a permission on your phone' }], // the phone's calendar switch asks for it
  screenshots: [{ text: 'Needs a permission on your phone' }], // the phone's screenshot switch asks for it
  'phone-screen': [{ text: 'Phone screens need an Android phone' }], // docs/FEATURES.md: the Orbit app or Wireless debugging on Android
  sharemouse: [{ text: 'Asks for Accessibility and Input Monitoring', on: ['mac'] }], // ShareMouse.svelte "needs"
  voice: [{ text: 'Downloads a speech model once' }, { text: 'Uses about 300 MB of memory while on' }], // lib/voice.ts COST
  claude: [{ text: 'Needs Claude Code on this computer' }, { text: 'Questions go to your own Claude account' }], // docs/FEATURES.md, FirstPerms
};
export const setupNote = 'Sets itself up when you turn it on';

// notesOf: a part's notes on this computer (os: host.os), the setup note last.
export function notesOf(id: string, os: string): string[] {
  const p = platformOf(os);
  const own = (NOTES[id] || []).filter((n) => !n.on || n.on.includes(p)).map((n) => n.text);
  return FEATURE_UI[id]?.setup ? [...own, setupNote] : own;
}
// shownNotes: a shown feature's card notes: those of the parts its switch turns on (all of them for one that sets up
// first), each once.
export function shownNotes(f: ShownHere, os: string): string[] {
  return [...new Set((setsUp(f) ? f.parts : f.main).flatMap((x) => notesOf(x, os)))];
}

// groupOf: the group a shown feature (or a part, by its shown feature) is in ('' none).
export const groupOf = (id: string) => FEATURE_GROUPS.find((g) => g.features.includes(shownOf(id)))?.id || '';

// groupsHere: the groups with the shown features this computer has, in the group's order; none empty.
export function groupsHere(os: string): GroupHere[] {
  const here = new Map(shownHere(os).map((f) => [f.id, f]));
  return FEATURE_GROUPS.map((g) => ({ ...g, features: g.features.filter((id) => here.has(id)).map((id) => here.get(id)!) }))
    .filter((g) => g.features.length > 0);
}

// The Features page (FeaturesSettings.svelte): "Turned on" lists the shown features that are on, "Add a feature" the
// ones that are off, each by group; a group appears in each list it has features in.
export function featuresPage(os: string, off: Set<string>): { on: GroupHere[]; add: GroupHere[] } {
  const pick = (want: boolean) => groupsHere(os).map((g) => ({ ...g, features: g.features.filter((f) => isOn(f, off) === want) }))
    .filter((g) => g.features.length > 0);
  return { on: pick(true), add: pick(false) };
}

// turnAll: what a group's "Turn all on" / "Turn all off" changes: the shown features that aren't that way yet (on:
// those that can switch on at once, the ones that set up first start from their own card), and the part switches
// that makes. features: the shown features that change, for focus and the count.
export function turnAll(g: GroupHere, off: Set<string>, on: boolean): { features: string[]; changes: { id: string; on: boolean }[] } {
  const fs = g.features.filter((f) => isOn(f, off) !== on && !(on && setsUp(f)));
  return { features: fs.map((f) => f.id), changes: fs.flatMap((f) => shownChanges(f, off, on)) };
}

// NO_PAGE: the shown features that are only a switch on this dashboard: their row in Features has no arrow, the
// sidebar doesn't list them, and a link to their page opens their row in Features.
export const NO_PAGE = new Set(['clipboard', 'find', 'media', 'calls', 'notifications']);
export const hasPage = (id: string) => !NO_PAGE.has(shownOf(id));

// ---- the sidebar (Settings.svelte): the shown features that are on and have a page, under their groups ----
export interface SideGroup { id: string; name: string; features: { id: string; name: string; icon: string }[] }
export function sidebar(os: string, off: Set<string>): SideGroup[] {
  return featuresPage(os, off).on.map((g) => ({ id: g.id, name: g.name, features: g.features.filter((f) => hasPage(f.id)).map((f) => ({ id: f.id, name: f.name, icon: f.icon })) }))
    .filter((g) => g.features.length > 0);
}

// ---- first-run setup: "What do you want to use Orbit for?" ----
// The choice is a set of part ids (what the agent switches). A group card picks or drops all of its shown features; a
// shown feature is chosen while any of its parts is. Picking one takes its main parts (one that sets up first: all
// its parts, which wait for their setup, setupChanges later).
export interface QuickPick { id: string; label: string; groups: string[]; features?: string[]; every?: boolean }
export const QUICK_PICKS: QuickPick[] = [
  { id: 'basics', label: 'Just the basics', groups: [EVERYDAY] },
  { id: 'all', label: 'Everything', groups: FEATURE_GROUPS.map((g) => g.id), every: true },
  { id: 'dev', label: 'I’m a developer', groups: [EVERYDAY, 'dev'], features: ['quick-search', 'clipboard'] },
];

const idsHere = (os: string) => shownHere(os).flatMap((f) => f.parts);
const pickParts = (f: ShownHere) => (setsUp(f) ? f.parts : f.main);

// pickOf: the parts a quick pick chooses on this computer. "Everything" is every part, as before the features were
// grouped.
export function pickOf(p: QuickPick, os: string): Set<string> {
  if (p.every) return new Set(idsHere(os));
  const fs = shownHere(os).filter((f) => p.features?.includes(f.id) || FEATURE_GROUPS.some((g) => p.groups.includes(g.id) && g.features.includes(f.id)));
  return new Set(fs.flatMap(pickParts));
}

// startChoice: what setup shows chosen when it opens. The first run: Everyday. Run again (About → Run setup again):
// exactly the parts on now, so their groups show chosen and nothing changes unless the person changes it.
export function startChoice(os: string, off: Set<string>, firstRun: boolean): Set<string> {
  return firstRun ? pickOf(QUICK_PICKS[0], os) : new Set(idsHere(os).filter((id) => !off.has(id)));
}

const chosen = (f: ShownHere, choice: Set<string>) => f.parts.some((x) => choice.has(x));
// chosenOf: the shown features of a group a choice has.
export const chosenOf = (g: GroupHere, choice: Set<string>) => g.features.filter((f) => chosen(f, choice));

// groupState: a group card's state in a choice: 'all', 'some' or 'none' of its shown features here.
export function groupState(g: GroupHere, choice: Set<string>): 'all' | 'some' | 'none' {
  const n = chosenOf(g, choice).length;
  return n === 0 ? 'none' : n === g.features.length ? 'all' : 'some';
}

// toggleGroup: a card clicked: a group with any feature chosen drops all of their parts, one with none takes them.
export function toggleGroup(g: GroupHere, choice: Set<string>): Set<string> {
  const next = new Set(choice);
  const drop = groupState(g, choice) !== 'none';
  for (const f of g.features) {
    if (drop) for (const x of f.parts) next.delete(x);
    else for (const x of pickParts(f)) next.add(x);
  }
  return next;
}

export const sameSet = (a: Set<string>, b: Set<string>) => a.size === b.size && [...a].every((x) => b.has(x));

// setupChanges: the switch calls (PUT /api/features, the Features page's) that apply a choice. The first run makes
// this computer match the choice: chosen on, the rest off. Run again, only the parts whose choice the person changed
// from start move, so nothing goes off unasked. A part that sets up first isn't turned on here: it's in later (it
// starts its setup from Settings → Features); turning one off is fine.
export function setupChanges(os: string, off: Set<string>, start: Set<string>, choice: Set<string>, firstRun: boolean):
  { changes: { id: string; on: boolean }[]; later: string[] } {
  const changes: { id: string; on: boolean }[] = [], later: string[] = [];
  for (const id of idsHere(os)) {
    const want = choice.has(id);
    if (!firstRun && start.has(id) === want) continue;
    if (!off.has(id) === want) continue;
    if (want && FEATURE_UI[id]?.setup) { later.push(id); continue; }
    changes.push({ id, on: want });
  }
  return { changes, later };
}

// ---- setup page 1: only the rows the chosen parts need ----
// The setup checks (GET /api/setup, "os.<id>" for an OS permission) and the OS permissions (GET /api/os/perms), by
// the parts that need them. '' is Orbit itself (pairing, Lock, a device's actions, the remote mic): a row Orbit
// itself needs always shows, and so does one that isn't listed. Today every row has a use outside any one feature
// (docs/MAC.md: Accessibility locks the Mac, Screen Recording plays its sound on the phone, the microphone is a
// remote mic, Notifications carry security prompts), so they all show; the parts named are kept so a row split
// by the agent (one row per use) only needs its '' dropped.
export const ROW_FEATURES: Record<string, string[]> = {
  firewall: [''], autostart: [''], lan: [''],
  accessibility: ['', 'remote', 'screen', 'sharemouse'],
  screen: ['', 'screen', 'pc-shots', 'meetings'],
  notifications: ['', 'calls', 'notifications', 'alerts', 'find'],
  automation: [''], bluetooth: [''], localnet: [''], fulldisk: ['sync'],
  mic: ['', 'voice', 'dictation', 'meetings', 'claude'],
};

// rowNeeded: whether setup shows a row (a check's id, "os." stripped, or an OS permission's id) for the chosen parts.
export function rowNeeded(id: string, choice: Set<string>, table: Record<string, string[]> = ROW_FEATURES): boolean {
  const owners = table[id.startsWith('os.') ? id.slice(3) : id];
  return !owners || owners.includes('') || owners.some((f) => choice.has(f));
}
