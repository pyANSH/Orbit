<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Home header: this PC and whether live updates are connected (the "n of m online" count is At a glance's), Meetings (with its word where there is room; only where
  // meetings exist and the feature is on), Home devices (HomeQuick, with the Home feature on and a device), Notes, search, notifications, help (Quick start / What's new / Tour: the first week only, lib/guide.ts introShown), settings. Under it, a slim line while Orbit is off (with Turn Orbit on), paused (with Resume) or Privacy mode is on.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import Menu from './Menu.svelte';
  import HomeQuick from './HomeQuick.svelte'; // Home devices popover (PROTOCOL 54)
  import { isSelf, nameOf } from '../lib/devices';
  import { host } from '../lib/session.svelte';
  import { conn, devices, extra, mods, now, run, selfId, unread } from '../lib/store.svelte';
  import { agents, waitingCount } from '../lib/agentmsg.svelte'; // docs/NOTES.md 6
  import { guide, openGuide, openSheet, ui } from '../lib/ui.svelte';
  import { introShown } from '../lib/guide';
  import { PAUSE_HOURS, clock, hoursLabel, privacyLine } from '../lib/privacy';
  import { loadPrivacy, pause, priv, resume, turnOff, turnOn } from '../lib/privacy.svelte'; // Privacy mode and Pause Orbit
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
  // Pause: paused or off, one press turns Orbit back on; else a menu of how long (or off until turned on). Turning it
  // off during a meeting asks first, in Settings (priv.ask).
  let pauseBtn = $state<HTMLElement>(), pauseMenu = $state(false);
  const held = $derived(!!(priv.v?.off || priv.v?.paused));
  const pauseItems = $derived([
    ...PAUSE_HOURS.map((h) => ({ label: `Pause for ${hoursLabel(h)}`, icon: 'pause', run: () => pause(h) })),
    { label: 'Turn Orbithread off', icon: 'power', sep: true, run: async () => { if (!(await turnOff()) && priv.ask) openSheet('settings', 'privacy'); } },
  ]);
  const pausePress = () => { if (!priv.v) return; if (priv.v.off) turnOn(); else if (priv.v.paused) resume(); else pauseMenu = !pauseMenu; };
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
</script>

<header class="hd">
  <span class="logo"><Icon name="orbit" size={20} /></span>
  <div class="ttl">
    <h1>{self ? nameOf(self) : 'Orbithread'}</h1>
    <p class="sub">
      {#if conn.loaded}
        <span class="dot" class:poll={conn.mode !== 'stream'}></span>{#if conn.mode === 'stream'}Live{:else}Reconnecting…<span class="sr"> to live updates</span>{/if}
      {:else}<span class="sk"></span>{/if}
    </p>
  </div>
  <div class="tools">
  {#if meetingsHere(host.os, featureOn('meetings'))}
    <button type="button" class="ib mt press" onclick={() => openSheet('meetings')} aria-label="Meetings" title="Meetings"><Icon name="users" /><span class="mw">Meetings</span></button>
  {/if}
  {#if featureOn('home')}<HomeQuick />{/if}
  <button type="button" class="ib press" onclick={() => openSheet('notes')} aria-label="Notes" title="Notes"><Icon name="note" /></button>
  <button type="button" class="ib press" onclick={() => { ui.paletteInit = ''; ui.palette = true; }} aria-label={`Search and run (${palKey})`} title={`Search and run · ${palKey}`} aria-keyshortcuts={host.mac ? 'Meta+K' : 'Control+K'}>
    <Icon name="search" />
  </button>
  {#if agents.list.length}
    <button type="button" class="ib press" class:ask={asks > 0} onclick={() => (agents.inbox = !agents.inbox)} aria-expanded={agents.inbox} title="Agent inbox"
      aria-label={`Agent inbox${inbox ? `, ${inbox} unread` : ''}${asks ? `, ${asks} waiting for your answer` : ''}`}>
      <Icon name="sparkles" />{#if inbox}<span class="cnt">{inbox > 9 ? '9+' : inbox}</span>{:else if asks}<span class="cnt wait" aria-hidden="true">?</span>{/if}
    </button>
  {/if}
  {#if mods().notifications}
    <button type="button" class="ib press" onclick={() => (ui.notifs = !ui.notifs)} aria-label={bell ? `Notifications, ${bell} unread` : 'Notifications'} aria-expanded={ui.notifs} title="Notifications · N">
      <Icon name="bell" />{#if bell}<span class="cnt">{bell > 9 ? '9+' : bell}</span>{/if}
    </button>
  {/if}
  {#if priv.v}
    <button type="button" class="ib press" class:on={held} bind:this={pauseBtn} onclick={pausePress} disabled={priv.busy}
      aria-label={priv.v.off ? 'Turn Orbithread on' : priv.v.paused ? 'Resume Orbithread' : 'Pause Orbithread'} title={priv.v.off ? 'Turn Orbithread on' : priv.v.paused ? 'Resume Orbithread' : 'Pause Orbithread'}
      aria-haspopup={held ? undefined : 'menu'} aria-expanded={held ? undefined : pauseMenu}><Icon name={held ? 'play' : 'pause'} /></button>
  {/if}
  {#if intro}<button type="button" class="ib press" bind:this={helpBtn} onclick={() => (help = !help)} aria-label="Help" title="Help" aria-haspopup="menu" aria-expanded={help}><Icon name="help" /></button>{/if}
  <button type="button" class="ib press" onclick={() => openSheet('settings')} aria-label="Settings" title="Settings"><Icon name="settings" /></button>
  </div>
</header>
{#if help && helpBtn && intro}<Menu anchor={helpBtn} items={helpItems} onclose={() => (help = false)} />{/if}
{#if pauseMenu && pauseBtn && !held}<Menu anchor={pauseBtn} items={pauseItems} onclose={() => (pauseMenu = false)} />{/if}
{#if priv.v?.off}
  <p class="banner pz" role="status"><Icon name="power" size={14} /><span class="grow">Orbithread is off</span>
    <button type="button" class="link" disabled={priv.busy} onclick={turnOn}>Turn Orbithread on</button></p>
{:else if priv.v?.paused}
  {@const until = clock(priv.v.pausedUntil)}
  <p class="banner pz" role="status"><Icon name="pause" size={14} /><span class="grow">Orbithread is paused{until ? ` until ${until}` : ''}</span>
    <button type="button" class="link" disabled={priv.busy} onclick={resume}>Resume</button></p>
{:else if priv.v?.on}
  <button type="button" class="chip press" onclick={() => openSheet('settings', 'privacy')} title="Privacy mode settings"><Icon name="hide" size={13} />Privacy mode {privacyLine(priv.v).replace(/^On/, 'on')}</button>
{/if}
{#if coding}
  <button type="button" class="chip press" bind:this={codeBtn} onclick={() => (codeMenu = !codeMenu)} aria-haspopup="menu" aria-expanded={codeMenu} title="Coding mode"><Icon name="leaf" size={13} />{coding}</button>
  {#if codeMenu && codeBtn}<Menu anchor={codeBtn} items={codeItems} onclose={() => (codeMenu = false)} />{/if}
{/if}
{#if saverOf(self)}
  <button type="button" class="chip press saver" onclick={() => openSheet('settings', 'saver')} title="Orbithread power saver: what it pauses"><Icon name="eco" size={13} />Orbithread power saver{self?.orbitSaverWhy === 'battery' ? ' · low battery' : ''}</button>
{/if}
{#if conn.error && conn.mode !== 'stream'}
  <p class="banner" role="status"><Icon name="wifi_off" size={14} />{conn.error}</p>
{/if}

<style>
  /* the name and the buttons share a line while the name has room for itself; else the buttons go under it */
  .hd { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 0; padding: 14px 0 10px; container-type: inline-size; }
  /* Meetings: its word beside the icon where the header has room */
  .mt .mw { display: none; font-size: 13px; font-weight: 500; }
  /* the tray flyout: room for the name beside one more button (:global, so the Home button from HomeQuick counts too) */
  @container (max-width: 419px) { .tools { gap: 2px; } .tools > :global(.ib) { width: 32px; } }
  @container (min-width: 520px) { .ib.mt { display: inline-flex; align-items: center; width: auto; gap: 6px; padding: 0 12px 0 10px; } .mt .mw { display: inline; } }
  .logo { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 11px; background: var(--surface); color: var(--text); margin-right: 8px; flex: none; }
  .logo :global(.pill) { fill: var(--live); } /* Orbit's logo in its colours: the ring in text colour, the pill green */
  /* beside the name the buttons sit at the right: the name's box takes (almost) all the spare room. Wrapped under it
     they are alone on their line and take it all, starting at the left. */
  .ttl { flex: 1000 1 150px; min-width: 0; }
  .tools { flex: 1 1 auto; display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-start; gap: 4px; min-width: 0; }
  h1 { font-size: 17px; font-weight: 600; letter-spacing: -.01em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .sub { display: flex; align-items: center; gap: 6px; color: var(--muted); font-size: var(--fs-meta); height: 17px; white-space: nowrap; overflow: hidden; }
  .dot { width: 6px; height: 6px; border-radius: 50%; background: var(--live); box-shadow: 0 0 0 3px color-mix(in srgb, var(--live) 18%, transparent); }
  .dot.poll { background: var(--warn); box-shadow: none; }
  .ib.on { color: var(--warn); } /* paused or off: the button that turns Orbit back on */
  .sk { width: 80px; height: 10px; border-radius: 4px; background: var(--surface); }
  .cnt {
    position: absolute; top: 4px; right: 3px; min-width: 16px; height: 16px; padding: 0 4px; border-radius: 999px; background: var(--live);
    color: var(--accent-text); font-size: 10px; font-weight: 600; line-height: 16px; text-align: center; animation: pop var(--dur-bouncy) var(--ease-bouncy);
  }
  @keyframes pop { from { transform: scale(0); } }
  .cnt.wait { background: var(--warn); }
  .ask { color: var(--text); }
  .pz { color: var(--text); background: var(--surface); }
  .pz :global(.icon) { color: var(--muted); }
  .grow { flex: 1; min-width: 0; }
  .link { color: var(--live); font-weight: 500; }
  .link:hover { text-decoration: underline; }
  .chip { display: inline-flex; align-items: center; gap: 6px; padding: 3px 10px; margin: 0 0 8px; border-radius: 999px; font-size: 12px; color: var(--muted); background: var(--surface); }
  .chip:hover { color: var(--text); }
  .chip.saver :global(svg) { color: var(--ok); }
  .banner { display: flex; align-items: center; gap: 8px; padding: 8px 12px; margin-bottom: 8px; border-radius: 12px; font-size: 13px; color: var(--warn); background: color-mix(in srgb, var(--warn) 10%, var(--surface)); }
</style>
