<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One property value, read-only, as the base views show it on cards: select and list values as colored chips,
  // dates as dates, checkboxes as a tick, links shortened, links to notes by their name, anything else as text.
  import Icon from '../components/Icon.svelte';
  import LinkText from './LinkText.svelte';
  import { linksIn } from '../lib/crm';
  import { cellText, chipHue, fmtDate } from '../lib/notes.svelte';
  import type { Column } from '../lib/bases';

  let { col, value, from = '' }: { col: Column; value: unknown; from?: string } = $props(); // from: the note it is a property of
  const list = $derived(Array.isArray(value) ? value.map(cellText).filter(Boolean) : value === null || value === undefined || value === '' ? [] : [cellText(value)]);
</script>

{#if col.type === 'checkbox' || typeof value === 'boolean'}
  <span class="ck" class:on={value === true}><Icon name={value === true ? 'check' : 'close'} size={12} /></span>
{:else if linksIn(value).length}
  <LinkText {value} {from} />
{:else if col.type === 'select' || col.type === 'multi' || Array.isArray(value)}
  {#each list as x, i (i)}{@const h = chipHue(x, col.options)}<span class="nchip" class:n={h < 0} style:--h={h}>{x}</span>{/each}
{:else if col.type === 'date'}
  <span class="tx">{fmtDate(value)}</span>
{:else if col.type === 'url'}
  <span class="tx url">{cellText(value).replace(/^https?:\/\/(www\.)?/i, '')}</span>
{:else}
  <span class="tx">{cellText(value)}</span>
{/if}

<style>
  .tx { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .url { color: var(--live); }
  .ck { display: inline-grid; place-items: center; width: 16px; height: 16px; border-radius: 4px; color: var(--faint); border: 1.5px solid var(--line); }
  .ck.on { background: var(--live); border-color: var(--live); color: var(--bg); }
</style>
