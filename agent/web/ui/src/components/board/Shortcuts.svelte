<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Pinned actions. One click runs; what can't be undone needs a hold; 1–9 run the first nine (App.svelte focuses
  // .sc .chip); arrows move between them; right-click offers more.
  import HoldButton from '../HoldButton.svelte';
  import Icon from '../Icon.svelte';
  import Menu, { type Item } from '../Menu.svelte';
  import Card from '../kit/Card.svelte';
  import { vertStep } from '../../lib/core';
  import { go, pin, shortcutList, status, suggestions, unpin, type Shortcut } from '../../lib/shortcuts.svelte';
  import { byId } from '../../lib/store.svelte';
  import { openDevice, openSheet } from '../../lib/ui.svelte';
  let { pw, ph, chips = false }: { pw: number; ph: number; chips?: boolean } = $props();
  const list = $derived(shortcutList()), sugg = $derived(list.length ? [] : suggestions());
  const across = $derived(Math.max(1,Math.floor((pw-16)/(chips ? 130 : 158)))), room = $derived(across*Math.max(1,Math.floor((ph-48)/(chips ? 44 : 60))));
  const icon = (s: Shortcut) => (status[s.id] === 'ok' ? 'check' : status[s.id] === 'err' ? 'close' : s.icon);
  const aria = (s: Shortcut) => [s.label, s.offline && 'offline', s.disabled && `unavailable: ${s.disabled}`].filter(Boolean).join(', ');
  let menuFor = $state.raw<{ s: Shortcut; at: HTMLElement }>();
  function key(e: KeyboardEvent) {
    if (e.altKey || e.ctrlKey || e.metaKey || !['ArrowLeft','ArrowRight','ArrowUp','ArrowDown','Home','End'].includes(e.key)) return;
    const all = [...(e.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('.chip')], i = all.indexOf(document.activeElement as HTMLElement);
    if (i < 0) return;
    const j = e.key === 'ArrowRight' ? i+1 : e.key === 'ArrowLeft' ? i-1 : e.key === 'Home' ? 0 : e.key === 'End' ? all.length-1
      : vertStep(all.map(t => t.getBoundingClientRect()),i,e.key === 'ArrowDown' ? 1 : -1);
    if (j >= 0 && all[j]) { e.preventDefault(); all[j].focus(); }
  }
  function more(e: MouseEvent, s: Shortcut) { e.preventDefault(); menuFor = {s,at:(e.currentTarget as HTMLElement)}; }
  const items = $derived.by<Item[]>(() => {
    const s = menuFor?.s;
    if (!s) return [];
    return [
      ...(s.device && byId(s.device) ? [{label:'Open device',icon:'chevron_right',run:() => openDevice(s.device!)}] : []),
      ...(!s.scene ? [{label:'Remove shortcut',icon:'pin_off',run:() => unpin(s.id,s.label)}] : []),
      {label:'Edit shortcuts…',icon:'edit',sep:true,run:() => openSheet('shortcuts')},
    ];
  });
</script>

{#snippet face(s: Shortcut)}
  <span class="ic" aria-hidden="true">{#if status[s.id] === 'busy'}<span class="spin"></span>{:else}<Icon name={icon(s)} size={17}/>{/if}</span>
  <span class="tx"><b>{s.short}</b>{#if s.sub && !chips}<small>{s.sub}</small>{/if}</span>
{/snippet}

<div class="sc">
  <Card title="Shortcuts" count={list.length > room ? list.length : 0} open={() => openSheet('shortcuts')} inset={false}>
    {#snippet actions()}<button type="button" class="ib sm" title="Add or change shortcuts" aria-label="Add or change shortcuts" onclick={() => openSheet('shortcuts')}><Icon name="plus" size={16}/></button>{/snippet}
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions (arrow keys between the buttons) -->
    <ul class:chips style:--n={across} onkeydown={key}>
      {#each list.slice(0,room) as s (s.id)}
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions (the menu of the button inside) -->
        <li oncontextmenu={e => more(e,s)}>
          {#if s.hold && !s.disabled}
            <HoldButton cls={'chip sct'+(s.offline ? ' dim' : '')} label={'run '+s.label} onconfirm={() => go(s)}>{@render face(s)}</HoldButton>
          {:else}
            <button type="button" class="chip sct" class:dim={s.offline || s.disabled} aria-label={aria(s)} aria-disabled={s.disabled ? true : undefined}
              aria-busy={status[s.id] === 'busy'} title={s.disabled || undefined} onclick={() => go(s)}>{@render face(s)}</button>
          {/if}
        </li>
      {:else}
        {#each sugg.slice(0,room) as g (g.id)}
          <li><button type="button" class="chip sct new" aria-label={'Add '+g.label+' to Shortcuts'} onclick={() => pin(g.id,g.label)}>
            <span class="ic"><Icon name={g.icon} size={17}/></span><span class="tx"><b>{g.label}</b>{#if !chips}<small>Click to add</small>{/if}</span></button></li>
        {/each}
      {/each}
    </ul>
  </Card>
</div>
{#if menuFor}<Menu anchor={menuFor.at} {items} onclose={() => menuFor = undefined}/>{/if}

<style>
  .sc { height:100%; }
  ul { list-style:none; margin:0; flex:1; min-height:0; display:grid; align-content:stretch; gap:8px; padding:0 12px 12px; grid-template-columns:repeat(var(--n),minmax(0,1fr)); grid-auto-rows:minmax(52px,76px); }
  ul.chips { align-content:start; grid-auto-rows:36px; }
  li { min-width:0; display:grid; }
  ul :global(.sct) { display:flex; align-items:center; justify-content:flex-start; gap:10px; width:100%; min-width:0; height:100%; min-height:0; padding:0 10px; border:0; border-radius:14px; background:var(--raised); text-align:left; line-height:1.25; white-space:nowrap; }
  ul :global(.sct:hover) { background:var(--raised-hover); }
  ul :global(.sct.dim) { opacity:.55; }
  ul :global(.sct:active) { transform:scale(.98); }
  .new { background:transparent !important; box-shadow:inset 0 0 0 1px var(--line); }
  .ic { flex:none; display:grid; place-items:center; width:32px; height:32px; border-radius:10px; background:var(--surface); }
  .chips .ic { width:20px; height:20px; background:none; }
  .tx { display:grid; min-width:0; }
  b,small { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  b { font-size:13px; font-weight:500; }
  small { font-size:12px; font-weight:400; color:var(--muted); }
</style>
