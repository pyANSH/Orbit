<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One line of Home's device table (Console): name, state, connection, battery, its one action. An accessory's
  // line is indented under its host. Click → the device view; files dropped on a phone or computer are sent to it.
  import DeviceGlyph from '../DeviceGlyph.svelte';
  import Icon from '../Icon.svelte';
  import PhoneMore from './PhoneMore.svelte';
  import { deviceCell } from '../../lib/devicecell.svelte';
  import { openDevice } from '../../lib/ui.svelte';
  import type { Device } from '../../lib/types';

  let { d, kid = false }: { d: Device; kid?: boolean } = $props();
  const c = deviceCell(() => d);
  const online = $derived(c.ring.online);
  // an online host is "Online" and its connection has its own column; everything else says where it is
  const plain = $derived(online && !c.acc && !c.warn && !c.notHome);
  const state = $derived(plain ? 'Online' : c.base);
</script>

<div class="tr" class:kid class:off={c.off} class:drop={c.drop} data-card data-id={d.id} role="listitem" ondragover={c.over} ondragleave={c.leave} ondrop={c.dropped}>
  <button type="button" class="open press" onclick={() => openDevice(d.id)} aria-label={`${c.label}. Open controls`}>
    <span class="c name">
      <span class="led tone-{c.ring.tone}" class:on={online} data-ring={d.id}></span>
      <DeviceGlyph pic={c.pic} px={22} icon={c.icon} size={15} />
      <span class="nm">{c.name}{#if c.self}<span class="badge">{c.here}</span>{/if}</span>
    </span>
    <span class="c sta" class:warn={c.warn}>{#if c.pending}<Icon name="timer" size={12} />{/if}<span>{state}{#if c.playing && plain}{' '}<span class="pl">· {c.playing}</span>{/if}</span></span>
    <span class="c net">{plain ? c.where : ''}</span>
    <span class="c bat tone-{c.ring.tone}">
      {#if c.bat}
        <span class="bar" aria-hidden="true"><i style:width={`${Math.max(4, c.bat.lv)}%`}></i></span>{#if c.ring.charging}<Icon name="wake" size={11} stroke={2.4} />{/if}<span class="pct">{c.bat.lv}%</span>
      {:else if !c.acc && online}<span class="ac">AC</span>{/if}
    </span>
  </button>
  <span class="c do">
    {#if c.spot}
      <button type="button" class="ib sm press" class:lost={c.lost} onclick={c.showSpot} title="Show where it was last connected" aria-label={`Show where ${c.name} was last connected on a map`}><Icon name="map_pin" size={14} /></button>
    {/if}
    {#if c.action}
      <button type="button" class="act press" class:wake={c.action === 'wake'} class:on={c.action === 'ring_stop'} aria-busy={c.busy} disabled={c.actionOff}
        title={c.notHome ? c.notHomeWhy : c.findHub ? 'Open Find Hub' : undefined} onclick={c.tap} aria-label={`${c.actionLabel} ${c.name}`}><Icon name={c.actionIcon} size={13} /><span>{c.actionLabel}</span></button>
    {/if}
    {#if c.phone}<PhoneMore {c} size={14} />{/if}
  </span>
  {#if c.drop}<span class="dropl"><Icon name="upload" size={14} />Drop to send</span>{/if}
</div>

<style>
  .tr { position: relative; display: grid; grid-template-columns: subgrid; grid-column: 1 / -1; align-items: center; min-height: 40px; border-top: 1px solid var(--line); }
  .tr:hover { background: color-mix(in srgb, var(--text) 4%, transparent); }
  .tr.drop { background: color-mix(in srgb, var(--live) 8%, transparent); }
  .open { display: grid; grid-template-columns: subgrid; grid-column: 1 / -2; align-items: center; min-width: 0; padding: 7px 0; border-radius: 6px; }
  .c { min-width: 0; padding: 0 10px; font-size: 13px; color: var(--muted); overflow-wrap: anywhere; }
  .name { display: flex; align-items: center; gap: 9px; color: var(--text); padding-left: 4px; }
  .name :global(.icon) { color: var(--muted); flex: none; }
  .name :global(.pic) { margin: 0 -3.5px; } /* as wide as an icon: names and the lines under them stay aligned */
  .kid .name { padding-left: 26px; }
  .kid .nm { font-weight: 400; }
  .nm { font-size: var(--fs-body); font-weight: 500; line-height: 1.25; }
  .badge { margin-left: 8px; font-size: 10px; font-weight: 600; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); background: var(--raised); padding: 1px 6px; border-radius: 999px; white-space: nowrap; }
  .led { width: 7px; height: 7px; border-radius: 50%; background: var(--offline); flex: none; }
  .led.on { background: var(--live); }
  .led.on.tone-warn { background: var(--warn); }
  .led.on.tone-bad { background: var(--bad); }
  .off .nm { color: var(--muted); }
  .sta { display: flex; align-items: center; gap: 5px; }
  .sta.warn { color: var(--warn); }
  .pl { color: var(--faint); }
  .bat { display: flex; align-items: center; justify-content: flex-end; gap: 6px; font-variant-numeric: tabular-nums; }
  .bat :global(.icon) { color: var(--live); }
  .bar { width: 34px; height: 5px; border-radius: 3px; background: color-mix(in srgb, var(--text) 12%, transparent); overflow: hidden; flex: none; }
  .bar i { display: block; height: 100%; border-radius: 3px; background: var(--live); }
  .tone-warn .bar i { background: var(--warn); }
  .tone-bad .bar i { background: var(--bad); }
  .tone-off .bar i { background: var(--offline); }
  .pct { min-width: 3.2ch; text-align: right; color: var(--text); }
  .off .pct { color: var(--muted); }
  .ac { color: var(--faint); font-size: var(--fs-meta); }
  .do { display: flex; align-items: center; justify-content: flex-end; gap: 2px; padding: 0 2px 0 6px; }
  .act { display: inline-flex; align-items: center; gap: 6px; height: 28px; padding: 0 9px; border-radius: 8px; font-size: var(--fs-meta); font-weight: 500; color: var(--text); background: var(--raised); white-space: nowrap; }
  .act:hover:not(:disabled) { background: var(--raised-hover); }
  .act:disabled { opacity: .5; }
  .act.wake { background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--live); }
  .act.on { background: var(--accent); color: var(--accent-text); }
  .act[aria-busy='true'] { opacity: .6; }
  .lost { color: var(--warn); }
  .dropl { position: absolute; inset: 0; display: grid; place-content: center; grid-auto-flow: column; gap: 6px; align-items: center; background: color-mix(in srgb, var(--bg) 70%, transparent); color: var(--live); font-size: 13px; font-weight: 500; pointer-events: none; }
</style>
