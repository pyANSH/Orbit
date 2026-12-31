// SPDX-License-Identifier: GPL-3.0-or-later
// Features (Settings → Features, PROTOCOL 48.5): one switch per thing Orbit can do. The list is shared with the phones
// (shared/features.json: ids, names, lines, the devices that have each); the agent keeps each switch (GET|PUT
// /api/features, server/features.go: a feature that had a master switch reads and writes that setting) and says
// which are off in the config event ("offFeatures"). This file is the dashboard's half of the table: what each
// feature hides here, and where turning it on starts when it needs a setup first. Its Settings rows are named in the
// settings index (lib/settings.ts SettingsItem.feat), so the page and search hide them in one place
// (lib/pagerows.ts), and the same field puts them on the feature's own page (Settings → Features → the feature,
// lib/settings.ts homeOf). Pure, so tests can run it; the live state is in features.svelte.ts.
import data from './shared/features.json';

export type Platform = 'win' | 'mac' | 'linux' | 'android' | 'ios';
export interface FeatureWords { name?: string; line?: string }
export interface Feature { id: string; name: string; line: string; on: Platform[]; win?: FeatureWords; mac?: FeatureWords; linux?: FeatureWords; android?: FeatureWords; ios?: FeatureWords }

export const FEATURES: Feature[] = (data as { features: Feature[] }).features;

// platformOf: this computer in the list's terms.
export const platformOf = (os: string): Platform => (os === 'darwin' ? 'mac' : os === 'linux' ? 'linux' : 'win');

// RETIRED: switches the agent and the shared list still have that this dashboard no longer offers: no Features row,
// page or setup pick here. Their switch keeps its value and its API. None now (the music screen was removed in 5.1.8).
export const RETIRED = new Set<string>();

// featuresHere: the features this computer has, in the list's order, in its own words.
export function featuresHere(os: string): { id: string; name: string; line: string }[] {
  const p = platformOf(os);
  return FEATURES.filter((f) => f.on.includes(p) && !RETIRED.has(f.id)).map((f) => ({ id: f.id, name: f[p]?.name || f.name, line: f[p]?.line || f.line }));
}

// featureIds: the ids of the features this computer has (the feature pages Settings has here).
export const featureIds = (os: string) => new Set(featuresHere(os).map((f) => f.id));

// Each feature's icon (lib/icons.ts), on its row in Settings → Features and on its page.
export const FEATURE_ICON: Record<string, string> = {
  calls: 'call', notifications: 'bell', remote: 'pointer', screen: 'monitor', 'phone-screen': 'phone', clipboard: 'clipboard',
  'clip-history': 'list', screenshots: 'image', 'pc-shots': 'camera', files: 'folder', find: 'radar', island: 'app_window',
  alerts: 'battery', sync: 'swap', automation: 'list_checks', calendar: 'calendar', notes: 'note',
  voice: 'mic', dictation: 'type', meetings: 'users', claude: 'message', agents: 'sparkles', 'quick-search': 'search',
  downloads: 'download', sharemouse: 'mouse', coding: 'leaf', home: 'home', commands: 'terminal',
};

// What a feature hides on this dashboard besides its Settings rows (those name their feature in the settings index):
//   home: the board’s cards (Transfers, the call cards, left behind);
//   setup: the Settings row that sets it up: turning it on opens that row instead of only flipping the switch, since
//          the feature asks for something first (a download, a microphone, Claude Code, a device to send to);
//   master: the anchor of the Settings row whose switch is the feature's own switch (the setting the agent's feature
//           switch reads and writes, server/features.go get/set). On the feature's page that row's switch isn't drawn
//           again: the page's top switch takes its anchor and its behaviour (features.svelte.ts master), and the
//           row's other lines show under it.
// Quick search commands go by palFeature, Home shortcuts by shortcutFeature (the agent's island uses the same, server/
// home_shortcuts.go).
export interface FeatureUI { home?: string[]; setup?: string; master?: string }

export const FEATURE_UI: Record<string, FeatureUI> = {
  calls: { home: ['calls'] }, // only a switch in Features (NO_PAGE)
  notifications: {}, // only a switch in Features (NO_PAGE)
  remote: {}, // with the other ways to see and control, one switch at the top of its page (Screens and control)
  screen: {},
  'phone-screen': {},
  sharemouse: {}, // its page is ShareMouse.svelte; off until turned on (the agent's default)
  clipboard: {},
  'clip-history': {},
  screenshots: {},
  'pc-shots': {},
  files: { home: ['transfers'] },
  find: {},
  island: { master: 'i-media' },
  alerts: { home: ['leftbehind'] },
  sync: {},
  automation: {},
  calendar: {},
  notes: {},
  voice: { setup: 'voice', master: 'voice' },
  dictation: { setup: 'voice-dictate', master: 'voice-dictate' },
  meetings: {},
  claude: { setup: 'voice-claude', master: 'voice-claude' },
  agents: {},
  'quick-search': { master: 'quick' },
  downloads: {}, // always on: no row and no feature of its own (shared/features.json "alwaysOn")
  coding: {}, // its switch has no row: the page's switch is all of it (off until turned on, the agent's default)
  home: {}, // Home (smart devices and cameras): its switch has no row either; the page's switch is all of it (off by default)
  // Commands (PROTOCOL 57, CommandsSettings.svelte): off by default; turning it on opens its page, which says what it
  // means the first time. Its switch is the agent's own (PUT /api/savedcommands/on), which keeps that rule.
  commands: { setup: 'cmd-on', master: 'cmd-on' },
};

// shortcutFeature: the feature a Home shortcut belongs to ('' none): a shortcut of a feature that is off isn't shown.
export function shortcutFeature(id: string): string {
  const [kind, , arg] = id.split(':');
  switch (kind) {
    case 'find': return 'find';
    case 'gaming': return 'agents';
    case 'coding': return 'coding';
    case 'screen': return 'screen';
    case 'mirror': case 'phoneapp': return 'phone-screen';
    case 'act': return arg === 'ring' || arg === 'find' ? 'find' : '';
  }
  return '';
}

// palFeature: the feature a Quick search row belongs to ('' none), by its id (lib/palette.ts palItems): device
// actions, phone apps, calls and the latest screenshot. The settings rows the
// palette offers name their feature themselves (palette.svelte.ts).
export function palFeature(id: string): string {
  const [k, , act] = id.split('|');
  switch (k) {
    case 'a': return act === 'ring' || act === 'ring_stop' ? 'find' : act === 'mirror' ? 'phone-screen' : act === 'screen' ? 'screen' : '';
    case 'p': return 'phone-screen';
    case 'n': case 'c': return 'calls';
  }
  return id === 'x|latest-shot' ? 'screenshots' : '';
}

// partsOff: the agent's switches that are off on this computer, from the config event's "offFeatures" (an older Orbit:
// none). offOf: what is off to people: the same, and the media half of the agent's "sync" switch while only Do Not
// Disturb uses it (config.sync.media off; lib/features.svelte.ts putSync).
export function offOf(cfg: { offFeatures?: unknown; sync?: unknown } | null | undefined): Set<string> {
  const off = partsOff(cfg), s = cfg?.sync;
  if (s && typeof s === 'object' && (s as { media?: unknown }).media === false) off.add('sync');
  return off;
}
export function partsOff(cfg: { offFeatures?: unknown } | null | undefined): Set<string> {
  const v = cfg?.offFeatures;
  return new Set(Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);
}
