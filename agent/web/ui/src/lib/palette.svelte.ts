// SPDX-License-Identifier: GPL-3.0-or-later
// The command palette's live state, shared by the dashboard's palette (components/Palette.svelte: Ctrl+K or just
// type) and the quick launcher window (components/Launcher.svelte, PROTOCOL 23.4: the global hotkey). It holds the
// query, the selection, the second Enter that confirms what can't be undone, the phone's contacts ("call mom") and
// the clipboard history ("clip …", Ctrl+Shift+V, PROTOCOL 27), and builds the items (lib/palette.ts palItems).
// What "open" means is the host's: the palette opens a device or a sheet in this window, the launcher asks the Orbit
// window to (window intents, lib/launcher.ts). Item runs return what they start (a promise when async) so the
// launcher can wait for the outcome; the palette ignores it.
// Construct it while a component initialises: its effects (debounced searches) belong to that component.
import { api, enc, post, type ApiError } from './api';
import { clipPalItems, clipQuery, fetchClips, type Clip } from './clips';
import { progressText } from './checklist'; // docs/NOTES.md 8
import { vault, type Entry } from './notes.svelte';
import { parseCommand } from './core';
import { contactQuery, delayHint, palItems, type Contact, type PalCtx, type PalItem } from './palette';
import { callQuery, normIntent, saidHint, saidItems, withSaid, type IntentAnswer } from './intent'; // plain sentences (PROTOCOL 49.11)
import { host } from './session.svelte';
import { callAct, defaultPhone, devices, extra, live, loadDevices, media, mods, openLatestShot, run, runScene, selfId, sendClip, takeShot } from './store.svelte';
import { dndPaused, toggleDND } from './dnd.svelte'; // Do Not Disturb for an hour
import { loadPrivacy, pause, priv, resume, togglePrivacy, turnOff, turnOn } from './privacy.svelte';
import { featureIds, offOf, palFeature } from './features'; // Settings → Features (PROTOCOL 48.5) // Privacy mode and Pause Orbit
import { PAUSE_HOURS, hoursLabel, pausedText } from './privacy';
import { codingHere, toggleGaming, toggleSaver } from './shortcuts.svelte'; // gaming mode (PROTOCOL 18.1), Coding mode (53)
import { saverHere, saverOf } from './saver'; // Orbit power saver (PROTOCOL 18)
import { actionBody, durLabel, parseDuration } from './coding'; // Coding mode (PROTOCOL 53)
import { canMirror, gamingText, pkgLabel } from './devices';
import { openPhoneAppWin, phoneAppLabel, phoneAppsOpen, phoneRecents } from '../screen/phoneapps.svelte'; // a phone's apps (PROTOCOL 24)
import { toggleMeet } from './meetkeys'; // the meeting shortcuts' actions (PROTOCOL 49.10)
import { ClaudeAsk } from './claudeask.svelte';
import { claudePalRows, loadClaudePal } from './claudepal.svelte'; // the Ask Claude shortcuts' actions (PROTOCOL 49.16)
import type { Device } from './types';
import { toast, type Sheet } from './ui.svelte';

export interface PaletteHost {
  device: (id: string) => unknown; // open a device's view
  sheet: (s: Sheet, arg?: string) => unknown; // open a sheet (arg: a Settings section, a device id, a clips search)
  copy: (c: Clip) => unknown; // Enter on a clipboard-history row: copy it here
}

export class PaletteState {
  q = $state('');
  sel = $state(0);
  confirm = $state(''); // the hold item waiting for its second Enter
  clipMode = $state(false); // Ctrl+Shift+V: the results are the clipboard history
  contacts = $state<{ q: string; items: Contact[] } | null>(null);
  clipRes = $state<{ q: string; items: Clip[] } | null>(null);
  said = $state.raw<IntentAnswer | null>(null); // what the agent understood of a query (GET /api/intent)
  ask = new ClaudeAsk(); // a question to Claude and its answer, shown in place of the results
  saidOff = false; // an agent without GET /api/intent: don't ask again
  checklists = $state.raw<Entry[]>([]); // the live checklists (docs/NOTES.md 8), each a row by its title
  h: PaletteHost;

  constructor(h: PaletteHost, init = '') {
    this.h = h;
    this.q = init;
    loadPrivacy(); // the Privacy mode and Pause commands (also in the quick launcher's own window)
    loadClaudePal(); // the Ask Claude rows' language and place
    if (!offOf(live.config).has('notes')) vault.checklists().then((c) => (this.checklists = c)).catch(() => {}); // an older agent: none
    $effect(() => { void this.items.length; if (this.sel >= this.items.length) this.sel = Math.max(0, this.items.length - 1); });
    $effect(() => {
      // contacts come from the phone's cached list on the agent (debounced); "can you call mom" asks for "mom"
      const cq = callQuery(this.saidNow) || contactQuery(parseCommand(this.q).text), phone = this.phone;
      if (!phone || cq.length < 2 || /^\+?[\d\s\-().]+$/.test(cq) || this.contacts?.q === cq) return;
      const id = phone.id;
      const t = window.setTimeout(async () => {
        try {
          const r = await api(`/api/contacts/${enc(id)}?q=${enc(cq)}`, { timeout: 6000 });
          const list = (Array.isArray(r.contacts) ? r.contacts : []).map((c: Contact) => ({ ...c, numbers: (Array.isArray(c.numbers) ? c.numbers : []).filter((n) => n && typeof n.number === 'string') }))
            .filter((c: Contact) => c.numbers.length).slice(0, 4);
          this.contacts = { q: cq, items: list };
        } catch { this.contacts = { q: cq, items: [] }; }
      }, 160);
      return () => clearTimeout(t);
    });
    // plain sentences (PROTOCOL 49.11): what the agent understands of the query, a moment after typing stops. The
    // rows never wait for it; an answer for an older query is dropped.
    $effect(() => {
      const q = this.q.trim();
      if (!q || q.length > 2000 || this.clipQ != null || this.saidOff || this.said?.q === q) return; // 2000: Ask Claude’s most
      const t = window.setTimeout(() => this.fetchSaid(q), 90);
      return () => clearTimeout(t);
    });
    // --- clipboard history (PROTOCOL 27) ---
    $effect(() => {
      const cq = this.clipQ;
      if (cq == null || this.clipRes?.q === cq) return;
      const t = window.setTimeout(() => fetchClips(cq).then((r) => (this.clipRes = { q: cq, items: r.on ? r.items : [] })).catch(() => (this.clipRes = { q: cq, items: [] })), 120);
      return () => clearTimeout(t);
    });
  }

  // The settings and screens the palette finds ("pair", "permissions", "triggers"…), opened by the host.
  settings = $derived.by(() => {
    const open = this.h.sheet, self = devices().find((d) => d.id === selfId()), off = offOf(live.config), here = featureIds(host.os);
    // Turn Orbit off: during a meeting the agent asks first, and Settings shows the question (Pause row)
    const offAsk = async () => { if (!(await turnOff()) && priv.ask) open('settings', 'pause'); };
    return [
      { label: 'Add a phone', icon: 'qr', words: 'pair a device phone tablet pc add new code qr', run: () => open('settings', 'pair') },
      { label: 'Settings', icon: 'settings', words: 'settings preferences options config', run: () => open('settings') },
      { label: 'Paired devices & trust', icon: 'shield', words: 'trust paired unpair', run: () => open('settings', 'paired') },
      { label: 'Permissions', icon: 'shield', words: 'permissions allow ask deny access privacy accessibility screen recording', run: () => open('settings', 'perms') },
      { label: 'Calls and notifications settings', icon: 'bell', words: 'modules calls notifications remote enable pop ups', run: () => open('settings', 'modules') },
      { label: 'Lock Orbithread', icon: 'lock', words: 'lock orbit app lock pin hello touch id password', run: () => open('settings', 'lock') },
      { label: 'Customise board', icon: 'dashboard', words: 'customize widgets layout', run: () => open('settings', 'look') },
      { label: 'Edit shortcuts', icon: 'edit', words: 'shortcuts scenes quick buttons pin', run: () => open('shortcuts') },
      // the Meetings page (PROTOCOL 49.9), where meetings exist (the filter below: lib/shared/features.json)
      { feat: 'meetings', label: 'Meetings', icon: 'users', words: 'meetings meeting notes transcript recordings calls minutes summary', run: () => open('meetings') },
      { feat: 'notes', label: 'Notes', icon: 'note', words: 'notes vault notebook obsidian markdown files share database databases inbox journal', run: () => open('notes') }, // docs/NOTES.md
      { feat: 'notes', label: 'CRM', icon: 'briefcase', words: 'crm customers contacts people companies deals pipeline projects follow-ups followups sales notes', run: () => open('notes', 'crm:') }, // docs/NOTES.md 11
      { feat: 'notes', label: 'Checklists', icon: 'list_checks', words: 'checklists checklist steps to do todo tick ai agent notes', run: () => open('notes') }, // docs/NOTES.md 8: Home lists them
      ...this.checklists.map((c) => ({ feat: 'notes', label: c.title || c.path, icon: 'list_checks', words: `checklist ${c.title || ''} ${c.checklist ? progressText(c.checklist) : ''}`, run: () => open('notes', c.path) })),
      { feat: 'claude', label: 'Claude’s last answer', icon: 'message', words: 'claude chat conversation reply continue session ask resume terminal last answer', run: () => this.ask.last(), stay: true }, // PROTOCOL 49.14
      ...claudePalRows().map((r) => ({ ...r, feat: 'claude' })), // the Ask Claude shortcuts' actions (PROTOCOL 49.16): the island shows what happened
      { feat: 'agents', label: 'Inbox', icon: 'sparkles', words: 'agent agents inbox messages questions reports alerts ask claude codex ai answer', run: () => open('inbox') }, // docs/NOTES.md 6
      ...(import.meta.env?.DEV ? [ // dev mock only (mock/agentmsg.ts): a new message arrives a moment later
        { label: 'Mock: an agent asks a question', icon: 'help', words: 'mock dev agent question ask incoming', run: () => { post('/api/dev/agentmsg', { kind: 'question' }).catch(() => {}); } },
        { label: 'Mock: an agent calls me (urgent)', icon: 'call', words: 'mock dev agent urgent call me alert incoming', run: () => { post('/api/dev/agentmsg', { kind: 'urgent' }).catch(() => {}); } },
        { label: 'Mock: an agent calls about its question', icon: 'call', words: 'mock dev agent call escalate incoming', run: () => { post('/api/dev/agentmsg', { kind: 'call' }).catch(() => {}); } },
        { label: 'Mock: an agent makes a priority call', icon: 'alert', words: 'mock dev agent priority call emergency incoming', run: () => { post('/api/dev/agentmsg', { kind: 'priority' }).catch(() => {}); } },
        { label: 'Mock: an agent opens a live call', icon: 'call', words: 'mock dev agent live call talk incoming', run: () => { post('/api/dev/livecall', { do: 'start' }).catch(() => {}); } },
        { label: 'Mock: an agent sends an alert', icon: 'bell', words: 'mock dev agent alert incoming', run: () => { post('/api/dev/agentmsg', { kind: 'alert' }).catch(() => {}); } },
      ] : []),
      // Privacy mode and Pause Orbit (lib/privacy.svelte.ts), where the agent has them
      ...(priv.v ? [
        { label: priv.v.on ? 'Turn off privacy mode' : 'Turn on privacy mode', icon: 'hide', words: 'privacy mode private hide notifications screen share sharing presenting', run: togglePrivacy },
        ...(priv.v.off
          ? [{ label: 'Turn Orbithread on', icon: 'power', words: 'turn orbit on back resume start enable unpause', run: turnOn }]
          : priv.v.paused
          ? [{ label: `Resume Orbithread · ${pausedText(priv.v)}`, icon: 'play', words: 'resume unpause pause orbit back on', run: resume },
            { label: 'Turn Orbithread off', icon: 'power', words: 'turn orbit off stop disable quit until i turn it on', run: () => offAsk() }]
          : [...PAUSE_HOURS.map((h) => ({ label: `Pause Orbithread for ${hoursLabel(h)}`, icon: 'pause', words: `pause orbit off break stop ${h} hours hour`, run: () => pause(h) })),
            { label: 'Turn Orbithread off', icon: 'power', words: 'turn orbit off stop disable quit until i turn it on', run: () => offAsk() }]),
      ] : []),
      // gaming mode on this PC (PROTOCOL 18.1), where the agent has it
      ...(gamingText(self) ? [{ label: self?.gaming ? (self.gamingUntil ? 'Turn off gaming mode' : 'Gaming mode settings') : 'Turn on gaming mode for 3 hours', icon: 'gamepad', words: 'gaming mode game play quiet agents calls', run: toggleGaming }] : []),
      // Orbit power saver on this PC (PROTOCOL 18): "power saver", "eco", "save power"
      ...(self && saverHere(self) ? [{ label: saverOf(self) ? 'Turn off Orbithread power saver' : 'Turn on Orbithread power saver', icon: 'eco',
        words: `orbit power saver eco mode save power battery saver energy low power quiet ${saverOf(self) ? 'off stop end' : 'on start'}`, run: toggleSaver },
        { label: 'Orbithread power saver settings', icon: 'settings', words: 'orbit power saver eco save power battery saver settings what it pauses automatic', run: () => open('settings', 'saver') }] : []),
      // Coding mode on this PC (PROTOCOL 53), where the agent has it: on (until turned off), off, for a while ("coding 3h")
      ...(self && codingHere(self) ? this.codingRows(self, open) : []),
      // a meeting (PROTOCOL 49.8): the answer, or why there's none, shows on the island
      { feat: 'meetings', label: 'Answer that', icon: 'message', words: 'meeting answer reply suggest what should i say help me answer claude', run: () => post('/api/voice/meeting/answer').catch(() => {}) },
      // the meeting shortcuts' actions (PROTOCOL 49.10): the island shows what happened
      { feat: 'meetings', label: 'Start or end listening to a meeting', icon: 'mic', words: 'meeting start stop end listen listening follow transcript', run: () => toggleMeet(false).catch(() => {}) },
      { feat: 'meetings', label: 'Start or stop recording the meeting', icon: 'film', words: 'meeting record recording start stop save notetaker', run: () => toggleMeet(true).catch(() => {}) },
      { feat: 'automation', label: 'Automations', icon: 'sparkles', words: 'triggers rules automation automate when leave home battery bedtime', run: () => open('rules') }, // PROTOCOL 26
      { label: 'Refresh devices', icon: 'refresh', words: 'refresh reload rescan', run: () => loadDevices(true) },
      { label: 'Features', icon: 'toggle', words: 'features turn on off enable disable switch', run: () => open('settings', 'features') }, // PROTOCOL 48.5
    ].filter((r: { feat?: string }) => !r.feat || (here.has(r.feat) && !off.has(r.feat))); // nothing of a feature this computer doesn't have (lib/shared/features.json) or that is off (Settings → Features)
  });
  phone = $derived(mods().calls ? defaultPhone() : null);

  // codingRows: the palette's Coding mode rows (feature "coding"). "coding 90m" offers that time too.
  private codingRows(self: Device, open: PaletteHost['sheet']) {
    const on = !!self.codingMode?.on, words = 'coding mode low power agents energy electricity';
    const go = (a: string, body: Record<string, unknown> = {}) => () => run(self, a, body, { toast: true });
    const typed = parseDuration(/^\s*coding(?: mode)?(?: for)?\s+(.+)$/i.exec(this.q)?.[1]);
    const rows = [
      on ? { feat: 'coding', label: 'Turn off Coding mode', icon: 'leaf', words: `${words} off stop end`, run: go('coding_off') }
        : { feat: 'coding', label: 'Turn on Coding mode', icon: 'leaf', words: `${words} on start`, run: go('coding_on') },
      { feat: 'coding', label: 'Coding mode for 2 hours', icon: 'leaf', words: `${words} 2h 2 hours two`, run: go('coding_on', actionBody({ minutes: 120 })) },
      { feat: 'coding', label: 'Coding mode settings', icon: 'settings', words: `${words} settings schedule cheap hours watchdog hogs auto kill`, run: () => open('settings', 'feature:coding') },
    ];
    if (typed && typed !== 120) rows.unshift({ feat: 'coding', label: `Coding mode for ${durLabel(typed)}`, icon: 'leaf', words: `${words} ${this.q.toLowerCase()}`, run: go('coding_on', actionBody({ minutes: typed })) });
    return rows;
  }

  // act: a device action row; what opens UI goes to the host.
  act = (d: Device, a: string, x: Record<string, unknown>) => {
    if (a === 'send_clip') return sendClip(d);
    if (a === 'send_file') return this.h.device(d.id);
    if (a === 'screen') return this.h.sheet('screen', d.id);
    if (a === 'mirror') return this.h.sheet('mirror', d.id);
    if (a === 'screenshot') return takeShot(d); // PROTOCOL 31.2
    if (a === 'play_pause' || a === 'next' || a === 'previous') return media(d, a);
    return run(d, a, x, { toast: true });
  };

  // a phone's recently opened apps (pref mirApps), when something is typed
  phoneApps = $derived.by(() => {
    if (!this.q.trim()) return [];
    const sub = phoneAppsOpen() === 'screen' ? 'Phone app · on the phone’s screen' : 'Phone app · in its own window';
    return devices().filter(canMirror).flatMap((d) => phoneRecents(d.id).map((pkg) => {
      const label = phoneAppLabel(d.id, pkg) || pkgLabel(pkg);
      return { dev: d, pkg, label, sub, run: () => openPhoneAppWin(d.id, { pkg, label }, 'auto') };
    }));
  });
  ctx: PalCtx = $derived({
    devices: devices(), selfId: selfId(), here: host.Here, scenes: extra.scenes || [], ringing: extra.ringing, phone: this.phone, contacts: this.contacts, act: this.act, latestShot: openLatestShot,
    settings: this.settings,
    openDevice: (d) => this.h.device(d.id), runScene: (s) => runScene(s),
    dial: (p, n) => callAct(p.id, 'dial', { number: n }),
    dnd: { on: dndPaused(), toggle: toggleDND },
    phoneApps: this.phoneApps,
  });
  base: PalItem[] = $derived(palItems(this.q, this.ctx, mods().screen && mods().remote, mods().screen).filter((i) => !offOf(live.config).has(palFeature(i.id))));
  // plain sentences (PROTOCOL 49.11): the agent's answer while it's for the query in the field
  saidNow = $derived(this.said && this.said.q === this.q.trim() ? this.said : null);
  saidRows: PalItem[] = $derived(saidItems(this.saidNow, this.ctx, {
    remote: mods().screen && mods().remote, shots: mods().screen,
    meet: featureIds(host.os).has('meetings') ? (record) => toggleMeet(record) : null,
    answer: featureIds(host.os).has('meetings') ? () => post('/api/voice/meeting/answer').catch(() => {}) : null,
    ask: (text) => this.ask.ask(text),
  }));
  hint = $derived(delayHint(this.q) || saidHint(this.saidNow));

  // --- clipboard history (PROTOCOL 27): "clip …" / "v …", or Ctrl+Shift+V switches the results to clips ---
  clipQ = $derived(this.clipMode ? this.q.trim() : clipQuery(this.q));
  items: PalItem[] = $derived(this.clipQ == null ? withSaid(this.base, this.saidRows)
    : clipPalItems(this.clipRes?.q === this.clipQ ? this.clipRes.items : [], { here: host.Here, copy: (c) => this.h.copy(c), open: () => this.h.sheet('clips', this.clipQ ?? '') }));

  // fetchSaid asks the agent what it understands of q (GET /api/intent); the answer stands only while q is the query.
  // Rows it puts on top move the choice down with them, so the row chosen meanwhile stays chosen.
  async fetchSaid(q: string) {
    try {
      const r = await api(`/api/intent?q=${enc(q)}`, { timeout: 4000, raw: true });
      if (this.q.trim() !== q) return;
      const had = new Set(this.items.map((i) => i.id));
      this.said = normIntent(q, r);
      const k = this.items.findIndex((i) => had.has(i.id));
      if (this.sel > 0 && k > 0) this.sel += k;
    } catch (e) { if ((e as ApiError).status === 404) this.saidOff = true; }
  }
  // settle: Enter on an empty list (a sentence typed fast) waits for what the agent understands of it.
  async settle() {
    const q = this.q.trim();
    if (this.items.length || !q || this.saidOff || this.saidNow || this.clipQ != null) return;
    await this.fetchSaid(q);
  }

  // typed: the query changed (the input's oninput).
  typed() { if (this.ask.open) this.ask.close(); this.sel = 0; this.confirm = ''; }
  hover(i: number) { if (this.sel !== i) { this.sel = i; this.confirm = ''; } }
  // reset: a fresh search (the launcher, each time it shows).
  reset() { this.ask.close(); this.q = ''; this.sel = 0; this.confirm = ''; this.clipMode = false; this.contacts = null; this.clipRes = null; this.said = null; loadClaudePal(); }

  // pick: Enter (or a click) on row i — the item to run, or null: nothing there, or the first Enter on an action
  // that can't be undone (it asks for a second one).
  pick(i: number): PalItem | null {
    const it = this.items[i];
    if (!it) return null;
    if (it.hold && this.confirm !== it.id) { this.confirm = it.id; this.sel = i; return null; }
    this.confirm = '';
    return it;
  }

  // nav: the keys the palette and the launcher share — ↑/↓ choose (list: keeps the choice in view), Ctrl+Shift+V
  // clips, Tab stays in the field. True when it was one of them.
  nav(e: KeyboardEvent, list?: HTMLElement | null): boolean {
    const n = this.ask.open ? 0 : this.items.length;
    if (this.ask.open && list && ['ArrowDown', 'ArrowUp', 'PageDown', 'PageUp'].includes(e.key)) { // the answer scrolls
      e.preventDefault();
      list.scrollBy({ top: (e.key.endsWith('Down') ? 1 : -1) * (e.key.startsWith('Page') ? list.clientHeight * 0.9 : 60) });
      return true;
    }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (n) { this.sel = (this.sel + (e.key === 'ArrowDown' ? 1 : n - 1)) % n; this.confirm = ''; }
      requestAnimationFrame(() => list?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }));
      return true;
    }
    if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === 'v') { e.preventDefault(); this.clipMode = !this.clipMode; this.sel = 0; this.confirm = ''; return true; } // PROTOCOL 27
    if (e.key === 'Tab') { e.preventDefault(); return true; }
    return false;
  }
}

// The quick launcher's hotkey as the dashboard last heard it (GET /api/app/shell `launcher.name`, PROTOCOL 23.4):
// the palette's footer mentions it. Read once per page; Settings keeps it current.
export const quickKey = $state({ name: '', loaded: false });
export function loadQuickKey() {
  if (quickKey.loaded) return;
  quickKey.loaded = true;
  api('/api/app/shell', { timeout: 5000, raw: true }).then((r) => setQuickKey(r)).catch(() => { /* older agent, or not this PC */ });
}
// setQuickKey: from a GET / PUT /api/app/shell answer.
export function setQuickKey(r: unknown) {
  const l = (r as { launcher?: { supported?: boolean; on?: boolean; name?: unknown; error?: unknown } } | null)?.launcher;
  quickKey.name = l?.supported && l.on && !l.error && typeof l.name === 'string' ? l.name : '';
}
