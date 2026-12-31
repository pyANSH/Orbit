<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  // Window-local, like a draft in an open editor. Never persist clipboard text.
  import { SvelteMap } from 'svelte/reactivity';
  const drafts = new SvelteMap<string, string>();
</script>
<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import DeviceStrip from './DeviceStrip.svelte';
  import Picture from './board/Picture.svelte';
  import { shortcutFeature } from '../lib/features';
  // Device view: the tile grown into its control deck (docs/REDESIGN.md 4.2/4.3). Only what the device can do
  // (caps) shows. Power: lock / sleep / screen off / keep awake; volume; media; send; ring; remote (labs);
  // Slide to shut down. Undo follows. Sign out and hibernate need a hold.
  // Pin (header button, or right-click / Menu key on an action): put any action, the screen or an app on the board.
  import { away } from '../lib/away.svelte'; // 5.1: a phone not at home while away is off
  import { NOT_HOME, NOT_HOME_WHY, notAtHome } from '../lib/homefirst';
  import { fade, slide } from 'svelte/transition';
  import GatedButton from './GatedButton.svelte'; // a button whose permission that device refused (lib/gate.ts)
  import HoldButton from './HoldButton.svelte';
  import Icon from './Icon.svelte';
  import MediaCard from './MediaCard.svelte';
  import Menu, { type Item } from './Menu.svelte';
  import OrbitRing from './OrbitRing.svelte';
  import SlideToConfirm from './SlideToConfirm.svelte';
  import VolumeSlider from './VolumeSlider.svelte';
  import DeviceLook from './DeviceLook.svelte'; // its picture (PROTOCOL 69.1)
  import DevFlow from './DevFlow.svelte'; // --- developer flow (PROTOCOL 28) ---
  import { showAccess } from '../lib/access';
  import { featureOn } from '../lib/features.svelte';
  import { actionNeed } from '../lib/gate.svelte';
  import { orderDevices, own } from '../lib/core';
  import { pcCamFor } from '../lib/webcam';
  import { webcamAsked } from '../lib/webcam.svelte';
  import { ACT, FIND_HUB_URL, KIND_LABEL, TRUST_LEVELS, TRUST_TEXT, batteryLine, can, canMirror, canSend, canSendFiles, capsOf, deviceFeature, deviceStrip, unpaired, hostLabel, isAcc, isFindHub, isPC, isPhone, isSelf, kindIcon, leftBehind, metaLine, nameOf, normMac, pendingText, pinOptions, spotMap, telephony, trustHint } from '../lib/devices';
  import { actShortcut, appShortcut, mirrorShortcut, screenShortcut } from '../lib/prefs';
  import { codingHere, isPinned, pin, pinnedApps, recentApps, togglePin } from '../lib/shortcuts.svelte';
  import { levelOf, loadPaired, pairedState, setTrust } from '../lib/paired.svelte';
  import { looksChosen, picOf } from '../lib/devicelook';
  import { ringOf } from '../lib/ring';
  import { host as thisHost } from '../lib/session.svelte';
  import { actState, byId, cancelOn, devices, extra, live, mods, now, openUrl, patchDevice, ringOfAction, run, selfId, sendClip, sendDropTo, sendFiles, sendText, setDND, takeShot } from '../lib/store.svelte';
  import { dndLine, dndOn } from '../lib/sync';
  import { backPage, closeDevice, openDevice, openSheet, reduced, toast, ui } from '../lib/ui.svelte';
  import type { Device, Trust } from '../lib/types';

  let { d, active }: { d: Device; active: boolean } = $props();

  // A known but unpaired row can still be inspected. Revoke an open
  // control session immediately if its pairing disappears.
  const pairedAtOpen = untrack(() => !unpaired(d));
  $effect(() => { if (pairedAtOpen && unpaired(d) && ui.device === d.id) closeDevice(); });
  const sid = $derived(selfId());
  const self = $derived(isSelf(d, sid));
  // what that device refused this computer, by action (lib/gate.svelte.ts): its buttons are disabled and say why
  const need = (a: string) => actionNeed({ id: d.id, name: nameOf(d) }, a, { self, here: nameOf(byId(sid)) || undefined });
  const acc = $derived(isAcc(d));
  const fh = $derived(isFindHub(d));
  const pc = $derived(isPC(d, sid));
  const iphoneNeeds = $derived.by(() => {
    const s = d.ios;
    if (d.os !== 'ios' || !s || unpaired(d)) return [];
    const needs: string[] = [];
    if (!s.foreground) needs.push('Open Orbithread on your iPhone to use its camera.');
    if (!s.cameraEnabled) needs.push('Turn on Phone microphone and camera in Orbithread on your iPhone.');
    if (!s.find) needs.push('Turn on Find my devices in Orbithread on your iPhone.');
    for (const [label, state] of [['Camera', s.camera], ['Microphone', s.microphone], ['Notifications', s.notifications]]) {
      if (state === 'denied') needs.push(`${label}: allow it in iPhone Settings → Orbithread.`);
      if (state === 'ask') needs.push(`${label}: allow it when Orbithread asks on your iPhone.`);
    }
    if (s.push === 'off') needs.push('Turn on Notifications while closed in Orbithread on your iPhone.');
    if (s.push === 'unavailable') needs.push('Push notifications are unavailable. Keep Orbithread open to ring this iPhone.');
    return needs;
  });
  const caps = $derived(capsOf(d, sid));
  const pend = $derived(d.online ? pendingText(d, now()) : '');
  const ordered = $derived(orderDevices(devices().filter(x => !x.hidden), sid));
  const kids = $derived(ordered.kids.get(d.id) || []);
  const strip = $derived(deviceStrip(ordered,d));
  const host = $derived(acc ? byId(d.parentId || '') : undefined);
  const lost = $derived(leftBehind(d, now(), host));
  const spot = $derived(spotMap(d));
  const nh = $derived(notAtHome(d, away.on)); // its actions are off with why, once, in place
  const meta = $derived([unpaired(d) ? 'Not paired' : nh ? NOT_HOME : metaLine(d, now(), hostLabel(host, sid, thisHost.here)), batteryLine(d)].filter(Boolean).join(' · '));
  const ringing = $derived(!!own(extra.ringing, d.id));
  const m = $derived(mods());
  const paired = $derived(pairedState.list?.find((p) => p.id === d.id));
  const info = $derived(acc
    ? [fh ? 'Find Hub tag' : 'Bluetooth', host && `paired with ${hostLabel(host, sid, thisHost.here)}`, d.id.startsWith('acc:bt:') && normMac(d.id.slice(7))].filter(Boolean).join(' · ')
    : [d.os && (d.os === 'darwin' ? 'macOS' : d.os === 'ios' ? 'iOS' : d.os[0].toUpperCase() + d.os.slice(1)), d.host, d.dns !== d.host && d.dns, d.wake?.mac && `MAC ${d.wake.mac}`].filter(Boolean).join(' · '));

  // ---- ⋯ menu and its inline panels ----
  let menuBtn = $state<HTMLElement>(), menu = $state(false), panel = $state<'' | 'rename' | 'look' | 'wake' | 'trust' | 'pin'>('');
  let nameIn = $state(''), macIn = $state(''), bcIn = $state('');
  const items = $derived.by(() => {
    const out: Item[] = [{ label: 'Rename', icon: 'edit', run: () => { nameIn = nameOf(d); panel = 'rename'; } }];
    if (looksChosen(d)) out.push({ label: 'Change its picture', icon: 'image', run: () => { panel = 'look'; } });
    if (pins.length) out.push({ label: 'Pin to the board…', icon: 'pin', run: () => { panel = 'pin'; } });
    if (!self && !isAcc(d) && (d.agent || d.source === 'report')) out.push({ label: 'Trust level', icon: 'shield', run: () => { panel = 'trust'; loadPaired(); } });
    if (!self && !acc) out.push({ label: 'Wake-on-LAN address', icon: 'wake', run: () => { macIn = d.wake?.mac || ''; bcIn = d.wake?.broadcast || ''; panel = 'wake'; } });
    if (!self) out.push({ label: 'Hide from the board', icon: 'hide', sep: true, run: hide });
    return out;
  });
  async function hide() {
    if (await patchDevice(d.id, { hidden: true }, `${nameOf(d)} hidden · Settings → Paired devices brings it back`) && ui.device === d.id) closeDevice();
  }
  async function saveName(e: SubmitEvent) {
    e.preventDefault();
    const v = nameIn.trim();
    if (!v) return;
    if (await patchDevice(d.id, { name: v }, 'Renamed')) panel = '';
  }
  async function saveWake(e: SubmitEvent) {
    e.preventDefault();
    const mac = normMac(macIn);
    if (macIn.trim() && !mac) return toast('A MAC address looks like AA:BB:CC:DD:EE:FF', { error: true });
    if (await patchDevice(d.id, { wake: mac ? { mac, broadcast: bcIn.trim() } : null }, mac ? 'Wake address saved' : 'Wake address cleared')) panel = '';
  }

  // ---- pin to the board: every action, the screen and apps on this PC (shortcut ids in lib/prefs.ts) ----
  const enabled = (key: string) => deviceFeature(d,key,featureOn(key));
  const screenOn = $derived(m.screen && m.remote && enabled('screen') && enabled('remote')); // screen shortcuts need Labs → Screen view
  const pins = $derived(pinOptions(d, sid).filter(o => {
    if (o.id.startsWith('screen:')) return screenOn;
    if (o.id.startsWith('mirror:')) return mirror;
    if (o.id.endsWith(':send_file')) return enabled('files');
    if (o.id.endsWith(':send_clip')) return enabled('clipboard');
    return enabled(shortcutFeature(o.id));
  }));
  const shares = $derived(screenOn && pc && caps.has('screen'));
  const apps = $derived(shares ? [...new Set([...pinnedApps(d.id), ...recentApps(d.id)])] : []);
  let appIn = $state('');
  // pinKey: the pinned action a device-view button stands for (toggles pin as one)
  const pinKey = (a: string) => (a.startsWith('keep_awake') ? 'keep_awake' : a === 'ring_stop' ? 'ring' : a);
  const pinIdOf = (a: string) => (a === 'screen' ? screenShortcut(d.id) : a === 'mirror' ? mirrorShortcut(d.id) : actShortcut(d.id, pinKey(a)));
  const pinLabel = (o: { label: string }) => `${o.label} · ${nameOf(d)}`;
  function pinApp(e: SubmitEvent) {
    e.preventDefault();
    const a = appIn.trim();
    if (a && pin(appShortcut(d.id, a), `${a} on ${nameOf(d)}`)) appIn = '';
  }
  // right-click / Menu key on an action button ([data-pin]) → Pin to the board / Remove from the board
  let deckEl = $state<HTMLElement>(), pinMenu = $state<{ at: HTMLElement; id: string; label: string } | null>(null);
  $effect(() => {
    const el = deckEl;
    if (!el) return;
    const ctx = (e: MouseEvent) => {
      const t = (e.target as HTMLElement).closest<HTMLElement>('[data-pin]'), o = t && pins.find((p) => p.id === pinIdOf(t.dataset.pin || ''));
      if (!t || !o) return;
      e.preventDefault();
      pinMenu = { at: t, id: o.id, label: pinLabel(o) };
    };
    el.addEventListener('contextmenu', ctx);
    return () => el.removeEventListener('contextmenu', ctx);
  });
  const pinItems = $derived.by<Item[]>(() => {
    const p = pinMenu; // the menu clears pinMenu before an item runs
    if (!p) return [];
    const on = isPinned(p.id);
    return [
      { label: on ? 'Remove from the board' : 'Pin to the board', icon: on ? 'pin_off' : 'pin', run: () => togglePin(p.id, p.label) },
      { label: 'More to pin…', icon: 'plus', run: () => { panel = 'pin'; } },
    ];
  });

  // ---- send ----
  const text = $derived(drafts.get(d.id) || '');
  let fileIn = $state<HTMLInputElement>(), folderIn = $state<HTMLInputElement>();
  async function sendT(e: SubmitEvent) {
    e.preventDefault();
    const sent = text, id = d.id;
    if (sent.trim() && await sendText(d, sent.trim()) && drafts.get(id) === sent) drafts.delete(id);
  }

  const deck = $derived(['lock', 'sleep', 'screen_off'].filter((a) => can(d, a, sid)));
  const awake = $derived(can(d, 'keep_awake_on', sid) || can(d, 'keep_awake_off', sid));
  const remote = $derived(screenOn && caps.has('screen') && can(d, 'screen', sid));
  const shot = $derived(m.screen && enabled('screen') && pc && can(d, 'screenshot', sid)); // PROTOCOL 31.2: saved here, shown on the island
  const photos = $derived(!unpaired(d) && enabled('files') && isPhone(d) && !self && !acc && d.source === 'report'); // a paired phone's photos (PROTOCOL 45)
  const mirror = $derived(enabled('phone-screen') && canMirror(d)); // a phone's screen over adb (PROTOCOL 24)
  const call = $derived(!unpaired(d) && m.calls && enabled('calls') && telephony(d));
  const find = $derived(enabled('find') && can(d, 'ring', sid));
  const send = $derived(caps.has('send') && canSend(d, sid));
  const files = $derived(caps.has('send') && canSendFiles(d, sid) && enabled('files'));
  const clipboard = $derived(send && enabled('clipboard'));
  let cameraAvailable = $state<boolean>(), cameraChecked = $state(false);
  const link = $derived(isPhone(d) && !self && !unpaired(d) && enabled('phone-mic'));
  const phoneCamera = $derived(link && cameraAvailable !== false && d.source === 'report');
  const camera = $derived(pcCamFor(d, sid));
  let commandsAllowed = $state(true);
  const access = $derived(showAccess(thisHost.win,d,paired?.os,self,unpaired(d)));
  const ms = (n: number) => (reduced() ? 0 : n);
  const stIcon = (st: string, icon: string) => (st === 'done' ? 'check' : st === 'failed' ? 'close' : icon);
  const level = $derived<Trust>(paired ? levelOf(paired) : (d.trust || 'custom'));

  // Do Not Disturb (docs/SYNC.md 4): a switch where Orbit can change it (caps "dnd"), else just the state when on
  const dnd = $derived(d.os !== 'ios' && (d.online || self) ? dndLine(d) : '');
  let dndBusy = $state(false);
  async function toggleDND() {
    dndBusy = true;
    await setDND(d, !dndOn(d));
    dndBusy = false;
  }

  // Controls are live immediately. Start watchers after the actual animations,
  // including the longer picture flight, and never for a page already closed.
  let ready = $state(false), visible = $state(false), dropping = $state(false);
  const running = $derived(active && visible && ready);
  const phoneLink = $derived(ready && link ? import('./PhoneLink.svelte') : null);
  const pcCamera = $derived(ready && camera ? import('./PcCamera.svelte') : null);
  const pcAccess = $derived(ready && access ? import('./PcAccess.svelte') : null);
  const showHogs = $derived(self && d.os === 'windows' && featureOn('coding') && codingHere(d));
  const hogs = $derived(ready && showHogs ? import('./CodingHogs.svelte') : null);
  onMount(() => {
    const root = deckEl!;
    const page = root.closest<HTMLElement>('.board-page')!;
    const ctl = new AbortController();
    root.addEventListener('keydown', e => {
      if (e.key === 'Escape' && panel && !menu && !pinMenu && !e.defaultPrevented) {
        e.preventDefault();
        panel = '';
        menuBtn?.focus({ preventScroll:true });
      }
    }, { signal: ctl.signal });
    const visibility = () => { visible = !document.hidden; };
    visibility();
    document.addEventListener('visibilitychange', visibility, { signal: ctl.signal });
    tick().then(async () => {
      if (!root.isConnected) return;
      const animations = [...page.getAnimations(), ...root.querySelector('[data-hero]')!.getAnimations()];
      await Promise.allSettled(animations.map(a => a.finished));
      if (root.isConnected) ready = true;
    });
    return () => ctl.abort();
  });

  function drop(e: DragEvent) {
    const dt = e.dataTransfer;
    if (!dt?.types.includes('Files')) return;
    e.preventDefault();
    const ok = files && !nh && active;
    dt.dropEffect = ok ? 'copy' : 'none';
    dropping = ok && e.type === 'dragover';
    if (ok && e.type === 'drop') sendDropTo(d, dt);
  }
  $effect(() => {
    if (panel && deckEl) tick().then(() => {
      const el = deckEl?.querySelector<HTMLElement>('.panel');
      el?.scrollIntoView({ block: 'nearest' });
      el?.querySelector<HTMLElement>('input, [role=slider], button:not(:disabled)')?.focus({ preventScroll:true });
    });
  });
</script>

{#snippet deckBtn(a: string, label: string, icon: string, on = false, onclick = () => run(d, a))}
  {@const st = actState(d.id, a)}
  <GatedButton gate={need(a)} block class="dk press{on ? ' on' : ''}{st === 'done' ? ' ok' : ''}{st === 'failed' ? ' bad' : ''}" aria-pressed={on || undefined} aria-busy={st === 'busy'} data-pin={a} {onclick}>
    <span class="dki">{#if st === 'busy'}<span class="spin"></span>{:else}<Icon name={stIcon(st, icon)} size={20} />{/if}</span>
    <span>{label}</span>
    {#if isPinned(pinIdOf(a))}<span class="pinb" title="On the board"><Icon name="pin" size={11} /><span class="sr">, on the board</span></span>{/if}
  </GatedButton>
{/snippet}

<section class="dv" aria-labelledby="dv-name" bind:this={deckEl} class:dropping
  ondragover={drop} ondrop={drop} ondragleave={e => { if (!deckEl?.contains(e.relatedTarget as Node)) dropping = false; }}>
  <div class="dv-scroll">
    <div class="columns">
      <div class="primary-column">
        <header class="top">
          {#if ui.canBack}<button type="button" class="ib press" onclick={backPage} aria-label="Back" title="Back"><Icon name="chevron_left" size={20} /></button>
          {:else if !ui.visibleButtons.includes('device:'+d.id)}
            <button type="button" class="ib press" onclick={closeDevice} aria-label="Close device" title="Close device"><Icon name="close" size={20}/></button>
          {/if}
          <div class="title"><h2 id="dv-name"><bdi>{nameOf(d)}</bdi>{#if self}<span class="badge">{thisHost.here}</span>{/if}</h2><p class="meta">{meta}</p></div>
          {#if pins.length}
            <button type="button" class="ib press" class:on={panel === 'pin'} onclick={() => (panel = panel === 'pin' ? '' : 'pin')} aria-expanded={panel === 'pin'} aria-controls="dv-pin"
              aria-label={`Pin ${nameOf(d)}’s actions to the board`} title="Pin to the board"><Icon name="pin" size={19} /></button>
          {/if}
          <button type="button" class="ib press" bind:this={menuBtn} onclick={() => (menu = !menu)} aria-haspopup="menu" aria-expanded={menu} aria-label={`More for ${nameOf(d)}`}>
            <Icon name="ellipsis" size={20} />
          </button>
        </header>
        {#if menu && menuBtn}<Menu anchor={menuBtn} {items} onclose={() => (menu = false)} />{/if}
        {#if pinMenu}<Menu anchor={pinMenu.at} items={pinItems} onclose={() => (pinMenu = null)} />{/if}

        {#if panel}
          <div class="panel" transition:slide={{ duration: ms(220) }}>
            {#if panel === 'rename'}
              <form onsubmit={saveName}>
                <label class="sr" for="dv-rn">Name</label>
                <input id="dv-rn" class="input" bind:value={nameIn} maxlength="40" autocomplete="off" />
                <button class="btn primary sm press">Save</button><button type="button" class="btn sm press" onclick={() => (panel = '')}>Cancel</button>
              </form>
            {:else if panel === 'look'}
              <DeviceLook {d} onclose={() => { panel = ''; menuBtn?.focus(); }} />
            {:else if panel === 'wake'}
              <form onsubmit={saveWake}>
                <input class="input mono" bind:value={macIn} placeholder="AA:BB:CC:DD:EE:FF" aria-label="Wake MAC address" autocomplete="off" />
                <input class="input" bind:value={bcIn} placeholder="Broadcast (optional)" aria-label="Broadcast address" autocomplete="off" />
                <button class="btn primary sm press">Save</button><button type="button" class="btn sm press" onclick={() => (panel = '')}>Cancel</button>
              </form>
            {:else if panel === 'pin'}
              <div class="pins" id="dv-pin" role="group" aria-labelledby="dv-pin-h">
                <p class="hint" id="dv-pin-h">Pinned actions are one tap away on the board.</p>
                <div class="pgrid">
                  {#each pins as o (o.id)}
                    {@const on = isPinned(o.id)}
                    <button type="button" class="pn press" aria-pressed={on} aria-label={`${o.label} · ${nameOf(d)}`} onclick={() => togglePin(o.id, pinLabel(o))}>
                      <Icon name={o.icon} size={16} /><span>{o.label}</span><Icon name={on ? 'check' : 'plus'} size={14} />
                    </button>
                  {/each}
                  {#each apps as a (a)}
                    {@const id = appShortcut(d.id, a)}
                    {@const on = isPinned(id)}
                    <button type="button" class="pn press" aria-pressed={on} aria-label={`${a} on ${nameOf(d)}`} onclick={() => togglePin(id, `${a} on ${nameOf(d)}`)}>
                      <Icon name="app_window" size={16} /><span>{a}</span><Icon name={on ? 'check' : 'plus'} size={14} />
                    </button>
                  {/each}
                </div>
                {#if shares}
                  <form onsubmit={pinApp}>
                    <input class="input" bind:value={appIn} maxlength="100" placeholder="Open an app, e.g. T3 Code" aria-label={`App on ${nameOf(d)} to open from the board`} autocomplete="off" spellcheck="false" />
                    <button class="btn sm press" disabled={!appIn.trim()}><Icon name="pin" size={14} />Pin app</button>
                  </form>
                {/if}
                <button type="button" class="btn sm ghost press" onclick={() => (panel = '')}>Done</button>
              </div>
            {:else}
              <div class="trust" role="radiogroup" aria-label={`Trust level of ${nameOf(d)}`}>
                {#if !paired && pairedState.list}<p class="hint">{nameOf(d)} isn’t paired with {thisHost.here}.</p>{/if}
                {#each TRUST_LEVELS as lv (lv)}
                  <button type="button" role="radio" class="tl press" aria-checked={level === lv} disabled={!paired} onclick={() => paired && setTrust(paired, lv)}>
                    <b>{TRUST_TEXT[lv][0]}</b><small>{trustHint(lv, thisHost.here)}</small>
                  </button>
                {/each}
                {#if level === 'custom' && paired}<p class="hint">Now: custom, set for each permission.</p>{/if}
                <button type="button" class="btn sm ghost press" onclick={() => (panel = '')}>Done</button>
              </div>
            {/if}
          </div>
        {/if}

        <div class="hero">
          <div class="art" data-hero><Picture {d} /></div>
          {#if nh}<p class="nh" id="dv-nothome">{NOT_HOME_WHY}. <button type="button" class="lnk" onclick={() => openSheet('settings', 'conn')}>Connections</button></p>{/if}
          {#if pend}
            <p class="pend" transition:fade={{ duration: ms(160) }}><Icon name="timer" size={14} />{pend}
              <button type="button" class="btn sm press" onclick={() => cancelOn(d.id).then((msg) => toast(msg)).catch((e) => toast(e.message, { error: true }))}>Cancel</button></p>
          {/if}
          {#if lost}
            <button type="button" class="btn sm live press" onclick={() => openUrl(lost.map)}><Icon name="map_pin" size={15} />{lost.text} · Map</button>
          {:else if spot}
            <button type="button" class="btn sm press" onclick={() => openUrl(spot)}><Icon name="map_pin" size={15} />Where it was last connected</button>
          {/if}
        </div>
        <div class="deck" class:nhd={nh} inert={nh}>
          {#if iphoneNeeds.length}
            <ul class="hint">{#each iphoneNeeds as need (need)}<li>{need}</li>{/each}</ul>
          {/if}
          {#if can(d, 'wake', sid)}
            <GatedButton gate={need('wake')} block class="btn wide big live press" aria-busy={actState(d.id, 'wake') === 'busy'} data-pin="wake" onclick={() => run(d, 'wake')}>
              {#if actState(d.id, 'wake') === 'busy'}<span class="spin"></span>{:else}<Icon name="wake" />{/if}Wake {nameOf(d)}
            </GatedButton>
          {/if}

          {#if deck.length || awake}
            <div class="grid4">
              {#each deck as a (a)}{@render deckBtn(a, ACT[a][0], ACT[a][1])}{/each}
              {#if awake}{@render deckBtn(d.keepAwake ? 'keep_awake_off' : 'keep_awake_on', 'Keep awake', 'coffee', !!d.keepAwake)}{/if}
            </div>
          {/if}
          {#if (find && !acc) || remote || shot || mirror || photos || call || phoneCamera}
            <div class="row2">
              {#if find && !acc}
                <GatedButton gate={need('ring')} block class="btn press{ringing ? ' primary' : ''}" data-pin="ring" onclick={() => run(d, ringing ? 'ring_stop' : 'ring')}>
                  <Icon name={ringing ? 'stop' : 'bell'} size={16} />{ringing ? 'Stop ringing' : 'Ring'}
                </GatedButton>
              {/if}
              {#if remote}
                <button type="button" class="btn primary press" data-pin="screen" onclick={() => openSheet('screen', d.id)}><Icon name="monitor" size={16} />Open screen</button>
              {/if}
              {#if shot}
                <button type="button" class="btn press" onclick={() => takeShot(d)} title={`Save a screenshot of ${nameOf(d)}’s screen on ${thisHost.here}`}><Icon name="camera" size={16} />Screenshot</button>
              {/if}
              {#if mirror}
                <button type="button" class="btn press" data-pin="mirror" onclick={() => openSheet('mirror', d.id)} title="See and control it from here"><Icon name="phone" size={16} />Phone screen</button>
                <button type="button" class="btn press" onclick={() => openSheet('phoneapps', d.id)} title={`Open one of ${nameOf(d)}’s apps in a window of its own on ${thisHost.here}`}><Icon name="grip" size={16} />Phone apps</button>
              {/if}
              {#if phoneCamera}
                <button type="button" class="btn press" disabled={!cameraAvailable} onclick={() => { webcamAsked.delete(d.id); openSheet('camera', d.id); }}><Icon name="camera" size={16} />Camera</button>
              {/if}
              {#if photos}
                <button type="button" class="btn press" onclick={() => openSheet('photos', d.id)} title={`Browse ${nameOf(d)}’s photos and videos`}><Icon name="image" size={16} />Photos</button>
              {/if}
              {#if call}
                <button type="button" class="btn press" onclick={() => { ui.paletteInit = 'call '; ui.palette = true; }}><Icon name="call" size={16} />Call…</button>
              {/if}
            </div>
          {/if}
          {#if d.os !== 'ios' && !unpaired(d) && caps.has('volume') && d.volume && d.online}<VolumeSlider {d} />{/if}
          {#if !unpaired(d) && dnd && (caps.has('dnd') || dndOn(d))}
            <div class="dnd" class:on={dndOn(d)} transition:fade={{ duration: ms(160) }}>
              <Icon name="moon" size={18} /><span class="grow">{dnd}</span>
              {#if caps.has('dnd')}
                <button type="button" class="switch" role="switch" aria-checked={dndOn(d)} aria-label={`Do Not Disturb on ${nameOf(d)}`} aria-busy={dndBusy} disabled={dndBusy} onclick={toggleDND}></button>
              {/if}
            </div>
          {/if}
          {#if acc && find}
            <GatedButton gate={need('ring')} block class="btn wide press{ringing ? ' primary' : ''}" onclick={() => run(d, ringing ? 'ring_stop' : 'ring')}>
              <Icon name={ringing ? 'stop' : 'bell'} size={16} />{ringing ? 'Stop ringing' : `Ring ${nameOf(d)}`}
            </GatedButton>
          {/if}

          {#if fh && enabled('find')}
            <button type="button" class="btn wide press" onclick={() => openUrl(FIND_HUB_URL)}><Icon name="radar" size={16} />Find in Find Hub</button>
            <p class="fhn">Find Hub tags ring and show on a map only through Google’s Find Hub; Orbithread keeps a shortcut here.</p>
          {/if}
        </div>
        {#if info}<p class="info">{KIND_LABEL[d.kind || ''] || ''}{KIND_LABEL[d.kind || ''] ? ' · ' : ''}{info}</p>{/if}
      </div>

      <div class="rest" class:nhd={nh} inert={nh}>
        <div class="deck">
          {#if d.os !== 'ios' && !unpaired(d) && enabled('media') && d.media && d.online && (d.media.title || d.media.app)}<MediaCard {d} {running} />{/if}
          {#if files || clipboard}
            <div class="send">
              <h3>Send</h3>
              {#if files && send}
              <form onsubmit={sendT}>
                <input class="input" value={text} oninput={e => drafts.set(d.id, e.currentTarget.value)} placeholder={`Send a link or text to ${nameOf(d)}`} aria-label={`Link or text for ${nameOf(d)}`} autocomplete="off" spellcheck="false" />
                <button class="ib press" aria-label="Send" disabled={!text.trim()}><Icon name="send" size={17} /></button>
              </form>
              {/if}
              <div class="row2">
                {#if clipboard}<button type="button" class="btn sm press" data-pin="send_clip" onclick={() => sendClip(d)}><Icon name="clipboard" size={15} />Clipboard</button>{/if}
                {#if files}
                <button type="button" class="btn sm press" onclick={() => fileIn?.click()}><Icon name="upload" size={15} />File</button>
                <button type="button" class="btn sm press" onclick={() => folderIn?.click()}><Icon name="folder" size={15} />Folder</button>
                <span class="hint">Drop files or folders anywhere on this page</span>
                {/if}
              </div>
              <input type="file" multiple hidden bind:this={fileIn} onchange={(e) => { sendFiles(d, e.currentTarget.files); e.currentTarget.value = ''; }} />
              <input type="file" multiple webkitdirectory hidden bind:this={folderIn} onchange={(e) => { sendFiles(d, e.currentTarget.files); e.currentTarget.value = ''; }} />
            </div>
          {/if}
          {#if kids.length}
            <div class="with"><h3>With {nameOf(d)}</h3>
            <ul class="kids">
              {#each kids as k (k.id)}
                <li><button type="button" class="kid press" onclick={() => openDevice(k.id)}>
                  <OrbitRing ring={ringOf(k)} icon={kindIcon(k)} pic={picOf(k)} size={32} state={ringOfAction(k.id)} />
                  <span><b>{nameOf(k)}</b><small>{[metaLine(k, now(), hostLabel(d, sid, thisHost.here)), batteryLine(k)].filter(Boolean).join(' · ')}</small></span>
                  <Icon name="chevron_right" size={16} />
                </button></li>
              {/each}
            </ul></div>
          {/if}
          {#if pc && ['sleep','shutdown','restart','logoff','hibernate'].some(a => can(d,a,sid))}
            <section class="power" aria-labelledby="dv-power">
              <h3 id="dv-power">Power</h3>
              {#if can(d, 'shutdown', sid)}
                {#if need('shutdown').ok}
                  <SlideToConfirm label={`Slide to shut down${self ? '' : ` ${nameOf(d)}`}`} onconfirm={() => run(d, 'shutdown')} />
                {:else}
                  <GatedButton gate={need('shutdown')} class="btn sm"><Icon name="power" size={15}/>Shut down</GatedButton>
                {/if}
              {/if}
              {#if can(d, 'restart', sid) || can(d, 'logoff', sid) || can(d, 'hibernate', sid)}
                <div class="row2">
                  {#if can(d, 'restart', sid)}<GatedButton gate={need('restart')} class="btn sm press" onclick={() => run(d,'restart')}><Icon name="restart" size={15}/>Restart</GatedButton>{/if}
                  {#if can(d, 'logoff', sid)}
                    {#if need('logoff').ok}
                      <HoldButton cls="btn sm" label="Sign out" onconfirm={() => run(d, 'logoff')}><Icon name="logout" size={15} />Sign out</HoldButton>
                    {:else}
                      <GatedButton gate={need('logoff')} class="btn sm"><Icon name="logout" size={15}/>Sign out</GatedButton>
                    {/if}
                  {/if}
                  {#if can(d, 'hibernate', sid)}
                    {#if need('hibernate').ok}
                      <HoldButton cls="btn sm" label="Hibernate" onconfirm={() => run(d, 'hibernate')}><Icon name="hibernate" size={15} />Hibernate</HoldButton>
                    {:else}
                      <GatedButton gate={need('hibernate')} class="btn sm"><Icon name="hibernate" size={15}/>Hibernate</GatedButton>
                    {/if}
                  {/if}
                </div>
              {/if}
              {#if can(d, 'sleep', sid)}
                <div class="row2">
                  <span class="label">Sleep later</span>
                  {#each [15,30,60] as minutes}
                    <GatedButton gate={need('sleep')} class="btn sm press" onclick={() => run(d,'sleep',{ delaySec:minutes*60 })}>{minutes} min</GatedButton>
                  {/each}
                </div>
              {/if}
            </section>
          {/if}
          {#if pc && !self && !unpaired(d) && d.customActions?.length && (!access || commandsAllowed) && !d.features?.off?.includes('commands')}<DevFlow {d} />{/if}
          {#if self}
            <button type="button" class="btn press" onclick={() => openSheet('settings','perms')}><Icon name="shield"/>What other devices may do here</button>
          {/if}
          {#if hogs}{#await hogs then loaded}<loaded.default active={running} />{/await}{/if}
        </div>
        {#if link || camera || access}
          <div class="deck services">
            {#if phoneLink}
              {#await phoneLink then loaded}<loaded.default {d} {running} onavailable={ok => cameraAvailable = ok} />{/await}
            {/if}
            {#if camera}
              <div class="webcam" class:pending={!cameraChecked}>
                {#if pcCamera}{#await pcCamera then loaded}<loaded.default {d} {running} checked={() => cameraChecked=true} />{/await}{/if}
              </div>
            {/if}
            {#if pcAccess}
              {#await pcAccess then loaded}<loaded.default {d} {running} onCommands={allowed => commandsAllowed = allowed} />{/await}
            {/if}
          </div>
        {/if}
      </div>
    </div>
  </div>
  <DeviceStrip list={strip} id={d.id} />
  {#if dropping}<div class="drop-target"><Icon name="upload"/>Send to {nameOf(d)}</div>{/if}
</section>

<style>
  .nh { font-size: var(--fs-meta); color: var(--muted); text-align: center; }
  .lnk { all: unset; cursor: pointer; color: var(--live); font-weight: 500; }
  .lnk:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; }
  .nhd { opacity: .45; }
  .dv { --gutter:clamp(14px,2vw,44px); --gap:clamp(12px,1.2vw,24px); height:100%; display:flex; flex-direction:column; }
  .dv-scroll { flex:1; overflow:auto; overscroll-behavior:contain; padding:var(--gutter); }
  .columns, .primary-column, .rest { display:grid; gap:var(--gap); align-items:start; grid-template-columns:minmax(0,1fr); overflow-wrap:anywhere; }
  .primary-column { background:var(--surface); padding:clamp(12px,1.3vw,24px); border-radius:22px; }
  .columns:not(:has(.rest .deck > *, .services)) { max-width:680px; margin:clamp(0px,6vh,68px) auto; }
  .columns:not(:has(.rest .deck > *, .services)) .rest, .deck:not(:has(> *)):not(.services) { display:none; }
  .dv .rest :global(.mc) { background:var(--surface); padding:16px; }
  .rest > .deck { gap:var(--gap); }
  .services :global(.acc) { min-width:0; }
  .rest :global(.row) { flex-wrap:wrap; }
  .rest :global(.row > .grow) { min-width:min(115px,100%); }
  .rest :global(.row > select) { max-width:100%; }
  .dv :global(.btn) { white-space:normal; height:auto; min-height:36px; max-width:100%; }
  .dv :global(.btn.sm) { min-height:32px; }
  .power, .with, .dv .send { background:var(--surface); padding:16px; border-radius:var(--r-card); display:grid; gap:12px; }
  .power { grid-template-columns:minmax(0,1fr); }
  .with .kid { padding:8px 0; }
  h3 { font-size:14px; font-weight:600; }
  .drop-target { pointer-events:none; position:absolute; inset:8px; border-radius:18px; border:2px dashed var(--live); font-weight:600; background:color-mix(in srgb,var(--surface) 92%,transparent); display:flex; gap:8px; align-items:center; justify-content:center; }
  @media (width >= 760px) {
    .columns:has(.rest .deck > *, .services) { grid-template-columns:repeat(2,minmax(0,1fr)); }
  }
  .webcam.pending { min-height:118px; }
  .webcam:not(.pending):not(:has(> *)) { display:none; }
  @media (760px <= width < 1160px) {
    /* The camera stays beside the main controls, ahead of a long list of commands. */
    .rest:has(.webcam) > .deck { display:contents; }
    .rest :global(.mc) { order:-3; }
    .send { order:-2; }
    .webcam { order:-1; min-height:118px; }
  }
  @media (width >= 1160px) {
    .columns:has(.rest .services.deck) { grid-template-columns:minmax(0,1fr) minmax(0,2fr); }
    .rest:has(.services) { grid-template-columns:repeat(2,minmax(0,1fr)); }
    .rest > .deck:not(:has(> *)) + .services { grid-column:1/-1; }
  }
  .top { display: flex; align-items: center; gap: 8px; }
  /* a long name takes a second line rather than widening the panel or losing its end */
  .title { flex:1; min-width:0; }
  h2 { font-size: clamp(19px,2vw,28px); font-weight: 600; line-height: 1.25; display: flex; flex-wrap: wrap; align-items: center; gap: 2px 8px; overflow-wrap: anywhere; }
  .badge { font-size: 10px; font-weight: 600; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); background: var(--raised); padding: 1px 6px; border-radius: 999px; }
  .hero { display: grid; justify-items: center; gap: 8px; padding: 6px 0 4px; text-align: center; }
  .art { display:block; width:100%; height:clamp(138px,min(20vw,28vh),290px); position:relative; }
  @media (width < 560px) { .art { height:126px; } }
  .primary-column .deck :global(.btn:not(.primary,.live)) { background:var(--raised); }
  .primary-column .deck :global(.btn:hover:not(.primary,.live)) { background:var(--raised-hover); }
  .meta { color: var(--muted); font-size: 13px; }
  .pend { display: flex; align-items: center; gap: 8px; color: var(--warn); font-size: 13px; padding: 4px 4px 4px 12px; border-radius: 999px; background: color-mix(in srgb, var(--warn) 10%, var(--surface)); }
  .deck { display:grid; grid-template-columns:minmax(0,1fr); gap:10px; }
  .deck :global(.big) { min-height: 48px; font-size: 15px; }
  .grid4 { display: grid; grid-template-columns: repeat(auto-fit, minmax(76px, 1fr)); gap: 8px; }
  .deck :global(.dk) {
    display: grid; justify-items: center; align-content: center; gap: 6px; min-height: 76px; padding: 10px 4px; border-radius: var(--r-card);
    background: var(--raised); font-size: 12px; font-weight: 500; color: var(--muted);
  }
  .deck :global(.dk:hover) { background: var(--raised-hover); color: var(--text); }
  .dki { display: grid; place-items: center; height: 22px; color: var(--text); }
  .deck :global(.dk.on) { background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--live); }
  .deck :global(.dk.on .dki) { color: var(--live); }
  .deck :global(.dk.ok .dki) { color: var(--live); animation: pop var(--dur-bouncy) var(--ease-bouncy); }
  .deck :global(.dk.bad) { animation: shake 400ms ease-out; }
  .deck :global(.dk.bad .dki) { color: var(--danger); }
  @keyframes pop { from { transform: scale(.4); } }
  @keyframes shake { 20% { transform: translateX(-4px); } 40% { transform: translateX(4px); } 60% { transform: translateX(-3px); } 80% { transform: translateX(2px); } }
  .row2 { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
  .row2 > :global(.btn), .row2 > :global(.gated) { flex: 1 1 auto; }
  .fhn { margin: 0; color: var(--muted); font-size: var(--fs-meta); text-align: center; }
  .row2 .hint { flex: 1 1 100%; text-align: center; }
  .dnd { display: flex; align-items: center; gap: 10px; padding: 10px 14px; border-radius: var(--r-card); background: var(--surface); color: var(--muted); font-size: var(--fs-meta); }
  .dnd.on { color: var(--text); }
  .dnd .grow { flex: 1; }
  .send input { flex:1; min-width:0; }
  .send form { display: flex; gap: 6px; }
  .kids { list-style: none; padding: 0; display: grid; gap: 4px; }
  .kid { display: flex; align-items: center; gap: 12px; width: 100%; padding: 8px 10px; border-radius: 14px; background: var(--surface); color: var(--muted); }
  .kid:hover { background: var(--raised); }
  .kid span { flex: 1; display: grid; min-width: 0; }
  .kid b { color: var(--text); font-weight: 500; font-size: 13px; }
  .kid small { font-size:var(--fs-meta); }
  .info { color: var(--faint); font-size: 11px; text-align: center; overflow-wrap: anywhere; }
  .panel { padding: 12px; border-radius: var(--r-card); background: var(--surface); }
  .panel form { display: flex; flex-wrap: wrap; gap: 8px; }
  .panel form .input { flex: 1 1 160px; }
  .trust { display: grid; gap: 6px; }
  .pins { display: grid; gap: 10px; }
  .pgrid { display: grid; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); gap: 6px; }
  .pn { display: flex; align-items: center; gap: 8px; min-height: 44px; padding: 0 10px; border-radius: var(--r-button); border: 1px solid var(--line); background: var(--bg); font-size: 13px; font-weight: 500; text-align: left; }
  .pn span { flex: 1; min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .pn:hover { background: var(--raised); }
  .pn :global(.icon:last-child) { color: var(--muted); }
  .pn[aria-pressed='true'] { border-color: color-mix(in srgb, var(--live) 55%, var(--line)); background: color-mix(in srgb, var(--live) 10%, var(--bg)); }
  .pn[aria-pressed='true'] :global(.icon:last-child) { color: var(--live); }
  .pins > .btn { justify-self: end; }
  .deck :global(.dk) { position: relative; }
  .pinb { position: absolute; top: 6px; right: 7px; color: var(--muted); }
  .tl { display: grid; gap: 2px; padding: 10px 12px; border-radius: 12px; border: 1px solid var(--line); text-align: left; }
  .tl b { font-weight: 600; font-size: 13px; }
  .tl small { color: var(--muted); font-size: var(--fs-meta); }
  .tl[aria-checked='true'] { border-color: var(--live); background: color-mix(in srgb, var(--live) 8%, transparent); }
  .tl:disabled { opacity: .5; }
  .trust > .btn { justify-self: end; }
</style>
