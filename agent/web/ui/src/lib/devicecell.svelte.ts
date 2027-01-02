// SPDX-License-Identifier: GPL-3.0-or-later
// One device as Home shows it, whatever the style (a card, a table row, a ring, a pill): its ring, the one meta
// line, its one primary action and the file drop. The drawing is each component's; what it says and does is here,
// once. Call deviceCell() while a component sets up (it holds $derived state).
import { away } from './away.svelte'; // 5.1: a phone not at home while away is off
import { batteryState, own } from './core';
import { ACT, FIND_HUB_URL, actLabel, can, canMirror, canSendFiles, hostLabel, isAcc, isFindHub, isSelf, kindIcon, leftBehind, metaLine, nameOf, pendingText, primaryOf, spotMap } from './devices';
import { picOf } from './devicelook';
import { NOT_HOME, NOT_HOME_WHY, notAtHome } from './homefirst';
import { ringOf } from './ring';
import { countLine, countOf, someOff } from './setupbar';
import { host as thisHost } from './session.svelte';
import { priv } from './privacy.svelte';
import { byId, extra, media, now, openUrl, ringOfAction, run, selfId, sendDropTo } from './store.svelte';
import { featureOn } from './features.svelte';
import { actionNeed } from './gate.svelte';
import { openSheet } from './ui.svelte';
import type { Device } from './types';

export function deviceCell(get: () => Device) {
  const d = $derived(get());
  const self = $derived(isSelf(d, selfId()));
  const acc = $derived(isAcc(d));
  const fh = $derived(isFindHub(d)); // a Find Hub tag: static ring, "Find" opens Find Hub on the web
  const ring = $derived(ringOf(d));
  const rs = $derived(ringOfAction(d.id));
  const bat = $derived(batteryState(d.battery));
  const pend = $derived(d.online ? pendingText(d, now()) : '');
  const host = $derived(acc ? byId(d.parentId || '') : undefined);
  const lost = $derived(acc ? leftBehind(d, now(), host) : null);
  const spot = $derived(acc ? spotMap(d) : ''); // where it dropped: a left-behind alert (phones) or just a map (PCs)
  const notHome = $derived(notAtHome(d, away.on)); // "Not at home", actions off with why (no Tailscale here)
  const base = $derived(acc && spot && priv.v?.on !== false ? (lost ? 'Left behind' : 'Not connected') : pend || lost?.text || (notHome ? NOT_HOME : metaLine(d, now(), hostLabel(host, selfId(), thisHost.here))));
  const primary = $derived(primaryOf(d, selfId()));
  const ringing = $derived(!!own(extra.ringing, d.id));
  // a phone's button is its screen, with the rest (ring, files, photos) in its menu (homepage/PhoneMore.svelte); while
  // it rings, Stop
  const phone = $derived(!acc && !self && !fh && d.kind === 'phone' && d.source === 'report');
  const shown = $derived(primary === 'ring' ? (ringing ? 'ring_stop' : phone ? (d.online && featureOn('phone-screen') && canMirror(d) ? 'mirror' : '') : 'ring') : primary);
  const playing = $derived(d.media?.state === 'playing');
  const sendable = $derived(canSendFiles(d, selfId()));
  // another PC's "9 of 14 features on" (its status says, lib/setupbar.ts countOf) while one is off; this PC has Home's
  // chip, and a phone or an older PC says nothing
  const cnt = $derived(self || acc ? null : countOf(d));
  let drop = $state(false);
  const hasFiles = (e: DragEvent) => [...(e.dataTransfer?.types || [])].includes('Files');

  return {
    get d() { return d; },
    get name() { return nameOf(d); },
    get phone() { return phone; },
    get canRing() { return can(d, 'ring', selfId()); },
    get icon() { return kindIcon(d); },
    /** its picture or drawing, shown instead of the icon ('' = the icon) */
    get pic() { return picOf(d); },
    get self() { return self; },
    get acc() { return acc; },
    get findHub() { return fh; },
    get ring() { return ring; },
    get state() { return rs; }, // the ring's action state: busy / done / failed
    get bat() { return bat; },
    get off() { return !ring.online && !fh; },
    /** the meta line: a pending power action, "Left behind 2 h ago", "Not at home", else where and how it is connected */
    get base() { return base; },
    /** the meta line with the battery in front, for the small styles that have no corner for it */
    get meta() { return acc && bat && !lost ? `${bat.lv}%${ring.charging ? ' · charging' : ''} · ${base}` : base; },
    /** where and how it is connected, whatever else is going on ("Home · 18 ms", "Seen 3 h ago", "With Pixel 8") */
    get where() { return metaLine(d, now(), hostLabel(host, selfId(), thisHost.here)); },
    /** what it plays right now: "Hey Jude · The Beatles", '' when nothing plays */
    get playing() { const m = d.media; return priv.v?.on === false && playing && m && (m.title || m.app) ? [m.title || m.app, m.artist].filter(Boolean).join(' · ') : ''; },
    /** "9 of 14 features on" for another PC that says and has one off, '' otherwise */
    get feats() { return cnt && someOff(cnt) ? countLine(cnt) : ''; },
    get warn() { return !!pend || !!lost; },
    get pending() { return !!pend; },
    get lost() { return !!lost; },
    get spot() { return spot; },
    get notHome() { return notHome; },
    get notHomeWhy() { return NOT_HOME_WHY; },
    /** the one primary action: '' when there is none */
    get action() { return shown; },
    get actionLabel() { return shown === 'play_pause' ? (playing ? 'Pause' : 'Play') : shown === 'ring_stop' ? 'Stop' : shown === 'mirror' ? 'Phone screen' : actLabel(d, shown); },
    get actionIcon() { return shown === 'play_pause' ? (playing ? 'pause' : 'play') : shown === 'mirror' ? 'phone' : fh ? 'radar' : acc ? (ringing ? 'stop' : 'bell') : ACT[shown]?.[1] || 'other'; },
    get ringing() { return ringing; },
    get busy() { return rs === 'busy'; },
    get actionOff() { return (rs === 'busy' && shown !== 'ring_stop') || notHome; },
    /** the primary action's permission: closed when the device refused it (lib/gate.ts) */
    get gate() { return actionNeed({ id: d.id, name: nameOf(d) }, ['play_pause', 'find', 'mirror'].includes(shown) ? '' : shown, { self, here: nameOf(byId(selfId())) || undefined }); },
    /** for screen readers: "Pixel 8, online, battery 81%, Home · 34 ms" */
    get label() { return `${nameOf(d)}${self ? `, ${thisHost.here}` : ''}, ${ring.label}${base ? `, ${base}` : ''}${cnt ? `, ${countLine(cnt)}` : ''}`; },
    get here() { return thisHost.here; },
    tap(ev?: Event) {
      ev?.stopPropagation();
      if (shown === 'play_pause') return media(d, 'play_pause'); // the media session, on PCs and phones alike
      if (shown === 'find') return openUrl(FIND_HUB_URL); // Orbit can't ring these; Google's Find Hub can
      if (shown === 'mirror') return openSheet('mirror', d.id);
      if (shown) run(d, shown);
    },
    showSpot(ev?: Event) { ev?.stopPropagation(); if (spot) openUrl(spot); },
    // files dropped on a phone or PC are sent to it (PROTOCOL 43)
    get drop() { return drop; },
    get sendable() { return sendable; },
    over(e: DragEvent) {
      if (!sendable || !hasFiles(e)) return;
      e.preventDefault();
      e.dataTransfer!.dropEffect = 'copy';
      drop = true;
    },
    leave() { drop = false; },
    dropped(e: DragEvent) {
      drop = false;
      if (!sendable || !hasFiles(e)) return;
      e.preventDefault();
      sendDropTo(d, e.dataTransfer ?? null);
    },
  };
}
export type DeviceCell = ReturnType<typeof deviceCell>;
