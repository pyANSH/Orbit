<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Volume: mute toggle + a real slider (native range input, so keys and screen readers work). Moves at once
  // (optimistic), sends at most every 200 ms while dragging and the final value on release.
  import GatedButton from './GatedButton.svelte';
  import Icon from './Icon.svelte';
  import { isSelf, nameOf } from '../lib/devices';
  import { gateText } from '../lib/gate';
  import { actionNeed } from '../lib/gate.svelte';
  import { byId, run, selfId } from '../lib/store.svelte';
  import type { Device } from '../lib/types';

  let { d, fill=false }: { d: Device;fill?:boolean } = $props();
  let drag = $state<number | null>(null), sent = 0, t = 0;
  const level = $derived(drag ?? Math.max(0, Math.min(100, Math.round(d.volume?.level ?? 0))));
  const muted = $derived(!!d.volume?.muted);
  // the Music & volume permission that device refused this computer (lib/gate.ts): the mute and the slider are disabled
  const gate = $derived(actionNeed({ id: d.id, name: nameOf(d) }, 'volume_set', { self: isSelf(d, selfId()), here: nameOf(byId(selfId())) || undefined }));

  function input(e: Event) {
    drag = Number((e.currentTarget as HTMLInputElement).value);
    clearTimeout(t);
    const go = () => { sent = Date.now(); run(d, 'volume_set', { value: drag }, { quiet: true }); };
    if (Date.now() - sent > 200) go(); else t = window.setTimeout(go, 200);
  }
  function change(e: Event) {
    clearTimeout(t);
    const v = Number((e.currentTarget as HTMLInputElement).value);
    run(d, 'volume_set', { value: v }, { quiet: true });
    setTimeout(() => (drag = null), 50);
  }
</script>

<div class="vol" class:muted class:fill style:--level={level+'%'} title={gateText(gate) || undefined}>
  <GatedButton {gate} class="ib press{muted ? ' on' : ''}" aria-pressed={muted} onclick={() => run(d, muted ? 'mute_off' : 'mute_on', {}, { quiet: true })}
    aria-label={muted ? `Unmute ${nameOf(d)}` : `Mute ${nameOf(d)}`} title={gate.ok ? (muted ? 'Unmute' : 'Mute') : undefined}>
    <Icon name={muted ? 'mute' : level < 40 ? 'volume_down' : 'volume_up'} />
  </GatedButton>
  <input type="range" min="0" max="100" step="1" value={level} oninput={input} onchange={change} style:--v={`${level}%`} disabled={!gate.ok}
    aria-label={`Volume of ${nameOf(d)}`} aria-valuetext={`${level}%${muted ? ', muted' : ''}`} />
  {#if fill}<span class="name">{nameOf(d)}</span>{/if}
  <span class="vv">{level}{fill?'%':''}</span>
</div>

<style>
  .vol { display: flex; align-items: center; gap: 8px; padding: 6px 12px 6px 6px; border-radius: var(--r-card); background: var(--raised); }
  .vol.fill { position:relative; height:100%; width:100%; border-radius:inherit; padding:12px; gap:8px;
    background:linear-gradient(90deg,color-mix(in srgb,var(--text) 15%,var(--surface)) var(--level),var(--surface) var(--level)); }
  .fill input { position:absolute; inset:0; width:100%; height:100%; margin:0; opacity:0; cursor:ew-resize; }
  .fill:has(input:focus-visible) {outline:2px solid var(--live);outline-offset:-3px;}
  .fill :global(.ib),.fill :global(.gated) {position:relative;z-index:1;}
  .fill .vv {width:auto;white-space:nowrap;}
  .name { flex:1;white-space:nowrap;overflow:hidden;text-overflow:ellipsis; }
  @container (width < 168px) { .fill .name {display:none;} .vol.fill {flex-direction:column;justify-content:center;gap:2px;padding:4px;} }
  input { min-width:0;flex: 1; appearance: none; height: 28px; background: transparent; cursor: pointer; }
  input::-webkit-slider-runnable-track { height: 6px; border-radius: 3px; background: linear-gradient(90deg, var(--text) var(--v), var(--line) var(--v)); }
  input::-webkit-slider-thumb {
    appearance: none; width: 18px; height: 18px; margin-top: -6px; border-radius: 50%; background: var(--text); border: 0;
    box-shadow: 0 2px 8px #0006; transition: transform var(--dur-bouncy) var(--ease-bouncy);
  }
  input:active::-webkit-slider-thumb { transform: scale(1.25); }
  input:focus-visible { outline: none; }
  input:focus-visible::-webkit-slider-thumb { outline: 2px solid var(--live); outline-offset: 2px; }
  .muted input::-webkit-slider-runnable-track { background: linear-gradient(90deg, var(--faint) var(--v), var(--line) var(--v)); }
  .vv { width: 26px; text-align: right; font-size: var(--fs-meta); color: var(--muted); }
</style>
