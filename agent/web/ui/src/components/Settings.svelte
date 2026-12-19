<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings in categories (lib/settings.ts): a sidebar with search beside one category on a wide window; on a narrow
  // one the category list, and a category opens over it (Back or Esc returns). "/" searches every setting. Deep links
  // (ui.sheetArg) open a category, or a row inside one, and highlight it.
  // Worded for the host (host.ts): "This Mac", Touch ID, Open at Login. The sidebar is Features, Devices, This PC
  // and About (lib/settings.ts GROUPS), plus More for a section that still has rows of its own; it opens on Features.
  // Feature pages (Settings → Features → a feature, FeaturePage.svelte): every row whose index item names a feature
  // shows on that feature's page and nowhere else. A page renders the parts (snippets and components below) that hold
  // its rows (lib/settings.ts PARTS, pageParts), and hides the rest of them by the index (lib/pagerows.ts), so each row is the same row it
  // was; a section whose rows all moved isn't listed, and its id opens where they went (lib/settings.ts placeOf).
  import { onMount, tick, untrack } from 'svelte';
  import { fade, slide } from 'svelte/transition';
  import HoldButton from './HoldButton.svelte';
  import Icon from './Icon.svelte';
  import IslandLook from './IslandLook.svelte';
  import PairCode from './PairCode.svelte';
  import QuietRows from './QuietRows.svelte'; // Do Not Disturb's quiet hours and pause (PROTOCOL 33)
  import Sheet from './Sheet.svelte';
  import DevFlowSettings from './DevFlowSettings.svelte'; // --- developer flow (PROTOCOL 28) ---
  import CodingSettings from './CodingSettings.svelte'; // Coding mode (PROTOCOL 53)
  import ControlScreenSettings from './ControlScreenSettings.svelte'; // the control screen (PROTOCOL 55)
  import SaverSettings from './SaverSettings.svelte'; // Orbit power saver (PROTOCOL 18)
  import { saver as saverState } from '../lib/saver.svelte';
  import HomeSettings from './HomeSettings.svelte'; // Home: smart devices and cameras (PROTOCOL 54)
  import CommandsSettings from './CommandsSettings.svelte'; // Commands: saved commands a phone can run (PROTOCOL 57)
  import VoiceSettings from './VoiceSettings.svelte'; // voice commands (PROTOCOL 49)
  import ClipSettings from './ClipSettings.svelte'; // PROTOCOL 27
  import ScreenshotSettings from './ScreenshotSettings.svelte'; // PROTOCOL 29
  import PermsSettings from './PermsSettings.svelte'; // every permission of every paired device, OS permissions
  import NotesSettings from './NotesSettings.svelte'; // Orbit Notes (docs/NOTES.md)
  import AgentSettings from './AgentSettings.svelte'; // AI agents (docs/NOTES.md 6)
  import PhoneAppSettings from './PhoneAppSettings.svelte'; // where phone apps open (PROTOCOL 24)
  import PhoneControlSettings from './PhoneControlSettings.svelte'; // how this PC controls each phone (CTRL-CONTRACT)
  import ShareMouse from './ShareMouse.svelte'; // Shared mouse and keyboard (SHARE-CONTRACT)
  import { PAUSE_HOURS, hoursLabel, pausedText, privacyLine } from '../lib/privacy';
  import { loadPrivacy, pause, priv, resume, setPrivacy, setPrivacyAuto, turnOff, turnOn } from '../lib/privacy.svelte'; // Privacy mode, Pause Orbit
  import { api, enc, post, type ApiError } from '../lib/api';
  import { lockModeOf } from '../lib/boot';
  import { normCode, validNewPin } from '../lib/core';
  import { cleanDevices } from '../lib/events';
  import { KIND_ICON, KIND_LABEL, TRUST_TEXT, ago, kindIcon, nameOf, pairedTitle, trustHint } from '../lib/devices';
  import { hotkeyKeys } from '../lib/host';
  import { setQuickKey } from '../lib/palette.svelte'; // the palette's "opens this from anywhere"
  import { levelOf, loadPaired, pairedState, renamePaired, revoke, setTrust } from '../lib/paired.svelte';
  import { host, session } from '../lib/session.svelte';
  import { allowLan, applyConfig, byId, devices, live, loadDevices, mods, now, openUrl, selfId } from '../lib/store.svelte';
  import { RING_CHOICES, RING_SAID, SIDES, SIDE_TITLES, dndNote, islandOf, mediaNote, snoozeText, ringChoice, ringPatch, snoozeUntil, syncDevices, syncOf, type SnoozeKind } from '../lib/sync';
  import { openGuide, openSheet, reduced, toast, ui } from '../lib/ui.svelte';
  import { ASK_WHY, AWAY_HOW, NEEDS_TS, awayOn, homeAsk, homeName, useLine } from '../lib/homefirst'; // 5.1 home first
  import { answerHome } from '../lib/away.svelte';
  import type { Config, Device, Paired } from '../lib/types';
  import { PALETTES, applyTheme, paletteColor, sysAccent, themeOf, type ThemeMode } from '../lib/theme.svelte'; // PROTOCOL 34
  import { CATS, DEFAULT_CAT, GROUPS, catOff, groupLabel, featurePage, hereOf, homeOf, itemOff, keyShown, labelled, offPlace, lanPCCode, pageFeature, pageMarks, pagePlan, placeOf, reflowText, searchPages, sectionGone, settingsItems, trustedWith, withoutNetwork, type SettingsItem } from '../lib/settings';
  import { MAX_POPUP_APPS, popupsOf, type Popups } from '../lib/popups'; // PROTOCOL 33
  import LauncherOpens from './LauncherOpens.svelte'; // the shortcut opens voice (PROTOCOL 49.20)
  import { WAKE_MODES, meetingOf, wakeModeOf, wakeModePatch } from '../lib/calendar'; // meeting reminders (PROTOCOL 25.1), wake-up modes (39)
  import { DND_CALLS, MAX_DND_APPS, dndPrefsOf, filterApps, normApps, type DNDPrefs, type PhoneApp } from '../lib/dnd'; // Do Not Disturb
  import { markRows } from '../lib/pagerows'; // which rows of the open page show
  import { basicItems, catAdvanced } from '../lib/advanced'; // Advanced settings: what only it shows
  import { adv, setAdvanced } from '../lib/advanced.svelte';
  import FeaturesSettings from './FeaturesSettings.svelte'; // Settings → Features (PROTOCOL 48.5)
  import FeaturePage from './FeaturePage.svelte'; // a feature's own page, with all of its settings
  import { feats, flipFeature, master, masters, onPage, offNow, setFeature, switchShown } from '../lib/features.svelte';
  import { FEATURE_ICON, FEATURE_UI, offOf } from '../lib/features';
  import { FEATURE_GROUPS, groupOf, isOn, partWords, setsUp, shownHere, sidebar } from '../lib/featuregroups'; // feature pages, their groups, the sidebar

  let cfg = $state<Config | null>(null), cfgErr = $state('');
  let conn = $state<any>(null), hidden = $state<Device[] | null>(null), shell = $state<any>(null);
  let agents = $state<any[] | null>(null), agentErr = $state(''), pairWith = $state(''), agentCode = $state(''), agentMsg = $state(''), agentBusy = $state(false);
  let name = $state('');
  const ms = (n: number) => (reduced() ? 0 : n);

  async function load() {
    try { cfg = await api('/api/config'); name = String(cfg?.name || ''); applyConfig(cfg); } catch (e) { cfgErr = (e as Error).message; }
    api('/api/devices?all=1').then((r) => { hidden = cleanDevices(r.devices).filter((d) => d.hidden); }).catch(() => { hidden = []; }); // ids deduped: the list is keyed by id
    api('/api/connections', { timeout: 8000 }).then((r) => (conn = r)).catch(() => (conn = { error: true }));
    api('/api/app/shell').then((r) => { shell = r; setQuickKey(r); }).catch(() => {}); // the global hotkeys' names and state (shell.go)
    api('/api/pair/agents').then((r) => (agents = Array.isArray(r.agents) ? r.agents : [])).catch((e) => { agents = []; agentErr = e.message; });
    loadPaired();
  }

  async function put(patch: Record<string, unknown>, msg = '') {
    const before = cfg;
    cfg = { ...cfg, ...patch } as Config;
    try {
      const c = await api('/api/config', { method: 'PUT', body: patch });
      cfg = { ...cfg, ...(c && typeof c === 'object' ? c : {}) };
      applyConfig(patch);
      if (msg) toast(msg);
    } catch (e) { cfg = before; toast((e as Error).message, { error: true }); }
  }
  const refreshConn = () => setTimeout(() => api('/api/connections').then((r) => (conn = r)).catch(() => {}), 1500);
  // PROTOCOL 20.8: "lan" is replaced whole by PUT /api/config, so send the current object with the change
  async function setHomeFull(on: boolean) {
    await put({ lan: { ...cfg!.lan!, full: on } }, on ? 'Full access on your trusted home network' : 'Full access off');
    refreshConn();
  }
  async function trustNetwork(n: string) {
    const lan = cfg!.lan!;
    await put({ lan: { ...lan, networks: trustedWith(lan.networks, n, conn?.lan?.legacy) } }, 'Network trusted');
    refreshConn();
  }
  // several home networks (PROTOCOL 20.1): "Trust this network" adds the current one; each can get a label or go
  let netEdit = $state(''), netLabel = $state('');
  async function labelNetwork(e: SubmitEvent, n: string) {
    e.preventDefault();
    const lan = cfg!.lan!;
    await put({ lan: { ...lan, labels: labelled(lan.labels, n, netLabel) } }, 'Network renamed');
    netEdit = '';
    refreshConn();
  }
  async function forgetNetwork(n: string) {
    const lan = cfg!.lan!;
    await put({ lan: { ...lan, ...withoutNetwork(lan.networks, lan.labels, n) } }, 'Network removed');
    refreshConn();
  }
  // the Home network switch (5.1): lanAuto (the default) or enabled or full is on; off turns all three off
  const homeOn = () => (cfg?.lan ? cfg.lanAuto !== false || cfg.lan.enabled === true || cfg.lan.full === true : null);
  async function setHomeOn(on: boolean) {
    await put({ lanAuto: on, lan: { ...cfg!.lan!, enabled: on, ...(on ? {} : { full: false }) } }, on ? 'Home network on' : 'Home network off');
    refreshConn();
  }
  // "Use ‘<Wi-Fi>’ as your home network?": the quiet card for people updating (asked once per network)
  let askBusy = $state(false);
  async function answer(tag: string, home: boolean) {
    askBusy = true;
    const e = await answerHome(tag, home);
    askBusy = false;
    if (e) toast(e, { error: true }); else { toast(home ? 'Home network saved' : 'Orbit won’t ask about this network again'); refreshConn(); load(); }
  }
  const m = $derived(mods());
  const hotkey = $derived(shell?.supported && shell.hotkeyOn && !shell.hotkeyError ? hotkeyKeys(shell.hotkey) : []);
  // ---- quick search: the launcher window a global hotkey opens over any app (PROTOCOL 23.4, shell.go) ----
  type QuickKey = { id: string; name: string };
  type Quick = { supported: boolean; on: boolean; key: string; name: string; error?: string; keys: QuickKey[] };
  const quick = $derived.by((): Quick | null => {
    const l = shell?.launcher;
    if (!l || typeof l !== 'object' || !l.supported) return null;
    return { supported: true, on: !!l.on, key: typeof l.key === 'string' ? l.key : '', name: typeof l.name === 'string' ? l.name : '',
      error: typeof l.error === 'string' ? l.error : '', keys: (Array.isArray(l.keys) ? l.keys : []).filter((k: QuickKey) => k && typeof k.id === 'string' && typeof k.name === 'string') };
  });
  const quickKeys = $derived(quick?.on && !quick.error ? hotkeyKeys(quick.name) : []);
  async function putShell(patch: { launcherOn?: boolean; launcherKey?: string }, msg: (r: any) => string) {
    const before = shell;
    if (shell?.launcher) shell = { ...shell, launcher: { ...shell.launcher, ...('launcherOn' in patch ? { on: patch.launcherOn } : {}), ...('launcherKey' in patch ? { key: patch.launcherKey } : {}) } };
    try {
      const r = await api('/api/app/shell', { method: 'PUT', body: patch });
      shell = r;
      setQuickKey(r);
      toast(r?.launcher?.on && r.launcher.error ? r.launcher.error : msg(r), { error: !!(r?.launcher?.on && r.launcher.error) });
    } catch (e) { shell = before; toast((e as Error).message, { error: true }); }
  }
  const setQuick = (v: boolean) => putShell({ launcherOn: v }, () => `Quick search ${v ? 'on' : 'off'}`);
  const setScreen = (v: boolean) => put({ labs: { ...(cfg?.labs || {}), screen: v } }, v ? 'Screen view on' : 'Screen view off');
  const setModule = (k: 'calls' | 'notifications' | 'remote', on: boolean) =>
    put({ modules: { calls: m.calls, notifications: m.notifications, remote: m.remote, [k]: on } }, `${k === 'calls' ? 'Calls' : k === 'notifications' ? 'Notifications' : 'Remote control'} ${on ? 'on' : 'off'}`);

  // ---- sync + media island (docs/SYNC.md 1) ----
  const sy = $derived(syncOf(cfg || live.config));
  const isl = $derived(islandOf(cfg || live.config));
  const ring = $derived(ringChoice(isl)); // where the battery ring shows (SYNC 2e)

  // Features whose own switch is a row here: on the feature's page that row isn't drawn; the page's top switch is it,
  // with its lines (lib/features.svelte.ts master, FEATURE_UI.master)
  master('calls', () => ({ on: m.calls, flip: () => setModule('calls', !m.calls), line: callsLine }));
  master('notifications', () => ({ on: m.notifications, flip: () => setModule('notifications', !m.notifications) }));
  master('remote', () => ({ on: m.remote, flip: () => setModule('remote', !m.remote), line: remoteLine }));
  master('screen', () => ({ on: m.screen, flip: () => setScreen(!m.screen), line: screenLine }));
  master('island', () => ({ on: isl.media, flip: () => setIsland({ media: !isl.media }), line: islandLine }));
  master('quick-search', () => quick && { on: quick.on, flip: () => setQuick(!quick.on), line: quickLine });
  const ringNote = $derived(
    ring === 'taskbar' ? 'Orbit’s taskbar icon becomes the ring, with an arc per device. Point at it to see levels. Windows only.'
    : ring === 'off' ? 'No battery ring anywhere.'
    : !isl.media ? 'Shows on the media island, which is off.'
    : 'One ring at the island’s right, with an arc per device: phones, this PC, earbuds. Point at it to see levels.');
  const snz = $derived(snoozeText(isl.snoozeUntil, new Date(now())));
  const syncDevs = $derived(syncDevices(devices(), selfId()));
  const setSync = (k: 'media' | 'dnd', on: boolean) =>
    put({ sync: { media: sy.media, dnd: sy.dnd, [k]: on } }, `${k === 'media' ? 'Media sync' : 'Do Not Disturb sync'} ${on ? 'on' : 'off'}`);
  const setIsland = (patch: Record<string, unknown>, msg = '') => put({ island: { ...isl, ...patch } }, msg);
  const snooze = (k: SnoozeKind) => setIsland({ snoozeUntil: snoozeUntil(k) }, 'Media island snoozed');
  const devName = (id: string) => { const d = byId(id); return d ? nameOf(d) : id; };
  // --- meeting reminders (PROTOCOL 25.1) ---
  const meet = $derived(meetingOf(cfg || live.config));
  const setMeet = (patch: { meetings?: boolean; meetingLead?: number }, msg: string) => setIsland({ meetings: meet.meetings, meetingLead: meet.lead, ...patch }, msg);
  // --- end meeting reminders ---
  // --- Do Not Disturb: what still gets through (PROTOCOL 33) ---
  const dp = $derived(dndPrefsOf(cfg || live.config));
  let fApps = $state<PhoneApp[] | null>(null), fQ = $state(''); // the phones' apps, for both app lists
  const fList = $derived(filterApps(fApps || [], fQ, dp.allowApps));
  const setDND = (patch: Partial<DNDPrefs>, msg = '') => put({ dnd: { ...dp, ...patch } }, msg);
  function toggleApp(a: PhoneApp) {
    const on = dp.allowApps.includes(a.pkg);
    if (!on && dp.allowApps.length >= MAX_DND_APPS) { toast(`You can add up to ${MAX_DND_APPS} apps`, { error: true }); return; }
    setDND({ allowApps: on ? dp.allowApps.filter((p) => p !== a.pkg) : [...dp.allowApps, a.pkg] }, `${a.app} ${on ? 'waits during Do Not Disturb' : 'gets through Do Not Disturb'}`);
  }
  onMount(() => { api('/api/dnd/apps', { timeout: 8000 }).then((r) => { fApps = normApps(r.apps); }).catch(() => { fApps = []; }); });
  // --- end Do Not Disturb ---
  // --- wake me before meetings (PROTOCOL 39) ---
  type Wake = { off: boolean; nudge: number; call: number; last: number; awayAfter: number; priority: boolean; workCall: boolean; workWords: string[] };
  let wake = $state<Wake | null>(null), wakeWords = $state('');
  onMount(() => { api('/api/meeting-wake', { timeout: 8000 }).then((r: Wake) => { wake = r; wakeWords = (r.workWords || []).join(', '); }).catch(() => { /* an older Orbit */ }); });
  async function setWake(patch: Partial<Wake>, msg: string) {
    if (!wake) return;
    const before = wake;
    wake = { ...wake, ...patch };
    try { const r: Wake = await api('/api/meeting-wake', { method: 'PUT', body: wake }); wake = r; wakeWords = (r.workWords || []).join(', '); toast(msg); }
    catch (e) { wake = before; toast((e as Error).message, { error: true }); }
  }
  const wakeSteps = [
    { k: 'nudge', label: 'Ask if I’m ready', sub: `On ${host.here} and your phones`, opts: [0, 10, 15, 30, 45, 60] },
    { k: 'call', label: 'Call me unless I’m ready', sub: `Also when ${host.here} is idle`, opts: [0, 5, 10, 15, 20, 30] },
    { k: 'last', label: `Call again if ${host.here} is still idle`, sub: 'The last call', opts: [0, 1, 2, 3, 5] },
  ] as const;
  // --- end wake me before meetings ---
  // --- appearance (PROTOCOL 34) ---
  const th = $derived(themeOf(cfg || live.config));
  function setTheme(patch: { mode?: ThemeMode; palette?: string }, msg: string) {
    const next = { ...th, ...patch };
    applyTheme(next); // at once, before the round trip
    put({ theme: next }, msg);
  }
  // --- end appearance ---
  // --- pop-ups: which phone notifications also show in Windows' own list (PROTOCOL 33) ---
  const pop = $derived(popupsOf((cfg || live.config)?.popups));
  let pQ = $state('');
  const pList = $derived(filterApps(fApps || [], pQ, pop.apps));
  const setPopups = (patch: Partial<Popups>, msg = '') => put({ popups: { ...pop, ...patch } }, msg);
  function togglePopApp(a: PhoneApp) {
    const on = pop.apps.includes(a.pkg);
    if (!on && pop.apps.length >= MAX_POPUP_APPS) { toast(`You can add up to ${MAX_POPUP_APPS} apps`, { error: true }); return; }
    setPopups({ apps: on ? pop.apps.filter((p) => p !== a.pkg) : [...pop.apps, a.pkg] }, `${a.app} ${on ? 'stays in Orbit' : pop.inOrbitOnly ? 'can pop up' : 'always pops up'}`);
  }
  // --- end pop-ups ---

  // ---- paired ----
  let renaming = $state(''), label = $state('');
  async function saveLabel(e: SubmitEvent, p: Paired) {
    e.preventDefault();
    if (label.trim() && (await renamePaired(p, label.trim()))) { renaming = ''; loadDevices(); }
  }

  // ---- other PCs ----
  // id "" = a PC on the home network: the 16-character code finds it and checks its key (PROTOCOL 20.1b)
  async function pairAgent(e: SubmitEvent, id: string) {
    e.preventDefault();
    const code = id ? normCode(agentCode) : lanPCCode(agentCode);
    if (!code) { agentMsg = id ? 'Enter the 8-character code, like ABCD-EFGH.' : 'Enter the 16-character code, like ABCD-EFGH-JKMN-PQRS.'; return; }
    agentBusy = true;
    try {
      const dv = await post('/api/pair/agent', id ? { id, code } : { code }, { timeout: 15000 });
      toast(`Paired with ${dv.name || 'that PC'}`);
      pairWith = '';
      agentCode = '';
      loadPaired();
      loadDevices(true);
      api('/api/pair/agents').then((r) => (agents = r.agents || [])).catch(() => {});
    } catch (err) {
      const s = (err as ApiError).status;
      agentMsg = s === 401 ? 'That code didn’t work. Codes expire after 5 minutes. Check the code on that PC and try again.' : (err as Error).message;
    }
    agentBusy = false;
  }

  // ---- app lock ----
  const lockMode = $derived(lockModeOf(cfg?.lock?.mode) || 'off');
  let lockEdit = $state(''), pin = $state(''), pin2 = $state(''), lockErr = $state('');
  async function putLock(body: Record<string, unknown>) {
    const r = await api('/api/app/lock', { method: 'PUT', body });
    cfg = { ...cfg, lock: { mode: r.mode || body.mode } } as Config;
    session.lockMode = lockModeOf(cfg.lock?.mode);
    if (body.pin) session.mustChangePin = false;
    lockEdit = '';
    toast(session.lockMode ? (body.pin ? 'PIN saved' : 'Orbit lock on') : 'Orbit lock off');
  }
  async function setLock(v: string) {
    if (v === (lockEdit || lockMode)) return;
    if (v !== 'off' && (lockMode === 'off' || session.mustChangePin)) { lockEdit = v; lockErr = ''; return; }
    try { await putLock({ mode: v }); } catch (e) {
      if (/PIN/i.test((e as Error).message) && v !== 'off') lockEdit = v;
      toast((e as Error).message, { error: true });
    }
  }
  async function saveLock(e: SubmitEvent) {
    e.preventDefault();
    if (!validNewPin(pin)) { lockErr = 'Enter a PIN of 6 to 16 digits.'; return; }
    if (pin !== pin2) { lockErr = 'The PINs don’t match. Enter the same PIN twice.'; return; }
    try { await putLock({ mode: lockEdit || lockMode, pin }); pin = pin2 = ''; } catch (err) { lockErr = (err as Error).message; }
  }

  async function unhide(d: Device) {
    try { await api(`/api/devices/${enc(d.id)}`, { method: 'PATCH', body: { hidden: false } }); hidden = (hidden || []).filter((x) => x.id !== d.id); loadDevices(); toast(`${nameOf(d)} is back on Home`); }
    catch (e) { toast((e as Error).message, { error: true }); }
  }

  onMount(load);

  // ---- privacy mode and pause (lib/privacy.svelte.ts): fresh each time Settings opens ----
  let privTried = $state(false);
  onMount(() => { loadPrivacy(true).then(() => (privTried = true)); });

  // ---- admin mode for screen sharing (GET|PUT /api/screen/admin; Windows). The first "on" waits for this PC's
  // one-time administrator prompt, so the PUT may take up to a minute. The admin password (POST
  // /api/screen/admin/password) is typed in a window Windows opens as administrator, never on this page. ----
  type Admin = { supported: boolean; installed: boolean; on: boolean; password: boolean; error: string };
  let admin = $state<Admin | null>(null), adminBusy = $state(false), adminErr = $state('');
  const adminOf = (r: any): Admin | null => (r && typeof r === 'object' && typeof r.supported === 'boolean'
    ? { supported: r.supported, installed: !!r.installed, on: !!r.on, password: r.password !== false, error: typeof r.error === 'string' ? r.error : '' } : null);
  onMount(() => { api('/api/screen/admin', { timeout: 8000 }).then((r) => { admin = adminOf(r); }).catch(() => { /* an older Orbit */ }); });
  async function setAdmin(on: boolean) {
    if (!admin || adminBusy) return;
    adminBusy = true;
    adminErr = '';
    try {
      const a = adminOf(await api('/api/screen/admin', { method: 'PUT', body: { on }, timeout: 90000 }));
      if (a) admin = a;
      if (!a?.error) toast(a?.on ? 'Admin mode on' : 'Admin mode off');
    } catch (e) { adminErr = (e as Error).message; }
    finally { adminBusy = false; }
  }
  async function setAdminPassword() {
    if (!admin || adminBusy) return;
    adminBusy = true;
    adminErr = '';
    try {
      const a = adminOf(await api('/api/screen/admin/password', { method: 'POST', timeout: 90000 }));
      if (a) admin = a;
      if (!a?.error) toast('Admin password saved');
    } catch (e) { adminErr = (e as Error).message; }
    finally { adminBusy = false; }
  }
  // DELETE /api/screen/admin: Windows asks for permission, then the helper and its task are removed.
  async function removeAdmin() {
    if (!admin || adminBusy) return;
    adminBusy = true;
    adminErr = '';
    try {
      const a = adminOf(await api('/api/screen/admin', { method: 'DELETE', timeout: 90000 }));
      if (a) admin = a;
      if (!a?.error) toast('Admin mode removed');
    } catch (e) { adminErr = (e as Error).message; }
    finally { adminBusy = false; }
  }

  // ---- categories, search, deep links ----
  const WIDE = '(min-width: 680px)';
  let wide = $state(typeof matchMedia === 'function' && matchMedia(WIDE).matches);
  // cat: the page open, a section's id or "feature:<id>" (lib/settings.ts); Features unless a deep link names one (also
  // on a narrow window, where Back shows the list)
  let cat = $state(untrack(() => ui.sheetArg) ? '' : DEFAULT_CAT), q = $state('');
  let root = $state<HTMLElement>(), pane = $state<HTMLElement>(), qEl = $state<HTMLInputElement>();
  const allItems = $derived(settingsItems(host));
  // Advanced settings off (About): the advanced rows hide and search leaves them out (lib/advanced.ts)
  const items = $derived(basicItems(allItems, adv.on));
  const here = $derived(hereOf(host)); // the features this computer has: each has a page
  const shown = $derived(cat || (wide ? DEFAULT_CAT : '')); // narrow + '' = the category list
  const fid = $derived(pageFeature(shown)); // a (shown) feature's page is open
  const shownList = $derived(shownHere(host.os));
  const feature = $derived(fid ? shownList.find((f) => f.id === fid) : undefined);
  const cur = $derived(fid ? (feature ? { id: shown, label: feature.name, icon: feature.icon } : undefined) : CATS.find((c) => c.id === shown));
  // the feature whose page is open, and its parts here: a page of one part hands its master row's switch to the top
  $effect.pre(() => { feats.page = fid && feature ? fid : ''; feats.parts = fid && feature ? feature.parts : []; });
  const single = $derived(!!feature && feature.parts.length === 1); // a page of one part: the top switch is that part's
  const plan = $derived(pagePlan(shown, items, here));
  const found = $derived(searchPages(q, items, here));
  const scroller = () => root?.closest<HTMLElement>('.body');
  // a page's name and icon in the sidebar and search: a section's, or its feature's
  const pageName = (page: string) => { const f = pageFeature(page); const x = f ? shownList.find((y) => y.id === f) : undefined; return f ? x?.name || f : CATS.find((c) => c.id === page)?.label || page; };
  const pageIcon = (page: string) => { const f = pageFeature(page); return f ? shownList.find((y) => y.id === f)?.icon || FEATURE_ICON[f] || 'other' : CATS.find((c) => c.id === page)?.icon || 'settings'; };

  // features turned off (Settings → Features): their rows hide, a section of nothing else isn't listed
  const off = $derived(offNow());
  // the sidebar's features: those that are on, under their groups (lib/featuregroups.ts sidebar)
  const side = $derived(sidebar(host.os, off));
  // the sidebar marks the page open: a feature's own entry when it lists it, else Features
  const navAt = $derived(fid && !side.some((g) => g.features.some((f) => f.id === fid)) ? 'features' : shown);
  // a section whose rows all moved to feature pages isn't listed
  const listed = (id: string) => id === cat || !sectionGone(id, allItems, here) && !catOff(id, allItems, off) && (adv.on || !catAdvanced(id, allItems));
  // applyNow marks the open page's rows: a feature's that is off hides, a section hides the rows that moved to feature
  // pages, and a feature's page keeps only its own (lib/pagerows.ts).
  function applyNow() {
    const pb = pane?.querySelector<HTMLElement>('.pb');
    if (!pb) return;
    const m = pageMarks(shown, allItems, here, offNow(), host.os, adv.on); // the only rows that hide (lib/settings.ts)
    markRows(pb, m.off, m.keep, m.title);
  }
  $effect(() => { if (pane) applyNow(); }); // again when the page or what's off changes
  // rows come and go with their settings (a switch shows its details, a page loads its rows): mark them before they paint
  $effect(() => {
    if (!pane) return;
    const mo = new MutationObserver(applyNow);
    mo.observe(pane, { childList: true, subtree: true, attributes: true, attributeFilter: ['id', 'data-anchor'] });
    return () => mo.disconnect();
  });

  // a row of a part that is off opens its feature's page at the part's switch (lib/settings.ts offPlace)
  function go(id: string, anchor = '') {
    const it = anchor ? allItems.find((i) => i.anchor === anchor) : undefined;
    if (it && itemOff(it, off)) ({ page: id, anchor } = offPlace(it.feat!, here));
    const from = cat;
    cat = id;
    tick().then(async () => {
      applyNow();
      let el = anchor && anchor !== id ? document.getElementById(`s-${anchor}`) : null;
      // a row that comes with its settings (voice, Ask Claude load theirs when the page opens): wait a moment for it
      for (let i = 0; !el && anchor && anchor !== id && i < 12; i++) {
        await new Promise((r) => setTimeout(r, 150));
        if (cat !== id) return;
        el = document.getElementById(`s-${anchor}`);
        if (el) applyNow();
      }
      if (el) {
        reveal(el);
        if (pageFeature(from) && anchor === `feature-${pageFeature(from)}`) el.querySelector<HTMLElement>('.go, .add')?.focus({ preventScroll: true }); // back from its page (a feature that's off: its card)
        return;
      }
      scroller()?.scrollTo({ top: 0 });
      if (pageFeature(id)) pane?.querySelector<HTMLElement>('[data-page-head]')?.focus({ preventScroll: true }); // a feature's page: its name
      else if (!id && from) root?.querySelector<HTMLElement>(`[data-cat="${from}"]`)?.focus({ preventScroll: true }); // back to the list
      else if (id && !wide) pane?.focus({ preventScroll: true });
    });
  }
  // jump: open whatever a deep link names (a page, an old section, a row), where it is now (lib/settings.ts placeOf)
  function jump(to: string) {
    const p = placeOf(to, allItems, here);
    if (p.page) go(p.page, p.anchor);
  }
  // open: a search result, on the page it's on now; a feature's row on the Features page opens the feature's page
  function open(it: SettingsItem) {
    const f = it.cat === 'features' && it.anchor?.startsWith('feature-') ? it.anchor.slice(8) : '';
    if (f && shownList.some((x) => x.id === f)) go(featurePage(f));
    else go(homeOf(it, here), it.anchor || '');
  }
  // back from a feature's page: the Features page, at that feature's row
  const backToFeatures = () => go('features', `feature-${fid}`);
  // a feature switched anywhere may change settings this page read (calls, the island, Quick search…): read them again
  let offSeen = '';
  $effect(() => {
    const k = [...offOf(live.config)].sort().join();
    untrack(() => {
      if (offSeen && k !== offSeen) api('/api/config').then((c) => { cfg = c; }).catch(() => {});
      offSeen = k || ' ';
    });
  });
  let flashT = 0;
  function reveal(el: HTMLElement) {
    const h = el.matches('h3');
    const box = h ? (el.nextElementSibling as HTMLElement | null) || el : el.closest<HTMLElement>('.row') || el;
    el.scrollIntoView({ block: h ? 'start' : 'center', behavior: reduced() ? 'auto' : 'smooth' });
    root?.querySelectorAll('.flash').forEach((x) => x.classList.remove('flash'));
    box.classList.add('flash');
    clearTimeout(flashT);
    flashT = window.setTimeout(() => box.classList.remove('flash'), 1600);
  }
  function first(e: KeyboardEvent) { // Enter in the search opens the first match
    if (e.key !== 'Enter' || !found.length) return;
    e.preventDefault();
    const h = found[0], it = h.items[0];
    if (it) open(it);
    else go(h.page);
  }
  function navVal(id: string) { // the narrow list shows a few current values, like a phone's settings
    if (id === 'paired') return !pairedState.list ? '' : pairedState.list.length ? String(pairedState.list.length) : 'None';
    if (id === 'privacy') return !priv.v ? '' : priv.v.off ? 'Orbit is off' : priv.v.paused ? 'Paused' : priv.v.on ? 'On' : 'Off';
    if (id === 'saver') return saverState.on ? 'On' : 'Off';
    if (id === 'lock') return !cfg ? '' : lockMode === 'pin' ? 'PIN' : lockMode === 'hello' ? host.helloShort : 'Off';
    if (id === 'look') return th.mode === 'system' ? 'System' : th.mode === 'dark' ? 'Dark' : 'Light';
    if (id === 'about') return session.boot?.version || '';
    if (id === 'features') return `${shownList.filter((f) => isOn(f, off)).length} on`;
    return '';
  }
  // navKey: the arrow keys move through the sidebar's entries (Tab does too), Home and End to the first and last
  function navKey(e: KeyboardEvent) {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
    const all = [...(root?.querySelectorAll<HTMLElement>('.nav .ni') || [])];
    const i = all.indexOf(e.currentTarget as HTMLElement);
    if (i < 0 || !all.length) return;
    e.preventDefault();
    const j = e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1 : Math.min(all.length - 1, Math.max(0, i + (e.key === 'ArrowDown' ? 1 : -1)));
    all[j].focus();
  }
  // Capture phase: runs before App's Esc (close the sheet), which skips a handled key.
  function onKey(e: KeyboardEvent) {
    if (ui.palette || ui.notifs || ui.sheet !== 'settings' || e.defaultPrevented) return;
    const t = e.target as HTMLElement | null;
    const typing = !!t && (t.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName));
    if (e.key === '/' && !typing && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      if (!wide) cat = '';
      tick().then(() => qEl?.focus());
      return;
    }
    if (e.key !== 'Escape') return;
    if (t === qEl && q) { e.preventDefault(); q = ''; return; }
    if (fid) { e.preventDefault(); backToFeatures(); return; } // a feature's page: back to Features
    if (!wide && cat) { e.preventDefault(); go(''); }
  }
  onMount(() => {
    const mq = matchMedia(WIDE);
    const w = () => { wide = mq.matches; };
    mq.addEventListener('change', w);
    addEventListener('keydown', onKey, true);
    return () => { mq.removeEventListener('change', w); removeEventListener('keydown', onKey, true); clearTimeout(flashT); feats.reveal = ''; };
  });
  // A deep link, also while Settings is open (the palette's "Permissions" over Settings).
  $effect(() => {
    const to = ui.sheetArg;
    untrack(() => {
      // where it is now: an old section opens the feature page that took its rows (lib/settings.ts placeOf)
      const p = placeOf(to, allItems, here);
      if (!p.page) return;
      const it = p.anchor ? allItems.find((i) => i.anchor === p.anchor) : undefined;
      if (it && itemOff(it, off)) { const o = offPlace(it.feat!, here); cat = o.page; setTimeout(() => go(o.page, o.anchor), 120); return; }
      cat = p.page;
      if (p.anchor || pageFeature(p.page)) setTimeout(() => go(p.page, p.anchor), 120); // after the sheet slides in
    });
  });
  // About → Open-source licences: the third-party notices and the GPL, embedded in the agent (GET /api/app/licences).
  const SOURCE_URL = 'https://github.com/pyANSH/Orbit';
  // About → Privacy: the privacy page in the repository (PRIVACY.md).
  const PRIVACY_URL = 'https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md';
  let licences = $state<{ notices: string; licence: string } | null>(null), licShown = $state<'notices' | 'licence' | null>(null);
  async function showLicence(which: 'notices' | 'licence') {
    if (licShown === which) { licShown = null; return; }
    try { licences ??= await api<{ notices: string; licence: string }>('/api/app/licences'); licShown = which; }
    catch (e) { toast((e as ApiError).message, { error: true }); }
  }
</script>

{#snippet sw(on: boolean, label: string, onchange: (v: boolean) => void, disabled = false)}
  <button type="button" class="switch" role="switch" aria-checked={on} aria-label={label} {disabled} onclick={() => onchange(!on)}></button>
{/snippet}

<Sheet title={!wide && cur ? (fid ? 'Features' : cur.label) : 'Settings'} onback={!wide && cur ? () => (fid ? backToFeatures() : go('')) : undefined} wide={wide}>
  <div class="st" class:wide bind:this={root}>
    {#if wide || !cur}
      <nav class="nav" aria-label="Settings">
        <div class="sq">
          <Icon name="search" size={16} />
          <input class="input" type="search" placeholder="Search settings" aria-label="Search settings" autocomplete="off" spellcheck="false"
            bind:value={q} bind:this={qEl} onkeydown={first} />
          {#if !q}<kbd aria-hidden="true">/</kbd>{/if}
        </div>
        {#if q.trim()}
          {#if !found.length}<p class="hint none">No settings match “{q.trim()}”. Try another word.</p>
          {:else}
            <div class="nl" role="group" aria-label="Matching settings">
              {#each found as h (h.page)}<!-- by the page each setting is on now: its section, or its feature's page -->
                {@render navItem(h.page, pageName(h.page), pageIcon(h.page))}
                {#each h.items as it, i (i)}
                  {#if itemOff(it, off)}<!-- its feature is off: the row is hidden, so the result opens the feature's page, which shows its switch -->
                    <button type="button" class="ni sub press" onclick={() => open(it)}><span class="grow">{it.label}</span><small class="tag">Turned off in Features</small></button>
                  {:else}
                  <button type="button" class="ni sub press" onclick={() => open(it)}><span class="grow">{it.label}</span></button>
                  {/if}
                {/each}
              {/each}
            </div>
          {/if}
        {:else}
          {#each GROUPS as g (g.id)}
            {@const cs = CATS.filter((c) => c.group === g.id && listed(c.id))}
            {#if cs.length}
            <div class="ng" class:end={g.id === 'end'}>
              {#if g.label}<h3 class="label">{groupLabel(g.id, host)}</h3>{/if}
              <div class="nl">{#each cs as c (c.id)}{@render navItem(c.id, c.label, c.icon)}{/each}</div>
            </div>
            {/if}
            {#if g.id === ''}<!-- under Features: the features that are on, by group, each opening its page (off ones aren't listed) -->
              {#each side as sg (sg.id)}
                <div class="ng fg" role="group" aria-labelledby="sg-{sg.id}">
                  <h3 class="label gl" id="sg-{sg.id}">{sg.name}</h3>
                  <div class="nl">{#each sg.features as f (f.id)}{@render navItem(featurePage(f.id), f.name, f.icon, true)}{/each}</div>
                </div>
              {/each}
            {/if}
          {/each}
        {/if}
      </nav>
    {/if}

    {#if cur}
      <section class="pane" tabindex="-1" aria-label={cur.label} bind:this={pane}>
        {#if fid && feature}
          {@const one = feature.parts[0]}
          {#if single}<!-- one part here: the top switch is that part's (its master row's, when it has one) -->
            <FeaturePage name={feature.name} line={feature.line} icon={cur.icon} group={FEATURE_GROUPS.find((g) => g.id === groupOf(fid))?.name} on={!off.has(one)} busy={feats.busy === one} setup={!!FEATURE_UI[one]?.setup} {wide}
              anchor={FEATURE_UI[one]?.master} sw={masters[one]}
              onback={backToFeatures} onflip={(v) => flipFeature(one, feature.name, v, jump)}>{@render body()}</FeaturePage>
          {:else}<!-- several: the whole feature's switch on top, each part's own above its rows -->
            <FeaturePage name={feature.name} line={feature.line} icon={cur.icon} group={FEATURE_GROUPS.find((g) => g.id === groupOf(fid))?.name} on={isOn(feature, off)} busy={feature.parts.includes(feats.busy)} setup={setsUp(feature)} several {wide}
              onback={backToFeatures} onflip={(v) => switchShown(feature, v, jump)}>{@render body()}</FeaturePage>
          {/if}
        {:else}
          {#if wide}<h2 class="pt">{cur.label}</h2>{/if}
          {@render body()}
        {/if}
      </section>
    {/if}
  </div>
</Sheet>

<!-- the open page: its rows. A feature's page with nothing to set says so. -->
{#snippet body()}
  {#if cfgErr}<p class="err" role="alert">{cfgErr}</p>{/if}
  {#key shown}
    <div class="pb" in:fade={{ duration: ms(140) }}>
      {#if shown === 'features'}<FeaturesSettings open={jump} />
      {:else}
        <!-- a part's own switch: a part with a master row has it only while it's off (lib/settings.ts switchAnchors) -->
        {#each plan as k (k)}{#if k.startsWith('sw:')}{#if !FEATURE_UI[k.slice(3)]?.master || off.has(k.slice(3))}{@render partSwitch(k.slice(3))}{/if}{:else if keyShown(k, shown, here, off)}{@render part(k)}{/if}{/each}
        {#if fid && !plan.length}<p class="hint lead">Nothing to set. It works while it’s on.</p>{/if}
      {/if}
    </div>
  {/key}
{/snippet}

<!-- The parts of the pages (lib/settings.ts PARTS): a section renders those of its rows that stay, a feature's page
  those that hold its rows. -->
{#snippet part(k: string)}
  {#if k === 'general'}{@render general()}
  {:else if k === 'quickSearch'}{@render quickSearch()}
  {:else if k === 'ControlScreenSettings'}<ControlScreenSettings /><!-- the control screen (PROTOCOL 55) -->
  {:else if k === 'look'}{@render look()}
  {:else if k === 'privacy'}{@render privacy()}
  {:else if k === 'islandShare'}{@render islandShare()}
  {:else if k === 'SaverSettings'}<SaverSettings /><!-- Orbit power saver (PROTOCOL 18) -->
  {:else if k === 'lock'}{@render lock()}
  {:else if k === 'PermsSettings'}<PermsSettings />
  {:else if k === 'pair'}{@render pair()}
  {:else if k === 'paired'}{@render paired()}
  {:else if k === 'screenSharing'}{@render screenSharing()}
  {:else if k === 'PhoneControlSettings'}<PhoneControlSettings />
  {:else if k === 'PhoneAppSettings'}<PhoneAppSettings />
  {:else if k === 'ShareMouse'}<ShareMouse />
  {:else if k === 'modules'}{@render modules()}
  {:else if k === 'island'}{@render island()}
  {:else if k === 'meetings'}{@render meetings()}
  {:else if k === 'syncing'}{@render syncing()}
  {:else if k === 'triggers'}{@render triggers()}
  {:else if k === 'clipboard'}{@render clipboard()}
  {:else if k === 'ScreenshotSettings'}<ScreenshotSettings /><!-- screenshots from phones (PROTOCOL 29) -->
  {:else if k === 'NotesSettings'}<NotesSettings />
  {:else if k === 'AgentSettings'}<AgentSettings />
  {:else if k === 'connections'}{@render connections()}
  {:else if k === 'leftHome'}{@render leftHome()}
  {:else if k === 'VoiceSettings'}<VoiceSettings /><!-- voice commands (PROTOCOL 49) -->
  {:else if k === 'DevFlowSettings'}<DevFlowSettings /><!-- developer flow (PROTOCOL 28): Downloads watch -->
  {:else if k === 'CodingSettings'}<CodingSettings /><!-- Coding mode (PROTOCOL 53) -->
  {:else if k === 'HomeSettings'}<HomeSettings /><!-- Home (PROTOCOL 54) -->
  {:else if k === 'CommandsSettings'}<CommandsSettings /><!-- Commands (PROTOCOL 57) -->
  {:else if k === 'labs'}{@render labs()}
  {:else if k === 'about'}{@render about()}
  {/if}
{/snippet}

<!-- a part's own switch on the page of a feature with several parts (lib/settings.ts partSwitches): its name and line,
  above its rows; it shows while the part is off (its rows hide), and turning it on that needs a setup opens it -->
{#snippet partSwitch(p: string)}
  {@const w = partWords(p, host.os)}
  {@const pon = !off.has(p)}
  <div class="group">
    <div class="row" id="s-part-{p}"><Icon name={FEATURE_ICON[p] || 'other'} /><span class="grow">{w.name}<small>{w.line}</small></span>
      <button type="button" class="switch" role="switch" aria-checked={pon} aria-label={w.name} disabled={feats.busy === p}
        onclick={() => (pon ? setFeature(p, false, w.name) : flipFeature(p, w.name, true, jump))}></button></div>
  </div>
{/snippet}

{#snippet navItem(id: string, label: string, icon: string, feat = false)}
  {@const v = wide ? '' : navVal(id)}
  <button type="button" class="ni press" class:f={feat} data-cat={id} aria-current={navAt === id ? 'page' : undefined} onclick={() => go(id)} onkeydown={navKey}>
    <Icon name={icon} size={wide ? 16 : 18} /><span class="grow">{label}</span>
    {#if !wide}{#if v}<small>{v}</small>{/if}<Icon name="chevron_right" size={16} />{/if}
  </button>
{/snippet}

{#snippet general()}
  <div class="group">
    <form class="row" onsubmit={(e) => { e.preventDefault(); if (name.trim()) put({ name: name.trim() }, 'Name saved').then(() => loadDevices()); }}>
      <label class="grow" for="s-name">Name<small>How {host.here} appears on your phones and other devices.</small></label>
      <input id="s-name" class="input w" bind:value={name} maxlength="40" autocomplete="off" onblur={() => { if (cfg && name.trim() && name.trim() !== cfg.name) put({ name: name.trim() }, 'Name saved'); }} />
    </form>
    <div class="row" id="s-type"><span class="grow">Type</span>
      <div class="seg" role="radiogroup" aria-label="Type">
        {#each [['pc', 'PC'], ['laptop', 'Laptop']] as [k, l] (k)}
          <button type="button" role="radio" aria-checked={cfg?.kind === k} onclick={() => put({ kind: k })}><Icon name={k} size={14} />{l}</button>
        {/each}
      </div>
    </div>
    <div class="row" id="s-login"><span class="grow">{host.login}</span>{@render sw(!!cfg?.autostart, host.login, (v) => put({ autostart: v }))}</div>
  </div>
{/snippet}

{#snippet quickLine()}
  {#if quick?.error}<small class="err">{quick.error}</small>
  {:else if quickKeys.length}<small>{#each quickKeys as k, i (i)}<kbd>{k}</kbd>{' '}{/each}opens it from any app, like the palette here.</small><small>If nothing opens, another app may use that shortcut. Pick another one.</small>
  {:else if quick?.on}<small>Search and run commands from any app.</small>{/if}
{/snippet}
{#snippet quickPick()}
  {#if quick}
    <select class="input" value={quick.key} aria-label="Quick search shortcut"
      onchange={(e) => { const v = e.currentTarget.value; putShell({ launcherKey: v }, (r) => `Quick search shortcut: ${r?.launcher?.name || quick?.keys.find((k) => k.id === v)?.name || 'Automatic'}`); }}>
      <option value="">Automatic</option>
      {#each quick.keys as k (k.id)}<option value={k.id}>{k.name}</option>{/each}
    </select>
  {/if}
{/snippet}

<!-- quick search (PROTOCOL 23.4): the palette over any app, from a global hotkey (Features → Quick search) -->
{#snippet quickSearch()}
  {#if quick}
    <div class="group">
      {#if onPage('quick-search')}
        <!-- its page: the switch and its lines are the page's own (quickLine); the shortcut stays here -->
        {#if quick.on}<div class="row qs" data-anchor="quick"><span class="grow">Shortcut</span>{@render quickPick()}</div>{/if}
      {:else}
      <div class="row qs" id="s-quick"><span class="grow">Quick search
        {#if !quick.on}<small>Search and run commands from any app with a keyboard shortcut.</small>{:else}{@render quickLine()}{/if}
      </span>
        {#if quick.on}{@render quickPick()}{/if}
        {@render sw(quick.on, 'Quick search', (v) => setQuick(v))}
      </div>
      {/if}
      {#if quick.on}<LauncherOpens />{/if}
    </div>
  {/if}
{/snippet}

{#snippet look()}
  <!-- appearance (PROTOCOL 34) -->
  <div class="group">
    <div class="row" id="s-theme"><Icon name="moon" /><span class="grow">Theme<small>For the dashboard and the islands.</small></span>
      <div class="seg" role="radiogroup" aria-label="Theme">
        {#each [['system', 'System'], ['dark', 'Dark'], ['light', 'Light']] as const as [k, l] (k)}
          <button type="button" role="radio" aria-checked={th.mode === k} onclick={() => setTheme({ mode: k }, `${l} theme`)}>{l}</button>
        {/each}
      </div>
    </div>
    <div class="row pal" id="s-colour"><span class="grow">Colour<small>{th.palette === 'system' ? `Follows the ${host.osName} accent colour.` : th.palette === 'mono' ? 'Orbit’s own black and white.' : PALETTES.find((p) => p.id === th.palette)?.label}</small></span>
      <div class="sw-row" role="radiogroup" aria-label="Accent colour">
        {#each PALETTES as p (p.id)}
          {@const c = p.id === 'system' ? sysAccent.color : p.color}
          {#if p.id !== 'system' || c}
            <button type="button" role="radio" class="swatch press" class:mono={p.id === 'mono'} aria-checked={th.palette === p.id}
              aria-label={p.id === 'system' ? `${host.osName} accent` : p.label} title={p.id === 'system' ? `${host.osName} accent` : p.label}
              style:--c={c || null} onclick={() => setTheme({ palette: p.id }, `${p.id === 'system' ? 'System' : p.label} colour`)}>
              {#if p.id === 'system'}<Icon name={host.mac ? 'laptop' : 'monitor'} size={12} />{/if}
            </button>
          {/if}
        {/each}
      </div>
    </div>
  </div>
{/snippet}

<!-- Privacy mode, Pause Orbit (lib/privacy.svelte.ts) and the island in screen shares -->
{#snippet privacy()}
  {#if priv.v}
    {@const v = priv.v}
    <div class="group">
      <div class="row" id="s-privacy-mode"><Icon name="hide" /><span class="grow">Privacy mode
        <small>Hides phone notifications, texts, one-time codes and clipboard previews.</small>
        <small>They don’t pop up on {host.here}, show on the island or reach this dashboard.</small>
        {#if v.on}<small class="on">{privacyLine(v)}</small>{/if}</span>
        {@render sw(v.on, 'Privacy mode', (on) => setPrivacy(on), priv.busy)}</div>
      <div class="row" id="s-privacy-auto"><span class="grow">Turn on while I share my screen
        <small>{v.sharing ? `You’re sharing your screen${v.sharingWith ? ` with ${v.sharingWith}` : ''} now.` : 'Turns on when you share this screen, and off when you stop.'}</small></span>
        {@render sw(v.auto, 'Turn on while I share my screen', (on) => setPrivacyAuto(on), priv.busy)}</div>
    </div>
    <h3 class="label">Pause</h3>
    <div class="group">
      <div class="row pz" id="s-pause"><Icon name={v.off ? 'power' : 'pause'} /><span class="grow">{v.paused ? pausedText(v) : 'Pause Orbit'}
        {#if v.off}<small>Nothing reaches or leaves {host.here}, and the microphone is free. This dashboard and Quick search still work.</small>
        <small>Stays off after a restart, until you turn it on.</small>
        {:else}<small>Turns Orbit off for a while: no notifications, calls or sync.</small>
        <small>Paired devices can’t reach or control {host.here} until it’s back.</small>{/if}</span>
        {#if v.off}
          <button type="button" class="btn sm primary press" disabled={priv.busy} onclick={turnOn}>Turn Orbit on</button>
        {:else if v.paused}
          <button type="button" class="btn sm primary press" disabled={priv.busy} onclick={resume}>Resume</button>
        {:else}
          <div class="seg" role="group" aria-label="Pause Orbit for">
            {#each PAUSE_HOURS as h (h)}<button type="button" disabled={priv.busy} onclick={() => pause(h)}>{hoursLabel(h)}</button>{/each}
            <button type="button" disabled={priv.busy} onclick={() => turnOff()}>Until I turn it on</button>
          </div>
        {/if}
      </div>
      {#if priv.ask}
        <div class="row" role="alertdialog" aria-label="Turn Orbit off"><Icon name="alert" /><span class="grow">{priv.ask}</span>
          <button type="button" class="btn sm press" disabled={priv.busy} onclick={() => (priv.ask = '')}>Cancel</button>
          <button type="button" class="btn sm primary press" disabled={priv.busy} onclick={() => turnOff(true)}>Stop it and turn Orbit off</button></div>
      {/if}
    </div>
  {:else if privTried}
    <p class="hint lead">Privacy mode and Pause didn’t load. Close Settings and open it again to retry.</p>
  {/if}
{/snippet}

<!-- the island in screen shares (Features → Island) -->
{#snippet islandShare()}
  <h3 class="label">Screen shares</h3>
  <div class="group">
    <div class="row" id="s-i-share"><Icon name="monitor" /><span class="grow">Show the island in screen shares<small>Off: the island and call island are hidden from screen shares, recordings and screenshots. Only you see them.</small></span>{@render sw(isl.inShare, 'Show the island in screen shares', (v) => setIsland({ inShare: v }, v ? 'Island shows in screen shares' : 'Island hidden from screen shares'))}</div>
  </div>
{/snippet}

{#snippet pair()}
  <div class="group" id="s-pair"><PairCode auto={ui.sheetArg === 'pair'} /></div>
  {#if agents?.length}
    <h3 class="label" id="s-agents">Other PCs you can reach from anywhere</h3>
    <div class="group">
      {#each agents as g (g.id)}
        <div class="row">
          <Icon name={KIND_ICON[g.kind] || 'pc'} />
          <span class="grow"><b>{g.name}</b><small>{[g.online ? 'online' : 'offline', g.host, g.version && `Orbit ${g.version}`].filter(Boolean).join(' · ')}</small></span>
          {#if pairWith !== g.id}<button type="button" class="btn sm press" disabled={!g.online} onclick={() => { pairWith = g.id; agentCode = ''; agentMsg = ''; }}><Icon name="link" size={14} />Pair</button>{/if}
        </div>
        {#if pairWith === g.id}
          <form class="row pf" onsubmit={(e) => pairAgent(e, g.id)} transition:slide={{ duration: ms(200) }}>
            <input class="input mono" bind:value={agentCode} maxlength="12" placeholder="ABCD-EFGH" aria-label={`Code shown on ${g.name}`} autocomplete="off" spellcheck="false" />
            <button class="btn primary sm press" disabled={agentBusy}>{#if agentBusy}<span class="spin"></span>{/if}Pair</button>
            <button type="button" class="btn sm press" onclick={() => (pairWith = '')}>Cancel</button>
            <small class:err={!!agentMsg}>{agentMsg || `On ${g.name}, open Settings → Add a phone or PC → Add a phone. Then enter the first 8 characters of its code here.`}</small>
          </form>
        {/if}
      {/each}
    </div>
  {:else if agentErr}<p class="hint">{agentErr}</p>{/if}
  <h3 class="label" id="s-agents-lan">Pair with a PC on your home network</h3>
  <div class="group">
    <form class="row pf" onsubmit={(e) => pairAgent(e, '')}>
      <input class="input mono" bind:value={agentCode} onfocus={() => { if (pairWith) { pairWith = ''; agentCode = ''; agentMsg = ''; } }} maxlength="24" placeholder="ABCD-EFGH-JKMN-PQRS" aria-label="Code shown on the other PC" autocomplete="off" spellcheck="false" />
      <button class="btn primary sm press" disabled={agentBusy}>{#if agentBusy}<span class="spin"></span>{/if}Pair</button>
      <small class:err={!!agentMsg && !pairWith}>{(!pairWith && agentMsg) || 'On the other PC, open Settings → Add a phone or PC → Add a phone, and type the 16-character code it shows here. Both PCs must be on your home network.'}</small>
    </form>
  </div>
{/snippet}

{#snippet paired()}
  <h3 class="label first" id="s-paired">{pairedTitle(pairedState.list?.length ?? null, pairedState.max)}</h3>
  <div class="group">
    {#if !pairedState.list}<div class="row"><span class="spin"></span></div>
    {:else if !pairedState.list.length}<div class="row"><small class="grow">Nothing is paired yet. Pair a phone or another PC to use it from here.</small><button type="button" class="btn sm primary press" onclick={() => go('pair')}><Icon name="qr" size={14} />Add a phone</button></div>{/if}
    {#each pairedState.list || [] as p (p.id)}
      {@const lv = levelOf(p)}
      <div class="pr">
        <div class="row">
          <Icon name={KIND_ICON[p.kind || ''] || 'other'} />
          <span class="grow"><b>{p.name}</b><small>{[KIND_LABEL[p.kind || ''] || 'Device', p.agent && (p.mutual ? 'paired both ways' : 'paired one way'), p.lastSeen ? `seen ${ago(p.lastSeen)}` : 'not seen yet'].filter(Boolean).join(' · ')}</small></span>
          <button type="button" class="ib sm press" onclick={() => { renaming = renaming === p.id ? '' : p.id; label = p.name; }} aria-label={`Rename ${p.name}`} title="Rename"><Icon name="edit" size={15} /></button>
          <HoldButton cls="ib sm" label={`unpair ${p.name}`} onconfirm={() => revoke(p).then(() => loadDevices(true))}><Icon name="trash" size={15} /></HoldButton>
        </div>
        {#if renaming === p.id}
          <form class="row pf" onsubmit={(e) => saveLabel(e, p)} transition:slide={{ duration: ms(200) }}>
            <input class="input" bind:value={label} maxlength="64" aria-label="Name" autocomplete="off" />
            <button class="btn primary sm press">Save name</button><button type="button" class="btn sm press" onclick={() => (renaming = '')}>Cancel</button>
          </form>
        {/if}
        <div class="trust">
          <div class="seg" role="radiogroup" aria-label={`Trust level of ${p.name}`}>
            {#each ['full', 'control', 'ask'] as const as l (l)}
              <button type="button" role="radio" aria-checked={lv === l} onclick={() => setTrust(p, l)}>{TRUST_TEXT[l][0]}</button>
            {/each}
          </div>
          <small>{trustHint(lv, host.here)}</small>
        </div>
      </div>
    {/each}
  </div>
  {#if hidden?.length}
    <h3 class="label" id="s-hidden">Hidden from Home</h3>
    <div class="group">
      {#each hidden as d (d.id)}
        <div class="row"><Icon name={kindIcon(d)} /><span class="grow">{nameOf(d)}</span><button type="button" class="btn sm press" onclick={() => unhide(d)}><Icon name="show" size={14} />Show on Home</button></div>
      {/each}
    </div>
  {/if}
{/snippet}

{#snippet screenLine()}{#if host.mac}<small>To share this Mac’s screen, macOS asks once for Screen Recording (to view) and Accessibility (to control).</small>{/if}{/snippet}

<!-- screen view and control (cfg.labs.screen) and admin mode (GET|PUT /api/screen/admin) -->
{#snippet screenSharing()}
  <p class="hint lead">An early feature. It works, but may change.</p>
  <div class="group">
    {#if !onPage('screen')}
      <div class="row" id="s-screen-view"><Icon name="monitor" /><span class="grow">Screen view and control<small>See and control your other PCs’ screens. They still ask before sharing.</small>{@render screenLine()}</span>
        {@render sw(m.screen, 'Screen view and control', (v) => setScreen(v))}</div>
    {/if}
    {#if admin?.supported}
      {@const aerr = adminErr || admin.error}
      <div class="row" id="s-screen-admin"><Icon name="shield" /><span class="grow">Admin mode
        <small>Phones and PCs that view this screen can see and use admin prompts and apps that run as administrator.</small>
        {#if adminBusy}<small>Approve the Windows prompt on {host.here}, then type the password in the window that opens.</small>
        {:else if !admin.installed}<small>Windows asks for permission once, then you choose a password.</small>
        {:else if !admin.password}<small class="err">No password yet. Admin mode set up by an older Orbit is still open to programs on this PC until you set a password or remove admin mode.</small>
        {:else}<small>Phones ask for the admin password each time they turn it on.</small>{/if}
        {#if aerr}<small class="err" role="alert">{aerr}</small>{/if}</span>
        {#if adminBusy}<span class="spin" aria-label="Working"></span>{/if}
        {#if admin.installed}<button type="button" class="btn sm press" disabled={adminBusy} onclick={setAdminPassword}>{admin.password ? 'Change password' : 'Set a password'}</button>
          <button type="button" class="btn sm press" disabled={adminBusy} onclick={removeAdmin}>Remove</button>{/if}
        {@render sw(admin.on, 'Admin mode', (v) => setAdmin(v), adminBusy)}</div>
    {/if}
  </div>
{/snippet}

{#snippet callsLine()}{#if host.mac}<small>The audio stays on the phone.</small>{/if}{/snippet}
{#snippet remoteLine()}{#if host.mac}<small>macOS asks for Accessibility once.</small>{/if}{/snippet}

{#snippet modules()}
  <div class="group">
    {#if !onPage('calls')}<div class="row" id="s-m-calls"><Icon name="call" /><span class="grow">Calls<small>{host.mac ? `Answer, decline and make your phone’s calls from ${host.here}. The audio stays on the phone.` : `Answer and make your phone’s calls on ${host.here}.`}</small><small>Reply to texts too.</small></span>{@render sw(m.calls, 'Calls', (v) => setModule('calls', v))}</div>{/if}
    {#if !onPage('notifications')}<div class="row" id="s-m-notifs"><Icon name="bell" /><span class="grow">Notifications<small>See your phones’ notifications here, and reply to texts.</small></span>{@render sw(m.notifications, 'Notifications', (v) => setModule('notifications', v))}</div>{/if}
    {#if !onPage('remote')}<div class="row" id="s-m-remote"><Icon name="mouse" /><span class="grow">Remote control<small>Use a paired phone as a trackpad and keyboard for {host.here}.{host.mac ? ' macOS asks for Accessibility once.' : ''}</small></span>{@render sw(m.remote, 'Remote control', (v) => setModule('remote', v))}</div>{/if}
  </div>
  {#if m.notifications}
    <!-- pop-ups (PROTOCOL 33): everything stays in Orbit's Notifications; only these also reach the system's list -->
    <h3 class="label" id="s-popups" transition:slide={{ duration: ms(200) }}>Pop-ups</h3>
    <div class="group" transition:slide={{ duration: ms(200) }}>
      <div class="row" id="s-popups-inorbit"><span class="grow">Notifications from other devices
        {#if pop.inOrbitOnly}<small>Your phones’ notifications stay in Orbit’s Notifications (bell, N) and off the island.</small><small>Texts, calls, codes and the apps below still pop up.</small>
        {:else}<small>They pop up in {host.osName} as set below.</small>{/if}</span>
        <div class="seg" role="radiogroup" aria-label="Notifications from other devices">
          {#each [[false, 'Pop up'], [true, 'In Orbit only']] as const as [k, l] (l)}
            <button type="button" role="radio" aria-checked={pop.inOrbitOnly === k} onclick={() => setPopups({ inOrbitOnly: k }, k ? 'Notifications from other devices stay in Orbit' : 'Notifications from other devices pop up')}>{l}</button>
          {/each}
        </div>
      </div>
      {#if !pop.inOrbitOnly}
      <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">Pop up in {host.osName}
        {#if pop.mode === 'important'}<small>Calls, messages, alarms, reminders, codes and the apps below.</small><small>Everything else stays in Orbit’s Notifications (bell, N).</small>
        {:else if pop.mode === 'all'}<small>Every phone notification pops up.</small>
        {:else}<small>Nothing pops up. Everything stays in Orbit’s Notifications (bell, N).</small>{/if}</span>
        <div class="seg" role="radiogroup" aria-label={`Phone notifications that pop up in ${host.osName}`}>
          {#each [['important', 'Important'], ['all', 'All'], ['none', 'None']] as const as [k, l] (k)}
            <button type="button" role="radio" aria-checked={pop.mode === k} onclick={() => setPopups({ mode: k }, k === 'important' ? 'Only important notifications pop up' : k === 'all' ? 'Every notification pops up' : 'Notifications stay in Orbit')}>{l}</button>
          {/each}
        </div>
      </div>
      {/if}
      {#if pop.mode === 'important' || pop.inOrbitOnly}
        <div class="row fa" id="s-popups-apps" transition:slide={{ duration: ms(200) }}><span class="grow">{pop.inOrbitOnly ? 'Apps allowed to pop up' : 'Apps that always pop up'}<small>{pop.apps.length ? `${pop.apps.length} app${pop.apps.length === 1 ? '' : 's'}` : 'No apps added'}</small></span>
          <input class="input fq" type="search" placeholder="Search apps" aria-label="Search apps that always pop up" bind:value={pQ} autocomplete="off" spellcheck="false" />
          {#if fApps === null}
            <small class="fe">Loading apps…</small>
          {:else if !pList.length}
            <small class="fe">{pQ.trim() ? `No apps match “${pQ.trim()}”.` : 'No apps yet. Apps show up here after a phone sends one of their notifications.'}</small>
          {:else}
            <ul class="fl" aria-label="Apps that always pop up">
              {#each pList as a (a.pkg)}
                {@const on = pop.apps.includes(a.pkg)}
                <li><button type="button" role="checkbox" aria-checked={on} class="fi press" onclick={() => togglePopApp(a)}>
                  <span class="grow">{a.app}{#if a.app !== a.pkg}<small>{a.pkg}</small>{/if}</span><Icon name={on ? 'check' : 'plus'} size={14} />
                </button></li>
              {/each}
            </ul>
          {/if}
        </div>
      {/if}
    </div>
    <!-- Do Not Disturb (the agent's dnd.go), one block: when it's on (quiet hours, a pause, a phone's own Do Not
      Disturb with Sync Do Not Disturb), then what still gets through (the exceptions) -->
    <h3 class="label" id="s-dnd" transition:slide={{ duration: ms(200) }}>Do Not Disturb</h3>
    <p class="hint" transition:slide={{ duration: ms(200) }}>Phone notifications wait quietly in Orbit’s Notifications. Codes and what you pick below still get through.</p>
    <div class="group" transition:slide={{ duration: ms(200) }}>
      <QuietRows quiet={pop.quiet} save={(quiet, msg) => setPopups({ quiet }, msg)} what="Do Not Disturb" hoursId="s-popups-quiet" pauseId="s-popups-pause"
        hoursText="Do Not Disturb turns on every day in these hours."
        pauseText="Turn on Do Not Disturb for a while." />
      <div class="row" id="s-dnd-phone"><Icon name="moon" /><span class="grow">When your phone is on Do Not Disturb
        <small>{sy.dnd ? 'Orbit is quiet too. Sync Do Not Disturb is on.' : 'Orbit doesn’t follow your phone. Turn on Sync Do Not Disturb for that.'}</small></span>
        <button type="button" class="btn sm press" onclick={() => jump('y-dnd')}>{sy.dnd ? 'Change' : 'Turn on'}</button></div>
    </div>
    <h3 class="label" transition:slide={{ duration: ms(200) }}>What still gets through</h3>
    <div class="group" transition:slide={{ duration: ms(200) }}>
      <div class="row" id="s-dnd-calls"><Icon name="call" /><span class="grow">Calls from</span>
        <div class="seg" role="radiogroup" aria-label="Calls that get through Do Not Disturb">
          {#each DND_CALLS as [k, l] (k)}
            <button type="button" role="radio" aria-checked={dp.calls === k} onclick={() => setDND({ calls: k }, `Calls from ${l.toLowerCase()} get through`)}>{l}</button>
          {/each}
        </div>
      </div>
      {#if dp.calls !== 'all'}
        <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">Repeat callers<small>A second call from the same number within 3 minutes gets through.</small></span>{@render sw(dp.repeatCallers, 'Repeat callers', (v) => setDND({ repeatCallers: v }, v ? 'Repeat callers get through' : 'Repeat callers wait'))}</div>
      {/if}
      <div class="row fa" id="s-dnd-apps"><span class="grow">Apps<small>{dp.allowApps.length ? `${dp.allowApps.length} app${dp.allowApps.length === 1 ? '' : 's'} get through` : 'No apps added'}</small></span>
        <input class="input fq" type="search" placeholder="Search apps" aria-label="Search apps that get through Do Not Disturb" bind:value={fQ} autocomplete="off" spellcheck="false" />
        {#if fApps === null}
          <small class="fe">Loading apps…</small>
        {:else if !fList.length}
          <small class="fe">{fQ.trim() ? `No apps match “${fQ.trim()}”.` : 'No apps yet. Apps show up here after a phone sends one of their notifications.'}</small>
        {:else}
          <ul class="fl" aria-label="Apps that get through Do Not Disturb">
            {#each fList as a (a.pkg)}
              {@const on = dp.allowApps.includes(a.pkg)}
              <li><button type="button" role="checkbox" aria-checked={on} class="fi press" onclick={() => toggleApp(a)}>
                <span class="grow">{a.app}{#if a.app !== a.pkg}<small>{a.pkg}</small>{/if}</span><Icon name={on ? 'check' : 'plus'} size={14} />
              </button></li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
{/snippet}

<!-- the island: the media island first, then how it looks, where it sits, its cards, meetings -->
{#snippet islandLine()}{#if isl.media}{#if !host.mac}<small>Drag it to the top or bottom of any screen.</small>{/if}{:else}<small>Off: calls still show in their own island; meetings and questions come as notifications.</small>{/if}{/snippet}

{#snippet island()}
  <div class="group">
    {#if !onPage('island')}<div class="row" id="s-i-media"><Icon name="music" /><span class="grow">Show the island<small>What’s playing on any of your devices, cards and questions, on top of {host.here}.</small>{@render islandLine()}</span>{@render sw(isl.media, 'Show the island', (v) => setIsland({ media: v }))}</div>{/if}
    {#if isl.media}
      <div class="row" data-anchor={onPage('island') ? 'i-media' : undefined} transition:slide={{ duration: ms(200) }}><span class="grow">Include {host.here}<small>Also show media playing here.</small></span>{@render sw(isl.thisPc, `Include ${host.here}`, (v) => setIsland({ thisPc: v }))}</div>
      <div class="row" data-anchor={onPage('island') ? 'i-media' : undefined} transition:slide={{ duration: ms(200) }}><span class="grow">Pop up on new songs<small>Off: new songs don’t open it. Questions, calls and meetings still do.</small></span>{@render sw(isl.popUp, 'Pop up on new songs', (v) => setIsland({ popUp: v }, v ? 'Pops up on new songs' : 'Opens only when you go to it'))}</div>
      <div class="row" id="s-i-hide" transition:slide={{ duration: ms(200) }}><span class="grow">Hide after</span>
        <div class="seg" role="radiogroup" aria-label="Hide the island after">
          {#each [[5, '5 s'], [10, '10 s'], [15, '15 s'], [30, '30 s'], [0, 'Never']] as const as [k, l] (k)}
            <button type="button" role="radio" aria-checked={isl.hideAfter === k} onclick={() => setIsland({ hideAfter: k }, k ? `Island hides after ${k} s` : 'Island stays open')}>{l}</button>
          {/each}
        </div>
      </div>
      <div class="row" id="s-i-snooze" transition:slide={{ duration: ms(200) }}>
        {#if snz}
          <span class="grow">{snz}</span>
          <button type="button" class="btn sm press" onclick={() => setIsland({ snoozeUntil: null }, 'Media island back on')}>Resume</button>
        {:else}
          <span class="grow">Snooze</span>
          <div class="seg" role="group" aria-label="Snooze the media island">
            <button type="button" onclick={() => snooze('1h')}>1 hour</button>
            <button type="button" onclick={() => snooze('tomorrow')}>Until tomorrow</button>
            <button type="button" onclick={() => snooze('forever')}>Until I turn it on</button>
          </div>
        {/if}
      </div>
      {#each isl.snoozedDevices as id (id)}
        <div class="row" transition:slide={{ duration: ms(200) }}><Icon name="hide" /><span class="grow">Hidden for {devName(id)}</span>
          <button type="button" class="btn sm press" onclick={() => setIsland({ snoozedDevices: isl.snoozedDevices.filter((x) => x !== id) }, `Media island shows ${devName(id)} again`)}><Icon name="show" size={14} />Show again</button></div>
      {/each}
    {/if}
  </div>

  {#snippet ringRow()}<!-- the battery ring: on the Windows island, or Orbit's tray icon becomes it (SYNC 2e) -->
    <div class="row" id="s-i-batt"><Icon name="battery" /><span class="grow">Battery ring<small>{ringNote}</small>{#if ring === 'taskbar' && isl.media && isl.bar}<small>
          The island has nothing to show at rest now. <button type="button" class="link" onclick={() => setIsland({ rest: 'hidden', bar: false }, 'Island hidden at rest · it shows only for songs, questions, calls and meetings')}>Hide it at rest</button></small>{/if}</span>
      <div class="seg" role="radiogroup" aria-label="Battery ring">
        {#each RING_CHOICES as [k, l] (k)}
          <button type="button" role="radio" aria-checked={ring === k} onclick={() => setIsland(ringPatch(k), RING_SAID[k])}>{l}</button>
        {/each}
      </div>
    </div>
  {/snippet}
  {#if isl.media}<!-- the island's look (SYNC 2f), on Windows and the Mac -->
    <IslandLook {isl} mac={host.mac} win={host.win} set={setIsland} ring={host.win ? ringRow : undefined} />
  {:else if host.win}
    <h3 class="label" transition:slide={{ duration: ms(200) }}>Look</h3>
    <div class="group" transition:slide={{ duration: ms(200) }}>{@render ringRow()}</div>
  {/if}

  {#if isl.media}
    <h3 class="label" id="s-i-place" transition:slide={{ duration: ms(200) }}>Placement</h3>
    <div class="group" transition:slide={{ duration: ms(200) }}>
      <div class="row"><span class="grow">Open from the screen edge<small>Rest the mouse at the top edge to open it.</small></span>{@render sw(isl.reveal, 'Open from the screen edge', (v) => setIsland({ reveal: v }, v ? 'Opens from the screen edge' : 'Doesn’t open from the screen edge'))}</div>
      {#if host.mac}<!-- the Mac Island's side; Windows ignores it (how it opens is in Look → At rest, for both) -->
        <div class="row"><span class="grow">Position on the top edge<small>Where the island waits at the top of each display. Centre uses the notch if there is one.</small></span>
          <div class="seg" role="radiogroup" aria-label="Position on the top edge">
            {#each SIDES as k (k)}
              {@const l = SIDE_TITLES[k]}
              <button type="button" role="radio" aria-checked={isl.side === k} onclick={() => setIsland({ side: k }, `Island position: ${l}`)}>{l}</button>
            {/each}
          </div>
        </div>
      {:else}<!-- the Mac has no bar and no dragging: its island is the notch on every display -->
        <div class="row"><span class="grow">Position<small>{isl.pos ? 'Where you last dropped it.' : 'Top centre of the main screen.'}</small></span>
          <button type="button" class="btn sm press" disabled={!isl.pos} onclick={() => setIsland({ pos: null }, 'Media island back at the top')}>Reset position</button></div>
      {/if}
    </div>
  {/if}

  <h3 class="label">Cards</h3>
  <div class="group">
    <div class="row" id="s-i-calls"><Icon name="call" /><span class="grow">Call card<small>How the island shows a call in progress.</small></span>
      <div class="seg" role="radiogroup" aria-label="Call card">
        {#each [[0, 'Keep showing'], [10, 'Fold after 10 s']] as const as [k, l] (k)}
          <button type="button" role="radio" aria-checked={isl.callHideAfter === k} onclick={() => setIsland({ callHideAfter: k }, k ? 'Call card folds after 10 s' : 'Call card keeps showing')}>{l}</button>
        {/each}
      </div>
    </div>
  </div>
{/snippet}

<!-- meeting reminders and the wake-up call, from the phone's calendar (Features → Calendar) -->
{#snippet meetings()}
  <h3 class="label">Meetings</h3>
  <div class="group">
    <!-- --- meeting reminders (PROTOCOL 25.1) --- -->
    <div class="row" id="s-i-meet"><Icon name="bell" /><span class="grow">Meeting reminders<small>A card with a Join button before each meeting starts.</small><small>Uses your phone’s calendar. In Orbit on your phone, turn on “Show my calendar on my PCs”.</small></span>{@render sw(meet.meetings, 'Meeting reminders', (v) => setMeet({ meetings: v }, v ? 'Meeting reminders on' : 'Meeting reminders off'))}</div>
    {#if adv.on && meet.meetings}
      <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">Remind me before</span>
        <div class="seg" role="radiogroup" aria-label="Minutes before a meeting">
          {#each [1, 2, 5, 10, 15] as k (k)}
            <button type="button" role="radio" aria-checked={meet.lead === k} onclick={() => setMeet({ meetingLead: k }, `Reminds you ${k} min before meetings`)}>{k} min</button>
          {/each}
        </div>
      </div>
    {/if}
    <!-- --- end meeting reminders --- -->
    <!-- --- wake me before meetings (PROTOCOL 39) --- -->
    {#if wake && !adv.on}<!-- Advanced settings off: one choice, Off / Nudge / Call (lib/calendar.ts) -->
      {@const wm = wakeModeOf(wake)}
      <div class="row" id="s-i-wake"><Icon name="call" /><span class="grow">Wake me before meetings<small>{wm === 'off' ? 'No wake-up before meetings.' : wm === 'nudge' ? `Asks if you’re ready, on ${host.here} and your phones. Never calls.` : `Asks if you’re ready, then calls your phones if you don’t answer or ${host.here} is idle.`}</small><small>Uses your phone’s calendar.</small></span>
        <div class="seg" role="radiogroup" aria-label="Wake me before meetings">
          {#each WAKE_MODES as m (m.id)}
            <button type="button" role="radio" aria-checked={wm === m.id} onclick={() => wake && wm !== m.id && setWake(wakeModePatch(m.id, wake), `Meeting wake-up: ${m.name.toLowerCase()}`)}>{m.name}</button>
          {/each}
        </div>
      </div>
    {:else if wake}
      <div class="row" id="s-i-wake"><Icon name="call" /><span class="grow">Wake me before meetings<small>Asks if you’re ready, then calls your phones if you don’t answer or {host.here} is idle.</small><small>Uses your phone’s calendar.</small></span>{@render sw(!wake.off, 'Wake me before meetings', (v) => setWake({ off: !v }, v ? 'Meeting wake-up on' : 'Meeting wake-up off'))}</div>
      {#if !wake.off}
        {#each wakeSteps as st (st.k)}
          <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">{st.label}<small>{st.sub}</small></span>
            <div class="seg" role="radiogroup" aria-label={st.label}>
              {#each st.opts as k (k)}
                <button type="button" role="radio" aria-checked={wake[st.k] === k} onclick={() => setWake({ [st.k]: k }, k ? `${st.label}: ${k} min before` : `${st.label}: off`)}>{k ? `${k}m` : 'Off'}</button>
              {/each}
            </div>
          </div>
        {/each}
        <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">Idle after<small>No keyboard or mouse use for this long means you’re away.</small></span>
          <div class="seg" role="radiogroup" aria-label="Idle after">
            {#each [2, 5, 10, 15] as k (k)}
              <button type="button" role="radio" aria-checked={wake.awayAfter === k} onclick={() => setWake({ awayAfter: k }, `Idle after ${k} min`)}>{k}m</button>
            {/each}
          </div>
        </div>
        <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">Ring through Do Not Disturb<small>Calls ring even when your phone is on Silent, Do Not Disturb or Focus.</small></span>{@render sw(wake.priority, 'Ring through Do Not Disturb', (v) => setWake({ priority: v }, v ? 'Calls ring through Do Not Disturb' : 'Calls respect Do Not Disturb'))}</div>
        <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">Call right away for work meetings<small>Skips the “ready?” question for Teams, Zoom, Webex and Meet links, or a work word below.</small></span>{@render sw(wake.workCall, 'Call right away for work meetings', (v) => setWake({ workCall: v }, v ? 'Work meetings call right away' : 'Work meetings ask first'))}</div>
        <div class="row" transition:slide={{ duration: ms(200) }}><span class="grow">Work words<small>A meeting with one of these words in its title or place counts as work. Separate them with commas.</small>
          <input class="input w" bind:value={wakeWords} maxlength="600" aria-label="Work words" autocomplete="off" spellcheck="false"
            onblur={() => { const ws = wakeWords.split(',').map((x) => x.trim()).filter(Boolean); if (wake && ws.join(',') !== wake.workWords.join(',')) setWake({ workWords: ws }, 'Work words saved'); }} /></span>
        </div>
      {/if}
    {/if}
    <!-- --- end wake me before meetings --- -->
  </div>
{/snippet}

{#snippet syncing()}
  <div class="group">
    <div class="row" id="s-y-media"><Icon name="music" /><span class="grow">Sync media across devices<small>Play on one device, and the others pause.</small></span>{@render sw(sy.media, 'Sync media across devices', (v) => setSync('media', v))}</div>
    {#if sy.media}
      <div class="notes" transition:slide={{ duration: ms(200) }}>
        {#each syncDevs as d (d.id)}<small><b>{d.id === selfId() ? host.Here : nameOf(d)}</b> · {mediaNote(d, d.id === selfId())}</small>{/each}
      </div>
    {/if}
    <div class="row" id="s-y-dnd"><Icon name="moon" /><span class="grow">Sync Do Not Disturb<small>Turn Do Not Disturb on or off anywhere, and your other devices follow.</small></span>{@render sw(sy.dnd, 'Sync Do Not Disturb', (v) => setSync('dnd', v))}</div>
    {#if sy.dnd}
      <div class="notes" transition:slide={{ duration: ms(200) }}>
        {#each syncDevs as d (d.id)}<small><b>{d.id === selfId() ? host.Here : nameOf(d)}</b> · {dndNote(d, d.id === selfId(), nameOf(d))}</small>{/each}
      </div>
    {/if}
  </div>
{/snippet}

<!-- smart triggers (PROTOCOL 26; Features → Automations, under the Smart triggers switch, so no heading of its own) -->
{#snippet triggers()}
  <div class="group"><div class="row" id="s-triggers"><Icon name="sparkles" /><span class="grow">Your triggers<small>Run actions on their own: when you leave home, sit down here, a battery runs low or it’s bedtime.</small></span><button type="button" class="btn sm press" onclick={() => openSheet('rules')}>Open triggers</button></div></div>
{/snippet}

{#snippet connections()}
  <!-- 5.1 home first: Home network (the default), Away from home (Tailscale, optional), Bluetooth; the rest below -->
  {@const awayNow = awayOn(conn)}
  <div class="group">
    <div class="row" id="s-c-lan"><Icon name="wifi" /><span class="grow">Home network<small>{!conn ? 'Checking…' : homeOn() === false ? 'Off. Your devices reach ' + host.here + ' only away from home or over Bluetooth.' : conn.lan?.active ? `On · ${homeName(conn.lan.label || conn.lan.network || '') || 'this network'} · your phones and PCs connect here, encrypted` : conn.lan?.prompt || live.config.lanPrompt ? 'Waiting for your OK to let Orbit through the firewall' : conn.lan?.error && conn.lan.error !== 'not on a trusted network' && conn.lan.error !== 'no home network connection' ? conn.lan.error : 'On · works when ' + host.here + ' is on one of your home networks'}</small></span>
      {#if conn?.lan?.prompt || live.config.lanPrompt}
        <button type="button" class="btn sm primary press" onclick={() => allowLan().then((ok) => { if (ok) refreshConn(); })} title={host.lanAsk ? host.lanAsk[0].toUpperCase() + host.lanAsk.slice(1) : undefined}>Allow</button>
      {:else if cfg?.lan}{@render sw(homeOn() !== false, 'Home network', (v) => setHomeOn(v))}
      {:else}<span class="pill" class:on={conn?.lan?.active}>{conn?.lan?.active ? 'On' : 'Off'}</span>{/if}</div>
    {#if homeAsk(conn) && homeOn() !== false}
      {@const a = homeAsk(conn)!}
      <div class="row ask" id="s-c-trust"><span class="grow">{useLine(a)}<small>{ASK_WHY}</small></span>
        <button type="button" class="btn sm primary press" disabled={askBusy} onclick={() => answer(a.tag, true)}>Yes</button>
        <button type="button" class="btn sm press" disabled={askBusy} onclick={() => answer(a.tag, false)}>Not here</button></div>
    {:else if conn?.lan?.legacy?.length && !conn?.lan?.trusted}
      <div class="row" id="s-c-trust"><span class="grow">Trust your home network again<small>Orbit now tells networks apart by their router, so {conn.lan.legacy.join(', ')} is no longer trusted.</small><small>Open this page on your home network and trust it here.</small></span>
        {#if conn.lan.network}<button type="button" class="btn sm press" onclick={() => trustNetwork(conn.lan.network)}>Trust this network</button>{/if}</div>
    {/if}
    {#if cfg?.lan}
      {#each conn?.lan?.networks || [] as n (n.name)}
        <div class="row sub">
          <Icon name="home" />
          <span class="grow">{n.label || homeName(n.show || n.name) || n.show || n.name}<small>{[n.label && homeName(n.show || n.name), n.current && 'On it now', n.legacy && 'From an older Orbit, matches no network'].filter(Boolean).join(' · ') || 'Home network'}</small></span>
          {#if !n.legacy}<button type="button" class="ib sm press" onclick={() => { netEdit = netEdit === n.name ? '' : n.name; netLabel = n.label || ''; }} aria-label={`Rename ${n.label || n.show || n.name}`} title="Rename"><Icon name="edit" size={15} /></button>{/if}
          <HoldButton cls="ib sm" label={`forget ${n.label || n.show || n.name}`} onconfirm={() => forgetNetwork(n.name)}><Icon name="trash" size={15} /></HoldButton>
        </div>
        {#if netEdit === n.name}
          <form class="row pf" onsubmit={(e) => labelNetwork(e, n.name)} transition:slide={{ duration: ms(200) }}>
            <input class="input" bind:value={netLabel} maxlength="40" placeholder="Home" aria-label="Network name" autocomplete="off" />
            <button class="btn primary sm press">Save name</button><button type="button" class="btn sm press" onclick={() => (netEdit = '')}>Cancel</button>
          </form>
        {/if}
      {/each}
    {/if}
    <div class="row" id="s-c-ts"><Icon name="globe" /><span class="grow">Away from home
      {#if !conn}<small>Checking…</small>
      {:else if awayNow}<small>On · through Tailscale{conn.tailscale?.ip ? ` · ${conn.tailscale.ip}` : ''}</small>
      {:else}<small>Off · Add Tailscale to use Orbit anywhere</small><small>{AWAY_HOW}</small>{/if}</span>
      {#if conn && !awayNow}<button type="button" class="btn sm press" onclick={() => openUrl('https://tailscale.com/download')}>Get Tailscale</button>{/if}
      {#if awayNow}<span class="pill on">On</span>{/if}</div>
    <div class="row" id="s-c-bt"><Icon name="bluetooth" /><span class="grow">Bluetooth<small>{conn?.bt?.active ? 'On · paired phones nearby reach ' + host.here + ' without Wi-Fi' : conn?.bt?.error || 'Off'}</small></span>
      {#if cfg && cfg.bluetooth && typeof cfg.bluetooth === 'object'}{@render sw((cfg.bluetooth as { enabled?: boolean }).enabled === true, 'Bluetooth', (v) => put({ bluetooth: { enabled: v } }, v ? 'Bluetooth on' : 'Bluetooth off').then(refreshConn))}
      {:else}<span class="pill" class:on={conn?.bt?.active}>{conn?.bt?.active ? 'On' : 'Off'}</span>{/if}</div>
    {#if host.lanHint}<div class="row"><small class="grow">{host.lanHint}</small></div>{/if}
    {#if cfg && cfg.lan}
      <div class="row" id="s-c-full"><span class="grow">Full access on the home network<small>On a home network, paired phones get every permission without asking.</small><small>Anything you set to Deny stays denied.</small></span>{@render sw(cfg.lan.full === true, 'Full access on the home network', (v) => setHomeFull(v))}</div>
    {/if}
  </div>
{/snippet}

<!-- a phone left home while this PC stays (Features → Battery alerts: the left-behind alerts) -->
{#snippet leftHome()}
  {#if cfg && 'leftHomeNotice' in cfg}
    {@const off = awayOn(conn) === false}
    <div class="group">
      <!-- the phone tells this PC it left over Tailscale only: without it the row is off, its choice kept for later -->
      <div class="row" id="s-c-left" class:needs={off}><span class="grow">Tell me when a device leaves home<small>Get a notification when a phone leaves your home Wi-Fi while {host.here} and your other devices stay.</small>{#if off}<small class="nt">{NEEDS_TS} · <button type="button" class="link" onclick={() => go('conn')}>Connections</button></small>{/if}</span>{@render sw(!off && cfg.leftHomeNotice === true, 'Tell me when a device leaves home', (v) => put({ leftHomeNotice: v }), off)}</div>
    </div>
  {/if}
{/snippet}

<!-- clipboard history, copied images and codes on the island (PROTOCOL 27) -->
{#snippet clipboard()}
  <h3 class="label first" id="s-clips">Clipboard</h3>
  <ClipSettings />
{/snippet}

{#snippet lock()}
  <div class="group">
    <div class="row" id="s-lock"><span class="grow">Lock Orbit<small>Asks for a PIN{host.hello ? ` or ${host.hello}` : ''} when this window opens, and after 5 minutes idle or hidden.</small></span>
      <div class="seg" role="radiogroup" aria-label="Lock Orbit">
        {#each [['off', 'Off'], ['pin', 'PIN'], ['hello', host.helloShort]].filter(([k]) => k !== 'hello' || host.hello || lockMode === 'hello') as [k, l] (k)}
          <button type="button" role="radio" aria-checked={(lockEdit || lockMode) === k} onclick={() => setLock(k)}>{l}</button>
        {/each}
      </div>
    </div>
    {#if lockEdit || session.mustChangePin}
      <form class="row pf" onsubmit={saveLock} transition:slide={{ duration: ms(200) }}>
        <input class="input mono" type="password" inputmode="numeric" maxlength="16" bind:value={pin} placeholder="New PIN (6–16 digits)" aria-label="New PIN" autocomplete="new-password" />
        <input class="input mono" type="password" inputmode="numeric" maxlength="16" bind:value={pin2} placeholder="Repeat PIN" aria-label="Repeat the PIN" autocomplete="new-password" />
        <button class="btn primary sm press">Save PIN</button>
        {#if lockEdit}<button type="button" class="btn sm press" onclick={() => (lockEdit = '')}>Cancel</button>{/if}
        <small class:err={!!lockErr}>{lockErr || ((lockEdit || lockMode) === 'hello' ? `${host.hello} unlocks Orbit. The PIN is a backup when ${host.helloShort} isn’t available.` : 'Each wrong PIN makes you wait longer.')}</small>
      </form>
    {:else if lockMode !== 'off'}
      <div class="row"><small class="grow">{lockMode === 'hello' ? `${host.hello} unlocks Orbit, or your PIN when ${host.helloShort} isn’t available.` : 'Your PIN unlocks Orbit.'}</small>
        <button type="button" class="btn sm press" onclick={() => (lockEdit = lockMode)}>Change PIN</button></div>
    {/if}
  </div>
{/snippet}

<!-- Labs' one row went to Features → AI agents (the Labs section is gone), headed by what it does: without a heading
     it would read as part of "Muted agents" above it -->
{#snippet labs()}
  <h3 class="label">Reaching an iPhone</h3>
  <div class="group">
    <div class="row" id="s-labs-iospush"><Icon name="phone" /><span class="grow">iPhone push<small>AI agents’ questions and calls reach a paired iPhone through its push relay. Only the iPhone can read them.</small><small>Needs Orbit for iPhone with push, which isn’t released yet.</small></span>
      {@render sw(cfg?.labs?.iosPush === true, 'iPhone push', (v) => put({ labs: { ...(cfg?.labs || {}), iosPush: v } }, v ? 'iPhone push on' : 'iPhone push off'))}</div>
  </div>
{/snippet}

{#snippet about()}
  <div class="group">
    <div class="row" id="s-version"><Icon name="orbit" /><span class="grow">Orbit {session.boot?.version || ''}</span></div>
    <div class="row guide" id="s-licences"><Icon name="file" /><span class="grow">Open-source licences<small>Copyright © Ayan Shrivastava (@pyANSH) and the Orbit contributors. Orbit is free software under the GNU GPL, version 3 or later, and comes with no warranty. It uses open-source components under their own licences.</small></span>
      <span class="gl">
        <button type="button" class="btn sm press" aria-pressed={licShown === 'notices'} onclick={() => showLicence('notices')}>Third-party notices</button>
        <button type="button" class="btn sm press" aria-pressed={licShown === 'licence'} onclick={() => showLicence('licence')}>GPL licence</button>
        <button type="button" class="btn sm press" onclick={() => openUrl(SOURCE_URL)}><Icon name="external" size={14} />Source code</button>
      </span></div>
    {#if licShown && licences}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <pre class="lic mono" tabindex="0" aria-label={licShown === 'notices' ? 'Third-party notices' : 'GPL licence'}>{reflowText(licShown === 'notices' ? licences.notices : licences.licence)}</pre>
    {/if}
    <div class="row" id="s-advanced"><Icon name="settings" /><span class="grow">Advanced settings<small>Show every setting: tuning numbers, per-place overrides and developer options. Hidden settings keep working as they are set.</small></span>
      {@render sw(adv.on, 'Advanced settings', (v) => setAdvanced(v))}</div>
    <div class="row guide" id="s-privacy-page"><Icon name="shield" /><span class="grow">Privacy<small>What Orbit keeps, where, and every case where something leaves your devices.</small></span>
      <button type="button" class="btn sm press" onclick={() => openUrl(PRIVACY_URL)}><Icon name="external" size={14} />Read</button></div>
  </div>
  <h3 class="label">Help</h3>
  <div class="group">
    <div class="row guide" id="s-guide"><span class="grow">Get to know Orbit<small>A short tour, a checklist and what’s new.</small></span>
      <span class="gl">
        <button type="button" class="btn sm press" onclick={() => openGuide('tour')}><Icon name="play" size={14} />Take the tour</button>
        <button type="button" class="btn sm press" onclick={() => openGuide('start')}><Icon name="list_checks" size={14} />Quick start</button>
        <button type="button" class="btn sm press" onclick={() => openGuide('new')}><Icon name="sparkles" size={14} />What’s new</button>
      </span></div>
    <!-- docs/ONBOARDING.md: the same two setup pages again -->
    <div class="row" id="s-setup"><span class="grow">Setup<small>Your home network, permissions and your phone, on two pages.</small></span>
      <button type="button" class="btn sm press" onclick={() => openSheet('onboarding')}><Icon name="list_checks" size={14} />Run setup again</button></div>
    <div class="row" id="s-keys"><span class="grow">Keyboard<small><kbd>{host.mod}</kbd> <kbd>K</kbd> or type: search and run · <kbd>1</kbd>–<kbd>9</kbd> shortcuts · <kbd>{host.mod}</kbd> <kbd>Z</kbd> undo · <kbd>Esc</kbd> back · <kbd>/</kbd> search settings{#if hotkey.length}{' '}· {#each hotkey as k, i (i)}<kbd>{k}</kbd>{' '}{/each}open Orbit{/if}</small></span></div>
    <div class="row" id="s-log"><span class="grow">Log<small class="mono">{host.log} · port {session.boot?.port || live.config.port || 17800}</small></span></div>
  </div>
{/snippet}

<style>
  .link { color: var(--live); font-weight: 500; }
  button.link { all: unset; cursor: pointer; color: var(--live); font-weight: 500; }
  button.link:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; border-radius: 2px; }
  .row.ask { background: color-mix(in srgb, var(--live) 7%, transparent); flex-wrap: wrap; }
  .row.sub { padding-left: 46px; }
  .row.needs .grow > :not(small.nt) { opacity: .6; }
  small.nt { color: var(--muted); font-weight: 500; }
  .row small.on { color: var(--live); }
  .link:hover { text-decoration: underline; }
  .st { display: grid; gap: 8px; }
  .st.wide { grid-template-columns: 216px minmax(0, 1fr); gap: 32px; align-items: start; }

  /* the category list: a sidebar when wide, grouped rows like a phone's settings when narrow */
  .nav { display: grid; gap: 14px; align-content: start; }
  .wide .nav { position: sticky; top: 0; max-height: calc(100dvh - 64px); overflow: auto; padding: 4px 2px 24px; scrollbar-width: none; gap: 16px; }
  .sq { position: relative; }
  .sq > :global(.icon) { position: absolute; left: 11px; top: 50%; translate: 0 -50%; color: var(--muted); pointer-events: none; }
  .sq .input { width: 100%; padding-left: 34px; padding-right: 34px; }
  .sq kbd { position: absolute; right: 10px; top: 50%; translate: 0 -50%; pointer-events: none; }
  .sq .input:focus ~ kbd { display: none; }
  .ng { display: grid; gap: 6px; }
  .ng .label { padding: 0 4px; }
  .nl { display: grid; }
  .st:not(.wide) .nl { background: var(--surface); border-radius: var(--r-card); overflow: hidden; }
  .ni { display: flex; align-items: center; gap: 12px; width: 100%; padding: 12px 14px; min-height: 48px; text-align: left; color: var(--text); font-size: 14px; }
  .ni + .ni { border-top: 1px solid var(--line); }
  .ni .grow { flex: 1; min-width: 0; }
  .ni :global(.icon) { color: var(--muted); flex: none; }
  .ni small { color: var(--muted); font-size: var(--fs-meta); }
  .ni:hover { background: var(--raised); }
  .ni.sub { padding-left: 44px; min-height: 40px; font-size: 13px; color: var(--muted); }
  .wide .ni { gap: 10px; min-height: 34px; padding: 7px 10px; border-radius: var(--r-button); font-size: 13px; color: var(--muted); }
  .wide .ni + .ni { border-top: 0; }
  .wide .nl { gap: 2px; } /* hover and the open category never run together */
  .wide .ni:hover { color: var(--text); background: var(--raised); }
  .wide .ni[aria-current='page'] { color: var(--text); font-weight: 500; background: color-mix(in srgb, var(--live) 14%, transparent); }
  .wide .ni[aria-current='page'] :global(.icon) { color: var(--live); }
  .wide .ni.sub { padding-left: 36px; min-height: 30px; font-size: 12.5px; }
  .wide .ng.end { padding-top: 6px; border-top: 1px solid var(--line); }
  /* the features that are on, under Features: compact, one line each, their group names quiet */
  .ng.fg { gap: 2px; }
  .ng.fg + .ng.fg { margin-top: -6px; }
  .st:not(.wide) .ng.fg + .ng.fg { margin-top: 0; }
  .gl { font-size: 11px; font-weight: 500; color: var(--muted); letter-spacing: .02em; text-transform: none; opacity: .85; }
  .ni.f .grow { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .wide .ni.f { min-height: 30px; padding: 5px 10px; }
  .ni:focus-visible { outline: 2px solid var(--live); outline-offset: -2px; }
  .none { padding: 4px; }

  /* one category */
  .pane { min-width: 0; outline: none; }
  .pt { font-size: 20px; font-weight: 600; padding: 6px 4px 10px; }
  .pb { display: grid; gap: 8px; }
  .pb > .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .pb > .label.first, .pb > .label:first-child { padding-top: 2px; }
  .lead { padding: 0 4px 4px; }
  .pb :global(.flash) { animation: flash 1.6s ease-out; }
  /* lib/pagerows.ts: hidden rows take no room; the first row showing draws no divider above itself */
  .pb :global([data-hide]) { display: none !important; }
  .pb :global(.group > [data-first]) { border-top: 0; }
  .pb :global(.label[data-first]) { padding-top: 2px; }
  .ni .tag { margin-left: auto; font-size: 11px; color: var(--faint); }
  @keyframes flash { from { background-color: color-mix(in srgb, var(--live) 18%, var(--surface)); } }
  .row b { font-weight: 500; display: block; }
  .row :global(.icon) { color: var(--muted); }
  .w { max-width: 220px; }
  .pf { flex-wrap: wrap; }
  .qs select { width: auto; max-width: 150px; min-height: 32px; padding: 4px 10px; font-size: 13px; border-radius: 10px; }
  .qs small kbd { margin-right: 1px; }
  .pf .input { flex: 1 1 140px; }
  .pf small { flex-basis: 100%; }
  .pr + .pr { border-top: 1px solid var(--line); }
  .pr .row { border: 0; }
  .trust { display: grid; gap: 6px; padding: 0 14px 12px 44px; }
  .trust small { color: var(--muted); font-size: var(--fs-meta); }
  .trust .seg { justify-self: start; }
  .notes { display: grid; gap: 4px; padding: 0 14px 12px 44px; }
  .notes small { color: var(--muted); font-size: var(--fs-meta); }
  .notes b { font-weight: 500; color: var(--text); }
  .pill { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; background: var(--raised); color: var(--muted); }
  .guide { flex-wrap: wrap; }
  .lic { margin: 0; max-height: 360px; overflow: auto; padding: 12px 14px; border-top: 1px solid var(--line); white-space: pre-wrap; overflow-wrap: anywhere; font-size: 12px; color: var(--muted); }
  .gl { display: flex; flex-wrap: wrap; gap: 6px; }
  .pill.on { background: color-mix(in srgb, var(--live) 18%, transparent); color: var(--live); }
  /* app pickers: Do Not Disturb and pop-ups */
  .fa { flex-wrap: wrap; }
  .fq { flex: 1 1 100%; }
  .fe { flex-basis: 100%; color: var(--muted); font-size: var(--fs-meta); }
  .fl { flex-basis: 100%; list-style: none; padding: 0; max-height: 240px; overflow: auto; display: grid; gap: 2px; }
  .fi { display: flex; align-items: center; gap: 10px; width: 100%; padding: 7px 10px; border-radius: 10px; text-align: left; color: var(--muted); }
  .fi:hover { background: var(--raised); }
  .fi .grow { flex: 1; min-width: 0; display: grid; color: var(--text); font-size: 13px; }
  .fi small { color: var(--faint); font-size: 11px; }
  .fi[aria-checked='true'] :global(.icon) { color: var(--live); }
  /* appearance (PROTOCOL 34) */
  .pal { flex-wrap: wrap; }
  .sw-row { display: flex; flex-wrap: wrap; gap: 8px; }
  .swatch {
    display: grid; place-items: center; width: 28px; height: 28px; border-radius: 50%; padding: 0; color: #fff;
    background: var(--c); border: 2px solid transparent; box-shadow: 0 0 0 1px var(--line) inset; cursor: pointer;
    transition: transform var(--dur-snappy) var(--ease-snappy), box-shadow var(--dur-snappy) var(--ease-snappy);
  }
  .swatch.mono { background: linear-gradient(135deg, #fafafa 0 50%, #09090b 50% 100%); }
  .swatch:hover { transform: scale(1.08); }
  .swatch[aria-checked='true'] { box-shadow: 0 0 0 2px var(--bg), 0 0 0 4px var(--c, var(--text)); }
</style>
