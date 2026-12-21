<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Notes (docs/NOTES.md): where the vault lives, and how each paired PC's copy is doing. Sync runs by itself;
  // the rest (how long checklists stay) is in the Settings file. How AI agents use notes is in Settings → AI agents.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { fmtWhen, vault, vaultLive, type VaultInfo, type VaultSettings } from '../lib/notes.svelte';
  import { openSheet, toast } from '../lib/ui.svelte';

  let st = $state<VaultSettings | null>(null), info = $state<VaultInfo | null>(null), dir = $state(''), err = $state(''), busy = $state(false);
  async function load() {
    try { const [s, i] = await Promise.all([vault.settings(), vault.info()]); st = s; info = i; if (!dir || dir === st.dir) dir = s.dir || s.defaultDir; err = ''; }
    catch (e) { err = (e as Error).message; }
  }
  onMount(load);
  let seen = vaultLive.tick;
  $effect(() => { const t = vaultLive.tick; if (t !== seen) { seen = t; vault.info().then((i) => (info = i)).catch(() => {}); } });

  async function put(patch: { dir?: string }, msg: string) {
    busy = true;
    try { st = await vault.putSettings(patch); dir = st.dir || st.defaultDir; toast(msg); info = await vault.info().catch(() => info); }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { busy = false; }
  }
  const changed = $derived(!!st && dir.trim() !== '' && dir.trim() !== (st.dir || st.defaultDir));
</script>

{#if err}<p class="err" role="alert">{err}</p>{/if}
<div class="group">
  <div class="row"><Icon name="note" /><span class="grow">Notes<small>Markdown notes, files and databases in one folder. It works in Obsidian too.</small>{#if info}<small>{info.notes} notes · {info.files} files</small>{/if}</span>
    <button type="button" class="btn sm press" onclick={() => openSheet('notes')}>Open Notes</button></div>
  <div class="row col" id="s-n-dir"><span class="grow">Vault folder<small>A new folder starts a new vault. The old folder stays as it is. An existing Obsidian vault works too.</small></span>
    <div class="dir">
      <input class="input mono" bind:value={dir} placeholder={st?.defaultDir || ''} aria-label="Vault folder" spellcheck="false" />
      <button type="button" class="btn sm press" disabled={!changed || busy} onclick={() => put({ dir: dir.trim() }, 'Vault folder changed')}>Save</button>
      {#if st?.dir && st.dir !== st.defaultDir}<button type="button" class="btn sm ghost press" disabled={busy} onclick={() => put({ dir: '' }, 'Back to the default folder')}>Use default</button>{/if}
    </div>
    {#if st?.dirWarning}<p class="err" role="alert">{st.dirWarning}</p>{/if}
  </div>
</div>

<div class="group" id="s-n-sync">
  <div class="row"><Icon name="swap" /><span class="grow">On all your PCs<small>{st?.inDrive ? 'The folder is in Google Drive, so Drive keeps it the same everywhere.' : 'Your other paired PCs keep the same notes by themselves. Phones read and write them through Orbithread.'}</small>
    {#if st && !st.sync}<small>Sync is off here. The settings file can turn it back on.</small>{/if}</span></div>
  {#if st?.sync}
    {#each info?.sync.peers || [] as p (p.id)}
      <div class="row sub"><Icon name="pc" /><span class="grow">{p.name}<small class:bad={!!p.lastError}>{p.shared ? 'Same Google Drive folder' : p.lastError ? p.lastError : p.lastSync ? `Synced ${fmtWhen(typeof p.lastSync === 'number' ? p.lastSync : Date.parse(p.lastSync))}` : 'Not synced yet'}</small></span></div>
    {/each}
  {/if}
</div>

<style>
  .row.col { flex-wrap: wrap; }
  .dir { display: flex; gap: 6px; flex: 1 1 100%; flex-wrap: wrap; }
  .dir .input { flex: 1 1 240px; min-height: 34px; padding: 6px 10px; font-size: 12.5px; }
  .bad { color: var(--bad); }
</style>
