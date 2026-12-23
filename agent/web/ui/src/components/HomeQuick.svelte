<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The header's Home button (feature "home", PROTOCOL 54): shown once there is a device not hidden from the phones;
  // it opens a small popover with the devices by kind, each with its line and its main control (HomeDeviceControl,
  // the same one Settings → Home uses), a colour swatch for a light that is on in colour mode, and a way to Home settings.
  // GET /api/home is read on mount, on the agent's "home" event and while the popover is open every 5 s when the event
  // stream is down. A switch flips at once and goes back if the agent says no.
  import { onMount, tick } from 'svelte';
  import { scale } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import HomeDeviceControl from './HomeDeviceControl.svelte';
  import { colourCommand, controlDevice, protectedRefusal, deviceLine, getHome, kindIcon, lightView, quickGroups, swatchHex, type Command, type HomeDevice } from '../lib/home';
  import { homeLive } from '../lib/home.svelte';
  import { conn } from '../lib/store.svelte';
  import { openSheet, reduced, toast } from '../lib/ui.svelte';

  let devs = $state<HomeDevice[]>([]), open = $state(false);
  let btn = $state<HTMLElement>(), el = $state<HTMLElement>();
  const groups = $derived(quickGroups(devs));
  let seq = 0;
  async function load() {
    const n = ++seq;
    try { const v = await getHome(); if (n === seq) devs = v.devices || []; } catch { /* the button just keeps what it had */ }
  }
  let evT = 0;
  $effect(() => { if (homeLive.tick) { clearTimeout(evT); evT = window.setTimeout(load, 150); } });
  onMount(() => {
    load();
    const id = window.setInterval(() => { if (open && document.visibilityState === 'visible' && conn.mode !== 'stream') load(); }, 5000);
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

  // ---- the popover: placed under the button like Menu, Esc or a click outside closes it ----
  let top = $state(0), left = $state(0), up = $state(false);
  function place() {
    if (!btn) return;
    const r = btn.getBoundingClientRect(), w = el?.offsetWidth || 300, h = el?.offsetHeight || 240;
    up = r.bottom + h + 8 > innerHeight && r.top - h - 8 > 0;
    top = up ? r.top - h - 6 : r.bottom + 6;
    left = Math.max(8, Math.min(innerWidth - w - 8, r.right - w));
  }
  function close(refocus = true) { open = false; if (refocus) btn?.focus(); }
  async function toggle() {
    open = !open;
    if (!open) return;
    load();
    place();
    await tick();
    place();
    el?.querySelector<HTMLElement>('button:not(:disabled), input')?.focus();
  }
  const focusables = () => [...(el?.querySelectorAll<HTMLElement>('button:not(:disabled), input') || [])];
  function key(e: KeyboardEvent) {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); return; }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      const fs = focusables(), i = fs.indexOf(document.activeElement as HTMLElement);
      e.preventDefault();
      fs[(i + (e.key === 'ArrowDown' ? 1 : fs.length - 1)) % fs.length]?.focus();
    }
  }
  $effect(() => {
    if (!open) return;
    const out = (e: PointerEvent) => { if (!el?.contains(e.target as Node) && !btn?.contains(e.target as Node)) close(false); };
    const re = () => place();
    document.addEventListener('pointerdown', out, true);
    addEventListener('resize', re);
    return () => { document.removeEventListener('pointerdown', out, true); removeEventListener('resize', re); };
  });
  // Tab out of the popover closes it
  const leave = (e: FocusEvent) => { const t = e.relatedTarget as Node | null; if (t && !el?.contains(t) && !btn?.contains(t)) close(false); };
  const settings = () => { close(false); openSheet('settings', 'hm-devices'); };
  // Nothing left to show (the last device removed or hidden): the popover goes too.
  $effect(() => { if (open && !groups.length) open = false; });
</script>

{#if groups.length}
  <button type="button" class="ib press" bind:this={btn} onclick={toggle} aria-label="Home devices" title="Home devices" aria-haspopup="dialog" aria-expanded={open}><Icon name="home" /></button>
{/if}
{#if open && groups.length}
  <div class="pop" class:up role="dialog" aria-label="Home devices" tabindex="-1" bind:this={el} onkeydown={key} onfocusout={leave}
    style:top={`${top}px`} style:left={`${left}px`} transition:scale={{ start: 0.92, duration: reduced() ? 0 : 160, opacity: 0 }}>
    <div class="list">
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
    <hr />
    <button type="button" class="foot" onclick={settings}><Icon name="settings" size={15} /><span>Home settings</span></button>
  </div>
{/if}

<style>
  .pop {
    position: fixed; z-index: 80; width: min(320px, calc(100vw - 16px)); padding: 5px; display: flex; flex-direction: column;
    max-height: min(70vh, 480px); border-radius: 14px; background: var(--raised); border: 1px solid var(--line); box-shadow: 0 18px 40px -12px #000a;
    transform-origin: top right;
  }
  .pop.up { transform-origin: bottom right; }
  .pop:focus { outline: none; }
  .list { overflow: auto; min-height: 0; }
  .cap { padding: 8px 10px 4px; font-size: 11px; font-weight: 600; letter-spacing: .04em; text-transform: uppercase; color: var(--muted); }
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
  hr { border: 0; border-top: 1px solid var(--line); margin: 4px 2px; flex: none; }
  .foot { display: flex; align-items: center; gap: 10px; width: 100%; padding: 8px 10px; border-radius: 9px; font-size: 13px; color: var(--text); flex: none; }
  .foot:hover, .foot:focus-visible { background: var(--raised-hover); outline: none; }
</style>
