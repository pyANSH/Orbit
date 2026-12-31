<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // How this computer looks on the user's other devices (PROTOCOL 69): its picture, or a drawing of its form with its
  // wallpaper on the screen. GET|PUT /api/look, PUT|DELETE /api/look/picture; sharing the wallpaper is PUT /api/config
  // {look: {wallpaper}}, which only this dashboard may change.
  import { onMount } from 'svelte';
  import { api } from '../lib/api';
  import { FORMS, pictureError } from '../lib/pclook';
  import { host } from '../lib/session.svelte';
  import { devices, selfId } from '../lib/store.svelte';
  import type { Config, Look } from '../lib/types';
  import { toast } from '../lib/ui.svelte';

  let { cfg, put }: { cfg: Config | null; put: (body: Record<string, unknown>, msg?: string) => Promise<unknown> } = $props();

  let look = $state<Look | null>(null), old = $state(false), busy = $state(false), picker = $state<HTMLInputElement>();
  // wallpaper: the switch as just sent, until the answer (the stored setting is its opposite, noWallpaper)
  const chosen = $derived((cfg?.look || {}) as { form?: string; noWallpaper?: boolean; wallpaper?: boolean; covers?: boolean });
  const shared = $derived(chosen.wallpaper ?? !chosen.noWallpaper);
  let form = $state<string | null>(null); // as chosen here since the page opened
  const paired = $derived(((cfg?.devices as unknown[]) || []).length > 0);
  const picked = $derived(form ?? chosen.form ?? '');
  const name = $derived(look?.model || (picked ? '' : FORMS[look?.form || ''] || '')); // a chosen form is in the row below
  onMount(() => { api<Look>('/api/look').then((l) => (look = l)).catch(() => (old = true)); }); // an older agent
  $effect(() => { const l = devices().find((d) => d.id === selfId())?.look; if (l) look = l; }); // a new wallpaper, or an agent's change

  async function change(path: string, method: string, body: unknown, msg: string) {
    busy = true;
    try { look = await api<Look>(path, { method, body, timeout: 60000 }); toast(msg); return true; }
    catch (e) { toast((e as Error).message, { error: true }); return false; }
    finally { busy = false; }
  }
  function pick() {
    const f = picker?.files?.[0];
    if (picker) picker.value = '';
    if (!f) return;
    const no = pictureError(f);
    if (no) toast(no, { error: true });
    else change('/api/look/picture', 'PUT', f, 'Picture saved');
  }
  async function setForm(v: string) {
    if (await change('/api/look', 'PUT', { form: v }, 'Form saved')) form = v;
  }
</script>

{#snippet screen(x: number, y: number, w: number, h: number)}
  <rect class="body" {x} {y} width={w} height={h} rx="3" />
  <rect class="glass" x={x + 2} y={y + 2} width={w - 4} height={h - 4} rx="1.5" />
  {#if look?.wallpaper}<image href={`/api/look/wallpaper?v=${look.wallpaper}`} x={x + 2} y={y + 2} width={w - 4} height={h - 4} preserveAspectRatio="xMidYMid slice" />{/if}
{/snippet}

{#if !old}
  <h3 class="label" id="s-pc-look">How {host.here} looks</h3>
  <div class="group">
    <div class="row">
      {#if look?.picture}<img class="pic" src={`/api/look/picture?v=${look.picture}`} alt="" />
      {:else if look}
        <svg class="pic {look.finish || 'graphite'}" viewBox="0 0 96 64" aria-hidden="true" focusable="false">
          {#if look.form === 'server'}
            {#each [0, 1, 2, 3] as i (i)}<rect class="body" x="24" y={8 + i * 12} width="48" height="10" rx="2" /><circle class="glass" cx="66" cy={13 + i * 12} r="1.5" />{/each}
          {:else if look.form === 'laptop' || look.form === 'gamingLaptop'}
            {@render screen(17, 9, 62, 41)}<rect class="body" x="8" y="51" width="80" height="4" rx="2" />
          {:else}
            {@const alone = look.form === 'allInOne'}
            {@const x = alone ? 14 : 4}
            {@const w = alone ? 68 : 64}
            <rect class="body" x={x + w / 2 - 5} y="47" width="10" height="9" /><rect class="body" x={x + w / 2 - 13} y="55" width="26" height="3" rx="1.5" />
            {@render screen(x, 6, w, 42)}
            {#if look.form === 'tower'}<rect class="body" x="73" y="8" width="19" height="50" rx="2.5" /><circle class="glass" cx="82.5" cy="14" r="1.5" />
            {:else if look.form === 'mini'}<rect class="body" x="72" y="49" width="21" height="9" rx="2.5" /><circle class="glass" cx="89" cy="53.5" r="1" />{/if}
          {/if}
        </svg>
      {/if}
      <span class="grow">{name}</span>
      {#if look?.picture}<button type="button" class="btn sm ghost press" disabled={busy} onclick={() => change('/api/look/picture', 'DELETE', undefined, 'Picture removed')}>Remove picture</button>{/if}
      <button type="button" class="btn sm press" disabled={busy || !look} onclick={() => picker?.click()}>Choose picture</button>
      <input type="file" accept="image/png,image/jpeg" hidden bind:this={picker} onchange={pick} />
    </div>
    <div class="row" id="s-pc-form"><label class="grow" for="pc-form">Form</label>
      <select id="pc-form" class="input" value={picked} disabled={busy || !look} onchange={(e) => setForm(e.currentTarget.value)}>
        <option value="">Automatic</option>
        {#each Object.entries(FORMS) as [k, l] (k)}<option value={k}>{l}</option>{/each}
      </select>
    </div>
    <div class="row" id="s-pc-wallpaper"><span class="grow">Show {host.here}’s wallpaper on your other devices
        {#if shared && paired && look && !look.wallpaper}<small>Orbithread has no wallpaper it can show yet.</small>{/if}</span>
      <button type="button" class="switch" role="switch" aria-checked={shared} aria-label="Show the wallpaper on your other devices" onclick={() => put({ look: { wallpaper: !shared } })}></button></div>
    <div class="row" id="s-pc-covers"><span class="grow">Send full-size album covers to your other devices</span>
      <button type="button" class="switch" role="switch" aria-checked={!!chosen.covers} aria-label="Send full-size album covers to your other devices" onclick={() => put({ look: { covers: !chosen.covers } })}></button></div>
  </div>
{/if}

<style>
  .pic { width: 96px; height: 64px; object-fit: contain; flex: none; }
  .body { fill: #55585e; }
  .silver .body { fill: #b9bdc4; }
  .black .body { fill: #26272a; stroke: var(--line); stroke-width: .5; }
  .glass { fill: #15161a; }
  select { width: auto; }
</style>
