<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // "Other devices without Orbit": the plain Tailscale peers, a collapsed list under Home's devices whatever their style.
  import { fade } from 'svelte/transition';
  import Icon from '../Icon.svelte';
  import { kindIcon, metaLine, nameOf } from '../../lib/devices';
  import { openDevice, reduced } from '../../lib/ui.svelte';
  import type { Device } from '../../lib/types';

  let { list }: { list: Device[] } = $props();
  let show = $state(false);
</script>

{#if list.length}
  <button type="button" class="more press" aria-expanded={show} onclick={() => (show = !show)}>
    Other devices without Orbithread ({list.length})<Icon name={show ? 'chevron_up' : 'chevron_down'} size={14} />
  </button>
  {#if show}
    <ul class="other" transition:fade={{ duration: reduced() ? 0 : 160 }}>
      {#each list as d (d.id)}
        <li><button type="button" class="orow press" onclick={() => openDevice(d.id)}>
          <Icon name={kindIcon(d)} size={16} /><span>{nameOf(d)}</span><small>{metaLine(d)}</small>
        </button></li>
      {/each}
    </ul>
  {/if}
{/if}

<style>
  .more { display: flex; align-items: center; gap: 6px; margin: 14px auto 0; color: var(--muted); font-size: 13px; padding: 6px 10px; border-radius: 10px; }
  .more:hover { background: var(--surface); color: var(--text); }
  .other { list-style: none; padding: 0; margin-top: 6px; display: grid; gap: 2px; }
  .orow { display: flex; align-items: center; gap: 10px; width: 100%; padding: 8px 10px; border-radius: 10px; color: var(--muted); }
  .orow:hover { background: var(--surface); color: var(--text); }
  .orow span { color: var(--text); font-weight: 500; overflow-wrap: anywhere; }
  .orow small { margin-left: auto; font-size: var(--fs-meta); }
</style>
