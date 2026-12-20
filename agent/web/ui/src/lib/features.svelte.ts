// SPDX-License-Identifier: GPL-3.0-or-later
// Features' live state (Settings → Features, PROTOCOL 48.5; the table is lib/features.ts). Which features are off
// comes with the config event ("offFeatures", in live.config), so every dashboard follows a change made anywhere;
// GET /api/features is read when the page opens. reveal: a feature turned on from a row that sets it up first shows
// its page and that row for this visit even while it is still off, so it can be set up. page: the (shown) feature
// whose page Settings shows now ('' none); parts: its parts this computer has (lib/featuregroups.ts).
import type { Snippet } from 'svelte';
import { api } from './api';
import { setClipSettings } from './clips';
import { applyConfig, live } from './store.svelte';
import { syncOf } from './sync';
import { FEATURE_UI, offOf, partsOff } from './features';
import { shownChanges, type ShownHere } from './featuregroups';
import { toast } from './ui.svelte';

export const feats = $state({ loaded: false, busy: '', reveal: '', page: '', parts: [] as string[] });

// A feature's master row (lib/features.ts FEATURE_UI.master: the row whose switch is the feature's own switch) on the
// feature's own page: the row isn't drawn there; its component hands its switch here (master) and the page's top
// switch is that switch, with the row's anchor, its state, its behaviour (a warning first, a download, a toast) and
// its lines (line: rendered under the feature's line). onPage: the row's component is on its feature's page, so it
// leaves the row out (and gives the row's anchor to what used to follow it, data-anchor, lib/pagerows.ts). That is a
// page of one part only: on a feature of several parts here, each part's switch is its own row, so a master row is
// drawn where its component puts it (the top of that part's rows) and the page's top switch is the whole feature's.
export interface MasterSwitch { on: boolean; disabled?: boolean; flip: () => void; line?: Snippet }
export const masters: Record<string, MasterSwitch | undefined> = $state({});
export const onPage = (feat: string) => feats.parts.length === 1 && feats.parts[0] === feat;
export function master(feat: string, get: () => MasterSwitch | null | undefined) {
  $effect(() => {
    if (!onPage(feat)) return;
    const m = get();
    if (!m) return;
    masters[feat] = m;
    return () => { delete masters[feat]; };
  });
}

// offNow: the features off on this computer now (reactive: reads live.config).
export const offNow = (): Set<string> => {
  const off = offOf(live.config);
  if (feats.reveal) off.delete(feats.reveal);
  return off;
};
export const featureOn = (id: string) => !offOf(live.config).has(id);

type List = { features?: { id: string; on: boolean }[] };
const offFrom = (r: List) => (r.features || []).filter((f) => !f.on).map((f) => f.id);

export async function loadFeatures() {
  try { const r = await api<List>('/api/features'); applyConfig({ offFeatures: offFrom(r) }); feats.loaded = true; } catch { /* keep what the stream said */ }
}

// flipFeature: a feature's switch (its row in Settings → Features, or the top of its page). A feature that needs
// setting up first opens its setup row on its page instead (open: a Settings deep link), which turns it on once set up.
export function flipFeature(id: string, name: string, on: boolean, open: (to: string) => void) {
  const setup = FEATURE_UI[id]?.setup;
  if (on && setup) { feats.reveal = id; open(setup); return; }
  setFeature(id, on, name);
}

// The agent's one "sync" switch holds media and Do Not Disturb together (config.sync says which of them it does). Here
// they are two things: Media's switch is the media half, and Do Not Disturb's (Settings → Miscellaneous) the other.
// The agent's switch goes off only when neither is wanted, and turning one on never turns the other on with it.
export const dndSync = () => !partsOff(live.config).has('sync') && syncOf(live.config).dnd;
async function putSync(media: boolean, dnd: boolean) {
  const off = partsOff(live.config).has('sync');
  const before = live.config.sync;
  applyConfig({ sync: { ...before, media, dnd } });
  try { await api('/api/config', { method: 'PUT', body: { sync: { media, dnd } } }); } catch (e) { applyConfig({ sync: before }); throw e; }
  if (off === !(media || dnd)) return;
  const r = await api<List>('/api/features', { method: 'PUT', body: { id: 'sync', on: media || dnd } });
  applyConfig({ offFeatures: offFrom(r) });
}
export async function setDndSync(on: boolean): Promise<boolean> {
  try { await putSync(!offOf(live.config).has('sync'), on); toast(on ? 'Do Not Disturb is the same on every device' : 'Each device has its own Do Not Disturb'); return true; }
  catch (e) { toast((e as Error).message, { error: true }); return false; }
}

// WITH_PART: what else a part's switch sets, so the one switch a page has is all of it: other PCs may use their mouse
// here with the shared mouse, and copied images go along with the clipboard.
const WITH_PART: Record<string, (on: boolean) => Promise<unknown>> = {
  sharemouse: (on) => api('/api/sharemouse', { method: 'PUT', body: { accept: on } }),
  clipboard: (on) => (on ? setClipSettings({ images: true }) : Promise.resolve()),
};

// setFeature turns one feature on or off here. The switch shows the new state at once and goes back on an error
// (quiet: no toast, the caller says it). true when it worked.
export async function setFeature(id: string, on: boolean, name = '', quiet = false): Promise<boolean> {
  if (id === 'sync') {
    feats.busy = id;
    try { await putSync(on, dndSync()); if (name) toast(on ? `${name} on` : `${name} off`); return true; }
    catch (e) { if (!quiet) toast((e as Error).message, { error: true }); return false; }
    finally { feats.busy = ''; }
  }
  const before = [...partsOff(live.config)];
  applyConfig({ offFeatures: on ? before.filter((x) => x !== id) : [...before.filter((x) => x !== id), id] });
  feats.busy = id;
  try {
    const r = await api<List>('/api/features', { method: 'PUT', body: { id, on } });
    applyConfig({ offFeatures: offFrom(r) });
    await WITH_PART[id]?.(on).catch(() => { /* an older agent: the part itself is switched */ });
    if (name) toast(on ? `${name} on` : `${name} off`);
    return true;
  } catch (e) {
    applyConfig({ offFeatures: before });
    if (!quiet) toast((e as Error).message, { error: true });
    return false;
  } finally { feats.busy = ''; }
}

const UNDO_MS = 8000;

// switchFeature: a switch on the Features page. A feature that sets up first opens its setup (flipFeature); the
// others switch at once and say so with an Undo. true when it switched.
export async function switchFeature(id: string, name: string, on: boolean, open: (to: string) => void): Promise<boolean> {
  if (on && FEATURE_UI[id]?.setup) { flipFeature(id, name, on, open); return false; }
  if (!(await setFeature(id, on))) return false;
  toast(on ? `${name} on` : `${name} off`, { undo: { until: Date.now() + UNDO_MS, run: async () => {
    if (!(await setFeature(id, !on, '', true))) throw new Error(`Couldn’t turn ${name} ${on ? 'off' : 'on'} again`);
    return on ? `${name} off` : `${name} on`;
  } } });
  return true;
}

// setFeatures: several switches in a row (a group's "Turn all on / off", first-run setup), one PUT each, the same
// call as one switch; what failed is returned (by id) and nothing is said: the caller says it.
export async function setFeatures(changes: { id: string; on: boolean }[]): Promise<string[]> {
  const failed: string[] = [];
  for (const c of changes) if (!(await setFeature(c.id, c.on, '', true))) failed.push(c.id);
  return failed;
}

// switchGroup: "Turn all on" / "Turn all off" on a group of the Features page (ids: the part switches it makes,
// count: the shown features that change), with an Undo for what changed.
export async function switchGroup(name: string, ids: string[], on: boolean, count = ids.length) {
  if (!ids.length) return;
  const failed = await setFeatures(ids.map((id) => ({ id, on })));
  const done = ids.filter((id) => !failed.includes(id));
  if (failed.length && !done.length) { toast(`Couldn’t turn ${name} ${on ? 'on' : 'off'}. Try again.`, { error: true }); return; }
  const n = count === 1 ? '1 feature' : `${count} features`;
  const msg = failed.length ? `Turned ${name} ${on ? 'on' : 'off'}, but some of it didn’t change.` : `${name}: ${n} turned ${on ? 'on' : 'off'}`;
  toast(msg, { undo: { until: Date.now() + UNDO_MS, run: async () => {
    const back = await setFeatures(done.map((id) => ({ id, on: !on })));
    if (back.length) throw new Error('Some features didn’t change back. Try their switches.');
    return 'Undone';
  } } });
}

// switchShown: a shown feature's switch (its row in Settings → Features, its card, the top of its page). One part
// here: that part's switch (switchFeature). Several: on turns on its main parts that are off, off turns off every part
// that is on (lib/featuregroups.ts shownChanges), one PUT each, and one Undo puts back exactly what changed. One whose
// parts all set up first opens its page instead (open: a Settings deep link). true when it switched.
// turnRest: the parts of a feature that is on which are off by themselves (lib/featuregroups.ts missingOf), turned on.
export async function turnRest(name: string, ids: string[]) {
  const failed = await setFeatures(ids.map((id) => ({ id, on: true })));
  toast(failed.length ? `Not all of ${name} turned on. Try again.` : `All of ${name} is on`, { error: !!failed.length });
}

export async function switchShown(f: ShownHere, on: boolean, open: (to: string) => void): Promise<boolean> {
  if (f.parts.length === 1) return switchFeature(f.parts[0], f.name, on, open);
  if (on && !f.main.length) { open(`feature:${f.id}`); return false; }
  const ids = shownChanges(f, offOf(live.config), on).map((c) => c.id);
  if (!ids.length) return false;
  const failed = await setFeatures(ids.map((id) => ({ id, on })));
  const done = ids.filter((id) => !failed.includes(id));
  if (!done.length) { toast(`Couldn’t turn ${f.name} ${on ? 'on' : 'off'}. Try again.`, { error: true }); return false; }
  toast(failed.length ? `${f.name} ${on ? 'on' : 'off'}, but not all of it changed` : `${f.name} ${on ? 'on' : 'off'}`, { undo: { until: Date.now() + UNDO_MS, run: async () => {
    if ((await setFeatures(done.map((id) => ({ id, on: !on })))).length) throw new Error(`Couldn’t turn ${f.name} ${on ? 'off' : 'on'} again`);
    return on ? `${f.name} off` : `${f.name} on`;
  } } });
  return true;
}
