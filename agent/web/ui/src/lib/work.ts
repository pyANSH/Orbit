// SPDX-License-Identifier: GPL-3.0-or-later
// Where heavy work runs (PROTOCOL 61): GET/PUT /api/work/local, for a paired Windows PC's page, or Settings → Voice without one
// (workPlace). workOf, choicesOf, deviceLine,
// kindLine and moved are pure, tested in test/work.test.ts.
import { bothWindows } from './access';
import { api } from './api';

export type WorkKindId = 'dictation' | 'meetings' | 'prompts';
export type WorkOffer = {
  models: { id: string; name: string; ms: number }[]; cpu: number; memFree: number; memAll: number;
  battery: { level: number; plugged: boolean } | null; jobs: number; claude: boolean;
};
export type WorkDevice = {
  id: string; name: string; kind: string; os: string; known: boolean; can: string[]; why: string; via: string; relay: boolean; rtt: number; out: boolean; offer: WorkOffer | null;
};
export type WorkKind = { id: WorkKindId; where: string; last: { device: string; name: string; at: string; ms: number; why: string } | null };
// auto: this Orbit can choose by itself; noClaude: null = this Orbit has no such switch
export type Work = { kinds: WorkKind[]; devices: WorkDevice[]; here: WorkOffer | null; auto: boolean; noClaude: boolean | null };
export type WorkPatch = { where?: Partial<Record<WorkKindId, string>>; order?: string[]; out?: string[]; noClaude?: boolean };

export const AUTO = 'auto';
export const KIND_LABEL: Record<WorkKindId, string> = { dictation: 'Dictation', meetings: 'Meetings', prompts: 'Claude’s answers and notes' };

export const KIND_ICON: Record<WorkKindId, string> = { dictation: 'mic', meetings: 'call', prompts: 'message' };

const str = (x: unknown) => (typeof x === 'string' ? x : '');
const num = (x: unknown) => (typeof x === 'number' && isFinite(x) ? x : 0);
const arr = (x: unknown): any[] => (Array.isArray(x) ? x : []);

function offerOf(o: any): WorkOffer | null {
  if (!o || typeof o !== 'object') return null;
  return { models: arr(o.models).map((m) => ({ id: str(m?.id), name: str(m?.name), ms: num(m?.ms) })), cpu: typeof o.cpu === 'number' ? o.cpu : -1,
    memFree: num(o.memFree), memAll: num(o.memAll), battery: o.battery ? { level: num(o.battery.level), plugged: !!o.battery.plugged } : null, jobs: num(o.jobs), claude: !!o.claude };
}

// workOf reads GET /api/work/local (null: an older Orbit).
export function workOf(x: any): Work | null {
  if (!x || typeof x !== 'object' || !Array.isArray(x.kinds)) return null;
  return {
    kinds: x.kinds.filter((k: any) => k?.id in KIND_LABEL).map((k: any) => ({ id: k.id, where: str(k.where),
      last: k.last ? { device: str(k.last.device), name: str(k.last.name), at: str(k.last.at), ms: num(k.last.ms), why: str(k.last.why) } : null })),
    devices: arr(x.devices).filter((d) => str(d?.id)).map((d) => ({ id: d.id, name: str(d.name) || d.id, kind: str(d.kind), os: str(d.os), known: !!d.known, can: arr(d.can).map(str),
      why: str(d.why), via: str(d.via), relay: !!d.relay, rtt: num(d.rtt), out: !!d.out, offer: offerOf(d.offer) })),
    here: offerOf(x.here), auto: !!x.auto, noClaude: typeof x.noClaude === 'boolean' ? x.noClaude : null,
  };
}

// choicesOf are the places kind k can run on: here, Automatic, then each device; one that can't now is there with the
// reason, and can't be picked (the one picked stays listed).
export function choicesOf(w: Work, k: WorkKind, here: string): { id: string; label: string; off: boolean }[] {
  const devs = w.devices.map((d) => ({ id: d.id, label: d.can.includes(k.id) ? d.name : `${d.name} (${d.known ? shortWhy(d.why || (k.id === 'prompts' ? 'no Claude Code' : 'no speech model')) : 'looking…'})`, off: !d.can.includes(k.id) && k.where !== d.id }));
  const gone = k.where && k.where !== AUTO && !w.devices.some((d) => d.id === k.where) ? [{ id: k.where, label: 'A device that isn’t paired any more', off: false }] : [];
  return [{ id: '', label: `On ${here}`, off: false }, ...(w.auto ? [{ id: AUTO, label: 'Automatic', off: false }] : []), ...devs, ...gone];
}

// shortWhy fits a reason into a menu.
export function shortWhy(why: string): string {
  if (/heavy work|allow/i.test(why)) return 'not allowed there';
  if (/speech model/i.test(why)) return 'no speech model';
  if (/Claude/.test(why)) return 'no Claude Code';
  if (/too old/i.test(why)) return 'needs an update';
  if (/off or away|answering/i.test(why)) return 'off or away';
  return why.length > 32 ? 'can’t now' : why || 'can’t now';
}

const gb = (b: number) => `${(b / 2 ** 30).toFixed(b < 10 * 2 ** 30 ? 1 : 0)} GB`;
export const secs = (ms: number) => (ms < 950 ? `${Math.max(0.1, ms / 1000).toFixed(1)} s` : `${(ms / 1000).toFixed(ms < 9500 ? 1 : 0)} s`);

// workPlace is the paired Windows PC whose page holds the choices, when this computer runs Windows too; '' otherwise.
export const workPlace = (w: Work, win: boolean, byId: (id: string) => { os?: string; agent?: boolean; source?: string } | null | undefined): string =>
  w.devices.find((d) => bothWindows(win, byId(d.id), d.os))?.id ?? '';

// whereText is the choice made for kind k, in words.
export const whereText = (w: Work, k: WorkKind, here: string): string =>
  !k.where ? `On ${here}` : k.where === AUTO ? 'Automatic: the best device each time' : `On ${w.devices.find((d) => d.id === k.where)?.name ?? 'a device that isn’t paired any more'}`;

// deviceLine is what a device can do and how busy it is, or why it can't. win: this computer runs Windows.
export function deviceLine(d: WorkDevice, win = false): { text: string; tone: '' | 'err' } {
  if (!d.known) return { text: 'Asking what it can do…', tone: '' };
  if (!d.can.length) {
    const how = shortWhy(d.why) === 'not allowed there' ? win && d.os === 'windows' ? `Not allowed on ${d.name} yet. Ask it on its page here, under Permissions and work.` : 'Not allowed there yet. On it: Settings → Devices, this computer, Do heavy work for this device.' : `${d.why.charAt(0).toUpperCase()}${d.why.slice(1)}.`;
    return { text: how, tone: 'err' };
  }
  const o = d.offer, p: string[] = [];
  const best = o?.models.filter((m) => m.ms > 0).sort((a, b) => a.ms - b.ms)[0];
  if (best) p.push(`reads 10 s of speech in ${secs(best.ms)}`);
  else if (o?.models.length) p.push('speed not measured yet');
  if (o && o.cpu >= 0) p.push(`${Math.round(o.cpu * 100)}% busy`);
  if (o?.memFree) p.push(`${gb(o.memFree)} free`);
  if (o?.battery) p.push(o.battery.plugged ? 'plugged in' : `${o.battery.level}% battery`);
  p.push(`${d.via === 'tailscale' ? 'Tailscale' : 'home network'}${d.rtt ? `, ${d.rtt} ms` : ''}`);
  if (d.relay) p.push('goes through a relay, may be slower');
  const t = p.join(' · ');
  return { text: t.charAt(0).toUpperCase() + t.slice(1), tone: '' };
}

// kindLine says where a kind's last job ran.
export function kindLine(k: WorkKind, here: string): { text: string; tone: '' | 'err' } {
  if (!k.where) return { text: '', tone: '' };
  if (!k.last) return { text: 'Nothing has run yet.', tone: '' };
  const took = k.last.ms ? `, in ${secs(k.last.ms)}` : '';
  if (k.last.device) return { text: `Last one ran on ${k.last.name}${took}.`, tone: '' };
  if (k.last.why) return { text: `Last one ran on ${here}: ${k.last.why}.`, tone: 'err' };
  return { text: `Last one ran on ${here}${took}.`, tone: '' };
}

// moved is the order with id one place up or down.
export function moved(ids: string[], id: string, by: -1 | 1): string[] {
  const i = ids.indexOf(id), j = i + by;
  if (i < 0 || j < 0 || j >= ids.length) return ids;
  const out = [...ids];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

export const getWork = () => api('/api/work/local').then(workOf);
export const putWork = (p: WorkPatch) => api('/api/work/local', { method: 'PUT', body: p, timeout: 10000 }).then(workOf);
