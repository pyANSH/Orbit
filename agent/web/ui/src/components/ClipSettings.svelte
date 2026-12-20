<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Clipboard (docs/PROTOCOL.md 27): the history, to open or clear. The page's one switch turns on sync,
  // images and the history together (lib/features.svelte.ts); codes from phones are under Notifications (CodesRow).
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { clearClips, fetchClips, type Clips } from '../lib/clips';
  import { host } from '../lib/session.svelte';
  import { openSheet, toast } from '../lib/ui.svelte';

  let st = $state<Clips | null>(null);
  onMount(() => { fetchClips('').then((r) => (st = r)).catch(() => {}); });

  async function clear() {
    try { await clearClips(false); toast('History cleared · pinned clips kept'); } catch (e) { toast((e as Error).message, { error: true }); }
  }
</script>

<div class="group">
  <div class="row" id="s-clip-history"><Icon name="clipboard" /><span class="grow">Clipboard history<small>Your last {st?.max || 50} clips from {host.here} and your devices. Passwords from password managers are never kept.</small>{#if st}<small>{st.stored ? 'Saved encrypted for your account on this computer.' : 'Kept in memory only.'}</small>{/if}</span>
    <span class="bs"><button type="button" class="btn sm press" onclick={() => openSheet('clips')}>Open</button>
      <button type="button" class="btn sm ghost press" onclick={clear}>Clear</button></span></div>
</div>

<style>
  .bs { display: flex; gap: 6px; flex: none; }
</style>
