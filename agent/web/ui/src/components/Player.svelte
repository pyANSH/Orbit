<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Full player: the mini player grown up. One device at a time; chips switch between devices that play.
  import Icon from './Icon.svelte';
  import MediaCard from './MediaCard.svelte';
  import Sheet from './Sheet.svelte';
  import { kindIcon, nameOf } from '../lib/devices';
  import { players } from '../lib/store.svelte';
  import { ui } from '../lib/ui.svelte';

  const list = $derived(players());
  let pick = $state(ui.sheetArg);
  const d = $derived(list.find((x) => x.id === pick) || list[0]);
  // Nothing plays: the same idle line as the island (platform/islandidle.go): the date, then "Nothing playing".
  const today = new Date().toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short' }).replace(',', '');
</script>

<Sheet title="Now playing">
  <div class="pl">
    {#if list.length > 1}
      <div class="chips" role="tablist" aria-label="Device">
        {#each list as x (x.id)}
          <button type="button" role="tab" class="chip press" aria-selected={x.id === d?.id} onclick={() => (pick = x.id)}>
            <Icon name={kindIcon(x)} size={14} />{nameOf(x)}{#if x.media?.state === 'playing'}<span class="dot"></span>{/if}
          </button>
        {/each}
      </div>
    {/if}
    {#if d}
      <div class="card"><MediaCard {d} big showDevice /></div>
    {:else}
      <div class="idle">
        <b>{today}</b>
        <p class="hint">Nothing playing. Media from your phones and PCs shows here.</p>
      </div>
    {/if}
  </div>
</Sheet>

<style>
  .pl { display: grid; gap: 14px; padding-top: 8px !important; }
  .chips { display: flex; gap: 8px; flex-wrap: wrap; justify-content: center; }
  .chip[aria-selected='true'] { background: var(--raised-hover); border-color: var(--faint); }
  .dot { width: 6px; height: 6px; border-radius: 50%; background: var(--live); }
  .idle { display: grid; gap: 4px; justify-items: center; text-align: center; }
  .card { border-radius: 28px; background: var(--surface); }
</style>
