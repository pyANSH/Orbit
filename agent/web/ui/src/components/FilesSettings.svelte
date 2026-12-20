<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Files and photos: its switch does all of it (files and links, screenshots from phones and from this computer), so
  // the one setting is where files are saved: GET|PUT /api/files/folder { folder, defaultFolder } ('' = the default).
  // An older agent has only the screenshots' folder (GET|PUT /api/phone/screenshots), used the same way.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { absPath, folderPrefsOf, isDefaultFolder, type FolderPrefs } from '../lib/medialink';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';

  let path = '/api/files/folder';
  let st = $state<FolderPrefs | null>(null), folder = $state(''), editing = $state(false), busy = $state(false);
  onMount(async () => {
    try { st = folderPrefsOf(await api(path)); } catch { /* an older agent */ }
    if (!st) { path = '/api/phone/screenshots'; api(path).then((r) => (st = folderPrefsOf(r))).catch(() => {}); }
  });
  async function put(v: string, msg: string) {
    busy = true;
    try { st = folderPrefsOf(await api(path, { method: 'PUT', body: { folder: v } })); toast(msg); editing = false; }
    catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  function save(e: SubmitEvent) {
    e.preventDefault();
    const v = folder.trim();
    if (v && !absPath(v)) { toast(`Enter a full folder path, like ${st?.defaultFolder || 'C:\\Users\\you\\Downloads\\Orbit'}`, { error: true }); return; }
    put(v, v ? 'Folder saved' : 'Back to the default folder');
  }
  const shown = $derived(st ? st.folder || st.defaultFolder : '');
  const focus = (el: HTMLInputElement) => { el.focus(); el.select(); };
</script>

<div class="group">
  {#if editing && st}
    <form class="row ed" onsubmit={save}>
      <Icon name="folder" />
      <input class="input mono grow" use:focus bind:value={folder} placeholder={st.defaultFolder} aria-label="Folder to save files to" autocomplete="off" spellcheck="false" />
      <button class="btn sm primary press" disabled={busy}>Save</button>
      <button type="button" class="btn sm ghost press" onclick={() => (editing = false)}>Cancel</button>
    </form>
  {:else if st}
    <div class="row" id="s-files-folder"><Icon name="folder" /><span class="grow">Save files to<small class="mono path" title={shown}>{shown}{isDefaultFolder(st) ? ' (default)' : ''}</small></span>
      {#if !isDefaultFolder(st)}<button type="button" class="btn sm ghost press" disabled={busy} onclick={() => put('', 'Back to the default folder')}>Use default</button>{/if}
      <button type="button" class="btn sm press" onclick={() => { folder = shown; editing = true; }}>Change</button></div>
  {/if}
  <div class="row"><Icon name="clipboard" /><span class="grow">Screenshots<small>A screenshot on any device is ready to paste on {host.here} and all the others. It takes no space until you paste it.</small></span></div>
</div>

<style>
  .path { overflow-wrap: anywhere; }
  .ed { flex-wrap: wrap; }
  .ed .input { flex: 1 1 220px; min-width: 0; }
</style>
