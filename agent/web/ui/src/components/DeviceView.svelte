<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Device view: the tile grown into its control deck (docs/REDESIGN.md 4.2/4.3). Only what the device can do
  // (caps) shows. Power: lock / sleep / screen off / keep awake; volume; media; send; ring; remote (labs);
  // slide to shut down (Undo follows); sign out / hibernate need a hold; ⋯ = rename, picture, hide, trust, wake MAC, restart.
  // Pin (header button, or right-click / Menu key on an action): put any action, the screen or an app on Home.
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
  import PhoneLink from './PhoneLink.svelte'; // phone ↔ PC media (PROTOCOL 29)
  import PcCamera from './PcCamera.svelte'; // this PC's camera on another PC (PROTOCOL 29.8)
  import PcAccess from './PcAccess.svelte'; // permissions both ways and where work is done (PROTOCOL 65)
  import CodingHogs from './CodingHogs.svelte'; // Coding mode's watchdog (PROTOCOL 53)
  import { bothWindows } from '../lib/access';
  import { featureOn } from '../lib/features.svelte';
  import { actionNeed } from '../lib/gate.svelte';
  import { orderDevices, own } from '../lib/core';
  import { pcCamFor } from '../lib/webcam';
  import { ACT, FIND_HUB_URL, KIND_LABEL, TRUST_LEVELS, TRUST_TEXT, batteryLine, can, canMirror, capsOf, hostLabel, isAcc, isFindHub, isPC, isPhone, isSelf, kindIcon, leftBehind, metaLine, nameOf, normMac, pendingText, pinOptions, spotMap, telephony, trustHint } from '../lib/devices';
  import { actShortcut, appShortcut, mirrorShortcut, screenShortcut } from '../lib/prefs';
  import { codingHere, isPinned, pin, pinnedApps, recentApps, togglePin } from '../lib/shortcuts.svelte';
  import { levelOf, loadPaired, pairedState, setTrust } from '../lib/paired.svelte';
  import { looksChosen, picOf } from '../lib/devicelook';
  import { ringOf } from '../lib/ring';
  import { host as thisHost } from '../lib/session.svelte';
  import { actState, byId, cancelOn, devices, extra, live, mods, now, openUrl, patchDevice, ringOfAction, run, selfId, sendClip, sendFiles, sendText, setDND, takeShot } from '../lib/store.svelte';
  import { dndLine, dndOn } from '../lib/sync';
  import { closeDevice, openDevice, openSheet, reduced, toast, ui } from '../lib/ui.svelte';
  import type { Device, Trust } from '../lib/types';

  let { d }: { d: Device } = $props();

  const sid = $derived(selfId());
  const self = $derived(isSelf(d, sid));
  // what that device refused this computer, by action (lib/gate.svelte.ts): its buttons are disabled and say why
  const need = (a: string) => actionNeed({ id: d.id, name: nameOf(d) }, a, { self, here: nameOf(byId(sid)) || undefined });
  const acc = $derived(isAcc(d));
  const fh = $derived(isFindHub(d));
  const pc = $derived(isPC(d, sid));
  const caps = $derived(capsOf(d, sid));
  const ring = $derived(ringOf(d));
  const pend = $derived(d.online ? pendingText(d, now()) : '');
  const kids = $derived(orderDevices(devices(), sid).kids.get(d.id) || []);
  const host = $derived(acc ? byId(d.parentId || '') : undefined);
  const lost = $derived(leftBehind(d, now(), host));
  const spot = $derived(spotMap(d));
  const nh = $derived(notAtHome(d, away.on)); // its actions are off with why, once, in place
  const meta = $derived([nh ? NOT_HOME : metaLine(d, now(), hostLabel(host, sid, thisHost.here)), batteryLine(d)].filter(Boolean).join(' · '));
  const ringing = $derived(!!own(extra.ringing, d.id));
  const m = $derived(mods());
  const paired = $derived(pairedState.list?.find((p) => p.id === d.id));
  const info = $derived(acc
    ? [fh ? 'Find Hub tag' : 'Bluetooth', host && `paired with ${hostLabel(host, sid, thisHost.here)}`, d.id.startsWith('acc:bt:') && normMac(d.id.slice(7))].filter(Boolean).join(' · ')
    : [d.os && (d.os === 'darwin' ? 'macOS' : d.os[0].toUpperCase() + d.os.slice(1)), d.host, d.dns !== d.host && d.dns, d.wake?.mac && `MAC ${d.wake.mac}`].filter(Boolean).join(' · '));

  // ---- ⋯ menu and its inline panels ----
  let menuBtn = $state<HTMLElement>(), menu = $state(false), panel = $state<'' | 'rename' | 'look' | 'wake' | 'trust' | 'pin'>('');
  let nameIn = $state(''), macIn = $state(''), bcIn = $state('');
  const items = $derived.by(() => {
    const out: Item[] = [{ label: 'Rename', icon: 'edit', run: () => { nameIn = nameOf(d); panel = 'rename'; } }];
    if (looksChosen(d)) out.push({ label: 'Change its picture', icon: 'image', run: () => { panel = 'look'; } });
    if (pins.length) out.push({ label: 'Pin to Home…', icon: 'pin', run: () => { panel = 'pin'; } });
    if (!self && !isAcc(d) && (d.agent || d.source === 'report')) out.push({ label: 'Trust level', icon: 'shield', run: () => { panel = 'trust'; loadPaired(); } });
    if (!self && !acc) out.push({ label: 'Wake-on-LAN address', icon: 'wake', run: () => { macIn = d.wake?.mac || ''; bcIn = d.wake?.broadcast || ''; panel = 'wake'; } });
    if (can(d, 'restart', sid)) out.push({ label: 'Restart', icon: 'restart', sep: true, run: () => run(d, 'restart') });
    if (!self) out.push({ label: 'Hide from Home', icon: 'hide', sep: !can(d, 'restart', sid), run: hide });
    return out;
  });
  async function hide() {
    if (await patchDevice(d.id, { hidden: true }, `${nameOf(d)} hidden · Settings → Paired devices brings it back`)) closeDevice();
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

  // ---- pin to Home: every action, the screen and apps on this PC (shortcut ids in lib/prefs.ts) ----
  const screenOn = $derived(m.screen && m.remote); // screen shortcuts need Labs → Screen view
  const pins = $derived(pinOptions(d, sid).filter((o) => screenOn || !o.id.startsWith('screen:')));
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
  // right-click / Menu key on an action button ([data-pin]) → Pin to Home / Remove from Home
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
      { label: on ? 'Remove from Home' : 'Pin to Home', icon: on ? 'pin_off' : 'pin', run: () => togglePin(p.id, p.label) },
      { label: 'More to pin…', icon: 'plus', run: () => { panel = 'pin'; } },
    ];
  });

  // ---- send ----
  let text = $state(''), fileIn = $state<HTMLInputElement>(), folderIn = $state<HTMLInputElement>();
  async function sendT(e: SubmitEvent) {
    e.preventDefault();
    if (text.trim() && (await sendText(d, text.trim()))) text = '';
  }

  const deck = $derived(['lock', 'sleep', 'screen_off'].filter((a) => can(d, a, sid)));
  const awake = $derived(can(d, 'keep_awake_on', sid) || can(d, 'keep_awake_off', sid));
  const remote = $derived(m.remote && m.screen && caps.has('screen') && can(d, 'screen', sid));
  const shot = $derived(m.screen && pc && can(d, 'screenshot', sid)); // PROTOCOL 31.2: saved here, shown on the island
  const photos = $derived(isPhone(d) && !self && !acc && d.source === 'report'); // a paired phone's photos (PROTOCOL 45)
  const mirror = $derived(canMirror(d)); // a phone's screen over adb (PROTOCOL 24)
  const ms = (n: number) => (reduced() ? 0 : n);
  const stIcon = (st: string, icon: string) => (st === 'done' ? 'check' : st === 'failed' ? 'close' : icon);
  const level = $derived<Trust>(paired ? levelOf(paired) : (d.trust || 'custom'));
  const back = () => closeDevice();
  // Do Not Disturb (docs/SYNC.md 4): a switch where Orbit can change it (caps "dnd"), else just the state when on
  const dnd = $derived(d.online || self ? dndLine(d) : '');
  let dndBusy = $state(false);
  async function toggleDND() {
    dndBusy = true;
    await setDND(d, !dndOn(d));
    dndBusy = false;
  }
</script>

{#snippet deckBtn(a: string, label: string, icon: string, on = false, onclick = () => run(d, a))}
  {@const st = actState(d.id, a)}
  <GatedButton gate={need(a)} block class="dk press{on ? ' on' : ''}{st === 'done' ? ' ok' : ''}{st === 'failed' ? ' bad' : ''}" aria-pressed={on || undefined} aria-busy={st === 'busy'} data-pin={a} {onclick}>
    <span class="dki">{#if st === 'busy'}<span class="spin"></span>{:else}<Icon name={stIcon(st, icon)} size={20} />{/if}</span>
    <span>{label}</span>
    {#if isPinned(pinIdOf(a))}<span class="pinb" title="On Home"><Icon name="pin" size={11} /><span class="sr">, on Home</span></span>{/if}
  </GatedButton>
{/snippet}

<section class="dv" aria-labelledby="dv-name">
  <header class="top">
    {#if !ui.wide}
      <button type="button" class="ib press" onclick={back} aria-label="Back to all devices" title="Back · Esc"><Icon name="chevron_left" size={20} /></button>
    {/if}
    <h2 id="dv-name">{nameOf(d)}{#if self}<span class="badge">{thisHost.here}</span>{/if}</h2>
    {#if pins.length}
      <button type="button" class="ib press" class:on={panel === 'pin'} onclick={() => (panel = panel === 'pin' ? '' : 'pin')} aria-expanded={panel === 'pin'} aria-controls="dv-pin"
        aria-label={`Pin ${nameOf(d)}’s actions to Home`} title="Pin to Home"><Icon name="pin" size={19} /></button>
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
          <p class="hint" id="dv-pin-h">Pinned actions are one tap away on Home.</p>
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
              <input class="input" bind:value={appIn} maxlength="100" placeholder="Open an app, e.g. T3 Code" aria-label={`App on ${nameOf(d)} to open from Home`} autocomplete="off" spellcheck="false" />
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
    <span class="hr"><OrbitRing {ring} icon={kindIcon(d)} pic={picOf(d)} size={ui.wide ? 136 : 120} hero state={ringOfAction(d.id)} /></span>
    <p class="meta">{meta}</p>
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

  <div class="deck" class:nhd={nh} inert={nh} bind:this={deckEl}>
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

    {#if caps.has('volume') && d.volume && d.online}<VolumeSlider {d} />{/if}

    {#if d.media && d.online && (d.media.title || d.media.app)}<MediaCard {d} />{/if}

    {#if dnd && (caps.has('dnd') || dndOn(d))}
      <div class="dnd" class:on={dndOn(d)} transition:fade={{ duration: ms(160) }}>
        <Icon name="moon" size={18} /><span class="grow">{dnd}</span>
        {#if caps.has('dnd')}
          <button type="button" class="switch" role="switch" aria-checked={dndOn(d)} aria-label={`Do Not Disturb on ${nameOf(d)}`} aria-busy={dndBusy} disabled={dndBusy} onclick={toggleDND}></button>
        {/if}
      </div>
    {/if}

    {#if (can(d, 'ring', sid) && !acc) || remote || shot || mirror || photos || (m.calls && telephony(d))}
      <div class="row2">
        {#if can(d, 'ring', sid) && !acc}
          <GatedButton gate={need('ring')} block class="btn press{ringing ? ' primary' : ''}" data-pin="ring" onclick={() => run(d, ringing ? 'ring_stop' : 'ring')}>
            <Icon name={ringing ? 'stop' : 'bell'} size={16} />{ringing ? 'Stop ringing' : 'Ring'}
          </GatedButton>
        {/if}
        {#if remote}
          <button type="button" class="btn press" data-pin="screen" onclick={() => openSheet('screen', d.id)}><Icon name="monitor" size={16} />Remote</button>
        {/if}
        {#if shot}
          <button type="button" class="btn press" onclick={() => takeShot(d)} title={`Save a screenshot of ${nameOf(d)}’s screen on ${thisHost.here}`}><Icon name="camera" size={16} />Screenshot</button>
        {/if}
        {#if mirror}
          <button type="button" class="btn press" data-pin="mirror" onclick={() => openSheet('mirror', d.id)} title="See and control it from here"><Icon name="phone" size={16} />Phone screen</button>
          <button type="button" class="btn press" onclick={() => openSheet('phoneapps', d.id)} title={`Open one of ${nameOf(d)}’s apps in a window of its own on ${thisHost.here}`}><Icon name="grip" size={16} />Phone apps</button>
        {/if}
        {#if photos}
          <button type="button" class="btn press" onclick={() => openSheet('photos', d.id)} title={`Browse ${nameOf(d)}’s photos and videos`}><Icon name="image" size={16} />Photos</button>
        {/if}
        {#if m.calls && telephony(d)}
          <button type="button" class="btn press" onclick={() => { ui.paletteInit = 'call '; ui.palette = true; }}><Icon name="call" size={16} />Call…</button>
        {/if}
      </div>
    {/if}

    {#if caps.has('send') && !self}
      <div class="send">
        <form onsubmit={sendT}>
          <input class="input" bind:value={text} placeholder={`Send a link or text to ${nameOf(d)}`} aria-label={`Link or text for ${nameOf(d)}`} autocomplete="off" spellcheck="false" />
          <button class="ib press" aria-label="Send" disabled={!text.trim()}><Icon name="send" size={17} /></button>
        </form>
        <div class="row2">
          <button type="button" class="btn sm press" data-pin="send_clip" onclick={() => sendClip(d)}><Icon name="clipboard" size={15} />Clipboard</button>
          <button type="button" class="btn sm press" onclick={() => fileIn?.click()}><Icon name="upload" size={15} />File</button>
          <button type="button" class="btn sm press" onclick={() => folderIn?.click()}><Icon name="folder" size={15} />Folder</button>
          <span class="hint">or drop files and folders on the tile</span>
        </div>
        <input type="file" multiple hidden bind:this={fileIn} onchange={(e) => { sendFiles(d, e.currentTarget.files); e.currentTarget.value = ''; }} />
        <input type="file" multiple webkitdirectory hidden bind:this={folderIn} onchange={(e) => { sendFiles(d, e.currentTarget.files); e.currentTarget.value = ''; }} />
      </div>
    {/if}

    {#if isPhone(d) && !self && !acc}<PhoneLink {d} />{/if}<!-- phone ↔ PC media (PROTOCOL 29): mic, listen, speakers, camera -->

    {#if pcCamFor(d, sid)}<PcCamera {d} />{/if}<!-- this PC's camera as that PC's webcam (PROTOCOL 29.8) -->

    {#if bothWindows(thisHost.win, d, paired?.os) && !self}<PcAccess {d} />{/if}<!-- permissions both ways, where work is done (PROTOCOL 65) -->

    {#if pc}<DevFlow {d} />{/if}<!-- developer flow (PROTOCOL 28): another PC's saved commands -->

    {#if self && d.os === 'windows' && featureOn('coding') && codingHere(d)}<CodingHogs />{/if}<!-- Coding mode's watchdog (PROTOCOL 53): this PC's power hogs -->

    {#if acc && can(d, 'ring', sid)}
      <GatedButton gate={need('ring')} block class="btn wide press{ringing ? ' primary' : ''}" onclick={() => run(d, ringing ? 'ring_stop' : 'ring')}>
        <Icon name={ringing ? 'stop' : 'bell'} size={16} />{ringing ? 'Stop ringing' : `Ring ${nameOf(d)}`}
      </GatedButton>
    {/if}

    {#if fh}
      <button type="button" class="btn wide press" onclick={() => openUrl(FIND_HUB_URL)}><Icon name="radar" size={16} />Find in Find Hub</button>
      <p class="fhn">Find Hub tags ring and show on a map only through Google’s Find Hub; Orbithread keeps a shortcut here.</p>
    {/if}

    {#if kids.length}
      <ul class="kids">
        {#each kids as k (k.id)}
          <li><button type="button" class="kid press" onclick={() => openDevice(k.id)}>
            <OrbitRing ring={ringOf(k)} icon={kindIcon(k)} pic={picOf(k)} size={38} state={ringOfAction(k.id)} />
            <span><b>{nameOf(k)}</b><small>{[metaLine(k, now(), hostLabel(d, sid, thisHost.here)), batteryLine(k)].filter(Boolean).join(' · ')}</small></span>
            <Icon name="chevron_right" size={16} />
          </button></li>
        {/each}
      </ul>
    {/if}

    {#if can(d, 'shutdown', sid) && pc}
      <SlideToConfirm label={`Slide to shut down${self ? '' : ` ${nameOf(d)}`}`} onconfirm={() => run(d, 'shutdown')} />
    {/if}
    {#if can(d, 'logoff', sid) || can(d, 'hibernate', sid)}
      <div class="row2">
        {#if can(d, 'logoff', sid)}<HoldButton cls="btn sm" label="Sign out" onconfirm={() => run(d, 'logoff')}><Icon name="logout" size={15} />Sign out</HoldButton>{/if}
        {#if can(d, 'hibernate', sid)}<HoldButton cls="btn sm" label="Hibernate" onconfirm={() => run(d, 'hibernate')}><Icon name="hibernate" size={15} />Hibernate</HoldButton>{/if}
      </div>
    {/if}
    {#if info}<p class="info">{KIND_LABEL[d.kind || ''] || ''}{KIND_LABEL[d.kind || ''] ? ' · ' : ''}{info}</p>{/if}
  </div>
</section>

<style>
  .nh { font-size: var(--fs-meta); color: var(--muted); text-align: center; }
  .lnk { all: unset; cursor: pointer; color: var(--live); font-weight: 500; }
  .lnk:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; }
  .nhd { opacity: .45; }
  .dv { display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; padding-bottom: 24px; view-transition-name: vt-card; }
  .top { display: flex; align-items: center; gap: 6px; padding: 12px 0 0; }
  /* a long name takes a second line rather than widening the panel or losing its end */
  h2 { flex: 1; min-width: 0; font-size: 17px; font-weight: 600; line-height: 1.25; display: flex; flex-wrap: wrap; align-items: center; gap: 2px 8px; overflow-wrap: anywhere; }
  .badge { font-size: 10px; font-weight: 600; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); background: var(--raised); padding: 1px 6px; border-radius: 999px; }
  .hero { display: grid; justify-items: center; gap: 8px; padding: 6px 0 4px; text-align: center; }
  .hr { view-transition-name: vt-ring; display: grid; }
  .meta { color: var(--muted); font-size: 13px; }
  .pend { display: flex; align-items: center; gap: 8px; color: var(--warn); font-size: 13px; padding: 4px 4px 4px 12px; border-radius: 999px; background: color-mix(in srgb, var(--warn) 10%, var(--surface)); }
  .deck { display: grid; gap: 10px; }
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
  .send { display: grid; gap: 8px; padding: 10px; border-radius: var(--r-card); background: var(--surface); }
  .send form { display: flex; gap: 6px; }
  .kids { list-style: none; padding: 0; display: grid; gap: 4px; }
  .kid { display: flex; align-items: center; gap: 12px; width: 100%; padding: 8px 10px; border-radius: 14px; background: var(--surface); color: var(--muted); }
  .kid:hover { background: var(--raised); }
  .kid span { flex: 1; display: grid; min-width: 0; }
  .kid b { color: var(--text); font-weight: 500; font-size: 13px; }
  .kid small { font-size: var(--fs-meta); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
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
