<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One device on Home, in the Cards style: ring, name, one meta line and its one primary action. Click the tile →
  // device view. Files dropped on a phone/PC tile are sent to it. Accessories are small
  // tiles. What it says and does is lib/devicecell.svelte.ts, shared with Home's other styles.
  import BoardRing from './BoardRing.svelte';
  import DeviceControls from './DeviceControls.svelte';
  import GatedButton from './GatedButton.svelte';
  import Icon from './Icon.svelte';
  import Picture from './board/Picture.svelte';
  import OrbitRing from './OrbitRing.svelte';
  import PhoneMore from './homepage/PhoneMore.svelte';
  import { devices } from '../lib/store.svelte';
  import { batteryState } from '../lib/core';
  import { kindIcon, nameOf } from '../lib/devices';
  import { deviceCell } from '../lib/devicecell.svelte';
  import { openDevice } from '../lib/ui.svelte';
  import type { Device } from '../lib/types';

  let { d, index = 0, expanded = false, compact = false, art = false, bar = false }: { d: Device; index?: number; expanded?: boolean; compact?:boolean; art?:boolean; bar?:boolean } = $props();
  const c = deviceCell(() => d);
</script>

<article class="tile" class:acc={c.acc} class:off={c.off} class:drop={c.drop} data-card data-id={d.id} style:--i={index}
  ondragover={c.over} ondragleave={c.leave} ondrop={c.dropped}>
  <button type="button" class="open press" onclick={e => openDevice(d.id, e.currentTarget)} aria-label={`${c.label}. Open controls`}>
    {#if art && !c.acc}<Picture {d} />
    {:else if bar && !c.acc}
      <span class="charge" aria-hidden="true"><i style:height={c.bat?c.bat.lv+'%':'0%'}></i></span>
    {:else if expanded}<BoardRing {d} size={86} state={c.state} ringing={c.ringing} />
    {:else}<OrbitRing ring={c.ring} icon={c.icon} pic={c.pic} size={c.acc ? 34 : 52} state={c.state} key={d.id} />{/if}
    <span class="txt">
      <span class="nm"><span class="name">{c.name}</span>{#if c.self}<span class="badge">{c.here}</span>{/if}</span>
      <span class="meta" class:warn={c.warn}>{#if c.pending}<Icon name="timer" size={12} />{/if}{c.meta}</span>
      {#if expanded}
        <span class="children">
          {#each devices().filter(x=>x.parentId===d.id && !x.hidden && x.online).slice(0,3) as x (x.id)}
            <span title={nameOf(x)}><Icon name={kindIcon(x)} size={14}/>{batteryState(x.battery)?.lv != null ? batteryState(x.battery)!.lv+'%' : nameOf(x)}</span>
          {/each}
        </span>
      {/if}
      {#if c.feats}<span class="fc">{c.feats}</span>{/if}
    </span>
    {#if c.bat && !c.acc}
      <span class="lv tone-{c.ring.tone}">{#if c.ring.charging}<Icon name="wake" size={11} stroke={2.4} />{/if}{c.bat.lv}%</span>
    {/if}
  </button>
  {#if c.spot}
    <button type="button" class="ib sm press" class:lost={c.lost} onclick={c.showSpot} title="Show where it was last connected" aria-label={`Show where ${c.name} was last connected on a map`}>
      <Icon name="map_pin" size={15} />
    </button>
  {/if}
  {#if expanded || compact}
    <DeviceControls {c} labels={expanded} {compact} />
  {:else if c.action && !c.acc}
    <GatedButton gate={c.gate} block class="act press{c.action === 'wake' ? ' wake' : ''}{c.action === 'ring_stop' ? ' on' : ''}" aria-busy={c.busy}
      disabled={c.actionOff} title={c.notHome ? c.notHomeWhy : undefined} onclick={c.tap} aria-label={`${c.actionLabel} ${c.name}`}>
      <Icon name={c.actionIcon} size={15} />{c.actionLabel}
    </GatedButton>
  {:else if c.action && c.acc}
    <button type="button" class="ib sm press" class:on={c.ringing} onclick={c.tap} aria-label={`${c.actionLabel} ${c.name}`} title={c.findHub ? 'Open Find Hub' : c.actionLabel}>
      <Icon name={c.actionIcon} size={15} />
    </button>
  {/if}
  {#if c.phone && !compact}<PhoneMore {c} />{/if}
  {#if c.drop}<span class="dropl"><Icon name="upload" size={16} />Drop to send</span>{/if}
</article>

<style>
  .charge { display:flex;align-items:end;width:10px;height:clamp(46px,36cqh,136px);background:var(--line);border-radius:8px;overflow:hidden; }
  .charge i {width:100%;background:var(--live);}
  .children {display:flex; flex-wrap:wrap; gap:5px;margin-top:5px;}
  .children span { display:inline-flex; align-items:center; gap:5px; padding:4px 6px; background:var(--raised); border-radius:8px; font-size:12px; overflow-wrap:anywhere; }
  .children:empty {display:none;}
  .tile {
    position: relative; display: flex; flex-direction: column; gap: 10px; padding: 12px; min-width: 0; height: 100%;
    background: var(--surface); border-radius: var(--r-tile); border: 1px solid transparent;
    transition: background-color var(--dur-snappy) ease-out, border-color var(--dur-snappy) ease-out, opacity var(--dur-smooth) ease-out;
  }
  .tile:hover { background: color-mix(in srgb, var(--surface) 60%, var(--raised)); }
  .tile.drop { border-color: var(--live); background: color-mix(in srgb, var(--live) 8%, var(--surface)); }
  .open { display: flex; flex-direction: column; align-items: flex-start; gap: 10px; width: 100%; min-width: 0; border-radius: 14px; position: relative; }
  .txt { display: grid; gap: 1px; min-width: 0; width: 100%; }
  .nm { display: flex; align-items: center; gap: 6px; min-width: 0; }
  /* a long name takes a second line before it is cut */
  .name { font-size: var(--fs-label); font-weight: 600; letter-spacing: -.01em; line-height: 1.2; overflow: hidden; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow-wrap: anywhere; }
  .badge { font-size: 10px; font-weight: 600; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); background: var(--raised); padding: 1px 6px; border-radius: 999px; flex: none; }
  .meta { display: flex; align-items: center; gap: 4px; color: var(--muted); font-size: var(--fs-meta); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; min-width: 0; }
  .meta.warn { color: var(--warn); }
  .fc { font-size: var(--fs-meta); color: var(--faint); font-variant-numeric: tabular-nums; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .lv { position: absolute; top: 2px; right: 0; display: inline-flex; align-items: center; gap: 2px; font-size: var(--fs-meta); font-weight: 500; color: var(--muted); }
  .lv.tone-live { color: var(--live); }
  .lv.tone-warn { color: var(--warn); }
  .lv.tone-bad { color: var(--bad); }
  .off .name { color: var(--muted); }
  .tile > :global(.gated) { margin-top: auto; }
  .tile :global(.act) {
    display: inline-flex; align-items: center; justify-content: center; gap: 7px; height: 36px; border-radius: 12px;
    background: var(--raised); font-weight: 500; font-size: 13px; margin-top: auto;
  }
  .tile :global(.act:hover:not(:disabled)) { background: var(--raised-hover); }
  .tile :global(.act:disabled) { opacity: .5; cursor: default; }
  .tile :global(.act.wake) { background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--live); }
  .tile :global(.act.on) { background: var(--accent); color: var(--accent-text); }
  .tile :global(.act[aria-busy='true']) { opacity: .6; }

  /* accessories: one compact row after their host */
  .tile.acc { flex-direction: row; align-items: center; padding: 8px 6px 8px 10px; gap: 4px; border-radius: 16px; }
  .tile.acc .open { flex-direction: row; align-items: center; gap: 10px; flex: 1; width: auto; min-width: 0; }
  .tile.acc .name { display:block; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; font-size:13px; font-weight:500; }
  .tile.acc .txt { flex:1;grid-template-columns:minmax(0,1fr); }
  .tile.acc .meta { display:block; text-overflow:ellipsis; }
  .lost { color: var(--warn); }

  .dropl {
    position: absolute; inset: 0; display: grid; place-content: center; grid-auto-flow: column; gap: 6px; align-items: center;
    border-radius: inherit; background: color-mix(in srgb, var(--bg) 70%, transparent); color: var(--live); font-weight: 500; pointer-events: none;
  }
</style>
