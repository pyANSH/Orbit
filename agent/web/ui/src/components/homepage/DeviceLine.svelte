<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Home's devices on one line (Focus): what there is in a sentence, then every device as a small pill; the
  // accessories follow their host, smaller.
  import Bubble from './Bubble.svelte';
  import AddDevices from './AddDevices.svelte';
  import { orbiting, type DeviceGroups } from '../../lib/homedevices';

  let { g }: { g: DeviceGroups } = $props();
  const hosts = $derived([...(g.self ? [g.self] : []), ...orbiting(g)]);
</script>

{#if g.count === 0}<AddDevices />{/if}
<ul class="ln" aria-labelledby="dev-h">
  {#each hosts as h (h.d.id)}
    <li><Bubble d={h.d} size={34} label="beside" /></li>
    {#each h.kids as k (k.id)}<li class="kid"><Bubble d={k} size={32} label="beside" /></li>{/each}
  {/each}
</ul>

<style>
  .ln { list-style: none; padding: 0; display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
  .ln:not(:first-child) { margin-top: 12px; }
  li { display: inline-grid; min-width: 0; }
  .kid { opacity: .9; }
</style>
