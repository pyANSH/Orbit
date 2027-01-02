// SPDX-License-Identifier: GPL-3.0-or-later
// Where heavy work runs (PROTOCOL 61): GET/PUT /api/work/local, for Settings → Processing device (ProcessingDevice.svelte):
// one device for all of it, and under Advanced each kind's own choice. Everything but getWork and putWork is pure, tested in
// test/work.test.ts.
import { bothWindows } from './access';
import { api } from './api';

export type WorkKindId = 'dictation' | 'meetings' | 'prompts' | 'jobs' | 'phoneMeetings';
export type WorkOffer = {
  models: { id: string; name: string; ms: number }[]; cpu: number; memFree: number; memAll: number;
  battery: { level: number; plugged: boolean } | null; jobs: number; claude: boolean;
};
export type WorkDevice = {
  id: string; name: string; kind: string; os: string; known: boolean; can: string[]; why: string; via: string; relay: boolean; rtt: number; out: boolean; offer: WorkOffer | null;
};
// where: the kind's own choice ('' the same as the Processing device, HERE, AUTO or an id); effective: where it runs ('' this computer, AUTO or an id)
export type WorkKind = { id: WorkKindId; where: string; effective: string; last: { device: string; name: string; at: string; ms: number; why: string } | null };
// device: the Processing device ('' this computer, AUTO or an id); auto: this Orbit can choose by itself; noClaude: null = this Orbit has no such switch
export type Work = { device: string; name: string; kinds: WorkKind[]; devices: WorkDevice[]; here: WorkOffer | null; auto: boolean; noClaude: boolean | null };
export type WorkPatch = { device?: string; where?: Partial<Record<WorkKindId, string>>; order?: string[]; out?: string[]; noClaude?: boolean };

export const AUTO = 'auto';
export const HERE = 'here'; // a kind's own choice of this computer, whatever the Processing device is
export const AUTO_LABEL = 'Auto (fastest reachable)', SAME_LABEL = 'Same as Processing device';
const GONE = 'A device that isn’t paired any more';
export const KIND_LABEL: Record<WorkKindId, string> = { dictation: 'Dictation', meetings: 'Meetings', prompts: 'Claude prompts', jobs: 'Agent jobs', phoneMeetings: 'Phone meeting recordings' };
export const KIND_ICON: Record<WorkKindId, string> = { dictation: 'mic', meetings: 'call', prompts: 'message', jobs: 'terminal', phoneMeetings: 'phone' };
// what a paired computer is, in words
const DEVICE_KIND: Record<string, string> = { pc: 'PC', laptop: 'Laptop', server: 'Server' };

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
  const device = str(x.device);
  const runs = (where: string) => (where === HERE ? '' : where || device);
  return {
    device, name: str(x.name),
    kinds: x.kinds.filter((k: any) => k?.id in KIND_LABEL).map((k: any) => ({ id: k.id, where: str(k.where), effective: typeof k.effective === 'string' ? k.effective : runs(str(k.where)),
      last: k.last ? { device: str(k.last.device), name: str(k.last.name), at: str(k.last.at), ms: num(k.last.ms), why: str(k.last.why) } : null })),
    devices: arr(x.devices).filter((d) => str(d?.id)).map((d) => ({ id: d.id, name: str(d.name) || d.id, kind: str(d.kind), os: str(d.os), known: !!d.known, can: arr(d.can).map(str),
      why: str(d.why), via: str(d.via), relay: !!d.relay, rtt: num(d.rtt), out: !!d.out, offer: offerOf(d.offer) })),
    here: offerOf(x.here), auto: !!x.auto, noClaude: typeof x.noClaude === 'boolean' ? x.noClaude : null,
  };
}

// optionsOf are the choices of Processing device: this computer, Auto, then each paired computer with what it is, how it's
// reached and how busy it is, or why it can't be used now (off: it can't be picked; the one picked always stays listed).
export interface WorkOption { id: string; label: string; line: string; icon: string; tone: '' | 'err'; off: boolean }
export function optionsOf(w: Work, here: string, win = false): WorkOption[] {
  const devs = w.devices.map((d): WorkOption => {
    const l = deviceLine(d, win), no = lacking(w, d, here);
    return { id: d.id, label: d.name, line: `${DEVICE_KIND[d.kind] ?? 'Computer'} · ${d.can.length ? low(l.text) : l.text}${no ? `. ${no}` : ''}`, icon: d.kind === 'laptop' || d.kind === 'server' ? d.kind : 'pc', tone: l.tone,
      off: !d.can.length && w.device !== d.id };
  });
  // "This computer" is also what nobody chose yet, so it leaves agents' jobs as they always were (PROTOCOL 64.3)
  const jobsLeave = w.devices.length > 0 && w.kinds.some((k) => k.id === 'jobs' && !k.where);
  const gone = w.device && w.device !== AUTO && !w.devices.some((d) => d.id === w.device);
  return [
    { id: '', label: 'This computer', line: [w.name, ...offerBits(w.here), jobsLeave ? 'agent jobs still go to your strongest other computer (Advanced keeps them here)' : ''].filter(Boolean).join(' · '), icon: 'monitor', tone: '', off: false },
    ...(w.auto ? [{ id: AUTO, label: AUTO_LABEL, line: `The fastest one that answers, chosen for each job. ${cap(here)} when none does.`, icon: 'swap', tone: '' as const, off: false }] : []),
    ...devs,
    ...(gone ? [{ id: w.device, label: GONE, line: `${cap(here)} does the work until you pick another.`, icon: 'other', tone: 'err' as const, off: false }] : []),
  ];
}

// lacking says which kinds device d can't do although it does others, and where they run instead.
export function lacking(w: Work, d: WorkDevice, here: string): string {
  if (!d.can.length) return '';
  const no = w.kinds.filter((k) => !d.can.includes(k.id)).map((k) => k.id);
  const say = (ids: WorkKindId[], why: string) => (ids.length ? `${why} on it: ${listed(ids.map((k) => low(KIND_LABEL[k])))} ${ids.length > 1 || ids[0] !== 'dictation' ? 'stay' : 'stays'} on ${here}.` : '');
  return [say(no.filter((k) => k !== 'prompts'), 'No speech model'), say(no.filter((k) => k === 'prompts'), 'No Claude Code')].filter(Boolean).join(' ');
}

// choicesOf are kind k's own choices (Advanced): the same as the Processing device, this computer, Auto, then each device;
// one that can't do it now is there with the reason, and can't be picked (the one picked stays listed).
export function choicesOf(w: Work, k: WorkKind): { id: string; label: string; off: boolean }[] {
  const devs = w.devices.map((d) => ({ id: d.id, label: d.can.includes(k.id) ? d.name : `${d.name} (${d.known ? shortWhy(d.why || (k.id === 'prompts' ? 'no Claude Code' : 'no speech model')) : 'looking…'})`, off: !d.can.includes(k.id) && k.where !== d.id }));
  const gone = k.where && k.where !== AUTO && k.where !== HERE && !w.devices.some((d) => d.id === k.where) ? [{ id: k.where, label: GONE, off: false }] : [];
  return [{ id: '', label: SAME_LABEL, off: false }, { id: HERE, label: 'This computer', off: false }, ...(w.auto ? [{ id: AUTO, label: AUTO_LABEL, off: false }] : []), ...devs, ...gone];
}

// advancedLine is what Advanced holds while it's closed: the kinds with a choice of their own, and Claude kept out.
export function advancedLine(w: Work): string {
  const own = w.kinds.filter((k) => k.where).map((k, i) => (i ? low(KIND_LABEL[k.id]) : KIND_LABEL[k.id]));
  return [own.length ? `Chosen on ${own.length > 1 ? 'their' : 'its'} own: ${listed(own)}` : 'Everything runs on the Processing device', w.noClaude ? 'Claude is kept out' : ''].filter(Boolean).join(' · ');
}

const cap = (x: string) => x.charAt(0).toUpperCase() + x.slice(1);
const low = (x: string) => (/^(Claude|Tailscale)/.test(x) ? x : x.charAt(0).toLowerCase() + x.slice(1));
const listed = (xs: string[]) => (xs.length > 1 ? `${xs.slice(0, -1).join(', ')} and ${xs.at(-1)}` : xs[0] ?? '');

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

// canAskIt: device d refuses, and is a Windows PC paired with this one (peer: what the store knows of it), so its page here can ask it (PROTOCOL 65).
export const canAskIt = (d: WorkDevice, win: boolean, peer: { os?: string; agent?: boolean; source?: string } | null | undefined): boolean =>
  d.known && !d.can.length && shortWhy(d.why) === 'not allowed there' && bothWindows(win, peer, d.os);

// whereText is where kind k runs, in words. An agent's job without a choice anywhere goes to the strongest computer with that
// command (PROTOCOL 64.3): only "This computer" chosen for it keeps it here.
export const whereText = (w: Work, k: WorkKind, here: string): string =>
  k.id === 'jobs' && !k.effective ? (k.where === HERE ? `Agents run them on ${here}, not on another computer` : 'The strongest paired computer with that command')
    : !k.effective ? `On ${here}` : k.effective === AUTO ? 'Automatic: the best device each time' : `On ${w.devices.find((d) => d.id === k.effective)?.name ?? 'a device that isn’t paired any more'}`;

// offerBits are how fast and how busy a computer is.
function offerBits(o: WorkOffer | null): string[] {
  const p: string[] = [];
  const best = o?.models.filter((m) => m.ms > 0).sort((a, b) => a.ms - b.ms)[0];
  if (best) p.push(`reads 10 s of speech in ${secs(best.ms)}`);
  else if (o?.models.length) p.push('speed not measured yet');
  if (o && o.cpu >= 0) p.push(`${Math.round(o.cpu * 100)}% busy`);
  if (o?.memFree) p.push(`${gb(o.memFree)} free`);
  if (o?.battery) p.push(o.battery.plugged ? 'plugged in' : `${o.battery.level}% battery`);
  return p;
}

// deviceLine is what a device can do and how busy it is, or why it can't. win: this computer runs Windows.
export function deviceLine(d: WorkDevice, win = false): { text: string; tone: '' | 'err' } {
  if (!d.known) return { text: 'Asking what it can do…', tone: '' };
  if (!d.can.length) {
    const how = shortWhy(d.why) === 'not allowed there' ? win && d.os === 'windows' ? `Not allowed on ${d.name} yet. Ask it on its page here, under Permissions and work.` : 'Not allowed there yet. On it: Settings → Devices, this computer, Do heavy work for this device.' : `${cap(d.why || 'it can’t now')}.`;
    return { text: how, tone: 'err' };
  }
  const p = offerBits(d.offer);
  p.push(`${d.via === 'tailscale' ? 'Tailscale' : 'home network'}${d.rtt ? `, ${d.rtt} ms` : ''}`);
  if (d.relay) p.push('goes through a relay, may be slower');
  return { text: cap(p.join(' · ')), tone: '' };
}

// kindLine says where a kind's last job ran, when it may run on another device (at: where it runs).
export function kindLine(k: WorkKind, here: string, at = k.where): { text: string; tone: '' | 'err' } {
  if (!at) return { text: '', tone: '' };
  if (!k.last) return { text: k.id === 'jobs' ? '' : 'Nothing has run yet.', tone: '' };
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

export const getWork = (signal?: AbortSignal) => api('/api/work/local', { signal }).then(workOf);
export const putWork = (p: WorkPatch) => api('/api/work/local', { method: 'PUT', body: p, timeout: 10000 }).then(workOf);
