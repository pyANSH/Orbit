<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One action: its icon and name on one line, always in the same place. on makes it a switch.
  import { OPEN, type Gate } from '../../lib/gate';
  import GatedButton from '../GatedButton.svelte';
  import Icon from '../Icon.svelte';
  let { icon, name, sub = '', on, onclick, disabled = false, busy = false, stack = false, gate = OPEN, title }: {
    icon: string; name: string; sub?: string; on?: boolean; onclick: (e: MouseEvent) => void; disabled?: boolean; busy?: boolean; stack?: boolean; gate?: Gate; title?: string;
  } = $props();
</script>
<GatedButton {gate} block class={'ktile'+(stack ? ' stack' : '')+(on ? ' on' : '')} {disabled} {title} {onclick} aria-pressed={on} aria-busy={busy}>
  <span class="ic">{#if busy}<span class="spin"></span>{:else}<Icon name={icon} size={18}/>{/if}</span>
  <span class="tx"><b>{name}</b>{#if sub}<small>{sub}</small>{/if}</span>
</GatedButton>
<style>
  :global(.ktile) { display:flex; align-items:center; gap:10px; width:100%; min-width:0; height:100%; padding:0 12px; border-radius:14px; background:var(--raised); text-align:left; line-height:1.25;
    transition:background-color .15s; }
  :global(.ktile:hover:not(:disabled,.off)) { background:var(--raised-hover); }
  :global(.ktile:active:not(:disabled,.off)) { transform:scale(.98); }
  :global(.ktile:disabled) { opacity:.45; }
  :global(.ktile.on) { background:color-mix(in srgb,var(--live) 18%,var(--raised)); }
  :global(.ktile.on) .ic { color:var(--live); }
  .ic { flex:none; display:grid; place-items:center; width:20px; height:20px; }
  .tx { display:grid; min-width:0; flex:1; }
  b,small { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  b { font-size:13px; font-weight:500; }
  small { font-size:12px; color:var(--muted); }
  :global(.ktile.stack) { flex-direction:column; justify-content:center; gap:5px; padding:0 2px; text-align:center; }
  :global(.ktile.stack) .tx { flex:none; max-width:100%; }
  :global(.ktile.stack) b { font-size:11px; letter-spacing:-.01em; color:var(--muted); }
  :global(.ktile.stack.on) b { color:var(--text); }
</style>
