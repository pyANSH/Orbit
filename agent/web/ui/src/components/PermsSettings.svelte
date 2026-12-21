<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Permissions: everything every paired phone and PC may do on this computer, in one place. Per device:
  // the trust levels as a quick "set all" row (PATCH {trust}), then every permission (lib/perms.ts, AllPerms order)
  // with allow / ask / deny (PATCH {perms: {name: decision}}, one at a time). Above them, this computer's own OS
  // privacy permissions where the OS has them (macOS Accessibility, Screen Recording; Windows microphone,
  // notifications: GET /api/os/perms), each with a button to its settings page. With two or more devices, a row sets
  // one level on all of them. Opening this section from Quick start / the palette, or changing anything here, ticks
  // Quick start's "Set all permissions at once".
  import { onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { api, enc, post } from '../lib/api';
  import { KIND_ICON, KIND_LABEL, TRUST_TEXT, trustHint } from '../lib/devices';
  import { levelOf, pairedState, setPerm, setTrust } from '../lib/paired.svelte';
  import { DECISIONS, DECISION_TEXT, normOSPerms, permNames, permRows, permSummary, type OSPerm } from '../lib/perms';
  import { host } from '../lib/session.svelte';
  import { markDone, reduced, toast, ui } from '../lib/ui.svelte';
  import type { Paired } from '../lib/types';

  const ms = (n: number) => (reduced() ? 0 : n);
  const isPC = (p: Paired) => !!p.agent || ['pc', 'laptop', 'server'].includes(p.kind || '');
  // the first device starts open when the section was asked for (Quick start, the palette)
  let open = $state<string[]>([]);
  let opened = false;
  $effect(() => {
    const l = pairedState.list;
    if (opened || !l?.length) return;
    opened = true;
    if (ui.sheetArg === 'perms') open = [l[0].id];
  });
  const toggle = (id: string) => { open = open.includes(id) ? open.filter((x) => x !== id) : [...open, id]; };

  let os = $state<OSPerm[] | null>(null);
  const loadOS = () => api('/api/os/perms').then((r) => (os = normOSPerms(r.perms))).catch(() => (os = []));
  async function openOS(p: OSPerm) {
    try { await post(`/api/os/perms/${enc(p.id)}/open`, {}); toast(`Turn on Orbithread under ${p.label}, then come back here`); }
    catch (e) { toast((e as Error).message, { error: true }); }
  }
  const done = () => markDone('perms');
  // every paired device to one trust level at once
  let allBusy = $state(false);
  async function setEvery(l: 'full' | 'control' | 'ask') {
    const list = pairedState.list || [];
    allBusy = true;
    try { for (const p of list) if (levelOf(p) !== l) await setTrust(p, l); done(); }
    finally { allBusy = false; }
  }
  const everyLevel = $derived.by(() => {
    const ls = (pairedState.list || []).map(levelOf);
    return ls.length && ls.every((l) => l === ls[0]) ? ls[0] : null;
  });
  const OS_ICON: Record<string, string> = { screen: 'monitor', accessibility: 'pointer', mic: 'mic', notifications: 'bell',
    automation: 'power', bluetooth: 'bluetooth', localnet: 'wifi', fulldisk: 'moon' };
  onMount(() => {
    if (ui.sheetArg === 'perms') done();
    loadOS();
    // back from System Settings: check again
    const back = () => { if (document.visibilityState === 'visible' && os?.some((p) => !p.granted)) loadOS(); };
    addEventListener('focus', back);
    return () => removeEventListener('focus', back);
  });
</script>

{#if os?.length}
  <div class="group" id="s-perms-os">
    {#each os as p (p.id)}
      <div class="row"><Icon name={OS_ICON[p.id] || 'shield'} />
        <span class="grow"><b>{p.label}</b><small>{p.why}{p.granted || p.unknown ? '' : `. Not allowed on ${host.here} yet.`}</small></span>
        {#if p.granted}<span class="ok"><Icon name="check" size={14} stroke={3} />On</span>
        {:else}<button type="button" class="btn sm primary press" onclick={() => openOS(p)}>Open {host.mac ? 'System Settings' : 'Settings'}</button>{/if}
      </div>
    {/each}
  </div>
{/if}

<div class="group" id="s-perms-devices">
  {#if !pairedState.list}<div class="row"><span class="spin"></span></div>
  {:else if !pairedState.list.length}<div class="row"><small>Nothing is paired yet. Pair a phone or PC, then choose what it can do here.</small></div>
  {:else if pairedState.list.length > 1}
    <div class="row every">
      <span class="grow"><b>All devices</b><small>{everyLevel ? trustHint(everyLevel, host.here) : 'Your devices have different levels. Pick one to use it on all of them.'}</small></span>
      <div class="seg" role="group" aria-label="Set every permission of every device">
        {#each ['full', 'control', 'ask'] as const as l (l)}
          <button type="button" aria-pressed={everyLevel === l} disabled={allBusy} onclick={() => setEvery(l)}>{TRUST_TEXT[l][0]}</button>
        {/each}
      </div>
    </div>
  {/if}
  {#each pairedState.list || [] as p (p.id)}
    {@const lv = levelOf(p)}
    {@const rows = permRows(permNames(pairedState.perms, p.perms), p.perms, { pc: isPC(p), here: host.here })}
    {@const on = open.includes(p.id)}
    <div class="pd">
      <button type="button" class="row head press" aria-expanded={on} aria-controls={`pm-${p.id}`} onclick={() => toggle(p.id)}>
        <Icon name={KIND_ICON[p.kind || ''] || 'other'} />
        <span class="grow"><b>{p.name}</b><small>{KIND_LABEL[p.kind || ''] || 'Device'} · {TRUST_TEXT[lv][0]} · {permSummary(rows)}</small></span>
        <span class="chev" class:on><Icon name="chevron_down" size={16} /></span>
      </button>
      {#if on}
        <div class="body" id={`pm-${p.id}`} transition:slide={{ duration: ms(220) }}>
          <div class="all">
            <span class="lbl">Set all</span>
            <div class="seg" role="group" aria-label={`Set every permission of ${p.name}`}>
              {#each ['full', 'control', 'ask'] as const as l (l)}
                <button type="button" aria-pressed={lv === l} onclick={() => { setTrust(p, l); done(); }}>{TRUST_TEXT[l][0]}</button>
              {/each}
            </div>
            <small>{lv === 'custom' ? 'Custom: set for each permission below. Pick a level to replace them all.' : trustHint(lv, host.here)}</small>
          </div>
          <ul class="perms">
            {#each rows as r, k (r.name)}
              {#if r.other && !rows[k - 1]?.other}<li class="sep">Rarely needed for {isPC(p) ? 'a PC' : 'a phone'}</li>{/if}
              <li class="pm" class:other={r.other}>
                <span class="ic"><Icon name={r.text.icon} size={15} /></span>
                <span class="grow"><b>{r.text.label}</b>{#if r.text.hint}<small>{r.text.hint}</small>{/if}</span>
                <div class="seg sm" role="group" aria-label={`${r.text.label} for ${p.name}`}>
                  {#each DECISIONS as d (d)}
                    <button type="button" class={d} aria-pressed={r.value === d} onclick={() => { if (r.value !== d) { setPerm(p, r.name, d); done(); } }}>{DECISION_TEXT[d]}</button>
                  {/each}
                </div>
              </li>
            {/each}
          </ul>
        </div>
      {/if}
    </div>
  {/each}
</div>
<p class="hint foot">Ask shows a prompt on {host.here} each time, with “Always allow”. You can always do everything from this window.</p>

<style>
  .row b, .pm b { font-weight: 500; display: block; }
  .row :global(.icon) { color: var(--muted); }
  .ok { display: inline-flex; align-items: center; gap: 4px; font-size: 12px; font-weight: 600; color: var(--live); }
  .ok :global(.icon) { color: var(--live) !important; }
  .pd + .pd { border-top: 1px solid var(--line); }
  .head { width: 100%; text-align: left; border-radius: 0; }
  .head:hover { background: var(--raised); }
  .chev { display: grid; transition: transform var(--dur-smooth) var(--ease-smooth); }
  .chev.on { transform: rotate(180deg); }
  .body { display: grid; gap: 8px; padding: 0 14px 12px; }
  .all { display: grid; grid-template-columns: auto 1fr; align-items: center; gap: 6px 10px; padding: 8px 10px; border-radius: 12px; background: var(--raised); }
  .all .seg { justify-self: start; }
  .all small { grid-column: 1 / -1; color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .lbl { font-size: var(--fs-meta); font-weight: 600; color: var(--muted); }
  .perms { list-style: none; padding: 0; margin: 0; display: grid; }
  .pm { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 10px; padding: 8px 0; }
  .pm + .pm { border-top: 1px solid var(--line); }
  .pm .grow { flex: 1 1 160px; min-width: 0; }
  .pm small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.35; }
  .pm.other { opacity: .7; }
  .sep { padding: 10px 0 2px; font-size: 11.5px; font-weight: 600; color: var(--faint); letter-spacing: .02em; }
  .ic { flex: none; display: grid; place-items: center; width: 28px; height: 28px; border-radius: 9px; background: var(--raised); color: var(--muted); }
  .seg.sm > button { min-height: 26px; padding: 0 9px; font-size: 12px; }
  .seg > button.allow[aria-pressed='true'] { color: var(--live); }
  .seg > button.deny[aria-pressed='true'] { color: var(--danger); }
  .every { flex-wrap: wrap; gap: 8px 12px; border-bottom: 1px solid var(--line); }
  .every .grow { flex: 1 1 200px; }
  .every small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.35; }
  .foot { padding: 2px 4px 0; }
</style>
