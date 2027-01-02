<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Log a contact: the day and a line of text, added to the note's contact log. When it can't be saved the text stays.
  import { onMount, untrack } from 'svelte';
  import { ApiError } from '../lib/api';
  import type { CrmRecord } from '../lib/crm';
  import type { Note } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';
  import { data } from './crmdata.svelte';

  let { record, today, onclose }: { record: CrmRecord; today: string; onclose: (n?: Note) => void } = $props();
  let on = $state(untrack(() => today)), words = $state(''), busy = $state(false), err = $state(''), input = $state<HTMLInputElement>();
  onMount(() => input?.focus());

  async function save(e: Event) {
    e.preventDefault();
    if (busy) return;
    if (!on || on > today) { err = 'Pick today or an earlier day'; return; }
    busy = true; err = '';
    try { const n = await data.log(record.path, on, words); toast(`Logged with “${record.title}”`); onclose(n); }
    catch (er) { err = (er as ApiError).status === 409 ? 'The note keeps changing somewhere else. Your text is still here, try again in a moment.' : (er as Error).message; }
    finally { busy = false; }
  }
</script>

<form class="log" onsubmit={save} aria-label={`Log a contact with ${record.title}`}>
  <input class="input d" type="date" bind:value={on} max={today} aria-label="Day" />
  <input class="input w" bind:this={input} bind:value={words} placeholder="What was it about?" aria-label="What was it about?" autocomplete="off"
    onkeydown={(e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onclose(); } }} />
  <button type="submit" class="btn sm primary press" disabled={busy}>Log</button>
  <button type="button" class="btn sm ghost press" onclick={() => onclose()}>Cancel</button>
  {#if err}<p class="err" role="alert">{err}</p>{/if}
</form>

<style>
  .log { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; width: 100%; }
  .input { min-height: 32px; height: 32px; padding: 0 9px; font-size: 13px; border-radius: 9px; }
  .d { width: 142px; flex: none; }
  .w { flex: 1 1 160px; width: auto; min-width: 0; }
  .err { flex-basis: 100%; font-size: 12.5px; }
  @media (pointer: coarse) { .log { padding-bottom: 6px; } .d { width: 168px; } .w { flex-basis: 220px; } }
  @media (pointer: coarse) and (max-width: 480px) { .w { flex-basis: 100%; } .btn { flex: 1; } }
</style>
