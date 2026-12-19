// SPDX-License-Identifier: GPL-3.0-or-later
// Coding mode's strength presets (Settings → Coding mode, row cm-preset): Light, Balanced and Aggressive each set
// every tuning number at once (idle time, the CPU cap, the watchdog's limits, auto-kill's timing and closes per hour,
// night sleep). Balanced is the agent's defaults (codingmode.Defaults). Numbers that match no preset are "custom".
// Each number stays inside the agent's limits (lib/coding.ts LIMITS). Pure, so tests can run it.
import type { CodingConfig } from './coding';

export type PresetName = 'light' | 'balanced' | 'aggressive';
export type PresetOf = PresetName | 'custom';

type Numbers = {
  idleMinutes: number; cpuMaxPercent: number; cpuPercent: number; gpuPercent: number; sustainedMinutes: number;
  throttleFirstMinutes: number; warningSeconds: number; graceSeconds: number; maxKillsPerHour: number; afterIdleMinutes: number;
};

export const PRESETS: Record<PresetName, Numbers> = {
  light: { idleMinutes: 20, cpuMaxPercent: 85, cpuPercent: 40, gpuPercent: 40, sustainedMinutes: 20,
    throttleFirstMinutes: 10, warningSeconds: 300, graceSeconds: 30, maxKillsPerHour: 1, afterIdleMinutes: 60 },
  balanced: { idleMinutes: 10, cpuMaxPercent: 70, cpuPercent: 25, gpuPercent: 25, sustainedMinutes: 10,
    throttleFirstMinutes: 5, warningSeconds: 120, graceSeconds: 15, maxKillsPerHour: 3, afterIdleMinutes: 30 },
  aggressive: { idleMinutes: 5, cpuMaxPercent: 50, cpuPercent: 15, gpuPercent: 15, sustainedMinutes: 5,
    throttleFirstMinutes: 2, warningSeconds: 60, graceSeconds: 10, maxKillsPerHour: 6, afterIdleMinutes: 15 },
};

// The picker's choices, in order: id, label, what it does.
export const PRESET_LIST: [PresetName, string, string][] = [
  ['light', 'Light', 'Waits longer and steps in less.'],
  ['balanced', 'Balanced', 'How it came.'],
  ['aggressive', 'Aggressive', 'Saves the most: turns on sooner and acts on hogs faster.'],
];

const numbersOf = (c: CodingConfig): Numbers => ({
  idleMinutes: c.schedule.idleMinutes, cpuMaxPercent: c.profile.cpuMaxPercent,
  cpuPercent: c.watchdog.cpuPercent, gpuPercent: c.watchdog.gpuPercent, sustainedMinutes: c.watchdog.sustainedMinutes,
  throttleFirstMinutes: c.watchdog.autoKill.throttleFirstMinutes, warningSeconds: c.watchdog.autoKill.warningSeconds,
  graceSeconds: c.watchdog.autoKill.graceSeconds, maxKillsPerHour: c.watchdog.autoKill.maxKillsPerHour,
  afterIdleMinutes: c.nightSleep.afterIdleMinutes,
});

// presetOf: the preset every tuning number of this config matches, else 'custom'.
export function presetOf(c: CodingConfig | null | undefined): PresetOf {
  if (!c) return 'custom';
  const n = numbersOf(c) as Record<string, number>;
  for (const [name, p] of Object.entries(PRESETS) as [PresetName, Numbers][]) {
    if (Object.entries(p).every(([k, v]) => n[k] === v)) return name;
  }
  return 'custom';
}

// presetPatch: the PUT /api/coding body that sets every number of a preset (nested like the config).
export function presetPatch(name: PresetName) {
  const p = PRESETS[name];
  return {
    schedule: { idleMinutes: p.idleMinutes },
    profile: { cpuMaxPercent: p.cpuMaxPercent },
    watchdog: { cpuPercent: p.cpuPercent, gpuPercent: p.gpuPercent, sustainedMinutes: p.sustainedMinutes,
      autoKill: { throttleFirstMinutes: p.throttleFirstMinutes, warningSeconds: p.warningSeconds, graceSeconds: p.graceSeconds, maxKillsPerHour: p.maxKillsPerHour } },
    nightSleep: { afterIdleMinutes: p.afterIdleMinutes },
  };
}
