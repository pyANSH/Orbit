// SPDX-License-Identifier: GPL-3.0-or-later
// the Automations widget: which smart triggers (PROTOCOL 26) just ran here, whether you are away, what runs next.
// Pure: covered by test/routines.test.ts.
import { clock, rel } from './devices';
import { trigIcon, type Rule, type RuleRun } from './rules';

export const RECENT_HOURS = 24; // runs older than this aren't on the card
export const RECENT_MAX = 5;
export const SOON_MAX = 3;
export const NONE_RAN = 'No routine ran today';

export interface RoutineRow {
  key: string;
  rule: string; // the rule to open in Smart triggers, '' when it was deleted since
  name: string;
  what: string; // what set it off: "Pixel 8 left home"
  when: string; // "12 min ago"
  failed: string; // '' when every step worked, else what went wrong
  icon: string;
}

// The server's trigger words are plain text ("It's 23:30"): curly apostrophes, as the dashboard writes them.
const curly = (s: unknown) => String(s ?? '').replace(/'/g, '’');

/** recentRuns: the last runs of GET /api/rules/log (newest first) from the past RECENT_HOURS, at most max. */
export function recentRuns(runs: RuleRun[] | null | undefined, rules: Rule[] | null | undefined, now: number, max = RECENT_MAX): RoutineRow[] {
  const byId = new Map((rules || []).map((r) => [r.id, r]));
  const out: RoutineRow[] = [];
  for (const [i, r] of (Array.isArray(runs) ? runs : []).entries()) {
    const t = Date.parse(r?.time);
    if (!Number.isFinite(t) || now - t > RECENT_HOURS * 3600e3 || t - now > 60e3) continue; // a minute of clock skew is fine
    const rule = byId.get(r.ruleId);
    out.push({
      key: `${r.time}|${r.ruleId}|${i}`,
      rule: rule ? rule.id : '',
      name: curly(r.name || rule?.name || 'A routine'),
      what: curly(r.trigger),
      when: rel(r.time, Math.max(now, t)),
      failed: r.ok ? '' : curly(r.message) || 'It didn’t finish',
      icon: rule ? trigIcon(rule.trigger.type) : 'sparkles',
    });
    if (out.length >= max) break;
  }
  return out;
}

/** awayLine: "Away since 18:04" from the log's awaySince (every phone that reported is away), '' when not away. */
export function awayLine(since: unknown, now: number): string {
  const t = Date.parse(String(since ?? ''));
  if (!since || !Number.isFinite(t) || t - now > 60e3) return '';
  return `Away since ${clock(since, Math.max(now, t))}`;
}

/** showCard: the card is there while the feature is on and there is a rule, or something ran today. */
export const showCard = (featureOn: boolean, rules: Rule[] | null | undefined, recent: number) =>
  featureOn && Array.isArray(rules) && (rules.some((r) => r.enabled) || (rules.length > 0 && recent > 0));
