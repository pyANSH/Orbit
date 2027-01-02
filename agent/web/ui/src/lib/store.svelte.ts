// SPDX-License-Identifier: GPL-3.0-or-later
// The one live store: fed by GET /api/events (SSE, docs/V3-API.md 1) while the window is visible, with a fallback
// to polling GET /api/devices every 10 s while the stream is down (reconnect back-off 1 → 2 → 5 → 10 s).
// Actions are optimistic: a tap records a pending action at once (ring sweep), the stream's `action` events (or
// the HTTP answer from older agents) settle it, and shutdown/restart get an Undo until `undoUntil`.
import { saver } from './saver.svelte'; // Orbit power saver (PROTOCOL 18)
import { slowMs } from './saver';
import { refusalIn, waitFor } from './access';
import { api, enc, post, type ApiError } from './api';
import { sendDrop, sendFileList } from './transfers.svelte'; // PROTOCOL 43
import { hexId, own, playingList } from './core';
import { DELAYABLE, UNDOABLE, UNDO_DELAY, actLabel, isSelf, nameOf, pickPhone, ringPhones, telephony } from './devices';
import { applyEvent, emptyLive, mergeAction, modulesOf, normCalls, normNotifs, pruneActions, ringState, type TrackedAction } from './events';
import { K, load, pref, save, setPref } from './prefs';
import { host, session } from './session.svelte';
import { onLeftBehindEvent } from './leftbehind.svelte'; // PROTOCOL 32
import { actionAnswer } from './gate.svelte'; // permission-gated buttons
import { forgetPrivacy, loadPrivacy, onPrivacyEvent, priv } from './privacy.svelte'; // Privacy mode and Pause Orbit
import { onVaultEvent } from './notes.svelte'; // Orbit Notes (docs/NOTES.md 3)
import { onShareEvent } from './sharemouse.svelte'; // Shared mouse and keyboard (SHARE-CONTRACT 2)
import { onPhoneControlEvent } from './phonecontrol.svelte'; // how this PC controls each phone (CTRL-CONTRACT 3)
import { onHomeEvent } from './home.svelte'; // Home: smart devices and cameras (PROTOCOL 54)
import { loadAgentLink, loadAgentMsgs, onAgentEvent, onAgentLinkEvent, onSessionsEvent, onTalkEvent } from './agentmsg.svelte'; // agent messages (docs/NOTES.md 6), the agents' connection (PROTOCOL 40), live sessions (PROTOCOL 42)
import { loadLive, onLiveCallEvent } from './livecall.svelte'; // live calls with an agent
import type { Call, Device, Media, Scene } from './types';
import { toast } from './ui.svelte';

export const live = $state(emptyLive());
export const calendarTick = $state({value:0});
export const conn = $state({ mode: 'connecting' as 'connecting' | 'stream' | 'poll', loaded: false, error: '' });
export const extra = $state({
  scenes: null as Scene[] | null,
  nSeen: 0,
  ringing: {} as Record<string, number>, // device id → until (ms): Ring shows Stop meanwhile
  over: {} as Record<string, { patch: Partial<Device>; until: number; base?: string }>, // optimistic device fields
  endedCall: null as (Call & { endedAt: number }) | null,
  tick: Date.now(), // 1 s clock while something time-based is on screen
});

const BACKOFF = [1, 2, 5, 10];
const POLL_MS = 10000;
let es: EventSource | null = null, attempt = 0, retryT = 0, pollT = 0, callT = 0, notifT = 0, privacyT = 0;
let installed = false, started = false, generation = 0;
const visible = () => started && session.view === 'app' && document.visibilityState === 'visible';

export const now = () => Date.now() - live.skew;
const streaming = () => conn.mode === 'stream'; // read fresh after an await
export const mods = () => modulesOf(live.config);

// devices: the live rows with optimistic overrides laid over them.
export function devices(): Device[] {
  const t = Date.now();
  return live.devices.map((d) => {
    const o = own(extra.over, d.id); // device ids come from other machines ("constructor", "__proto__")
    if (!o || o.until < t) return d;
    const p = o.patch;
    return { ...d, ...p, volume: p.volume ? { ...d.volume, ...p.volume } : d.volume, media: p.media ? { ...d.media, ...p.media } as Media : d.media };
  });
}
export const byId = (id: string) => devices().find((d) => d.id === id);
export const selfId = () => live.selfId || session.selfId;
export const ringOfAction = (id: string) => ringState(live, id, extra.tick);

// base: the media sample time the override was made against; a newer sample replaces the override.
function override(id: string, patch: Partial<Device>, ms = 8000, base?: string) {
  const cur = own(extra.over, id);
  extra.over[id] = { patch: { ...(cur && cur.until > Date.now() ? cur.patch : {}), ...patch }, until: Date.now() + ms, base: base ?? cur?.base };
}

// ---- stream ----
function handle(type: string, ev: MessageEvent) {
  if (type === 'vault') return onVaultEvent(type); // Orbit Notes (docs/NOTES.md 3): no body, views refetch
  if (type === 'sharemouse') return onShareEvent(); // Shared mouse and keyboard: no body, its page refetches
  if (type === 'phonecontrol') return onPhoneControlEvent(); // how this PC controls each phone: no body, its views refetch
  if (type === 'calendar') { calendarTick.value++; return; }
  if (type === 'home') return onHomeEvent(); // Home (PROTOCOL 54): {"changed":true}, its page refetches GET /api/home
  let data: unknown;
  try { data = JSON.parse(ev.data); } catch { if (type === 'agentmsg') onAgentEvent(null); return; }
  if (type === 'agentmsg') return onAgentEvent(data); // docs/NOTES.md 6: one message, or none after bulk changes
  if (type === 'agentsessions') return onSessionsEvent(data); // PROTOCOL 42: the live agent sessions
  if (type === 'agenttalk') return onTalkEvent(data); // PROTOCOL 62: one session's page has news
  if (type === 'livecall') return onLiveCallEvent(data); // the live call's newest lines and state
  const r = applyEvent(live, type, data);
  onLeftBehindEvent(type, data); // PROTOCOL 32
  onAgentLinkEvent(type, data); // Orbit's MCP server allowed / asking (PROTOCOL 40)
  onPrivacyEvent(type, data); // Privacy mode and Pause Orbit
  if (type === 'hello' || type === 'devices') { conn.loaded = true; settleOverrides(); }
  if (r?.kind === 'action') onAction(r.action);
  if (r?.kind === 'call' && r.call.state === 'ended') endCall(r.call);
}

function refreshPrivacy(conceal = false) {
  clearTimeout(privacyT);
  if (conceal) forgetPrivacy();
  const current = generation;
  void loadPrivacy(true).then(() => {
    if (generation !== current || !visible()) return;
    clearTimeout(privacyT);
    if (!streaming() || !priv.v) privacyT = window.setTimeout(refreshPrivacy, slowMs(POLL_MS,saver.on));
  });
}

function open() {
  if (es || document.visibilityState !== 'visible' || session.view !== 'app') return;
  clearTimeout(retryT);
  const s = new EventSource('/api/events');
  es = s;
  s.addEventListener('hello', (e) => {
    if (es !== s) return;
    attempt = 0;
    conn.mode = 'stream';
    conn.error = '';
    stopPolls();
    // A visible reconnect must keep drafts focused and Pause in place during the read.
    refreshPrivacy();
    void loadAgentMsgs();
    void loadLive();
    handle('hello', e as MessageEvent);
  });
  for (const t of ['devices', 'action', 'call', 'calls', 'notify', 'config', 'left_behind', 'agentlink', 'vault', 'agentmsg', 'agentsessions', 'agenttalk', 'livecall', 'privacy', 'sharemouse', 'phonecontrol', 'home','calendar']) s.addEventListener(t, (e) => { if (es === s) handle(t, e as MessageEvent); });
  s.onerror = () => {
    if (es !== s) return;
    s.close();
    es = null;
    conn.mode = 'poll';
    refreshPrivacy();
    startPolls();
    api('/api/status').catch(() => {}); // a lost (401) or locked (423) session shows through the api hooks
    if (session.view === 'app' && document.visibilityState === 'visible') retryT = window.setTimeout(open, BACKOFF[Math.min(attempt++, BACKOFF.length - 1)] * 1000);
  };
}

function close() {
  generation++;
  conn.mode = 'connecting';
  clearTimeout(privacyT);
  forgetPrivacy();
  clearTimeout(retryT);
  es?.close();
  es = null;
  stopPolls();
}

// ---- polling fallback (and the first paint, in case the stream is slow) ----
export async function loadDevices(refresh = false) {
  const current = generation;
  try {
    const r = await api(`/api/devices${refresh ? '?refresh=1' : ''}`, { timeout: refresh ? 12000 : 8000 });
    if (current !== generation) return;
    applyEvent(live, 'devices', r);
    conn.loaded = true;
    conn.error = '';
    settleOverrides();
  } catch (e) {
    if (current !== generation) return;
    const err = e as ApiError;
    if (!err.cancelled && err.status !== 423) conn.error = err.status ? `Orbithread couldn’t load your devices (${err.message})` : "Can’t reach Orbithread. Trying again…";
  }
}

async function pollCalls() {
  clearTimeout(callT);
  const current = generation;
  if (!mods().calls || streaming()) return;
  try {
    const r = await api('/api/calls', { timeout: 5000 });
    if (current === generation && !streaming()) live.calls = normCalls(r.calls);
  } catch { /* module off or older agent */ }
  if (current === generation && !streaming() && visible()) callT = window.setTimeout(pollCalls, live.calls.length ? 1000 : 5000);
}

let notifError = $state('');
export const notifsError = () => notifError;

export async function loadNotifs() {
  const current = generation;
  clearTimeout(notifT);
  if (!mods().notifications) return;
  try {
    const r = await api('/api/notifications', { timeout: 8000 });
    if (current === generation) { live.notifs = normNotifs(r.items); notifError = ''; }
  } catch (e) { if (current === generation) notifError = (e as Error).message; }
  if (current === generation && !streaming() && visible()) notifT = window.setTimeout(loadNotifs, 15000);
}

function startPolls() {
  const current = generation;
  stopPolls();
  const tickPoll = async () => {
    await Promise.all([loadDevices(), loadLive()]);
    if (current === generation && !streaming() && visible()) pollT = window.setTimeout(tickPoll, slowMs(POLL_MS, saver.on)); // Orbit power saver: SLOW times less often
  };
  tickPoll();
  pollCalls();
  notifT = window.setTimeout(loadNotifs, 15000);
}
function stopPolls() { clearTimeout(pollT); clearTimeout(callT); clearTimeout(notifT); }

export async function loadScenes() {
  try { const r = await api('/api/scenes', { timeout: 8000 }); extra.scenes = (Array.isArray(r.scenes) ? r.scenes : []).filter((s: Scene) => s && s.id != null).map((s: Scene) => ({ ...s, id: String(s.id), steps: Array.isArray(s.steps) ? s.steps.filter((x) => x && typeof x.action === 'string') : [] })); }
  catch { extra.scenes ??= []; }
}
export async function loadConfig() {
  try { applyEvent(live, 'config', await api('/api/config')); } catch { /* keep defaults */ }
}

// Every unlock and visibility change needs a fresh connection. Install listeners only once.
function resumeLive() {
  if (!visible()) return;
  attempt = 0;
  refreshPrivacy(true);
  const current = generation, callsEnabled = mods().calls;
  startPolls();
  loadConfig().then(() => {
    if (current !== generation || !visible()) return;
    if (!callsEnabled && mods().calls) void pollCalls();
    void loadNotifs();
  });
  open();
}

export function startLive() {
  if (started) return;
  started = true;
  live.selfId = session.selfId;
  extra.nSeen = Number(load(K.nSeen, 0)) || 0;
  loadScenes();
  loadAgentLink();
  resumeLive();
  if (installed) return;
  installed = true;
  document.addEventListener('visibilitychange', () => {
    if (visible()) resumeLive();
    else close();
  });
  setInterval(() => {
    if (!visible()) return;
    extra.tick = Date.now();
    pruneActions(live);
    for (const [k, t] of Object.entries(extra.ringing)) if (t < Date.now()) delete extra.ringing[k];
    if (extra.endedCall && Date.now() - extra.endedCall.endedAt > 2600) extra.endedCall = null;
  }, 1000);
}
export function stopLive() { started = false; close(); }

// ---- actions ----
const actionPath = (d: Device) => (isSelf(d, selfId()) ? '/api/action' : `/api/devices/${enc(d.id)}/action`);
const refreshSoon = (ms = 900) => { if (conn.mode !== 'stream') window.setTimeout(() => loadDevices(), ms); };

// Optimistic device fields per action, so toggles and sliders move at once.
function optimistic(d: Device, a: string, extraBody: Record<string, unknown>) {
  if (a === 'keep_awake_on' || a === 'keep_awake_off') override(d.id, { keepAwake: a === 'keep_awake_on' });
  else if (a === 'gaming_on') override(d.id, { gaming: true, gamingUntil: new Date(Date.now() + 3 * 3600e3).toISOString() }); // PROTOCOL 18.1
  else if (a === 'gaming_off') override(d.id, { gaming: false, gamingUntil: undefined });
  else if (a === 'orbit_saver_on' || a === 'orbit_saver_off' || a === 'power_saver_on' || a === 'power_saver_off') { // PROTOCOL 18
    const on = a.endsWith('_on');
    override(d.id, { orbitSaver: on, powerSaver: on, orbitSaverWhy: on ? 'hand' : undefined });
  }
  else if ((a === 'coding_on' || a === 'coding_off') && d.codingMode) // PROTOCOL 53: the agent's status follows within a second
    override(d.id, { codingMode: { ...d.codingMode, on: a === 'coding_on', source: a === 'coding_on' ? 'manual' : '', until: a === 'coding_on' && Number(extraBody.value) > 0 ? new Date(Date.now() + Number(extraBody.value) * 60e3).toISOString() : undefined, pausedUntil: undefined, pausedBy: undefined } });
  else if (a === 'mute_on' || a === 'mute_off') override(d.id, { volume: { level: d.volume?.level ?? 0, muted: a === 'mute_on' } });
  else if (a === 'volume_set') override(d.id, { volume: { level: Number(extraBody.value) || 0, muted: false } });
  else if (a === 'ring') extra.ringing[d.id] = Date.now() + 30000;
  else if (a === 'ring_stop') delete extra.ringing[d.id];
}

// When fresh rows arrive after an action finished, its override has done its job.
function settleOverrides() {
  const t = Date.now();
  for (const [id, o] of Object.entries(extra.over)) {
    const busy = Object.values(live.actions).some((a) => a.device === id && a.state === 'pending');
    const fresh = o.base !== undefined && live.devices.find((d) => d.id === id)?.media?.at !== o.base;
    if (o.until < t || fresh || (!busy && o.base === undefined && o.until - t < 6500)) delete extra.over[id];
  }
}

// Toasts and Undo only for actions started here (others just animate their device's ring).
function onAction(a: TrackedAction) {
  if (!a.local) return;
  if (a.state === 'failed' && !a.quiet) {
    delete extra.over[a.device];
    if (a.action === 'ring') delete extra.ringing[a.device];
    const message = a.error || a.message || 'That didn’t work';
    const direct = a.action === 'ring' || a.action === 'ring_stop' || refusalIn(message);
    toast(direct ? message : `${nameOf(byId(a.device)) || 'Device'}: ${message}`, { error: true });
  }
  if (a.state === 'done' && a.undoUntil && !a.quiet) showUndo(a);
}

function showUndo(a: TrackedAction) {
  const until = Date.parse(a.undoUntil || '');
  if (!Number.isFinite(until) || until <= now()) return;
  const d = byId(a.device);
  toast(a.message || `${nameOf(d)} · ${actLabel(d, a.action)} in ${Math.round((until - now()) / 1000)} s`, {
    undo: { until: until + live.skew, run: () => cancelOn(a.device) },
  });
}

export async function cancelOn(id: string): Promise<string> {
  const d = byId(id) || ({ id } as Device);
  const r = await post(actionPath(d), { action: 'cancel', actionId: hexId(16) });
  refreshSoon(600);
  return r.message || `Cancelled on ${nameOf(d)}`;
}

// run: every device action from a tile, the device view, the palette or a shortcut.
export async function run(d: Device, a: string, body: Record<string, unknown> = {}, o: { quiet?: boolean; toast?: boolean } = {}) {
  const actionId = hexId(16), payload: Record<string, unknown> = { action: a, actionId, ...body };
  if (UNDOABLE.has(a)) payload.delaySec = Math.max(UNDO_DELAY, Number(body.delaySec) || 0);
  live.actions[actionId] = { actionId, device: d.id, action: a, state: 'pending', at: Date.now(), local: true, quiet: o.quiet };
  optimistic(d, a, body);
  try {
    const r = await post(actionPath(d), payload, { timeout: a === 'wake' ? 15000 : waitFor(host.win, d, 12000) });
    const delay = Number(payload.delaySec) || 0;
    const undoUntil = delay > 0 && DELAYABLE.has(a) && UNDOABLE.has(a) ? new Date(now() + delay * 1000).toISOString() : undefined;
    const prev = live.actions[actionId];
    // the stream may already have settled it; never undo a failure the stream reported
    actionAnswer(d.id, a); // it worked there: the device's refusals go (lib/gate.svelte.ts)
    if (!prev || prev.state === 'pending') {
      live.actions[actionId] = { ...mergeAction(prev, { actionId, state: 'done', message: r.message, undoUntil: prev?.undoUntil || undoUntil }, Date.now()), local: true };
      onAction(live.actions[actionId]);
    } else if (prev.state === 'done' && !prev.undoUntil && undoUntil) {
      live.actions[actionId] = { ...prev, undoUntil };
      onAction(live.actions[actionId]);
    }
    // a wake changes nothing on the page until the PC answers, which takes seconds: without a word the button looks dead
    if (a === 'ring' && r.canStop === false) {
      delete extra.ringing[d.id];
      if (!o.quiet && r.message) toast(r.message);
    } else if (a === 'wake' && !o.quiet) toast(`Wake signal sent to ${nameOf(d)}. It takes a few seconds to answer.`);
    else if (o.toast && !undoUntil && !o.quiet) toast(r.message || `${nameOf(d)} · ${actLabel(d, a)}`);
  } catch (e) {
    const prev = live.actions[actionId];
    live.actions[actionId] = { ...mergeAction(prev, { actionId, state: 'failed', error: (e as Error).message }, Date.now()), local: true };
    actionAnswer(d.id, a, (e as Error).message); // a refusal of its permission gates its buttons
    onAction(live.actions[actionId]);
  } finally {
    refreshSoon();
  }
}

// ---- media (PROTOCOL 22.2; not part of the action lifecycle) ----
const mediaPath = (d: Device) => (isSelf(d, selfId()) ? '/api/media' : `/api/devices/${enc(d.id)}/media`);
export async function media(d: Device, action: string, extraBody: Record<string, unknown> = {}) {
  const m = d.media || {};
  const at = new Date(now()).toISOString();
  const base = live.devices.find((x) => x.id === d.id)?.media?.at || '';
  if (action === 'play_pause') override(d.id, { media: { state: m.state === 'playing' ? 'paused' : 'playing', positionMs: posNow(m), at } }, 25000, base);
  if (action === 'seek') override(d.id, { media: { positionMs: Number(extraBody.positionMs) || 0, at } }, 25000, base);
  try {
    await post(mediaPath(d), { action, ...extraBody }, { timeout: waitFor(host.win, d, 10000) });
    if (action === 'output_picker') toast(`Choose the output on ${nameOf(d)}`);
    if (conn.mode !== 'stream') window.setTimeout(() => loadDevices(!isSelf(d, selfId()) && !!d.agent), isSelf(d, selfId()) ? 600 : 1500);
  } catch (e) {
    delete extra.over[d.id];
    toast((e as Error).message, { error: true });
  }
}
function posNow(m: Media) {
  const t = Date.parse(m.at || ''), p = Number(m.positionMs) || 0;
  return m.state === 'playing' && Number.isFinite(t) ? p + Math.max(0, now() - t) : p;
}
export const players = () => playingList<Device>(devices());

// ---- send (PROTOCOL 10) ----
function postMsg(to: string, type: string, body: unknown) {
  const msg = { id: hexId(16), type, from: selfId(), to, time: new Date(now()).toISOString().replace(/\.\d+Z$/, 'Z'), body };
  return post('/api/msg', msg);
}
// sendClip sends this PC's clipboard to d; false when it couldn't (the toast says why).
export async function sendClip(d: Device) {
  try { await post('/api/clipboard', { to: d.id }); toast(`Clipboard sent to ${nameOf(d)}`); return true; }
  catch (e) { toast((e as Error).message, { error: true }); return false; }
}
// --- PC screenshots (PROTOCOL 31.2/31.3) ---
// takeShot grabs another PC's screen into this PC's screenshots folder; the island shows it with Open / Show / Copy.
export async function takeShot(d: Device) {
  toast(`Taking a screenshot of ${nameOf(d)}…`, { ms: 0 });
  try {
    const r = await api(`/api/devices/${enc(d.id)}/screen/shot`, { method: 'POST', body: { display: 'primary', format: 'png' }, timeout: 120000 });
    toast(`Screenshot of ${nameOf(d)} saved${r?.name ? ` · ${String(r.name).slice(0, 80)}` : ''}`);
  } catch (e) { toast((e as Error).message, { error: true }); }
}
// openLatestShot opens the newest screenshot received here (from a phone, or grabbed from a PC).
export async function openLatestShot() {
  try { const r = await post('/api/phone/screenshots/latest/open', {}); toast(`Opened ${String(r?.name || 'the screenshot').slice(0, 80)}`); }
  catch (e) { toast((e as ApiError).status === 404 ? 'No screenshots yet' : (e as Error).message, { error: true }); }
}
// --- end PC screenshots ---
export async function sendText(d: Device, v: string) {
  const url = /^https?:\/\/\S+$/i.test(v);
  try {
    await postMsg(d.id, 'share', url ? { kind: 'url', url: v } : { kind: 'text', text: v });
    toast(url ? `Link sent to ${nameOf(d)} · it opens when they tap Open` : `Text sent to ${nameOf(d)}`);
    return true;
  } catch (e) { toast((e as Error).message, { error: true }); return false; }
}
// sendFiles / sendDropTo: files (and dropped folders) to a device, in resumable parts; an offline device gets them
// when it is back (PROTOCOL 43, transfers.svelte.ts).
export const sendFiles = (d: Device, files: FileList | File[] | null | undefined) => sendFileList(d.id, nameOf(d), files, d.os);
export const sendDropTo = (d: Device, dt: DataTransfer | null) => sendDrop(d.id, nameOf(d), dt, d.os);
export const openUrl = (url: string) => post('/api/app/open', { url }).catch((e) => toast(e.message, { error: true }));

// ---- device settings (local) ----
export async function patchDevice(id: string, body: Record<string, unknown>, msg = 'Saved') {
  try { await api(`/api/devices/${enc(id)}`, { method: 'PATCH', body }); toast(msg); loadDevices(); return true; }
  catch (e) { toast((e as Error).message, { error: true }); return false; }
}

// setDND switches Do Not Disturb on a device whose caps has "dnd" (docs/SYNC.md 4).
export async function setDND(d: Device, on: boolean) {
  try {
    await post(`/api/devices/${enc(d.id)}/dnd`, { on });
    toast(`Do Not Disturb ${on ? 'on' : 'off'} on ${nameOf(d)}`);
    refreshSoon(1500);
    return true;
  } catch (e) { toast((e as Error).message, { error: true }); return false; }
}

// ---- shortcuts ----
export async function runScene(sc: Scene) {
  try {
    const r = await post(`/api/scenes/${enc(sc.id)}/run`, {}, { timeout: 120000 });
    const fail = (Array.isArray(r.results) ? r.results : []).find((x: { ok?: boolean }) => !x.ok);
    const msg = `${r.message || `${sc.name} · done`}${fail?.message ? ` — ${fail.message}` : ''}`;
    const undoable = sc.steps.some((s) => UNDOABLE.has(s.action)) && !fail;
    if (undoable) {
      const ids = [...new Set(sc.steps.filter((s) => UNDOABLE.has(s.action)).map((s) => s.deviceId))];
      toast(msg, { undo: { until: Date.now() + 10000, run: async () => { await Promise.all(ids.map(cancelOn)); return `Cancelled ${sc.name}`; } } });
    } else toast(msg, { error: r.ok === false || !!fail });
    return !fail && r.ok !== false;
  } catch (e) { toast((e as Error).message, { error: true }); return false; } finally { refreshSoon(1000); }
}

export function lockAll() {
  const pcs = devices().filter((d) => !d.parentId && (isSelf(d, selfId()) || d.agent) && d.online && (d.actions || []).includes('lock'));
  if (!pcs.length) { toast('No PC to lock is online', { error: true }); return; }
  // this PC last, or it locks before the others got the message
  for (const d of pcs.sort((a, b) => Number(isSelf(a, selfId())) - Number(isSelf(b, selfId())))) run(d, 'lock', {}, { quiet: false });
  toast(`Locking ${pcs.length} PC${pcs.length > 1 ? 's' : ''}`);
}
export function findPhone() {
  const p = pickPhone(ringPhones(devices()), pref('phone', ''));
  if (!p) { toast('Pair a phone first', { error: true }); return; }
  run(p, own(extra.ringing, p.id) ? 'ring_stop' : 'ring', {}, { toast: true });
}
export async function clipAll() {
  try { await post('/api/clipboard', { to: '*' }); toast('Clipboard sent to all devices'); } catch (e) { toast((e as Error).message, { error: true }); }
}

// ---- calls (V3-API 4) ----
export const defaultPhone = () => {
  const ph = devices().filter(telephony), on = ph.filter((d) => d.online);
  return on.find((d) => d.id === pref('phone', '')) || on[0] || ph[0] || null;
};

// callAct answers, declines, hangs up or dials on a phone; the call (and its audio) stays on the phone.
export async function callAct(phoneId: string, act: 'answer' | 'decline' | 'hangup' | 'dial', o: { number?: string } = {}) {
  const c = live.calls.find((x) => x.phoneId === phoneId);
  if (c && act === 'answer') c.state = 'answering';
  try {
    const r = await post(`/api/calls/${enc(phoneId)}/${act}`, act === 'dial' ? { number: o.number } : {}, { timeout: 30000 });
    if (act === 'dial') { setPref('phone', phoneId); toast(r.message || 'Done'); }
  } catch (e) {
    toast((e as Error).message, { error: true });
  } finally {
    if (conn.mode !== 'stream') pollCalls();
  }
}
function endCall(c: Call) { extra.endedCall = { ...c, endedAt: Date.now() }; }

// ---- notifications ----
export function markSeen() {
  const t = Math.max(0, ...(live.notifs || []).map((i) => Date.parse(i.time || '') || 0));
  if (t > extra.nSeen) {
    extra.nSeen = t;
    save(K.nSeen, t);
    post('/api/notifications/seen', { time: new Date(t).toISOString() }, { raw: true }).catch(() => {});
  }
}
export const unread = () => (live.notifs || []).filter((i) => (Date.parse(i.time || '') || 0) > extra.nSeen).length;
export async function dismiss(ids: string[] | 'all') {
  const before = live.notifs;
  live.notifs = ids === 'all' ? [] : (live.notifs || []).filter((i) => !ids.includes(i.id));
  try {
    if (ids === 'all') await api('/api/notifications', { method: 'DELETE' });
    else await Promise.all(ids.map((id) => api(`/api/notifications/${enc(id)}`, { method: 'DELETE' })));
  } catch (e) { live.notifs = before; toast((e as Error).message, { error: true }); }
}

// actState: the newest action a on device id, for the button that started it (spinner / check / cross).
export function actState(id: string, a: string): '' | 'busy' | 'done' | 'failed' {
  let best: TrackedAction | null = null;
  for (const x of Object.values(live.actions)) if (x.device === id && x.action === a && (!best || x.at >= best.at)) best = x;
  if (!best) return '';
  if (best.state === 'pending') return 'busy';
  return extra.tick - best.at < 1500 || Date.now() - best.at < 1500 ? best.state : '';
}

// allowLan: the click that lets the OS ask for the home-network firewall rule (V3-API 5, lanPrompt).
export async function allowLan() {
  try { await post('/api/connections/lan/allow', {}, { timeout: 30000 }); applyEvent(live, 'config', { lanPrompt: false }); toast(host.win ? 'Home network on — Windows may ask you to allow Orbithread' : host.lanAsk ? `Home network on — ${host.lanAsk}` : 'Home network on'); return true; }
  catch (e) { toast((e as Error).message, { error: true }); return false; }
}

// applyConfig: a local settings change (Settings sheet) shows at once, before the stream's `config` event.
export function applyConfig(patch: unknown) { applyEvent(live, 'config', patch); }
