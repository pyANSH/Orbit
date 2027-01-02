<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Reuse the Home controls and optimistic updates on a page under the bar.
  import { onMount } from 'svelte';
  import Sheet from './Sheet.svelte';
  import Icon from './Icon.svelte';
  import HomeDeviceControl from './HomeDeviceControl.svelte';
  import { colourCommand, controlDevice, protectedRefusal, deviceLine, getHome, kindIcon, lightView, quickGroups, swatchHex, type Command, type HomeDevice } from '../lib/home';
  import { homeLive } from '../lib/home.svelte';
  import { conn } from '../lib/store.svelte';
  import { openSheet, toast } from '../lib/ui.svelte';

  let settings = $state<HTMLButtonElement>();
  function key(e: KeyboardEvent) {
    if (e.defaultPrevented || (e.key !== 'ArrowDown' && e.key !== 'ArrowUp')) return;
    const page = settings?.closest('.board-page');
    if (!page?.contains(e.target as Node)) return;
    const controls = [...page.querySelectorAll<HTMLElement>('button:not(:disabled),input:not(:disabled)')];
    const i = controls.indexOf(e.target as HTMLElement);
    const down = e.key === 'ArrowDown';
    e.preventDefault();
    controls[i < 0 ? (down ? 0 : controls.length - 1) : (i + (down ? 1 : -1) + controls.length) % controls.length]?.focus();
  }

  let devs = $state<HomeDevice[]>([]);
  const groups = $derived(quickGroups(devs));
  let loaded = $state(false), failed = $state(false);
  let seq = 0;
  async function load() {
    const n = ++seq;
    try {
      const v = await getHome();
      if (n === seq) { devs = v.devices || []; failed = false; }
    } catch { if (n === seq) failed = true; }
    finally { if (n === seq) loaded = true; }
  }
  let evT = 0;
  $effect(() => { if (homeLive.tick) { clearTimeout(evT); evT = window.setTimeout(load, 150); } });
  onMount(() => {
    load();
    const id = window.setInterval(() => { if (document.visibilityState === 'visible' && conn.mode !== 'stream') load(); }, 5000);
    return () => { clearInterval(id); clearTimeout(evT); };
  });

  async function control(d: HomeDevice, c: Command) {
    seq++; // a read already on its way would undo the flip
    const x = devs.find((y) => y.id === d.id);
    if (x?.state && typeof c.on === 'boolean' && d.kind !== 'scene') x.state.on = c.on;
    if (x?.state && typeof c.locked === 'boolean') x.state.locked = c.locked;
    try {
      const s = await controlDevice(d.id, c);
      seq++; // a read started meanwhile has the state from before the command
      const y = devs.find((z) => z.id === d.id);
      if (y) y.state = s;
    } catch (e) { toast(protectedRefusal(e) ? `${d.name} is protected now: turn it off again to confirm` : (e as Error).message, { error: true }); load(); }
  }

</script>

<svelte:window onkeydown={key} />
<Sheet title="Home">
  {#snippet tools()}
    <button type="button" class="ib" bind:this={settings} aria-label="Home settings" title="Home settings" onclick={() => openSheet('settings', 'hm-devices')}><Icon name="settings" /></button>
  {/snippet}
  <div>
    {#if !loaded}<p class="hint">Loading…</p>
    {:else if failed}<button type="button" class="btn" onclick={load}>Retry loading Home</button>
    {:else if !groups.length}
      <button type="button" class="btn" onclick={() => openSheet('settings', 'hm-devices')}>Set up Home devices</button>
    {/if}
      {#each groups as g (g.kind)}
        <p class="cap">{g.label}</p>
        {#each g.devices as d (d.id)}
          {@const s = d.state}
          <div class="dev" class:off={!!s && !s.online}>
            <Icon name={kindIcon(d.kind)} size={16} />
            <span class="grow"><span class="nm">{d.name}</span><small>{deviceLine(d)}</small></span>
            {#if d.kind === 'light' && !d.readOnly && s?.online && s.on && lightView(d)?.colour}
              <input type="color" class="sw" value={swatchHex(s.color)} aria-label={`${d.name} colour`} title="Colour"
                onchange={(e) => { const c = colourCommand(e.currentTarget.value, d); if (c) control(d, c); }} />
            {/if}
            <HomeDeviceControl {d} oncontrol={control} />
          </div>
        {/each}
      {/each}
    </div>
</Sheet>

<style>
  .cap { padding: 16px 8px 8px; font-weight: 600; }
  .dev { display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 4px 6px 4px 10px; border-radius: 9px; font-size: 13px; color: var(--text); }
  .dev:hover { background: var(--raised-hover); }
  .dev > :global(.icon) { color: var(--muted); flex: none; }
  .dev.off { opacity: .55; }
  .grow { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .nm, small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  small { font-size: 11.5px; color: var(--muted); }
  .dev :global(.switch), .dev :global(.btn) { flex: none; }
  .sw { flex: none; width: 22px; height: 22px; padding: 0; border: 1px solid var(--line); border-radius: 50%; background: none; cursor: pointer; overflow: hidden; }
  .sw::-webkit-color-swatch-wrapper { padding: 0; }
  .sw::-webkit-color-swatch { border: none; border-radius: 50%; }
  .sw::-moz-color-swatch { border: none; border-radius: 50%; }
  .sw:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; }
</style>
