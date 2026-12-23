// SPDX-License-Identifier: GPL-3.0-or-later
// Home first (PROTOCOL 20.1, 20.9): the home network is the default way in; Tailscale is "Away from home", an
// option. Pure rules the dashboard shares: whether away is on (THE rule, from GET /api/connections or /api/setup),
// the "Is this your home network?" question, a device that isn't at home, and the "Needs Tailscale" lines.
import type { Device } from './types';

const str = (v: unknown) => (typeof v === 'string' ? v : '');

// awayOn: this PC has Tailscale ("Away from home": on). The agent decides it (hasTailscale) and reports it as
// connections.tailscale.active and setup.away; null = not known yet (say nothing until it is).
export function awayOn(conn: unknown): boolean | null {
  if (!conn || typeof conn !== 'object') return null;
  const c = conn as { tailscale?: { active?: unknown }; away?: unknown };
  if (typeof c.away === 'boolean') return c.away;
  if (c.tailscale && typeof c.tailscale === 'object') return c.tailscale.active === true;
  return null;
}

// The away-only things say this once each, in place (devices not at home, left-behind alerts, agent machines).
export const NEEDS_TS = 'Needs Tailscale';
export const NOT_HOME = 'Not at home';
export const NOT_HOME_WHY = 'Works at home. Add Tailscale to reach it from anywhere';
export const AWAY_HOW = 'Install Tailscale on this computer and on your other devices, and sign in with the same account on each.';

export interface HomeAsk { tag: string; name: string; wired: boolean }

// homeAsk: the question GET /api/connections says to ask now (lan.ask), or null.
export function homeAsk(conn: unknown): HomeAsk | null {
  const l = conn && typeof conn === 'object' ? (conn as { lan?: Record<string, unknown> }).lan : null;
  if (!l || l.ask !== true || !/^[0-9a-f]{12}$/.test(str(l.askTag))) return null;
  const wired = l.wired === true;
  return { tag: str(l.askTag), name: wired ? '' : homeName(str(l.label) || str(l.network)), wired };
}

// homeName: the Wi-Fi name without the gateway part macOS and Linux add ("Home · gw 3c:… · 192.168.1.0/24").
export function homeName(n: string): string {
  const i = n.indexOf(' · gw ');
  if (i > 0) return n.slice(0, i);
  return n.startsWith('gw ') ? '' : n;
}

// askLine: "Is ‘Home’ your home network?" ("Is this network your home network?" for a cable or a nameless one).
export const askLine = (a: { name: string; wired: boolean }) =>
  a.wired || !a.name ? 'Is this network your home network?' : `Is ‘${a.name}’ your home network?`;
// useLine: the quiet card for people updating.
export const useLine = (a: { name: string; wired: boolean }) =>
  a.wired || !a.name ? 'Use this network as your home network?' : `Use ‘${a.name}’ as your home network?`;
export const ASK_WHY = 'Orbithread will work here without Tailscale. Say yes only for your own network.';

// notAtHome: a phone this PC can't reach while away is off: it isn't on the home network, and without Tailscale
// that is the only way to it. PCs keep "Offline" (asleep at home is as likely; Wake still works there).
export function notAtHome(d: Partial<Device> | null | undefined, away: boolean | null): boolean {
  if (away !== false || !d || d.online === true || d.off === true) return false;
  return (d.kind === 'phone' || d.kind === 'tablet' || d.kind === 'watch') && d.source !== 'tailscale' && !(d as { accessory?: unknown }).accessory;
}

// awayTrigger: smart triggers that fire away from home: the phone says it left once it is off the Wi-Fi, which only
// reaches this PC through Tailscale. Shown "Needs Tailscale" without it; the rule itself is kept.
export const awayTrigger = (type: string) => type === 'leave_home';
