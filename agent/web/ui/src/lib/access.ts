// SPDX-License-Identifier: GPL-3.0-or-later
// What two paired Windows PCs may do on each other (PROTOCOL 65), for a PC's page (PcAccess.svelte), and the refusals
// that name a permission. Only when both run Windows: a Mac, Linux or a phone has none of this. Pure but for the two
// requests at the end; tested in test/access.test.ts.
import { api, enc, post } from './api';
import { decisionOf, permRows, permSummary, permText, type Decision, type PermRow } from './perms';

export type AccessState = 'ok' | 'older' | 'unpaired' | 'away';
export interface Access { state: AccessState; name: string; perms: Record<string, Decision>; error: string }

type Dev = { os?: string; agent?: boolean; source?: string } | null | undefined;
// bothWindows: this window's computer and device d (a PC with Orbithread) both run Windows. os: its system when the
// device list doesn't know it.
export const bothWindows = (win: boolean, d: Dev, os = ''): boolean => win && !!d && !!d.agent && d.source !== 'self' && (d.os || os) === 'windows';

// ASK_WAIT is how long a request waits for the other PC's person: its question closes after 30 s.
export const ASK_WAIT = 52000;
// waitFor: a request to d usually takes ms; between two Windows PCs its person may be asked first.
export const showAccess = (win: boolean, d: Dev, os: string | undefined, self: boolean, unpaired: boolean) =>
  !self && !unpaired && bothWindows(win,d,os);
export const waitFor = (win: boolean, d: Dev, ms: number): number => (bothWindows(win, d) ? ASK_WAIT : ms);

// accessOf reads GET /api/devices/{id}/perms (null: not for this pair).
export function accessOf(x: any): Access | null {
  if (!x || typeof x !== 'object' || !['ok', 'older', 'unpaired', 'away'].includes(x.state)) return null;
  const perms: Record<string, Decision> = {};
  for (const [k, v] of Object.entries(x.perms && typeof x.perms === 'object' ? x.perms : {})) { const d = decisionOf(v); if (d) perms[k] = d; }
  return { state: x.state, name: typeof x.name === 'string' ? x.name : '', perms, error: typeof x.error === 'string' ? x.error : '' };
}

// Words for what this computer may do there, where lib/perms.ts speaks from the other side. {name} = that PC, {me} = this one.
const THERE: Record<string, { label?: string; hint?: string }> = {
  notify: { hint: 'Show the notifications of {me} on {name} and sync Do Not Disturb.' },
  files: { hint: 'Send files to {name}, and sync Notes with it.' },
  telephony: { hint: 'Calls and messages between {me} and {name}.' },
  mic: { label: 'Be its camera and microphone', hint: 'Be the webcam of {name}, and the microphone of its calls while its sound plays here.' },
  listen: { label: 'Listen to {name}', hint: 'Play what {name} plays on {me}.' },
  heavy_work: { label: 'Do heavy work for {me}', hint: 'Read dictation and meetings, and run Claude prompts, of {me} on {name}.' },
  agent_jobs: { label: 'Run jobs for AI agents on {me}', hint: 'Start the commands marked for agents on {name}, read what they print and stop them.' },
};

// thereRows: every permission this computer has on PC name, with that PC's decision.
export function thereRows(a: Access, me: string): PermRow[] {
  const fill = (s: string) => s.replaceAll('{name}', a.name).replaceAll('{me}', me);
  return permRows(Object.keys(a.perms), a.perms, { pc: true, here: a.name, win: true }).map((r) => {
    const t = THERE[r.name];
    return t ? { ...r, text: { ...r.text, label: fill(t.label ?? r.text.label), hint: fill(t.hint ?? r.text.hint) } } : r;
  });
}

// canAsk: a permission this computer can ask that PC's person for (saved commands are for phones only).
export const canAsk = (r: PermRow): boolean => r.value !== 'allow' && r.name !== 'run_saved';

// accessLine is one line for the list of what this computer may do there.
export function accessLine(a: Access | null, me: string): string {
  if (!a) return 'Checking…';
  if (a.state === 'ok') return permSummary(thereRows(a, me));
  if (a.state === 'older') return `Update Orbithread on ${a.name} to see this and to ask from here. Until then, change it on ${a.name}: Settings → Permissions, ${me === 'this PC' ? 'this PC’s name' : me}.`;
  if (a.state === 'unpaired') return `Only ${a.name} can use ${me}. Pair them again so it works both ways.`;
  return `${a.error || `${a.name} didn’t answer`}. It decides this, so it has to be on.`;
}

// askedText says what the other PC's person decided.
export const askedText = (d: Decision | '', name: string, perm: string): string => {
  const l = permText(perm, name, true).label;
  return d === 'allow' ? `${name} allows it now: ${l}` : d === 'ask' ? `${name} asks each time now: ${l}` : `${name} doesn’t allow it: ${l}`;
};

export const getAccess = (id: string, signal?: AbortSignal) => api(`/api/devices/${enc(id)}/perms`, { timeout: 9000, signal }).then(accessOf);
export const askAccess = (id: string, perm: string) =>
  post<{ decision?: unknown }>(`/api/devices/${enc(id)}/perms/ask`, { perm }, { timeout: ASK_WAIT }).then((r) => decisionOf(r?.decision));

// ---- refusals ----
// A 403 between two Windows PCs carries the permission and the PC. The last one is kept, so the toast that shows its
// text (whichever code writes it) can offer the way there.
export interface Refusal { text: string; perm: string; id: string; name: string; at: number }
let last: Refusal | null = null;
const FRESH = 60000;

export function refusalOf(data: any, at = Date.now()): Refusal | null {
  if (typeof data?.error !== 'string' || !data.error || typeof data.perm !== 'string' || !data.perm || typeof data.pc?.id !== 'string') return null;
  return { text: data.error, perm: data.perm, id: data.pc.id, name: typeof data.pc.name === 'string' ? data.pc.name : 'the other PC', at };
}
export const noteRefusal = (r: Refusal | null) => { if (r) last = r; };
export const refusalIn = (msg: string, at = Date.now()): Refusal | null => (last && at - last.at < FRESH && msg.includes(last.text) ? last : null);
