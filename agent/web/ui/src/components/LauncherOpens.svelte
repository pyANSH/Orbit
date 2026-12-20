<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → This PC → Quick search: "The shortcut opens" the search box (the default) or voice (PROTOCOL 49.20,
  // lib/voicekey.ts). Hidden where the shortcut can't open voice (no speech here, or no quick launcher).
  import { onDestroy, onMount } from 'svelte';
  import { getVoiceKey, LAUNCHER_OPENS, launcherHint, putVoiceKey, type LauncherOpens, type VoiceKey } from '../lib/voicekey';
  import { toast } from '../lib/ui.svelte';

  let k = $state<VoiceKey | null>(null), busy = $state(false);
  let timer: ReturnType<typeof setInterval> | undefined;
  const load = () => getVoiceKey().then((x) => (k = x)).catch(() => {});
  onMount(() => {
    load();
    timer = setInterval(() => { if (!document.hidden && k?.installing) load(); }, 1500);
  });
  onDestroy(() => clearInterval(timer));
  const hint = $derived(k ? launcherHint(k) : { text: '', tone: '' as const });

  async function pick(id: LauncherOpens) {
    busy = true;
    try { k = await putVoiceKey({ launcher: id }); toast(id === 'voice' ? 'The shortcut listens' : 'The shortcut opens the search box'); }
    catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
</script>

{#if k?.supported}
  <div class="row" id="s-quick-opens"><span class="grow">The shortcut opens<small class:err={hint.tone === 'err'}>{hint.text}</small></span>
    <select class="input" aria-label="The shortcut opens" value={k.launcher} disabled={busy}
      onchange={(e) => pick((e.currentTarget as HTMLSelectElement).value as LauncherOpens)}>
      {#each LAUNCHER_OPENS as o (o.id)}<option value={o.id}>{o.label}</option>{/each}
    </select></div>
{/if}

<style>
  .row > select.input { flex: 0 0 230px; width: auto; min-width: 0; }
  @media (max-width: 480px) { .row > select.input { flex-basis: 182px; padding-left: 10px; } }
</style>
