<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Glass shell (Windows only, docs/SHELL.md, PROTOCOL 70): Orbithread's own dock, tabs, rail or hub in place of
  // the taskbar. GET|PUT /api/app/glass; a change applies at once.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { GLASS_RESTS, GLASS_STYLES, glassLine, glassOf, keysLine, noticesLine, perfText, restLine, savedLine, speedLine, type GlassPatch, type GlassStyle, type GlassView } from '../lib/glassshell';
  import { hotkeyKeys } from '../lib/host';
  import { toast } from '../lib/ui.svelte';

  let v = $state<GlassView | null>(null), failed = $state(''), busy = $state(false);
  let tiles = $state<HTMLElement>();

  async function load() {
    try { v = glassOf(await api('/api/app/glass', { timeout: 8000 })); failed = v ? '' : 'The glass shell’s settings didn’t load.'; }
    catch (e) { if (!v) failed = (e as Error).message; }
  }
  onMount(() => {
    load();
    const again = () => { if (!busy) load(); }; // back from Windows' settings page
    addEventListener('focus', again);
    return () => removeEventListener('focus', again);
  });

  async function put(p: GlassPatch) {
    if (!v || busy) return;
    const before = v;
    busy = true;
    v = { ...v, ...p };
    try {
      const r = glassOf(await api('/api/app/glass', { method: 'PUT', body: p, timeout: 20000 }));
      if (r) v = r;
      if (r?.error) toast(r.error, { error: true }); else toast(savedLine(p));
    } catch (e) { v = before; toast((e as Error).message, { error: true }); }
    finally { busy = false; }
  }
  async function allow() {
    busy = true;
    try { v = glassOf(await api('/api/app/glass/notices', { method: 'POST', timeout: 130000 })) || v; }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { busy = false; }
  }

  const speed = $derived(v && speedLine(v));
  async function copyDetails() {
    try { await navigator.clipboard.writeText(perfText(await api('/api/app/glass/perf', { timeout: 8000 }))); toast('Copied. Paste it into your message to support.'); }
    catch (e) { toast(`Couldn’t copy: ${(e as Error).message}`, { error: true }); }
  }

  const pick = (s: GlassStyle) => { if (s !== v?.style || (s !== 'off' && !v.running)) put({ style: s }); };
  // the arrow keys move between the previews, Enter or Space picks one: moving alone would swap the taskbar each time
  function move(e: KeyboardEvent, i: number) {
    const n = GLASS_STYLES.length;
    const to = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (i + 1) % n : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (i + n - 1) % n
      : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
    if (to < 0) return;
    e.preventDefault();
    tiles?.querySelectorAll<HTMLElement>('[role=radio]')[to]?.focus();
  }
</script>

{#if !v}
  <p class="hint lead" role={failed ? 'alert' : undefined}>{failed || 'Loading…'}</p>
{:else}
  <p class="hint lead">Orbithread’s own glass in place of the taskbar, the notification centre and the quick actions. It comes when you point at it, and your windows keep the whole screen. Windows’ shortcuts keep working, but for the few it takes below.</p>
  {#if !v.supported}<p class="hint lead" role="status">Not on this PC: {v.reason}.</p>{/if}
  <div class="tiles" id="s-glass-style" role="radiogroup" aria-label="Glass shell" bind:this={tiles}>
    {#each GLASS_STYLES as s, i (s.id)}
      <button type="button" role="radio" class="tile press" aria-checked={v.style === s.id} aria-describedby="gs-{s.id}" tabindex={v.style === s.id ? 0 : -1}
        disabled={!v.supported || busy} onclick={() => pick(s.id)} onkeydown={(e) => move(e, i)}>
        <span class="pic {s.id}" aria-hidden="true"><i class="w1"></i><i class="w2"></i><i class="p1"></i><i class="p2"></i><i class="p3"></i></span>
        <span class="nm">{s.name}{#if v.style === s.id}<Icon name="check" size={14} stroke={2.4} />{/if}</span>
        <span class="ab" id="gs-{s.id}">{s.about}</span>
      </button>
    {/each}
  </div>
  {#if v.error}<p class="err" role="alert">{v.error}</p>{/if}
  <div class="group">
    <div class="row rest" id="s-glass-rest"><Icon name="moon" /><span class="grow">When you are not using it<small>{restLine(v.style, v.rest)}</small></span>
      <div class="rests" role="radiogroup" aria-label="When you are not using it">
        {#each GLASS_RESTS as r (r.id)}
          <button type="button" role="radio" class="press" aria-checked={v.rest === r.id} aria-describedby="{r.recommended ? `gm-${r.id} ` : ''}gr-{r.id}" disabled={!v.supported || busy}
            onclick={() => { if (v?.rest !== r.id) put({ rest: r.id }); }}><span class="rn">{r.name}{#if v.rest === r.id}<Icon name="check" size={14} stroke={2.4} />{/if}</span>{#if r.recommended}<span class="rec" id="gm-{r.id}">Recommended</span>{/if}<small id="gr-{r.id}">{r.about}</small></button>
        {/each}
      </div>
    </div>
    <div class="row" id="s-glass-taskbar"><Icon name="hide" /><span class="grow">Hide the Windows taskbar<small>Only while the shell is on. It comes back when you turn the shell off or quit Orbithread.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={v.hideTaskbar} aria-label="Hide the Windows taskbar" disabled={!v.supported || busy} onclick={() => put({ hideTaskbar: !v!.hideTaskbar })}></button></div>
    <div class="row" id="s-glass-light"><Icon name="gauge" /><span class="grow">Lighter glass<small>A dark tint without blur, and no light under the pointer. Turn it on when the shell is slow, or on battery.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={v.light} aria-label="Lighter glass" disabled={!v.supported || busy} onclick={() => put({ light: !v!.light })}></button></div>
    <div class="row" id="s-glass-keys"><Icon name="keyboard" /><span class="grow">Use the Win key and Alt+Tab<small>{keysLine(v.style)}</small>
      <small>Every other Win shortcut stays Windows’. While this and the shell are on, Orbithread reads your key presses to notice these. It keeps and sends none, and all others go through.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={v.takeKeys} aria-label="Use the Win key and Alt+Tab" disabled={!v.supported || busy} onclick={() => put({ takeKeys: !v!.takeKeys })}></button></div>
    {#if v.supported}
      <div class="row" id="s-glass-hotkey"><Icon name="show" /><span class="grow">Hide the shell and bring it back{#if v.hotkeyError}<small class="err" role="alert">{v.hotkeyError}</small>{:else}<small>It also hides by itself for full-screen apps.</small>{/if}</span>
        {#each hotkeyKeys(v.hotkey) as k, i (i)}<kbd>{k}</kbd>{/each}</div>
      <div class="row" id="s-glass-notices"><Icon name="bell" /><span class="grow">Windows notifications<small>{noticesLine(v.notices)}</small></span>
        {#if v.notices === 'denied'}<button type="button" class="btn sm press" disabled={busy} onclick={allow}>Allow in Windows</button>{/if}</div>
    {/if}
  </div>
  {#if speed && v.speed}
    <div class="speed" id="glass-speed"><p class="hint" class:warn={speed.warn} role="status">{speed.text}{#if v.speed.glass}<br />{glassLine(v.speed)}{/if}</p>
      <button type="button" class="btn sm press" onclick={copyDetails}>Copy details</button></div>
  {/if}
{/if}

<style>
  .lead { padding: 0 4px 4px; }
  .speed { display: flex; align-items: center; gap: 12px; padding: 0 4px; }
  .speed p { flex: 1; margin: 0; }
  .speed .warn { color: var(--warn); }
  .tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(132px, 1fr)); gap: 8px; }
  .tile { display: grid; align-content: start; gap: 6px; padding: 8px 8px 12px; text-align: left; color: var(--text); background: var(--surface); border: 1.5px solid transparent; border-radius: var(--r-card); }
  .tile:hover:not(:disabled) { background: var(--raised); }
  .tile[aria-checked='true'] { border-color: var(--tint, var(--text)); }
  .tile:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; }
  .tile:disabled { opacity: .6; }
  .nm { display: flex; align-items: center; gap: 6px; padding: 0 4px; font-size: 13px; font-weight: 500; }
  .ab { padding: 0 4px; font-size: var(--fs-meta); line-height: 1.4; color: var(--muted); }
  .row kbd { flex: none; }
  .rest { flex-wrap: wrap; }
  .rests { flex: 1 0 100%; display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 6px; }
  .rests button { display: grid; align-content: start; gap: 2px; min-height: 52px; padding: 8px 10px; text-align: left; color: var(--text); background: var(--bg); border: 1.5px solid var(--line); border-radius: var(--r-button); }
  .rests button:hover:not(:disabled) { background: var(--raised); }
  .rests button[aria-checked='true'] { border-color: var(--tint, var(--text)); }
  .rests button:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; }
  .rests button:disabled { opacity: .6; }
  .rn { display: flex; align-items: center; gap: 6px; font-size: 13px; font-weight: 500; }
  .rec { justify-self: start; padding: 1px 7px; font-size: var(--fs-meta); line-height: 1.35; color: var(--text); background: var(--raised); border-radius: 99px; }
  .rests small { margin: 0; font-size: var(--fs-meta); line-height: 1.35; color: var(--muted); }

  /* a small screen: two windows (w1, w2) on a wallpaper, and the shell's glass (p1 to p3) where the style puts it */
  .pic { position: relative; display: block; aspect-ratio: 16 / 9; overflow: hidden; border-radius: calc(var(--r-card) - 6px);
    background: radial-gradient(60% 80% at 12% 95%, #ff4d8d 0, transparent 65%), radial-gradient(50% 65% at 90% 8%, #3d6bff 0, transparent 65%),
      radial-gradient(45% 60% at 64% 80%, #ff9a3d 0, transparent 62%), radial-gradient(50% 60% at 20% 10%, #8a3ffc 0, transparent 65%), #0a0d24; }
  .pic i { position: absolute; display: block; }
  .w1 { left: 16%; top: 17%; width: 42%; height: 52%; border-radius: 3px; background: #1b1c26; }
  .w2 { left: 46%; top: 27%; width: 38%; height: 50%; border-radius: 3px; background: #f4f4f7; }
  .p1, .p2, .p3 { border-radius: 99px; background: rgb(255 255 255 / .5); box-shadow: inset 0 0 0 1px rgb(255 255 255 / .5), 0 2px 6px rgb(0 0 10 / .35); }
  .off .p1 { left: 0; right: 0; bottom: 0; height: 9%; border-radius: 0; background: #20212b; box-shadow: none; }
  .off .p2 { left: 40%; width: 20%; bottom: 3%; height: 3%; box-shadow: none; }
  .off .p3 { display: none; }
  .float .p1 { left: 4%; width: 17%; bottom: 5%; height: 10%; }
  .float .p2 { left: 31%; width: 38%; bottom: 4%; height: 13%; }
  .float .p3 { right: 4%; width: 18%; bottom: 5%; height: 10%; }
  .bar .p1, .bar .p2, .bar .p3 { top: 0; height: 9%; border-radius: 0 0 5px 5px; box-shadow: 0 2px 6px rgb(0 0 10 / .35); }
  .bar .p1 { left: 1.5%; width: 27%; }
  .bar .p2 { left: 39%; width: 22%; background: #050508; }
  .bar .p3 { right: 1.5%; width: 21%; }
  .rail .p1 { left: 1.5%; width: 6%; top: 14%; bottom: 14%; border-radius: 6px; }
  .rail .p2 { right: 1.5%; width: 23%; top: 4%; height: 42%; border-radius: 6px; }
  .rail .p3 { right: 1.5%; width: 23%; top: 50%; bottom: 4%; border-radius: 6px; }
  .hub .p1 { left: 43%; width: 14%; bottom: 3%; height: 2.6%; background: #fff; }
  .hub .p2, .hub .p3 { display: none; }
</style>
