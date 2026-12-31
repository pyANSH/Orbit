<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import Pause from './Pause.svelte';
  import Menu from './Menu.svelte';
  import BarDevice from './BarDevice.svelte';
  import { orderDevices } from '../lib/core';
  import { fitBar } from '../lib/shell';
  import { dndPaused, toggleDND } from '../lib/dnd.svelte';
  import { isSelf, nameOf } from '../lib/devices';
  import { host } from '../lib/session.svelte';
  import { conn, devices, extra, mods, now, run, selfId, unread } from '../lib/store.svelte';
  import { agents, waitingCount } from '../lib/agentmsg.svelte'; // docs/NOTES.md 6
  import { guide, openGuide, currentButton, pressBar, closeSheet, openPalette, openSheet, ui } from '../lib/ui.svelte';
  import { introShown } from '../lib/guide';
  import { clock, privacyLine } from '../lib/privacy';
  import { loadPrivacy, priv, resume, turnOn } from '../lib/privacy.svelte'; // Privacy mode and Pause Orbit
  import { featureOn } from '../lib/features.svelte';
  import { meetingsHere } from '../lib/meetings'; // the Meetings page (PROTOCOL 49.9)
  import { CODING_FOR, actionBody, codingChip } from '../lib/coding'; // Coding mode (PROTOCOL 53)
  import { saverOf } from '../lib/saver'; // Orbit power saver (PROTOCOL 18): a small sprout chip while it's on

  onMount(() => { loadPrivacy(); });

  const self = $derived(devices().find((d) => isSelf(d, selfId())));
  const bell = $derived(unread());
  const asks = $derived(waitingCount(agents.list, agents.now)), inbox = $derived(agents.unread);
  const palKey = $derived(host.mac ? '⌘K' : 'Ctrl+K');
  let helpBtn = $state<HTMLElement>(), help = $state(false);
  const intro = $derived(introShown(guide.introSince, extra.tick >= 0 ? Date.now() : 0)); // after a week the guide lives in Settings → About
  const helpItems = [
    { label: 'Quick start', icon: 'list_checks', run: () => openGuide('start') },
    { label: 'What’s new', icon: 'sparkles', run: () => openGuide('new') },
    { label: 'What can Orbithread do?', icon: 'play', run: () => openGuide('tour') },
  ];
  // Coding mode (PROTOCOL 53): a chip while it's on (or an agent paused it); its menu turns it off or on for a while
  const coding = $derived(featureOn('coding') && extra.tick >= 0 ? codingChip(self?.codingMode, now()) : ''); // extra.tick: a pause's end passes
  let codeBtn = $state<HTMLElement>(), codeMenu = $state(false);
  const codeItems = $derived(self ? [
    ...(self.codingMode?.on || self.codingMode?.pausedUntil ? [{ label: 'Turn off', icon: 'power', run: () => run(self, 'coding_off', {}, { toast: true }) }] : []),
    ...CODING_FOR.map((f, i) => ({ label: f.minutes ? `On for ${f.label}` : f.label.replace(/^Until/, 'On until'), icon: f.minutes ? 'timer' : 'leaf', sep: i === 0 && !!(self.codingMode?.on || self.codingMode?.pausedUntil),
      run: () => run(self, 'coding_on', actionBody(f), { toast: true }) })),
    { label: 'Coding mode settings', icon: 'settings', sep: true, run: () => openSheet('settings', 'feature:coding') },
  ] : []);
  const here = $derived(currentButton());
  const order = $derived(orderDevices(devices(), selfId()));
  const list = $derived([...order.online, ...order.offline].filter(d => !d.hidden));
  const status = $derived((self ? nameOf(self) : 'Orbithread') + ', ' + (!conn.loaded ? 'Connecting' : conn.mode === 'stream' ? 'Live' : 'Reconnecting'));
  const privacy = $derived(priv.v?.on && !priv.v.off && !priv.v.paused ? 'Privacy mode ' + privacyLine(priv.v).replace(/^On/, 'on') : '');
  const saving = $derived(saverOf(self) ? 'Orbithread power saver' + (self?.orbitSaverWhy === 'battery' ? ', low battery' : '') : '');
  const quiet = $derived(extra.tick >= 0 && dndPaused());
  const notifications = $derived(featureOn('notifications') && mods().notifications);
  const agentOn = $derived(featureOn('agents'));
  const count = $derived((notifications ? bell : 0) + (agentOn ? inbox : 0));
  const badge = $derived(count > 9 ? '9+' : count || (agentOn && asks ? '?' : ''));
  const detail = $derived([agentOn && inbox && inbox + ' unread agent messages', agentOn && asks && asks + ' waiting for your answer',
    notifications && bell && bell + ' unread notifications'].filter(Boolean).join(', '));
  const areas = $derived([
    { id: 'inbox', label: 'Inbox', icon: 'inbox', show: agentOn || notifications },
    { id: 'notes', label: 'Notes', icon: 'note', show: featureOn('notes') },
    { id: 'meetings', label: 'Meetings', icon: 'users', show: meetingsHere(host.os, featureOn('meetings')) },
    { id: 'home', label: 'Home', icon: 'home', show: featureOn('home') },
    { id: 'rules', label: 'Automations', icon: 'list_checks', show: featureOn('automation') },
    { id: 'tools', label: 'All tools', icon: 'grid', show: true },
    { id: 'settings', label: 'Settings', icon: 'settings', show: true },
  ] as const);
  let bar: HTMLElement, width = $state(0);
  function fit() {
    if (!bar) return;
    const hidden = fitBar((steps) => {
      bar.dataset.fit = steps.join(' ');
      return bar.scrollWidth <= bar.clientWidth;
    });
    bar.dataset.fit = hidden.join(' ');
    ui.visibleButtons = [...bar.querySelectorAll<HTMLElement>('[data-bar]')].filter(b => b.offsetWidth).map(b => b.dataset.bar!);
  }
  // Names and badges keep their space behind the close icon, so opening a page never causes a refit.
  const signature = $derived([list.map(d=>d.id+':'+!!d.online).join(','), areas.filter(a => a.show).map(a => a.id),
    intro, !!priv.v, coding, privacy, saving, quiet, conn.mode, palKey].join('|'));
  $effect(() => {
    void width; void signature;
    fit();
  });
  onMount(() => { document.fonts.ready.then(fit); });
  function board() {
    if (currentButton()) closeSheet();
    else document.querySelector('[data-board-scroll]')?.scrollTo({ top: 0 });
  }
</script>

<header bind:this={bar} bind:clientWidth={width}>
  <button type="button" data-board class="logo" onclick={board} title={status} aria-label={'Back to the board, ' + status}>
    <Icon name="orbit" size={24} />
  </button>
  <button type="button" class="find" onclick={() => openPalette()} aria-label="Search and run" title={'Search and run, ' + palKey} aria-keyshortcuts={host.mac ? 'Meta+K' : 'Control+K'}>
    <Icon name="search" size={17} /><span>Search<span>&nbsp;or run anything</span></span><kbd>{palKey}</kbd>
  </button>
  {#if conn.mode !== 'stream'}
    <span class="chip warn" role="status" title={status}><Icon name="refresh" size={16} /><span>{conn.loaded ? 'Reconnecting' : 'Connecting'}</span></span>
  {/if}
  {#if privacy}
    <button type="button" class="chip warn" onclick={() => openSheet('settings', 'privacy')} title={privacy} aria-label={privacy}><Icon name="shield" size={16} /><span>{privacy}</span></button>
  {/if}
  {#if coding}
    <button type="button" class="chip" bind:this={codeBtn} onclick={() => (codeMenu = !codeMenu)} aria-haspopup="menu" aria-expanded={codeMenu} title={coding} aria-label={coding}><Icon name="leaf" size={16} /><span>{coding}</span></button>
  {/if}
  {#if saving}
    <button type="button" class="chip" onclick={() => openSheet('settings', 'saver')} title={saving} aria-label={saving}><Icon name="eco" size={16} /><span>{saving}</span></button>
  {/if}
  {#if quiet}
    <button type="button" class="chip" onclick={toggleDND} title="End alert pause" aria-label="End alert pause"><Icon name="moon" size={16} /><span>Alerts paused</span></button>
  {/if}
  <nav class="devices" aria-label="Devices">
    <span class="sr" id="peek-help">Press the down arrow for quick controls.</span>
    {#each list as d (d.id)}<BarDevice {d} active={here === 'device:' + d.id} />{/each}
  </nav>
  <nav class="areas" aria-label="Orbithread">
    {#each areas.filter(a => a.show) as a (a.id)}
      {@const on = here === a.id}
      {@const label = (on ? 'Close ' : '') + a.label + (a.id === 'inbox' && detail ? ', ' + detail : '')}
      <button type="button" class="nav" class:labelled={a.id !== 'tools' && a.id !== 'settings'} data-bar={a.id}
        aria-expanded={on} aria-label={label} title={label} onclick={(e) => pressBar(e.currentTarget, a.id)}>
        <span class="symbol"><Icon name={a.icon} size={19} /></span><span class="word">{a.label}</span>
        {#if a.id === 'inbox'}<span class="badge" class:empty={!badge}>{badge}</span>{/if}
        {#if on}<span class="cross"><Icon name="close" size={19} /></span>{/if}
      </button>
    {/each}
  </nav>
  <Pause compact />
  {#if intro}
    <button type="button" class="nav" bind:this={helpBtn} onclick={() => (help = !help)} aria-label="Help" title="Help" aria-haspopup="menu" aria-expanded={help}><Icon name="help" size={19} /></button>
  {/if}
  <button type="button" data-bar="customise" class="nav labelled" aria-expanded={here === 'customise'} title={ui.edit ? 'Done' : 'Customise the board'}
    aria-label={ui.edit ? 'Done' : 'Customise the board'} onclick={(e) => pressBar(e.currentTarget, 'settings', 'look')}>
    <Icon name={ui.edit ? 'check' : 'dashboard'} size={19} /><span class="word" class:done={ui.edit}>Customise</span>
    {#if ui.edit}<span class="over">Done</span>{/if}
  </button>
</header>
{#if help && helpBtn && intro}<Menu anchor={helpBtn} items={helpItems} onclose={() => (help = false)} />{/if}
{#if codeMenu && codeBtn && coding}<Menu anchor={codeBtn} items={codeItems} onclose={() => (codeMenu = false)} />{/if}
{#if priv.v?.off || priv.v?.paused || conn.error && conn.mode !== 'stream'}
  <div class="notices" inert={!!ui.sheet || !!ui.device}>
    {#if priv.v?.off || priv.v?.paused}
      {@const until = clock(priv.v.pausedUntil)}
      <p role="status"><Icon name={priv.v.off ? 'power' : 'pause'} size={16} />
        {priv.v.off ? 'Orbithread is off' : 'Orbithread is paused' + (until ? ' until ' + until : '')}
        <button type="button" class="btn sm primary" disabled={priv.busy} onclick={priv.v.off ? turnOn : resume}>{priv.v.off ? 'Turn Orbithread on' : 'Resume'}</button>
      </p>
    {/if}
    {#if conn.error && conn.mode !== 'stream'}<p role="status" class="warn"><Icon name="wifi_off" size={16} />{conn.error}</p>{/if}
  </div>
{/if}

<style>
  header, nav, button, .chip, .notices p { display: flex; align-items: center; }
  header { flex: none; height: var(--bar); gap: 8px; padding: 0 16px; white-space: nowrap; }
  button, .chip { justify-content: center; gap: 8px; height: 44px; border-radius: 14px; flex: none; }
  .logo { width: 40px; }
  .logo :global(.pill) { fill: var(--live); }
  .find { container-type: inline-size; flex: 1; min-width: 210px; background: var(--surface); color: var(--muted); padding: 0 14px; }
  .find span { flex: 1; text-align: left; overflow: hidden; text-overflow: ellipsis; }
  kbd { font: inherit; font-size: 11px; padding: 1px 4px; border: 1px solid var(--line); border-radius: 4px; }
  .chip { height: 36px; padding: 0 12px; border-radius: 12px; font-size: 13px; background: var(--surface); color: color-mix(in srgb,var(--live) 65%,var(--text)); }
  .warn { color: color-mix(in srgb,var(--warn) 60%,var(--text)); }
  nav { gap: 2px; flex: none; }
  .nav { position: relative; color: var(--muted); padding: 0 12px; font-weight: 500; font-size: 13.5px; }
  .nav:hover, .logo:hover { background: var(--surface); color: var(--text); }
  .chip:hover, .find:hover { background: var(--raised); }
  .symbol { display: flex; }
  .word, .over { display: none; }
  .done { visibility: hidden; }
  @media (min-width: 1180px) {
    header:global(:not([data-fit~="areas"])) .over { display: block; position: absolute; left: 43px; }
  }
  .nav[data-bar][aria-expanded=true] { background: var(--accent); color: var(--accent-text); }
  [aria-expanded=true] :is(.symbol, .word, .badge), .empty { visibility: hidden; }
  .cross { position: absolute; inset: 0; display: grid; place-items: center; }
  .badge { position: absolute; top: 4px; right: 2px; width: 19px; text-align: center; background: var(--warn); border-radius: 10px; font: 600 11px/18px var(--font); color: var(--amber-text); }
  .notices { margin: 0 16px 8px; display: grid; gap: 4px; }
  .notices p { gap: 8px; border-radius: 12px; padding: 8px 12px; background: var(--surface); }
  .notices button { margin-left: auto; white-space: normal; max-width: 50%; }
  @media (min-width: 1180px) {
    header:global(:not([data-fit~="areas"])) .labelled .word { display: inline; }
    header:global(:not([data-fit~="areas"])) .badge { position: static; }
  }
  @media (1180px <= width < 1500px) {
    header:global(:not([data-fit~="areas"])) .labelled .symbol { display: none; }
  }
  header:global([data-fit~="icons"]) .chip span { display: none; }
  header:global([data-fit~="compact"]) { gap: 6px; --device-size: 40px; }
  header:global([data-fit~="compact"]) :is(.nav, .chip) { padding: 0 9px; }
  header:global([data-fit~="search"]) .find { min-width: 44px; padding: 0; }
  @container (width < 201px) { .find span span, .find kbd { display: none; } }
  @container (width < 96px) { .find > span { display: none; } }
  header:global([data-fit~="search"]) .find > span { flex: none; }
  header:global([data-fit~="online"]) { padding: 0 10px; --device-size: 38px; }
  header:global([data-fit~="online"]) .nav { padding: 0 7px; }
  header:global([data-fit~="online"]) :global(.bar-device.off), header:global([data-fit~="none"]) .devices { display: none; }
  @media (width < 920px) { .find { min-width: 44px; } kbd { display: none; } }
  @media (width < 560px) {
    header { padding: 0 12px; }
    .devices, .chip span { display: none; }
    .areas { position: fixed; inset: auto 0 0; z-index: 38; padding: 8px 10px; height: var(--areas); background: var(--surface); border-top: 1px solid var(--line); }
    header .areas .nav { flex: 1; padding: 0; }
  }
  @media (560px <= width < 650px) {
    header:global([data-fit~="none"]) { gap: 3px; padding: 0 6px; }
    header:global([data-fit~="none"]) :is(.chip, .nav) { padding: 0 6px; }
  }
  @media (width < 380px) {
    header:global([data-fit~="none"]) { gap: 2px; padding: 0 4px; }
    header:global([data-fit~="none"]) .chip { padding: 0 5px; }
  }
</style>
