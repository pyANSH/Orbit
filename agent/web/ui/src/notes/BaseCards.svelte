<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A base's cards view (docs/NOTES.md 9): a gallery, one card per row, its picture from the view's image property
  // (found as a note's pictures are: lib/bases.ts cardImage; web pictures are never loaded), its title and the
  // view's other properties under it. A click opens the row's note (the title's button covers the card; a link in it
  // opens its own note).
  import Icon from '../components/Icon.svelte';
  import PropValue from './PropValue.svelte';
  import { fileUrl } from '../lib/notes.svelte';
  import { cardImage, valueOf, type BaseRow, type Column } from '../lib/bases';

  let { rows, shown, imageId = '', cur = '', loaded = true, empty = 'Nothing here yet.', onopen }:
    { rows: BaseRow[]; shown: Column[]; imageId?: string; cur?: string; loaded?: boolean; empty?: string; onopen: (r: BaseRow) => void } = $props();
  let broken = $state<Record<string, boolean>>({});
</script>

<ul class="cards" aria-busy={!loaded}>
  {#if !loaded}{#each [0, 1, 2, 3] as i (i)}<li><span class="nsk sk"></span></li>{/each}{/if}
  {#each rows as r (r.path)}
    {@const img = imageId ? cardImage(valueOf(r, imageId), r.path) : null}
    <li>
      <div class="card" class:cur={cur === r.path}>
        {#if imageId}
          <span class="cpic">{#if img && !broken[img]}<img src={fileUrl(img)} alt="" loading="lazy" onerror={() => (broken[img] = true)} />{:else}<Icon name="image" size={22} stroke={1.5} />{/if}</span>
        {/if}
        <button type="button" class="t" onclick={() => onopen(r)}>{r.title}</button>
        {#each shown as c (c.id)}
          {@const v = valueOf(r, c.id)}
          {#if v !== null && v !== undefined && v !== '' && !(Array.isArray(v) && !v.length)}<span class="pv" title={c.name}><PropValue col={c} value={v} from={r.path} /></span>{/if}
        {/each}
      </div>
    </li>
  {/each}
</ul>
{#if loaded && !rows.length}<p class="hint none">{empty}</p>{/if}

<style>
  .cards { list-style: none; padding: 0; margin: 0; display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 10px; }
  @media (max-width: 480px) { .cards { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; } }
  .card { position: relative; display: flex; flex-direction: column; gap: 6px; width: 100%; height: 100%; padding: 0 0 12px; border-radius: 14px; overflow: hidden; background: var(--surface); border: 1px solid var(--line); text-align: left; color: var(--text); font-size: 12.5px; }
  .card:hover { background: var(--raised); }
  .card.cur { box-shadow: inset 0 0 0 1.5px var(--live); }
  .card > :not(.cpic) { margin: 0 12px; }
  .card > .t { margin-top: 10px; }
  .cpic { display: grid; place-items: center; aspect-ratio: 16 / 10; background: var(--raised); color: var(--faint); overflow: hidden; }
  .cpic img { width: 100%; height: 100%; object-fit: cover; }
  .t { font-weight: 600; font-size: 13.5px; overflow-wrap: anywhere; text-align: left; color: inherit; }
  .t::after { content: ''; position: absolute; inset: 0; border-radius: inherit; }
  .t:focus-visible { outline: none; }
  .t:focus-visible::after { outline: 2px solid var(--live); outline-offset: -2px; border-radius: 13px; }
  .pv :global(.nl) { position: relative; z-index: 1; }
  .pv { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; min-width: 0; color: var(--muted); }
  .sk { height: 180px; border-radius: 14px; }
  .none { padding: 26px 12px; text-align: center; }
</style>
