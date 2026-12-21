// SPDX-License-Identifier: GPL-3.0-or-later
// First-run setup (docs/ONBOARDING.md): the two pages' checks, fixes and connection test (§2), plus the pure
// helpers the pages use. Every platform; Linux and --demo have no OS permissions to ask for.
import { api, enc, post, type ApiError } from './api';

export type CheckState = 'ok' | 'warn' | 'bad' | 'unknown';
export type CheckGroup = 'tailscale' | 'network' | 'permissions' | 'phone';
export interface Fix { id: string; label: string }
export interface Check {
  id: string; group: CheckGroup; title: string; detail: string; state: CheckState; optional?: boolean; fix?: Fix;
  no?: Fix; network?: string; wired?: boolean; // the home network question: "Not here", the network, a cable
}
export interface SetupInfo { platform: string; checks: Check[]; away?: boolean | null; ready?: boolean }
export interface FixResult { ok: boolean; checks?: Check[]; error?: string }
export interface TestResult {
  id?: string; name: string; ip: string; kind: 'pc' | 'phone'; paired: boolean; ok: boolean;
  ms?: number; via?: 'direct' | 'relay' | 'lan'; error?: string;
}

// ---- pages (5.1: two pages replace the seven slides) ----
// "What do you want to use Orbit for?" (the feature groups to pick, lib/featuregroups.ts, then this PC: the home
// network question, the missing permissions and what failed that the picked features need, "Away from home" folded),
// then "Add your phone" (the QR, the check that runs by itself, Open Orbit).
export const PAGES = ['pc', 'phone'] as const;
export type Page = (typeof PAGES)[number];
export const PAGE_TITLE: Record<Page, string> = { pc: 'What do you want to use Orbithread for?', phone: 'Add your phone' };

const STATES: CheckState[] = ['ok', 'warn', 'bad', 'unknown'];
const GROUPS: CheckGroup[] = ['tailscale', 'network', 'permissions', 'phone'];
// the order rows show in; unknown ids keep the agent's order after these
const ORDER = ['lan', 'firewall', 'listen.tailscale', 'tailscale.installed', 'tailscale.running', 'tailscale.login', 'tailscale.address'];
const rank = (id: string) => {
  const i = ORDER.indexOf(id);
  if (i >= 0) return i;
  if (id.startsWith('os.')) return 100;
  if (id === 'autostart') return 200;
  return 150;
};
const sorted = (rows: Check[]) => rows.map((c, i) => ({ c, i })).sort((a, b) => rank(a.c.id) - rank(b.c.id) || a.i - b.i).map((x) => x.c);

const str = (v: unknown) => (typeof v === 'string' ? v : '');
const fixOf = (f: unknown): Fix | undefined =>
  f && typeof f === 'object' && str((f as Fix).id) ? { id: str((f as Fix).id), label: str((f as Fix).label) || 'Fix' } : undefined;

// normChecks: the agent's checks, junk dropped, fields defaulted (an unknown state reads as "unknown").
export function normChecks(raw: unknown): Check[] {
  if (!Array.isArray(raw)) return [];
  const out: Check[] = [];
  const seen = new Set<string>();
  for (const c of raw) {
    if (!c || typeof c !== 'object') continue;
    const id = str(c.id), group = str(c.group) as CheckGroup;
    if (!id || seen.has(id) || !GROUPS.includes(group)) continue;
    seen.add(id);
    const state = STATES.includes(c.state) ? (c.state as CheckState) : 'unknown';
    const fix = fixOf(c.fix), no = fixOf(c.no);
    out.push({
      id, group, title: str(c.title) || id, detail: str(c.detail), state, ...(c.optional ? { optional: true } : {}), ...(fix ? { fix } : {}),
      ...(no ? { no } : {}), ...(str(c.network) ? { network: str(c.network) } : {}), ...(c.wired === true ? { wired: true } : {}),
    });
  }
  return out;
}

// mergeChecks: a fix's answer replaces the rows it names; rows it leaves out stay.
export function mergeChecks(cur: Check[] | null, fresh: Check[]): Check[] {
  if (!cur) return fresh;
  const by = new Map(fresh.map((c) => [c.id, c]));
  const out = cur.map((c) => by.get(c.id) || c);
  for (const c of fresh) if (!cur.some((x) => x.id === c.id)) out.push(c);
  return out;
}

// desktopSetup: the platforms with OS permissions to ask for (Linux and the demo skip that part).
export const desktopSetup = (platform: unknown) => platform === 'windows' || platform === 'darwin';

// needsWork: a row that isn't done yet (and keeps the 3 s re-check running).
export const needsWork = (c: Check) => !c.optional && c.state !== 'ok';

// homeQuestion: the "Is this your home network?" row, while it asks (a "Yes" and a "Not here").
export const homeQuestion = (checks: Check[] | null): Check | null =>
  checks?.find((c) => c.id === 'lan' && c.fix && c.no) || null;

// homeLine: the quiet line under the question once it is settled: "Home network: Home" (ok) or null.
export function homeLine(checks: Check[] | null): Check | null {
  const c = checks?.find((x) => x.id === 'lan');
  return c && c.state === 'ok' ? c : null;
}

// pageOneRows: what page 1 lists besides the question and the permissions: only what failed and has a fix (the
// firewall, start with the computer, the home network's "Allow" / "Try again"), never Tailscale, never a tick; need:
// whether the features picked need the row (lib/featuregroups.ts rowNeeded; all of them without it).
export function pageOneRows(checks: Check[] | null, need: (id: string) => boolean = () => true): Check[] {
  if (!checks) return [];
  return sorted(checks.filter((c) => (c.group === 'network' || c.group === 'permissions') && !c.id.startsWith('os.') &&
    c.id !== 'listen.tailscale' && c.state !== 'ok' && !!c.fix && !c.no && !c.optional && need(c.id)));
}

// awayRows: the Tailscale rows "Away from home (optional)" opens, in order; the ones with something to do first.
export function awayRows(checks: Check[] | null): Check[] {
  return sorted((checks || []).filter((c) => c.group === 'tailscale' || c.id === 'listen.tailscale'));
}

// pageOnePoll: page 1 re-checks every 3 s while something on it still waits (or nothing is loaded yet).
export const pageOnePoll = (checks: Check[] | null, need?: (id: string) => boolean) => !checks || !!homeQuestion(checks) || pageOneRows(checks, need).length > 0;

// allSet: every required row ok, the phone aside (the agent's "ready"; computed when an older agent leaves it out).
export const allSet = (checks: Check[] | null) => !!checks && !checks.some((c) => c.id !== 'phone.paired' && needsWork(c));

// testFailures: the automatic check after pairing speaks only about what failed.
export const testFailures = (results: TestResult[] | null) => (results || []).filter((r) => !r.ok);

// testRow: one connection-test result as a row: "Pixel 9" · "direct · 12 ms" / "via relay · 84 ms" / "not reachable".
export function testRow(r: TestResult): { title: string; detail: string; state: CheckState } {
  const title = r.name || r.ip || 'Device';
  if (!r.ok) return { title, detail: r.error ? `not reachable · ${r.error}` : 'not reachable', state: 'bad' };
  const via = r.via === 'relay' ? 'via relay' : r.via === 'lan' ? 'home network' : r.via === 'direct' ? 'direct' : '';
  const ms = typeof r.ms === 'number' && Number.isFinite(r.ms) ? `${Math.round(r.ms)} ms` : '';
  return { title, detail: [via, ms].filter(Boolean).join(' · ') || 'reachable', state: r.via === 'relay' ? 'warn' : 'ok' };
}

export function normResults(raw: unknown): TestResult[] {
  if (!Array.isArray(raw)) return [];
  return raw.filter((r) => r && typeof r === 'object' && (str(r.name) || str(r.ip))).map((r) => ({
    ...(str(r.id) ? { id: str(r.id) } : {}), name: str(r.name), ip: str(r.ip), kind: r.kind === 'pc' ? 'pc' : 'phone',
    paired: !!r.paired, ok: !!r.ok, ...(typeof r.ms === 'number' ? { ms: r.ms } : {}),
    ...(r.via === 'direct' || r.via === 'relay' || r.via === 'lan' ? { via: r.via } : {}), ...(str(r.error) ? { error: str(r.error) } : {}),
  }));
}

// newPhone: a phone in the paired list that wasn't there before (null: none).
export function newPhone<T extends { id: string; kind?: string }>(before: Iterable<string>, list: T[] | null | undefined): T | null {
  const b = new Set(before);
  return (list || []).find((p) => !b.has(p.id) && (p.kind === 'phone' || p.kind === 'tablet')) || null;
}

// ---- API (§2) ----

// getSetup: null when the agent has no setup API (404: an older agent), so the old welcome shows.
export async function getSetup(signal?: AbortSignal): Promise<SetupInfo | null> {
  try {
    const r = await api('/api/setup', { timeout: 8000, signal });
    return { platform: str(r.platform), checks: normChecks(r.checks), away: typeof r.away === 'boolean' ? r.away : null, ready: r.ready === true };
  } catch (e) {
    if ((e as ApiError).status === 404) return null;
    throw e;
  }
}

export async function runFix(fix: string): Promise<FixResult> {
  try {
    const r = await post(`/api/setup/fix/${enc(fix)}`, {}, { timeout: 30000 }); // a UAC prompt can take a while
    if (r.ok === false) return { ok: false, error: str(r.error) || 'That didn’t work' };
    return { ok: true, checks: normChecks(r.checks) };
  } catch (e) {
    return { ok: false, error: (e as Error).message };
  }
}

export async function runTest(): Promise<TestResult[]> {
  const r = await post('/api/setup/test', {}, { timeout: 12000 });
  return normResults(r.results);
}
