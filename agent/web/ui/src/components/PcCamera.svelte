<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // This PC's camera as another PC's webcam (docs/PROTOCOL.md 29.8), on that PC's view: on / off, which camera (only
  // when this PC has more than one), and what to pick there. The same switch is in its screen viewer; both show one
  // state (lib/webcam.svelte.ts). Hidden where this PC can't send a camera or has none.
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { nameOf } from '../lib/devices';
  import { pref, setPref } from '../lib/prefs';
  import { host } from '../lib/session.svelte';
  import { openSheet, reduced } from '../lib/ui.svelte';
  import { chosenCam, pcCamBusy, pcCamLabel, pcCamShown, pcCamText } from '../lib/webcam';
  import { pcCam, setPcCam, watchPcCam } from '../lib/webcam.svelte';
  import type { Device } from '../lib/types';

  let { d, checked, running = true }: { d: Device; running?: boolean; checked: () => void } = $props();
  const id = $derived(d.id), name = $derived(nameOf(d) || 'the other PC');
  const c = $derived(pcCam(id)), busy = $derived(pcCamBusy(c));
  const on = $derived(c.phase === 'on' || c.phase === 'starting');
  const off = $derived(!d.online && c.phase === 'off');
  let saved = $state(pref<unknown>('pcCam', ''));
  const picked = $derived(chosenCam(saved, c.cameras) || c.cameras?.[0]?.id || '');
  let watched = '';
  $effect(() => {
    if (!running) return;
    const stop = watchPcCam(id, checked, watched === id);
    watched = id;
    return stop;
  });

  function pick(cam: string) {
    saved = cam; setPref('pcCam', cam);
    if (c.phase === 'on') setPcCam(id, name, true); // starts again with this one
  }
</script>

{#if pcCamShown(c)}
  <div class="group">
    <div class="row" class:on={c.phase === 'on'} class:wait={c.phase === 'starting'} class:err={c.phase === 'error'}>
      <span class="ic"><Icon name="webcam" /></span>
      <span class="grow">{pcCamLabel(name, host.here)}
        <small aria-live="polite">
          {#if off}{name} is offline
          {:else if c.phase === 'on'}<span class="ok">{pcCamText(c, name, host.here)}</span>{' '}<button type="button" class="lnk" onclick={() => openSheet('settings', 'share-arrange')}>Sound settings</button>
          {:else if c.phase === 'error'}<span class="bad" role="alert">{c.error}</span>
          {:else}{pcCamText(c, name, host.here)}{/if}
        </small>
      </span>
      {#if busy}<span class="spin" aria-hidden="true"></span>{/if}
      <button type="button" class="switch" role="switch" aria-checked={on} aria-label={pcCamLabel(name, host.here)} disabled={busy || off} onclick={() => setPcCam(id, name, !on)}></button>
    </div>
    {#if (c.cameras?.length ?? 0) > 1 && !off}
      <label class="row sub" transition:slide={{ duration: reduced() ? 0 : 160 }}>
        <span>Camera</span>
        <select class="input grow" value={picked} disabled={busy} onchange={(e) => pick(e.currentTarget.value)}>
          {#each c.cameras ?? [] as k (k.id)}<option value={k.id}>{k.name}</option>{/each}
        </select>
      </label>
    {/if}
  </div>
{/if}

<style>
  .ic { display: grid; place-items: center; color: var(--muted); }
  .row.on .ic { color: var(--live); }
  .row.wait .ic { color: var(--warn); }
  .row.err .ic { color: var(--danger); }
  .ok { color: var(--live); }
  .bad { color: var(--danger); }
  .row .spin { color: var(--muted); }
  .row.sub { min-height: 44px; padding-top: 0; padding-bottom: 10px; padding-left: 44px; border-top: none; }
  .lnk { padding: 0; background: none; color: inherit; font: inherit; text-decoration: underline; }
  .lnk:hover { color: var(--text); }
</style>
