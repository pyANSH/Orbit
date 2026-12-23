// SPDX-License-Identifier: GPL-3.0-or-later
// Settings → Permissions: what each paired phone and PC may do on this computer, one row per permission
// (agent/internal/auth/perms.go AllPerms, PROTOCOL 19.5), each allow / ask / deny. Pure logic and wording only;
// the page is PermsSettings.svelte, saving goes through PATCH /api/paired/{id} {"perms": {name: decision}}.

export type Decision = 'allow' | 'ask' | 'deny';
export const DECISIONS: Decision[] = ['allow', 'ask', 'deny'];
export const DECISION_TEXT: Record<Decision, string> = { allow: 'Allow', ask: 'Ask', deny: 'Deny' };

// for: the permission only matters for that kind of device (a phone never relays).
// pc: its words for a PC, where they differ.
export interface PermText { label: string; hint: string; icon: string; for?: 'phone' | 'pc'; pc?: { label: string; hint: string } }

// PERM_TEXT: every permission in plain words, {here} = this computer ("this PC", "this Mac"). In AllPerms order.
export const PERM_TEXT: Record<string, PermText> = {
  power: { label: 'Lock, sleep & shut down', hint: 'Lock, sleep, restart or shut down {here}.', icon: 'power' },
  media: { label: 'Music & volume', hint: 'Play, pause, skip, volume and speakers on {here}.', icon: 'music' },
  ring: { label: 'Ring', hint: 'Play a sound on {here} to find it.', icon: 'bell' },
  wake: { label: 'Wake other devices', hint: 'Wake sleeping PCs on your network through {here}.', icon: 'wake' },
  notify: { label: 'Notifications & Do Not Disturb', hint: 'Show its notifications here and sync Do Not Disturb.', icon: 'bell' },
  clipboard: { label: 'Clipboard', hint: 'Read and set the clipboard of {here}.', icon: 'clipboard' },
  files: { label: 'Files', hint: 'Send files to {here}.', icon: 'upload' },
  telephony: { label: 'Calls & texts', hint: 'Calls and messages between it and {here}.', icon: 'call' },
  location: { label: 'Location', hint: 'Where {here} is, for Find my device.', icon: 'map_pin' },
  scenes: { label: 'Shortcuts', hint: 'Run your shortcuts and smart triggers on {here}.', icon: 'sparkles' },
  relay: { label: 'Relay to your other devices', hint: 'Use {here} to reach the devices it is paired with.', icon: 'swap', for: 'pc' },
  screen_view: { label: 'View the screen', hint: 'See the screen of {here}.', icon: 'monitor' },
  screen_control: { label: 'Control the screen', hint: 'Move the pointer and type on {here}.', icon: 'pointer' },
  commands: { label: 'Shortcut commands & busy apps', hint: 'Start the commands of your shortcuts on {here}, and see or stop apps that use a lot of power.', icon: 'terminal' },
  mic: { label: 'Its microphone or camera, here', hint: 'Use its microphone as the mic of {here}, or its camera as the webcam.', icon: 'mic',
    // a PC: PROTOCOL 29.8, and GET /api/pc/mic (its calls hear this PC's microphone while its sound plays here)
    pc: { label: 'Its camera, here', hint: 'Use its camera as the webcam of {here}. Also lets calls on it use the microphone of {here} while you play its sound here.' } },
  listen: { label: 'Listen to this computer', hint: 'Play what {here} plays on it.', icon: 'headphones', for: 'phone' },
  approve: { label: 'Approve what AI agents ask to run', hint: 'Answer yes or no when an AI agent on {here} asks to run something.', icon: 'sparkles' },
  home: { label: 'Home', hint: 'Switch the smart devices {here} controls, watch its cameras and their clips.', icon: 'home' },
  run_saved: { label: 'Run saved commands', hint: 'Start the commands from Settings → Commands on {here} that are marked for phones, and see their output.', icon: 'terminal', for: 'phone' },
  heavy_work: { label: 'Do heavy work for this device', hint: 'Read its dictation and meetings, and run its Claude prompts, on {here}. Only over your home network or Tailscale. The sound and text are deleted here when each job ends.', icon: 'server', for: 'pc' },
  agent_jobs: { label: 'Run its agents’ jobs here', hint: 'Its coding agents can start the commands you marked for agents in Settings → Commands on {here}, read what they print and stop them. Nothing else. Only over your home network or Tailscale.', icon: 'terminal', for: 'pc' },
  agent_prompt: { label: 'Write to AI agents', hint: 'Send messages to Claude Code sessions on {here}. The agent acts on them with your account, and still asks before it runs what it always asks about.', icon: 'sparkles' },
};

const humanize = (n: string) => n.replace(/_/g, ' ').replace(/^./, (c) => c.toUpperCase());

// permText: the wording of a permission (one this dashboard doesn't know yet gets its name), {here} filled in.
// pc: the device is a PC.
export function permText(name: string, here = 'this PC', pc = false): PermText {
  const { pc: own, ...t } = PERM_TEXT[name] ?? { label: humanize(name), hint: '', icon: 'shield' };
  const w = pc && own ? { ...t, ...own } : t;
  return { ...w, hint: w.hint.replaceAll('{here}', here) };
}

export const decisionOf = (v: unknown): Decision | '' => (DECISIONS as unknown[]).includes(v) ? (v as Decision) : '';

// permNames: the permissions to list — the agent's own list (GET /api/paired "perms", AllPerms order), else the
// device's table, else this dashboard's; known order first, unknown names after, each once.
export function permNames(agent: readonly unknown[] | null | undefined, perms?: Record<string, unknown> | null): string[] {
  const src = (Array.isArray(agent) && agent.length ? agent : Object.keys(perms && typeof perms === 'object' ? perms : {}))
    .filter((x): x is string => typeof x === 'string' && /^[a-z][a-z0-9_]*$/.test(x));
  const list = src.length ? src : Object.keys(PERM_TEXT);
  return [...new Set(list)];
}

export interface PermRow { name: string; value: Decision | ''; text: PermText; other: boolean }

// permRows: one row per permission with its decision ('' = not set: the agent fills in its default); `other` marks
// a permission that only matters for the other kind of device (shown last, dimmed). win: both are Windows PCs, where
// Shared mouse plays the other PC's sound: "listen" matters.
export function permRows(names: string[], perms: Record<string, unknown> | null | undefined, o: { pc: boolean; here?: string; win?: boolean }): PermRow[] {
  const p = perms && typeof perms === 'object' ? perms : {};
  const rows = names.map((name) => {
    const text = permText(name, o.here, o.pc);
    return { name, value: decisionOf(p[name]), text, other: !(o.win && name === 'listen') && !!text.for && text.for !== (o.pc ? 'pc' : 'phone') };
  });
  return [...rows.filter((r) => !r.other), ...rows.filter((r) => r.other)];
}

// permCounts: how many permissions allow / ask / deny ("14 allowed · 3 ask").
export function permCounts(rows: PermRow[]): Record<Decision, number> {
  const c = { allow: 0, ask: 0, deny: 0 };
  for (const r of rows) if (r.value) c[r.value]++;
  return c;
}
export function permSummary(rows: PermRow[]): string {
  const c = permCounts(rows);
  return [c.allow && `${c.allow} allowed`, c.ask && `${c.ask} ask`, c.deny && `${c.deny} denied`].filter(Boolean).join(' · ') || 'Defaults';
}

// OS privacy permissions of this computer (GET /api/os/perms; macOS Accessibility, Screen Recording, Notifications,
// Automation, Bluetooth, Local Network; Windows microphone, notifications). unknown: the OS doesn't let Orbit read it;
// optional: only extras need it.
export interface OSPerm { id: string; label: string; why: string; granted: boolean; unknown?: boolean; optional?: boolean }
export const normOSPerms = (v: unknown): OSPerm[] =>
  (Array.isArray(v) ? v : []).filter((x) => x && typeof x.id === 'string' && typeof x.label === 'string')
    .map((x) => ({ id: x.id, label: x.label, why: String(x.why || ''), granted: x.granted === true, unknown: x.unknown === true, optional: x.optional === true }));
