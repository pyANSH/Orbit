<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Cider, an Apple Music player, on this Mac (PROTOCOL 22.5): Cider itself asks whether Orbithread may control it.
  // Not shown without Cider.
  import { api, post } from '../lib/api';
  import type { Cider } from '../lib/types';
  import { toast } from '../lib/ui.svelte';
  import Icon from './Icon.svelte';

  let c = $state<Cider | null>(null), busy = $state(false);
  const load = () => api<Cider>('/api/cider').then((r) => { if (!busy) c = r; }).catch(() => {});
  $effect(() => {
    load();
    const t = setInterval(load, 3000); // Cider opens, quits or stops allowing it while the page is open
    return () => clearInterval(t);
  });

  async function run(ask: () => Promise<Cider>, done: string) {
    busy = true;
    try { c = await ask(); toast(done); } catch (e) { toast((e as Error).message, { error: true }); }
    busy = false;
  }
  const connect = () => run(() => post<Cider>('/api/cider/connect', {}, { timeout: 140_000 }), 'Cider connected'); // Cider waits 2 minutes for the answer
  const disconnect = () => run(() => api<Cider>('/api/cider', { method: 'DELETE' }), 'Cider disconnected');
  const line = $derived(!c ? '' : busy ? 'Answer the question in Cider.' : c.connected ? 'Connected' : c.token && !c.running ? 'Not running'
    : 'Shows from the next song on. Connect to control it and see the current song.');
</script>

{#if c?.here}
  <div class="row" id="s-i-cider"><Icon name="music" /><span class="grow">Cider<small>{line}</small></span>
    {#if c.running && !c.connected}<button type="button" class="btn sm press" disabled={busy} onclick={connect}>{busy ? 'Waiting…' : 'Connect'}</button>
    {:else if c.token}<button type="button" class="btn sm press" disabled={busy} onclick={disconnect}>Disconnect</button>{/if}</div>
{/if}
