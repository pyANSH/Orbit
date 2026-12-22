// SPDX-License-Identifier: GPL-3.0-or-later
// The bookmarks and highlights of an open book: read again when the vault changes, shown at once when changed here and
// put back if they can't be saved.
import { untrack } from 'svelte';
import type { Mark, NewMark } from '../lib/folderbook';
import { vault, vaultLive } from '../lib/notes.svelte';
import { toast } from '../lib/ui.svelte';

// marksOf: call while a component is made. path: the book's folder or the note; book: the folder that becomes a book
// with its first mark ('' = a note read on its own).
export function marksOf(path: string, book = '') {
  let list = $state.raw<Mark[]>([]), busy = 0;
  async function load() {
    try { const l = await vault.marks(path); if (!busy && JSON.stringify(l) !== JSON.stringify(list)) list = l; } catch { /* what is shown stays */ }
  }
  $effect(() => { void vaultLive.tick; untrack(load); });
  let line = Promise.resolve();
  function change(set: NewMark[], del: string[]) {
    const ids = new Set([...del, ...set.map((m) => m.id)]);
    const made = set.map((m) => ({ ...m, id: m.id || Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) => b.toString(16).padStart(2, '0')).join('') }));
    list = [...list.filter((m) => !ids.has(m.id)), ...made];
    busy++;
    line = line.then(async () => {
      try { await vault.setMarks(book, made, del); }
      catch (e) { toast(`Not saved: ${(e as Error).message}`, { error: true }); }
      if (!--busy) await load();
    });
  }
  return { get list() { return list; }, change };
}
