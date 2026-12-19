// SPDX-License-Identifier: GPL-3.0-or-later
// Advanced settings (Settings → About → "Advanced settings", config "advancedSettings", off by default). Off, the
// dashboard shows the essentials only: the rows named here hide (lib/settings.ts pageMarks hands them to lib/pagerows.ts markRows)
// and search leaves them out; a component hides the parts of a row that have no anchor of their own with adv.on
// (advanced.svelte.ts). Hiding never changes a value: a hidden setting keeps applying as it was set.
// Pure, so tests can run it; the live switch is in advanced.svelte.ts.
import type { SettingsItem } from './settings';

// The rows (index anchors, lib/settings.ts) only Advanced shows, by the rule that put them there (docs/FEATURES.md).
export const ADVANCED = new Set<string>([
  // set once: Appearance's theme and colour apply everywhere; these are per-place overrides
  'i-colour', 'control-theme', 'control-accent',
  // set once: Claude's model, the language and the speech model are Voice's; per-place overrides
  'voice-claude-model', 'voice-fallback-model', 'voice-dictate-clean-model', 'voice-meeting-model',
  'voice-dictate-language', 'voice-dictate-speech', 'voice-meeting-speech',
  // set once: one quiet hours (Do Not Disturb's); AI agents' own quiet hours are an override
  'n-quiet', 'n-quiet-priority',
  // set once: screen off while coding is Coding mode's
  'hm-screenoff',
  // tuning knobs
  'i-hide', 'i-calls', 'i-width',
  'control-night', 'control-density', 'control-sound', 'control-edge',
  'voice-record-keep', 'voice-claude-rate', 'n-checklists',
  'cm-windows', 'cm-idle', 'cm-cpumax', 'cm-limits', 'cm-watts', 'cm-ak-times', 'cm-ak-max', 'cm-sleep',
  // detected or automatic: where Claude Code runs, WSL, the microphone, how this PC reaches a phone
  'voice-claude-where', 'voice-claude-distro', 'voice-claude-wsldir', 'voice-mic', 'phone-control',
  // edge cases and developer rows
  'screen-admin', 'keys', 'log', 'labs-iospush', 'c-full', 'i-share', 'cm-elevate', 'cm-meter',
  'voice-meeting-mcp', 'voice-claude-mcp', 'voice-record-readers',
  // the island's look: its named styles are basic, each choice is advanced
  'i-rest', 'i-player', 'i-shortcuts', 'i-status', 'i-listen', 'i-answers', 'i-place',
]);

// advancedOf: Advanced settings is on in this config (the config event or GET /api/config).
export const advancedOf = (cfg: { advancedSettings?: unknown } | null | undefined) => cfg?.advancedSettings === true;

// isAdvanced: a row only Advanced shows.
export const isAdvanced = (anchor: string | undefined) => !!anchor && ADVANCED.has(anchor);

// basicItems: the settings index search offers: all of it with Advanced on, else without the advanced rows.
export const basicItems = (items: SettingsItem[], on: boolean) => (on ? items : items.filter((i) => !isAdvanced(i.anchor)));

// catAdvanced: every row of a section is advanced, so the section isn't listed while Advanced is off.
export function catAdvanced(cat: string, items: SettingsItem[]): boolean {
  const its = items.filter((i) => i.cat === cat && i.anchor);
  return its.length > 0 && its.every((i) => isAdvanced(i.anchor));
}
