<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Add existing notes to the CRM: pick a kind, search, tick notes. Each only gets a `type`; nothing moves. A note that
  // has another type is left alone, and the answer says how many were.
  import { onDestroy } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import Icon from '../components/Icon.svelte';
  import CrmDialog from './CrmDialog.svelte';
  import { KINDS, kindInfo, type Kind } from '../lib/crm';
  import { baseName, parentOf, vault, type Hit } from '../lib/notes.svelte';
  import { addType, data } from './crmdata.svelte';

  let { onclose }: { onclose: () => void } = $props();
  let kind = $state<Kind>('person'), q = $state(''), hits = $state<Hit[] | null>(null), busy = $state(false), err = $state(''), said = $state('');
  const ticked = new SvelteMap<string, string>(); // path → title; stays while the search changes
  const list = $derived((hits || []).filter((h) => h.kind === 'note' && !baseName(h.path).startsWith('_') && !data.byPath.has(h.path)));

  let wait = 0;
  async function search() {
    const s = q.trim();
    try { const h = s ? await vault.search(s, 60) : await vault.recent(40); if (s === q.trim()) { hits = h; err = ''; } } catch (e) { err = (e as Error).message; }
  }
  search();
  const typed = () => { clearTimeout(wait); wait = window.setTimeout(search, 150); };
  onDestroy(() => clearTimeout(wait));
  const flip = (h: Hit) => { said = ''; if (!ticked.delete(h.path)) ticked.set(h.path, h.title); };

  async function add(e: Event) {
    e.preventDefault();
    if (busy || !ticked.size) return;
    busy = true; err = ''; said = '';
    let added = 0, other = 0;
    const bad: string[] = [];
    for (const [path, title] of [...ticked]) {
      try { if ((await addType(path, kind)) === null) added++; else other++; ticked.delete(path); } catch (er) { bad.push(`${title}: ${(er as Error).message}`); } // it stays ticked, to try again
    }
    const info = kindInfo(kind);
    said = `${added} added as ${(added === 1 ? info.label : info.many).toLowerCase()}.${other ? ` ${other} left alone: ${other === 1 ? 'it has' : 'they have'} another type.` : ''}`;
    err = bad.join('\n');
    busy = false;
  }
</script>

<CrmDialog title="Add existing notes" {onclose}>
  <form onsubmit={add}>
    <p class="hint">The notes stay where they are and only get a type.</p>
    <label class="k"><span>Add as</span><select class="input" bind:value={kind}>{#each KINDS as k (k.id)}<option value={k.id}>{k.label}</option>{/each}</select></label>
    <input class="input" type="text" role="searchbox" data-first bind:value={q} oninput={typed} onkeydown={(e) => { if (e.key === 'Enter') e.preventDefault(); }} placeholder="Search notes" aria-label="Search notes" autocomplete="off" />
    <ul aria-label="Notes">
      {#each list as h (h.path)}
        <li><label><input type="checkbox" checked={ticked.has(h.path)} onchange={() => flip(h)} /><span class="n">{h.title}</span><small>{parentOf(h.path) || 'Vault'}</small></label></li>
      {:else}<li class="none hint">{hits === null ? 'Loading…' : 'No notes found that aren’t in the CRM.'}</li>{/each}
    </ul>
    {#if said}<p class="said" role="status"><Icon name="check" size={14} />{said}</p>{/if}
    {#if err}<p class="err" role="alert">{err}</p>{/if}
    <div class="acts"><button type="button" class="btn sm ghost press" onclick={onclose}>{said ? 'Done' : 'Cancel'}</button>
      <button type="submit" class="btn sm primary press" disabled={busy || !ticked.size}>{ticked.size ? `Add ${ticked.size}` : 'Add'}</button></div>
  </form>
</CrmDialog>

<style>
  form { display: grid; gap: 10px; }
  .k { display: grid; grid-template-columns: 72px minmax(0, 1fr); align-items: center; font-size: 13px; color: var(--muted); }
  ul { list-style: none; margin: 0; padding: 4px; max-height: 40vh; overflow-y: auto; border: 1px solid var(--line); border-radius: 12px; scrollbar-width: thin; }
  li label { display: flex; align-items: center; gap: 9px; min-height: 34px; padding: 2px 8px; border-radius: 8px; font-size: 13.5px; color: var(--text); cursor: pointer; }
  li label:hover { background: var(--raised); }
  input[type='checkbox'] { flex: none; width: 15px; height: 15px; accent-color: var(--live); }
  .n { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  small { flex: none; max-width: 40%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--faint); font-size: 12px; }
  .none { padding: 12px; text-align: center; }
  .said { display: flex; align-items: center; gap: 7px; font-size: 13px; }
  .said :global(svg) { color: var(--live); flex: none; }
  .err { white-space: pre-line; font-size: 12.5px; }
  .acts { display: flex; justify-content: flex-end; gap: 8px; }
  @media (pointer: coarse) { .acts { position: sticky; bottom: -18px; margin-bottom: -18px; padding: 8px 0 18px; background: var(--surface); } li label { min-height: 44px; font-size: 14.5px; } input[type='checkbox'] { width: 20px; height: 20px; } }
</style>
