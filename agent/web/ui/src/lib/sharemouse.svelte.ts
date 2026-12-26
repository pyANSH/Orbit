// SPDX-License-Identifier: GPL-3.0-or-later
// Shared mouse and keyboard, live (SHARE-CONTRACT 2): GET /api/sharemouse when its page opens, when the window gets
// focus and on the agent's "sharemouse" event (no body: the page refetches); PUT for each change. A refetch that comes
// while a device is being dragged waits until it's dropped, so the drawing doesn't jump under the pointer. On a 400
// (a spot the agent refuses: the page never sends one, but the screens may have changed meanwhile) it reloads and
// says the agent's sentence. The arithmetic is lib/sharemouse.ts.
import { api } from './api';
import { normShare, placesOf, spotsOf, withScreen, type Point, type Share, type ShareDevice } from './sharemouse';
import { toast } from './ui.svelte';

export const sm = $state({
  share: null as Share | null,
  err: '', // the first load failed
  tick: 0, // bumped by the "sharemouse" event
  dragging: false, // a device is being dragged: refetches wait
});
let waiting = false, seq = 0, saveT = 0, unsaved = false; // unsaved: the arrow keys' places wait to be saved

export function onShareEvent() { sm.tick++; }

export async function loadShare() {
  if (sm.dragging) { waiting = true; return; }
  const n = ++seq;
  try {
    const r = normShare(await api('/api/sharemouse'));
    if (n === seq && !sm.dragging) { sm.share = r; sm.err = ''; }
  } catch (e) {
    if (n === seq && !sm.share) sm.err = (e as Error).message;
  }
}

// dragDone: the drag is over; a refetch that waited runs now.
export function dragDone() {
  sm.dragging = false;
  if (waiting) { waiting = false; loadShare(); }
}

async function put(body: Record<string, unknown>) {
  clearTimeout(saveT);
  if (unsaved && sm.share && !body.places) body = { ...body, places: placesOf(sm.share.devices), spots: spotsOf(sm.share.devices) };
  unsaved = false;
  const n = ++seq;
  try {
    const r = normShare(await api('/api/sharemouse', { method: 'PUT', body }));
    if (n === seq && !sm.dragging) sm.share = r;
    return true;
  } catch (e) {
    toast((e as Error).message, { error: true });
    if (n === seq) { seq++; await loadShare(); }
    return false;
  }
}

// setDevices: a device placed, moved or taken off: drawn at once, saved now (a drop, Place, Remove, the Side choice)
// or after the arrow keys rest for a moment (later).
export function setDevices(devs: ShareDevice[], later = false) {
  if (!sm.share) return;
  sm.share = { ...sm.share, devices: devs };
  clearTimeout(saveT);
  if (later) { unsaved = true; saveT = window.setTimeout(() => put({ places: placesOf(sm.share!.devices), spots: spotsOf(sm.share!.devices) }), 600); return; }
  put({ places: placesOf(devs), spots: spotsOf(devs) });
}

// moveScreen: one of this PC's own screens dragged to p: drawn at once, then the system moves the display. The
// answer is the arrangement as the system has it then; it is read once more when the displays have settled.
export async function moveScreen(index: number, p: Point) {
  if (!sm.share) return;
  clearTimeout(saveT);
  if (unsaved) await put({ places: placesOf(sm.share.devices), spots: spotsOf(sm.share.devices) });
  if (!sm.share) return;
  sm.share = withScreen(sm.share, index, p);
  if (await put({ screens: [{ index, x: Math.round(p.x), y: Math.round(p.y) }] })) window.setTimeout(loadShare, 1500);
}

// fixNeed: "Open settings" for one need (SHAREX-CONTRACT 3): the agent opens the system page; the page refetches on
// focus when the person comes back, so a need that was allowed goes then.
export async function fixNeed(id: string) {
  try {
    const r = normShare(await api('/api/sharemouse/fix', { method: 'POST', body: { id } }));
    if (!sm.dragging) sm.share = r;
  } catch (e) {
    toast((e as Error).message, { error: true });
    loadShare();
  }
}

// setAdmin: the admin password of Windows PC id, typed here; that PC's helper checks it (POST /api/sharemouse/admin).
// Right: only its key is kept here. "" forgets it. → the error to show, "" when it worked.
export async function setAdmin(id: string, password: string): Promise<string> {
  try {
    if (password) await api('/api/sharemouse/admin', { method: 'POST', body: { device: id, password }, timeout: 60000 });
    else await api(`/api/sharemouse/admin?device=${encodeURIComponent(id)}`, { method: 'DELETE' });
  } catch (e) {
    return (e as Error).message;
  }
  await loadShare();
  return '';
}

// setSound: play PC id's sound on this PC, or stop (PUT "sound": every PC whose sound plays here).
export function setSound(id: string, on: boolean) {
  if (!sm.share) return;
  const devices = sm.share.devices.map((d): ShareDevice => {
    if (d.id !== id) return d;
    const { sound: _, ...rest } = d;
    return on ? { ...rest, sound: 'waiting' } : rest;
  });
  sm.share = { ...sm.share, devices };
  put({ sound: devices.filter((d) => d.sound).map((d) => d.id) });
}

// setWiFi: a Mac's switch for AirDrop's direct link. The first time macOS asks for the password, for up to 3 minutes.
export async function setWiFi(on: boolean) {
  try {
    await api('/api/sharemouse/wifi', { method: 'POST', body: { on }, timeout: 200000 });
  } catch (e) {
    toast((e as Error).message, { error: true });
  }
  await loadShare();
}

// setPointer: one pointer size on every connected device; 0: each device's own again.
export function setPointer(n: number) {
  if (!sm.share) return;
  sm.share = { ...sm.share, pointer: n };
  put({ pointer: n });
}

// setScroll: how far this PC's mouse scrolls on the other devices, in percent.
export function setScroll(n: number) {
  if (!sm.share) return;
  sm.share = { ...sm.share, scroll: n };
  put({ scroll: n });
}

// setOption: "clipboard", "accept" or "bright".
export function setOption(k: 'clipboard' | 'accept' | 'bright', v: boolean) {
  if (!sm.share) return;
  sm.share = { ...sm.share, [k]: v };
  put({ [k]: v });
}
