<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One phone's choice of how this PC controls it (CTRL-CONTRACT 1, 3): through the Orbit app on the phone or through
  // Wireless debugging, each way with its state in words; under it, what to do when the way in force isn't ready
  // (Wireless debugging not set up: its pairing steps, in the phone's viewer). Wireless debugging is offered only for a
  // phone connected through it; else it is under Developer options here. Used in "Where your devices are" (ShareMouse.svelte).
  // A change is saved at once (lib/phonecontrol.svelte.ts setVia). No row ids here: the rows around it carry them.
  import { ADB_WORDS, APP_WORDS, VIA_NAME, stateOf, twoWays, type PhoneCtl, type Via } from '../lib/phonecontrol';
  import { pc, setVia } from '../lib/phonecontrol.svelte';
  import { openSheet } from '../lib/ui.svelte';

  let { p }: { p: PhoneCtl } = $props();
  const WAYS: Via[] = ['app', 'adb'];
  const uid = $derived(`pcx-${p.id}`);
  const now = $derived(stateOf(p));
  const short = (w: Via) => (w === 'app' ? APP_WORDS[p.app].short : ADB_WORDS[p.adb].short);
  const ready = (w: Via) => (w === 'app' ? p.app === 'ready' : p.adb === 'ready');
</script>

<div class="pcx">
  <span class="lbl" id={uid}>Control this phone through</span>
  {#if twoWays(p)}
  <div class="ways" role="radiogroup" aria-labelledby={uid}>
    {#each WAYS as w (w)}
      <button type="button" role="radio" class="way press" aria-checked={p.via === w} disabled={pc.busy === p.id}
        aria-label={`${VIA_NAME[w]}: ${short(w)}`} onclick={() => setVia(p.id, w)}>
        <span class="dot" aria-hidden="true"></span>
        <span class="wn">{VIA_NAME[w]}</span>
        <span class="ws" class:ok={ready(w)}>{short(w)}</span>
      </button>
    {/each}
  </div>
  {:else}
    <span class="one"><span class="wn">{VIA_NAME.app}</span><span class="ws" class:ok={ready('app')}>{short('app')}</span></span>
  {/if}
  {#if !now.ready}
    <div class="need" role="status">
      <span>{now.line}</span>
      {#if now.more}<small>{now.more}</small>{/if}
      {#if p.via === 'adb' && p.adb === 'setup'}<button type="button" class="btn sm press" onclick={() => openSheet('mirror', p.id)}>Set up Wireless debugging</button>{/if}
    </div>
  {/if}
  {#if !twoWays(p)}
    <details class="dev"><summary>Developer options</summary>
      <small>Wireless debugging also brings the phone’s sound to this computer. It needs pairing once, in the phone’s Developer options.</small>
      <button type="button" class="btn sm press" onclick={() => { setVia(p.id, 'adb'); openSheet('mirror', p.id); }}>Set up Wireless debugging</button>
    </details>
  {/if}
</div>

<style>
  .pcx { display: flex; flex-direction: column; gap: 6px; min-width: 0; width: 100%; }
  .lbl { font-size: var(--fs-meta); color: var(--muted); }
  .ways { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; max-width: 460px; }
  @media (max-width: 420px) { .ways { grid-template-columns: 1fr; } }
  .way { display: grid; grid-template-columns: auto 1fr; grid-template-rows: auto auto; column-gap: 8px; align-items: center; text-align: left;
    padding: 8px 10px; border: 1px solid var(--line); border-radius: 10px; background: var(--bg); color: var(--text); font: inherit; cursor: pointer; min-width: 0; }
  .way:hover:not(:disabled) { background: var(--raised); }
  .way:disabled { cursor: progress; }
  .way[aria-checked='true'] { border-color: var(--live); background: color-mix(in srgb, var(--live) 10%, var(--surface)); }
  .dot { grid-row: 1 / span 2; width: 14px; height: 14px; border-radius: 50%; border: 2px solid var(--faint); box-sizing: border-box; }
  .way[aria-checked='true'] .dot { border-color: var(--live); background: radial-gradient(circle, var(--live) 0 3px, transparent 3.5px); }
  .wn { font-size: 13px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .ws { font-size: var(--fs-meta); color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .ws.ok { color: var(--ok); }
  .one { display: flex; gap: 8px; align-items: baseline; }
  .dev summary { font-size: var(--fs-meta); color: var(--muted); cursor: pointer; width: fit-content; }
  .dev small { display: block; margin: 6px 0; color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; max-width: 460px; }
  .need { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; font-size: 13px; color: var(--warn); }
  .need small { color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .need .btn { margin-top: 2px; color: var(--text); }
</style>
