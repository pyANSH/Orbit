<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A property that holds [[links]] (one, or a list): each shows by its name, and a click opens its note (links.ts says
  // how). Other list items are plain text. from: the note the property is of.
  import { linkOf } from '../lib/crm';
  import { cellText } from '../lib/notes.svelte';
  import { noteLinks } from './links';

  let { value, from }: { value: unknown; from: string } = $props();
  const links = noteLinks();
  const list = $derived((Array.isArray(value) ? value : [value]).map((v) => ({ link: linkOf(v), text: cellText(v) })).filter((x) => x.link || x.text));
</script>

{#each list as { link, text }, i (i)}
  {@const name = link ? links?.name?.(link.target, from) ?? link.label : text}
  {#if link && links}<button type="button" class="nl" onclick={(e) => { e.stopPropagation(); links.open(link.target, from); }} title={`Open ${link.target}`}>{name}</button>
  {:else}<span class="nt">{name}</span>{/if}
{/each}

<style>
  .nl, .nt { min-width: 0; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font: inherit; }
  .nl { color: var(--live); border-radius: 5px; text-align: left; }
  .nl:hover { text-decoration: underline; text-underline-offset: 3px; }
  .nl:focus-visible { outline-offset: -1px; }
  .nl + .nl, .nl + .nt, .nt + .nl, .nt + .nt { margin-left: 6px; }
</style>
