<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  const heading = $props.id();
  // Shortcuts on the board: large tiles (icon, name, device) in a 2–4 column grid, or compact chips (the look's style). One tap runs; destructive ones need a
  // hold; 1–9 on the keyboard run the first nine (App.svelte, which focuses `.sc .chip` for hold ones), arrows move
  // between tiles, the context menu (right-click, Menu key, Shift+F10) removes one. Empty: suggestions to pin.
  import { flip } from 'svelte/animate';
  import { scale } from 'svelte/transition';
  import HoldButton from './HoldButton.svelte';
  import Icon from './Icon.svelte';
  import Menu, { type Item } from './Menu.svelte';
  import { vertStep } from '../lib/core';
  import { MAX_SHORTCUTS } from '../lib/prefs';
  import { go, pin, shortcutList, status, suggestions, unpin, type Shortcut } from '../lib/shortcuts.svelte';
  import { byId } from '../lib/store.svelte';
  import { openDevice, openSheet, reduced } from '../lib/ui.svelte';

  let { style = 'grid' }: { style?: string } = $props(); // grid: large tiles; chips: one compact row that wraps (Home's Focus, Console and Rings)
  const list = $derived(shortcutList());
  const sugg = $derived(list.length ? [] : suggestions());
  const icon = (id: string, fallback: string) => (status[id] === 'ok' ? 'check' : status[id] === 'err' ? 'close' : fallback);
  const aria = (s: Shortcut) => [s.label, s.offline && 'offline', s.disabled && `unavailable: ${s.disabled}`].filter(Boolean).join(', ');

  let grid = $state<HTMLElement>(), menuFor = $state<{ s: Shortcut; at: HTMLElement } | null>(null);
  const tiles = () => [...(grid?.querySelectorAll<HTMLElement>('.sct') || [])];

  // arrows between tiles (←/→ reading order, ↑/↓ the tile above/below), Home/End; listeners on the list itself
  $effect(() => {
    const el = grid;
    if (!el) return;
    const key = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return;
      const ts = tiles(), i = ts.indexOf(document.activeElement as HTMLElement);
      if (i < 0) return;
      const j = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? ts.length - 1
        : vertStep(ts.map((t) => t.getBoundingClientRect()), i, e.key === 'ArrowDown' ? 1 : -1);
      if (j < 0 || !ts[j]) return;
      e.preventDefault();
      ts[j].focus();
    };
    const ctx = (e: MouseEvent) => {
      const t = (e.target as HTMLElement).closest<HTMLElement>('.sct'), i = t ? tiles().indexOf(t) : -1;
      if (!t || i < 0 || !list[i]) return;
      e.preventDefault();
      menuFor = { s: list[i], at: t };
    };
    el.addEventListener('keydown', key);
    el.addEventListener('contextmenu', ctx);
    return () => { el.removeEventListener('keydown', key); el.removeEventListener('contextmenu', ctx); };
  });
  const menuItems = $derived.by<Item[]>(() => {
    const s = menuFor?.s;
    if (!s) return [];
    const out: Item[] = [];
    if (s.device && byId(s.device)) out.push({ label: 'Open device', icon: 'chevron_right', run: () => openDevice(s.device!) });
    if (!s.scene) out.push({ label: 'Remove from the board', icon: 'pin_off', run: () => unpin(s.id, s.label) });
    out.push({ label: 'Edit shortcuts…', icon: 'edit', sep: out.length > 0, run: () => openSheet('shortcuts') });
    return out;
  });
</script>

{#snippet body(s: Shortcut, i: number)}
  <span class="ic" aria-hidden="true">{#if status[s.id] === 'busy'}<span class="spin"></span>{:else}<Icon name={icon(s.id, s.icon)} size={20} />{/if}</span>
  <span class="tx"><b>{s.short}</b>{#if s.sub}<small>{s.sub}</small>{/if}</span>
  {#if i < 9}<kbd aria-hidden="true">{i + 1}</kbd>{/if}
{/snippet}

<section class="sc s-{style}" aria-labelledby={heading}>
  <div class="hd">
    <h2 id={heading} class="label">Shortcuts</h2>
    {#if list.length}<button type="button" class="btn sm ghost press" onclick={() => openSheet('shortcuts')}><Icon name="edit" size={14} />Edit</button>{/if}
  </div>
  {#if list.length}
    <!-- the container query box (it contains layout, so the fixed Menu stays outside it) -->
    <div class="gw"><ul class="grid" bind:this={grid}>
      {#each list as s, i (s.id)}
        <li animate:flip={{ duration: reduced() ? 0 : 320 }} in:scale={{ start: 0.9, duration: reduced() ? 0 : 220 }}>
          {#if s.hold && !s.disabled}
            <HoldButton cls={`chip sct${s.offline ? ' dim' : ''}${status[s.id] === 'ok' ? ' ok' : status[s.id] === 'err' ? ' err' : ''}`} label={`run ${s.label}`} onconfirm={() => go(s)}>
              {@render body(s, i)}
            </HoldButton>
          {:else}
            <button type="button" class="chip sct press" class:dim={s.offline} class:off={!!s.disabled} class:ok={status[s.id] === 'ok'} class:err={status[s.id] === 'err'}
              aria-label={aria(s)} aria-disabled={s.disabled ? true : undefined} aria-keyshortcuts={i < 9 ? String(i + 1) : undefined}
              aria-busy={status[s.id] === 'busy'} title={s.disabled || undefined} onclick={() => go(s)}>
              {@render body(s, i)}
            </button>
          {/if}
        </li>
      {/each}
      {#if list.length < MAX_SHORTCUTS}
        <li>
          <button type="button" class="sct add press" onclick={() => openSheet('shortcuts')} aria-label="Add a shortcut">
            <span class="ic" aria-hidden="true"><Icon name="plus" size={20} /></span><span class="tx"><b>Add</b><small>Any device action</small></span>
          </button>
        </li>
      {/if}
    </ul></div>
  {:else}
    <div class="empty">
      <p><b>Add your first shortcut</b>One tap here opens a PC’s screen, finds your phone or locks everything.</p>
      {#if sugg.length}
        <ul class="sugg" aria-label="Suggested shortcuts">
          {#each sugg as g (g.id)}
            <li><button type="button" class="btn sm press" onclick={() => pin(g.id, g.label)} aria-label={`Pin ${g.label} to the board`}><Icon name={g.icon} size={15} />{g.label}</button></li>
          {/each}
        </ul>
      {/if}
      <button type="button" class="btn sm primary press" onclick={() => openSheet('shortcuts')}><Icon name="plus" size={15} />Add a shortcut</button>
    </div>
  {/if}
  {#if menuFor}<Menu anchor={menuFor.at} items={menuItems} onclose={() => (menuFor = null)} />{/if}
</section>

<style>
  .sc { min-width: 0; }
  .gw { container-type: inline-size; }
  .hd { display: flex; align-items: center; justify-content: space-between; min-height: 32px; margin-bottom: 6px; }
  .hd h2 { font-size: var(--fs-meta); }
  .hd .btn { color: var(--muted); }
  .grid { list-style: none; padding: 0; display: grid; gap: 8px; grid-template-columns: repeat(2, minmax(0, 1fr)); }
  @container (min-width: 520px) { .grid { grid-template-columns: repeat(3, minmax(0, 1fr)); } }
  @container (min-width: 700px) { .grid { grid-template-columns: repeat(4, minmax(0, 1fr)); } }
  li { min-width: 0; display: grid; }

  /* the tile (also a HoldButton, hence :global); `chip` stays for App.svelte's 1–9 focus selector */
  .grid :global(.sct) {
    position: relative; display: flex; align-items: center; gap: 10px; width: 100%; height: auto; min-height: 60px; padding: 10px 12px;
    border-radius: var(--r-card); background: var(--surface); border: 1px solid var(--line); color: var(--text);
    font-size: var(--fs-body); text-align: left; white-space: normal;
  }
  .grid :global(.sct:hover:not([aria-disabled='true'])) { background: var(--raised); border-color: color-mix(in srgb, var(--text) 14%, var(--line)); }
  .grid :global(.sct:focus-visible) { outline: 2px solid var(--live); outline-offset: 2px; border-radius: var(--r-card); }
  .ic { display: grid; place-items: center; width: 38px; height: 38px; border-radius: 12px; background: var(--raised); color: var(--text); flex: none; }
  .tx { display: grid; min-width: 0; flex: 1; line-height: 1.25; }
  /* a long name or device takes a second line rather than losing its end */
  .tx b, .tx small { overflow: hidden; overflow-wrap: anywhere; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; }
  .tx b { font-weight: 600; }
  .tx small { font-size: var(--fs-meta); color: var(--muted); }
  kbd { position: absolute; top: 5px; right: 6px; display: none; min-width: 16px; padding: 0 4px; line-height: 15px; font-size: 10px; }
  .grid:focus-within kbd { display: inline-block; }
  .grid :global(.sct.ok .ic) { color: var(--live); background: color-mix(in srgb, var(--live) 16%, var(--raised)); }
  .grid :global(.sct.err .ic) { color: var(--danger); background: color-mix(in srgb, var(--danger) 14%, var(--raised)); }
  .grid :global(.sct.dim .ic) { background: transparent; color: var(--faint); box-shadow: inset 0 0 0 1px var(--line); }
  .grid :global(.sct.off) { border-style: dashed; background: transparent; cursor: default; }
  .grid :global(.sct.off .ic) { background: transparent; color: var(--faint); }
  .grid :global(.sct.hold .ic) { box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--danger) 45%, transparent); }
  .grid .add { border-style: dashed; background: transparent; color: var(--muted); }
  .grid .add:hover { background: var(--surface); color: var(--text); }
  .add .ic { background: transparent; color: inherit; box-shadow: inset 0 0 0 1px var(--line); }

  /* Chips: one line a tile, as many across as fit */
  .s-chips .grid { grid-template-columns: repeat(auto-fill, minmax(min(168px, 100%), 1fr)); gap: 6px; }
  .s-chips .grid :global(.sct) { min-height: 44px; padding: 6px 10px 6px 6px; gap: 8px; border-radius: 12px; }
  .s-chips .ic { width: 30px; height: 30px; border-radius: 9px; }
  .s-chips .ic :global(.icon) { width: 16px; height: 16px; }
  .s-chips .tx b { font-size: 13px; }
  .s-chips .tx small { font-size: 11px; }

  .empty { display: grid; gap: 12px; justify-items: start; padding: 14px; border-radius: var(--r-card); border: 1px dashed var(--line); color: var(--muted); font-size: 13px; }
  .empty p b { display: block; color: var(--text); font-size: var(--fs-label); font-weight: 600; margin-bottom: 2px; }
  .sugg { list-style: none; padding: 0; display: flex; flex-wrap: wrap; gap: 8px; }
  .sugg .btn { min-height: 44px; }
  .empty > .btn { min-height: 44px; }
</style>
