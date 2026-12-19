<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A feature's own page (Settings → Features → the feature): a way back to Features, its group's name over the
  // feature's name (lib/featuregroups.ts), its switch
  // with its line, then every setting that belongs to it (children: the rows Settings.svelte renders for it, the same
  // rows its sections render, picked by the index's feat, lib/settings.ts pageParts). While the feature is off the page
  // shows only its switch and one line; its settings are kept. Turning on a feature that needs setting up first opens
  // its setup row here (lib/features.svelte.ts flipFeature).
  // One switch per page: when the feature's switch is a setting with its own row (lib/features.ts FEATURE_UI.master),
  // the top row is that setting: it carries the row's anchor (s-<anchor>: search and old links land here),
  // and once the row's component is showing (sw, lib/features.svelte.ts master) its state, behaviour and lines.
  // several: a feature of several parts here (lib/featuregroups.ts). Its top switch is the whole feature's (on: its
  // main parts, off: all of them) and each part has its own switch above its rows below, so the rows render while
  // it's off too (a part that is off shows only its switch, lib/pagerows.ts). One whose parts all set up first
  // (setup) has no top switch while it's off: it's set up part by part below.
  // One on/off per feature: Settings → Features is the only switch. With Advanced settings off (About) the page has
  // none of its own: on, its line; off, "Off" and a way to Features. Advanced on: the switch as described above.
  import type { Snippet } from 'svelte';
  import type { MasterSwitch } from '../lib/features.svelte';
  import Icon from './Icon.svelte';
  import { adv } from '../lib/advanced.svelte';

  let { name, line, icon, group = '', on, busy = false, setup = false, several = false, anchor = '', sw, wide, onback, onflip, children }: {
    name: string; line: string; icon: string; group?: string; on: boolean; busy?: boolean; setup?: boolean; several?: boolean; anchor?: string; sw?: MasterSwitch; wide: boolean;
    onback: () => void; onflip: (on: boolean) => void; children: Snippet;
  } = $props();
  const checked = $derived(on && sw ? sw.on : on);
</script>

<div class="fp" class:wide>
  {#if wide}<button type="button" class="ib sm press" onclick={onback} aria-label="Back to Features" title="Back to Features · Esc"><Icon name="chevron_left" size={18} /></button>{/if}
  <div class="ht">{#if group}<small class="eb">{group}</small>{/if}<h2 tabindex="-1" data-page-head>{name}</h2></div>
</div>
<div class="group top">
  {#if !adv.on}
  <div class="row" id={anchor ? `s-${anchor}` : undefined}><Icon name={icon} /><span class="grow">{#if on}{line}{#if sw?.line}{@render sw.line()}{/if}{:else}Off — turn it on in Features{#if several}<small>Or set up only what you want below.</small>{/if}{/if}</span>
    {#if !on}<button type="button" class="btn sm press" onclick={onback}>Features</button>{/if}</div>
  {:else}
  <div class="row" id={anchor ? `s-${anchor}` : undefined}><Icon name={icon} /><span class="grow">{#if on}{line}{#if sw?.line}{@render sw.line()}{/if}{:else if several}{line}<small>{setup ? 'Set up what you want below.' : 'Turn it all on here, or only what you want below.'}</small>{:else}Turn it on to see its settings.{#if setup}<small>Turning it on starts its setup.</small>{/if}{/if}</span>
    {#if on || !several || !setup}<button type="button" class="switch" role="switch" aria-checked={checked} aria-label={name} disabled={busy || (on && !!sw?.disabled)}
      onclick={() => (on && sw ? sw.flip() : onflip(!on))}></button>{/if}</div>
  {/if}
</div>
{#if on || several}{@render children()}{/if}

<style>
  .fp { display: flex; align-items: center; gap: 4px; padding: 2px 0 8px; }
  .fp.wide { padding-top: 6px; }
  .ht { flex: 1; min-width: 0; display: grid; }
  .eb { padding: 0 4px; font-size: var(--fs-meta); font-weight: 500; color: var(--muted); letter-spacing: .02em; }
  h2 { min-width: 0; font-size: 18px; font-weight: 600; padding: 0 4px 4px; outline: none; }
  .wide h2 { font-size: 20px; }
  .fp :global(.ib) { margin-left: -4px; color: var(--muted); }
  .top { margin-bottom: 12px; }
  .top :global(.icon) { color: var(--live); flex: none; }
  .top :global(.flash) { animation: flash 1.6s ease-out; }
  @keyframes flash { from { background-color: color-mix(in srgb, var(--live) 18%, var(--surface)); } }
</style>
