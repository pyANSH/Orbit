<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One note as a book, with its bookmarks and highlights (docs/NOTES.md 10).
  import { untrack } from 'svelte';
  import NoteBook from './NoteBook.svelte';
  import { marksOf } from './marks.svelte';

  let { title, html, path, onclose, onclick }: { title: string; html: string; path: string; onclose: () => void; onclick: (e: MouseEvent) => void } = $props();
  const marks = marksOf(untrack(() => path));
  const chapters = $derived([{ path, title, ver: html, units: [], size: html.length }]);
</script>

<NoteBook {title} {chapters} load={() => html} marks={marks.list} onmark={marks.change} {onclose} {onclick} />
