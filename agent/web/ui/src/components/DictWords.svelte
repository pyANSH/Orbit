<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Voice → Dictation → Your words (PROTOCOL 49.18, lib/dictwords.ts): the corrections and words Dictation
  // applies, newest first, with how each was learned; search, add, change, delete one or all. Only on the PC itself.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { addWord, deleteWord, deleteWords, editWord, getWords, wordHow, wordLabel, wordsFind, type Word, type WordPatch, type Words } from '../lib/dictwords';
  import { toast } from '../lib/ui.svelte';

  let w = $state<Words | null>(null), busy = $state(false), q = $state(''), open = $state(false);
  let editing = $state(''), heard = $state(''), meant = $state(''); // editing: the entry's id, "+" for a new one
  onMount(() => { getWords().then((x) => (w = x)).catch(() => {}); });
  const shown = $derived(w ? wordsFind(w.words, q) : []);

  async function run(f: () => Promise<Words | null>, msg: string) {
    busy = true;
    try { w = await f(); editing = ''; toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  const begin = (e: Word | null) => { editing = e ? e.id : '+'; heard = e?.heard ?? ''; meant = e?.meant ?? ''; };
  function save() {
    const p: WordPatch = { heard: heard.trim(), meant: meant.trim() };
    if (!p.meant) return;
    run(() => (editing === '+' ? addWord(p) : editWord(editing, p)), `${editing === '+' ? 'Added' : 'Changed'}: ${wordLabel(p)}`);
  }
  function removeAll() {
    if (w && confirm(`Delete all ${w.words.length} of your words? Dictation forgets every correction and spelling it learned.`)) run(deleteWords, 'Your words were deleted');
  }
</script>

{#if w}
  <div class="row" id="s-voice-dictate-words"><Icon name="book" /><span class="grow">Your words
    <small>{w.words.length ? `${w.words.length} kept. ` : ''}What you correct in the dictation panel, or by saying it (“ignite, I mean Ignyte”), is kept here by itself.</small></span>
    <button type="button" class="btn sm ghost press" aria-expanded={open} onclick={() => (open = !open)}>{open ? 'Hide' : 'Show'}</button></div>
  {#if open}
    <div class="row words">
      <div class="grow">
        <div class="bar">
          <input class="input" type="search" placeholder="Search your words" aria-label="Search your words" autocomplete="off" spellcheck="false" bind:value={q} />
          <button type="button" class="btn sm press" disabled={busy || editing === '+'} onclick={() => begin(null)}>Add</button>
        </div>
        {#if editing === '+'}
          {@render form()}
        {/if}
        {#each shown as e (e.id)}
          {#if editing === e.id}
            {@render form()}
          {:else}
            <div class="word"><span class="grow"><b>{wordLabel(e)}</b><small>{wordHow(e)}</small></span>
              <button type="button" class="btn sm ghost press" disabled={busy} aria-label="Change {wordLabel(e)}" onclick={() => begin(e)}>Change</button>
              <button type="button" class="btn sm ghost press" disabled={busy} aria-label="Delete {wordLabel(e)}"
                onclick={() => run(() => deleteWord(e.id), `Deleted: ${wordLabel(e)}`)}>Delete</button></div>
          {/if}
        {:else}
          <small class="none">{q.trim() ? 'None match.' : 'None yet.'}</small>
        {/each}
        <small>Kept up to {w.max}; past that the least used go first. They stay on this PC. Orbithread can’t see what you change in other apps after a dictation.</small>
        {#if w.words.length}
          <button type="button" class="btn sm ghost press danger" disabled={busy} onclick={removeAll}>Delete all</button>
        {/if}
      </div>
    </div>
  {/if}
{/if}

{#snippet form()}
  <form class="form" onsubmit={(e) => { e.preventDefault(); save(); }}>
    <label><small>Heard (empty for how a word is spelled)</small>
      <input class="input" aria-label="Heard" placeholder="ignite" maxlength="80" spellcheck="false" bind:value={heard} /></label>
    <label><small>Meant</small>
      <input class="input" aria-label="Meant" placeholder="Ignyte" maxlength="80" spellcheck="false" bind:value={meant} /></label>
    <span class="acts">
      <button type="submit" class="btn sm press" disabled={busy || !meant.trim()}>Save</button>
      <button type="button" class="btn sm ghost press" disabled={busy} onclick={() => (editing = '')}>Cancel</button>
    </span>
  </form>
{/snippet}

<style>
  .words .grow { display: flex; flex-direction: column; gap: 8px; min-width: 0; }
  .bar { display: flex; gap: 8px; }
  .bar .input { flex: 1; min-width: 0; }
  .word { display: flex; align-items: center; gap: 6px; }
  .word .grow { display: flex; flex-direction: column; min-width: 0; overflow-wrap: anywhere; }
  .form { display: flex; flex-wrap: wrap; gap: 8px; align-items: flex-end; }
  .form label { display: flex; flex-direction: column; flex: 1 1 140px; min-width: 0; }
  .acts { display: flex; gap: 6px; }
  .none { opacity: 0.8; }
  .danger { color: var(--bad, var(--err)); align-self: flex-start; }
</style>
