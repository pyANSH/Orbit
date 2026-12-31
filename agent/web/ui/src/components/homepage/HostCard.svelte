<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A device with what belongs to it, on Home (Groups): its ring, name, one line of where it is, what it plays, its
  // one action, and its accessories inside the same card. `self`: this computer, a band across the page with its
  // accessories beside it; `quiet`: an offline device, smaller and outlined. Click → the device view; files dropped
  // on a phone or computer are sent to it.
  import Icon from '../Icon.svelte';
  import OrbitRing from '../OrbitRing.svelte';
  import AccRow from './AccRow.svelte';
  import PhoneMore from './PhoneMore.svelte';
  import { deviceCell } from '../../lib/devicecell.svelte';
  import type { Host } from '../../lib/homedevices';
  import { openDevice } from '../../lib/ui.svelte';

  let { host, variant = 'card' }: { host: Host; variant?: 'self' | 'card' | 'quiet' } = $props();
  const c = deviceCell(() => host.d);
  const size = $derived(variant === 'self' ? 60 : variant === 'quiet' ? 38 : 48);
</script>

<article class="hc" ondragover={c.over} ondragleave={c.leave} ondrop={c.dropped}>
 <div class="box v-{variant}" class:off={c.off} class:drop={c.drop} class:long={c.name.length > 24}>
  <div class="head" data-card data-id={host.d.id}>
    <button type="button" class="open press" onclick={() => openDevice(host.d.id)} aria-label={`${c.label}. Open controls`}>
      <OrbitRing ring={c.ring} icon={c.icon} pic={c.pic} {size} state={c.state} key={host.d.id} />
      <span class="tx">
        <span class="nm"><span class="name">{c.name}</span>{#if c.self}<span class="badge">{c.here}</span>{/if}</span>
        <span class="meta" class:warn={c.warn}>
          {#if c.pending}<Icon name="timer" size={12} />{/if}
          {#if c.bat && !c.warn}<span class="lv tone-{c.ring.tone}">{#if c.ring.charging}<Icon name="wake" size={11} stroke={2.4} />{/if}{c.bat.lv}%</span>{/if}
          <span>{c.base}</span>
        </span>
        {#if c.playing}<span class="play"><Icon name="music" size={12} /><span>{c.playing}</span></span>{/if}
        {#if c.feats}<span class="fc">{c.feats}</span>{/if}
      </span>
    </button>
    {#if c.action}
      <button type="button" class="act press" class:wake={c.action === 'wake'} class:on={c.action === 'ring_stop'} aria-busy={c.busy}
        disabled={c.actionOff} title={c.notHome ? c.notHomeWhy : undefined} onclick={c.tap} aria-label={`${c.actionLabel} ${c.name}`}>
        <Icon name={c.actionIcon} size={15} />{c.actionLabel}
      </button>
    {/if}
    {#if c.phone}<PhoneMore {c} />{/if}
  </div>
  {#if host.kids.length}
    <ul class="acc" aria-label={`With ${c.name}`}>
      {#each host.kids as k (k.id)}<li><AccRow d={k} /></li>{/each}
    </ul>
  {/if}
  {#if c.drop}<span class="dropl"><Icon name="upload" size={16} />Drop to send</span>{/if}
 </div>
</article>

<style>
  .hc { min-width: 0; container-type: inline-size; } /* the box inside answers to the card's own width */
  .box {
    position: relative; display: flex; flex-direction: column; min-width: 0; padding: 12px 14px;
    border-radius: var(--hp-r, var(--r-tile)); background: var(--hp-panel, var(--surface)); border: 1px solid var(--hp-edge, transparent);
    transition: background-color var(--dur-snappy) ease-out, border-color var(--dur-snappy) ease-out;
  }
  .box.drop { border-color: var(--live); background: color-mix(in srgb, var(--live) 8%, var(--surface)); }
  .head { display: flex; align-items: center; gap: 10px; min-width: 0; }
  .open { display: flex; align-items: center; gap: 12px; flex: 1; min-width: 0; border-radius: 14px; }
  .tx { display: grid; gap: 2px; min-width: 0; }
  .nm { display: flex; align-items: center; flex-wrap: wrap; gap: 2px 7px; min-width: 0; }
  .name { font-size: var(--fs-label); font-weight: 600; letter-spacing: -.01em; line-height: 1.2; overflow-wrap: anywhere; }
  .badge { font-size: 10px; font-weight: 600; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); background: var(--raised); padding: 1px 6px; border-radius: 999px; flex: none; }
  .meta { color: var(--muted); font-size: var(--fs-meta); line-height: 1.35; min-width: 0; overflow-wrap: anywhere; text-wrap: pretty; }
  .meta > :global(.icon) { vertical-align: -2px; margin-right: 4px; }
  .meta.warn { color: var(--warn); }
  .lv { display: inline-flex; align-items: center; gap: 2px; font-weight: 600; color: var(--text); margin-right: 5px; }
  .lv::after { content: '·'; margin-left: 5px; color: var(--faint); font-weight: 400; }
  .lv.tone-live :global(.icon) { color: var(--live); }
  .lv.tone-warn { color: var(--warn); }
  .lv.tone-bad { color: var(--bad); }
  .play { display: flex; align-items: center; gap: 5px; font-size: var(--fs-meta); color: var(--muted); min-width: 0; }
  .play :global(.icon) { color: var(--live); flex: none; }
  .play span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .fc { font-size: var(--fs-meta); color: var(--faint); font-variant-numeric: tabular-nums; }
  .off .name { color: var(--muted); }
  .act {
    display: inline-flex; align-items: center; justify-content: center; gap: 7px; height: 34px; padding: 0 12px; border-radius: 11px; flex: none;
    background: var(--raised); font-weight: 500; font-size: 13px; white-space: nowrap;
  }
  .act:hover:not(:disabled) { background: var(--raised-hover); }
  .act:disabled { opacity: .5; cursor: default; }
  .act.wake { background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--live); }
  .act.on { background: var(--accent); color: var(--accent-text); }
  .act[aria-busy='true'] { opacity: .6; }
  .acc { list-style: none; padding: 8px 0 0; margin-top: 12px; border-top: 1px solid var(--line); display: grid; gap: 2px; }
  .acc li { min-width: 0; }
  /* a narrow card: the action under the name, with the phone's other actions beside it */
  @container (max-width: 345px) {
    .head { flex-wrap: wrap; }
    .head:has(.act) .open { flex-basis: 100%; }
    .act { flex: 1; }
  }

  /* this computer: a band, its accessories beside it once there is room */
  .v-self { padding: 16px 18px; }
  .v-self .name { font-size: 17px; }
  /* a card with a row to itself lies down: its accessories beside it */
  @container (min-width: 560px) {
    .v-self:not(.long), .v-card:not(.long) { flex-direction: row; align-items: center; gap: 22px; }
    .v-self:not(.long) .head, .v-card:not(.long) .head { flex: 1 1 46%; min-width: 290px; }
    .v-self:not(.long) .acc, .v-card:not(.long) .acc { flex: 1 1 56%; margin: 0; padding: 0 0 0 22px; border-top: 0; border-left: 1px solid var(--line); grid-template-columns: repeat(auto-fill, minmax(190px, 1fr)); gap: 2px 14px; }
    /* a long name keeps the whole width: its accessories go under it, side by side */
    .v-self.long .acc, .v-card.long .acc { grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 2px 14px; }
  }

  /* offline: smaller, outlined, out of the way */
  .v-quiet { padding: 9px 12px; background: transparent; border-color: var(--line); border-radius: min(var(--hp-r, 16px), 16px); }
  .v-quiet .name { font-size: var(--fs-body); font-weight: 500; }
  .v-quiet .act { height: 30px; padding: 0 10px; border-radius: 9px; }
  .v-quiet .acc { margin-top: 8px; padding-top: 6px; }

  .dropl {
    position: absolute; inset: 0; display: grid; place-content: center; grid-auto-flow: column; gap: 6px; align-items: center;
    border-radius: inherit; background: color-mix(in srgb, var(--bg) 70%, transparent); color: var(--live); font-weight: 500; pointer-events: none;
  }
</style>
