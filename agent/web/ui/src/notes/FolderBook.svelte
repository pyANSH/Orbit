<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A folder of notes as one book (docs/NOTES.md 10): its notes are the chapters, its folders the units. Links between
  // chapters turn to them; a link out of the book closes it and opens the note. The place, the bookmarks and the
  // highlights belong to the book.
  import { untrack } from 'svelte';
  import NoteBook from './NoteBook.svelte';
  import { marksOf } from './marks.svelte';
  import { ApiError } from '../lib/api';
  import { chaptersOf, loadChapter, saveChapter, type BookInfo } from '../lib/folderbook';
  import { nextSpeed, speedLabel } from '../lib/fileview';
  import { renderMarkdown, toggleTask } from '../lib/markdown';
  import { baseName, parentOf, vault, type Entry } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';

  let { root, at = '', entries, books, onclose, onopen, ontag }: {
    root: string; at?: string; entries: Entry[]; books: BookInfo[]; onclose: () => void; onopen: (p: string) => void; ontag: (t: string) => void;
  } = $props();

  const info = $derived(books.find((b) => b.path.toLowerCase() === root.toLowerCase()));
  const chapters = $derived(chaptersOf(entries, root, info?.order));
  const marks = marksOf(untrack(() => root), untrack(() => root));
  let book = $state<NoteBook>();

  async function load(path: string): Promise<string> {
    const n = await vault.note(path), links = new Map((n.links || []).map((l) => [l.target, l.path || null]));
    return renderMarkdown(n.content, { resolve: (t) => links.get(t) ?? null, dir: parentOf(path) });
  }
  function leave(p: string) { onclose(); onopen(p); }
  async function click(e: MouseEvent, path: string) {
    const t = e.target as HTMLElement;
    const box = t.closest<HTMLInputElement>('input[data-task]');
    if (box) {
      e.preventDefault();
      try { const n = await vault.note(path); await vault.save(path, toggleTask(n.content, Number(box.dataset.task)), n.hash); }
      catch (er) { toast((er as ApiError).status === 409 ? 'The note changed somewhere else — try again' : (er as Error).message, { error: true }); }
      return;
    }
    const rate = t.closest<HTMLButtonElement>('.snd .rate'), au = rate?.parentElement?.querySelector('audio');
    if (rate) { if (au) { au.playbackRate = nextSpeed(au.playbackRate); rate.textContent = speedLabel(au.playbackRate); } return; }
    const img = t.closest<HTMLImageElement>('.md .pic img');
    if (img?.dataset.path) { e.preventDefault(); leave(img.dataset.path); return; }
    const a = t.closest<HTMLAnchorElement>('a');
    if (a?.classList.contains('tag')) { e.preventDefault(); onclose(); ontag(a.dataset.tag || ''); return; }
    if (!a?.classList.contains('wl')) return;
    e.preventDefault();
    const to = a.dataset.path;
    if (!to) toast('There is no such note yet');
    else if (chapters.some((c) => c.path === to)) book?.open(to);
    else leave(to);
  }
</script>

{#if chapters.length}
  <NoteBook bind:this={book} title={info?.title || baseName(root)} {chapters} {load} at={at || loadChapter(root)} marks={marks.list} onmark={marks.change} onat={(p) => saveChapter(root, p)} {onclose} onclick={click} />
{/if}
