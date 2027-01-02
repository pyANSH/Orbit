<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import Icon from './Icon.svelte';
  import Menu from './Menu.svelte';
  import { openSheet } from '../lib/ui.svelte';
  import { PAUSE_HOURS, hoursLabel } from '../lib/privacy';
  import { pause, priv, resume, turnOff, turnOn } from '../lib/privacy.svelte';

  // Pause: paused or off, one press turns Orbit back on; else a menu of how long (or off until turned on). Turning it
  // off during a meeting asks first, in Settings (priv.ask).
  let { compact = false }: { compact?: boolean } = $props();
  let pauseBtn = $state<HTMLElement>(), pauseMenu = $state(false);
  const held = $derived(!!(priv.v?.off || priv.v?.paused));
  const pauseItems = $derived([
    ...PAUSE_HOURS.map((h) => ({ label: `Pause for ${hoursLabel(h)}`, icon: 'pause', run: () => pause(h) })),
    { label: 'Turn Orbithread off', icon: 'power', sep: true, run: async () => { if (!(await turnOff()) && priv.ask) openSheet('settings', 'privacy'); } },
  ]);
  const pausePress = () => { if (!priv.v) return; if (priv.v.off) turnOn(); else if (priv.v.paused) resume(); else pauseMenu = !pauseMenu; };
</script>

{#if priv.v}
  {@const label = priv.v.off ? 'Turn Orbithread on' : held ? 'Resume' : 'Pause'}
  <button type="button" class:compact title={label} aria-label={label} bind:this={pauseBtn} onclick={pausePress} disabled={priv.busy}
    aria-haspopup={held ? undefined : 'menu'} aria-expanded={held ? undefined : pauseMenu}>
    <Icon name={held ? 'play' : 'pause'} size={compact ? 18 : 24} />{#if !compact}{label}{/if}
  </button>
{/if}
{#if pauseMenu && pauseBtn && !held}<Menu anchor={pauseBtn} items={pauseItems} onclose={() => (pauseMenu = false)} />{/if}

<style>
  .compact { display: grid; place-items: center; width: 40px; height: 44px; flex: none; border-radius: 14px; color: var(--muted); }
  .compact:hover { color: var(--text); background: var(--surface); }
  @media (width < 650px) { .compact { width: 34px; } }
</style>
