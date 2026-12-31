<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Permissions and work, on another Windows PC's page: what that PC may do here (set here), what this one may do there
  // (that PC decides; this one can ask) (PROTOCOL 65). Permissions and refusals link here (openAccess). Which device does
  // the work is chosen in one place, Settings → Processing device (PROTOCOL 61); a row leads there.
  import { onDestroy, onMount, tick } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import PermRows from './PermRows.svelte';
  import { accessLine, askAccess, askedText, getAccess, thereRows, type Access } from '../lib/access';
  import { nameOf } from '../lib/devices';
  import { loadPaired, pairedState, setPerm } from '../lib/paired.svelte';
  import { permNames, permRows, permSummary } from '../lib/perms';
  import { host } from '../lib/session.svelte';
  import { openSheet, reduced, toast, ui } from '../lib/ui.svelte';
  import type { Device } from '../lib/types';

  let { d, running = true, onCommands }: { d: Device; running?:boolean; onCommands?: (allowed: boolean) => void } = $props();
  const id = $derived(d.id), name = $derived(nameOf(d) || 'the other PC');
  const paired = $derived(pairedState.list?.find((p) => p.id === d.id));
  const mine = $derived(paired ? permRows(permNames(pairedState.perms, paired.perms), paired.perms, { pc: true, here: host.here, win: true }) : []);
  let a = $state<Access | null>(null), gone = $state(false), asking = $state(''), mark = $state('');
  let open = $state({ here: false, there: false });
  let root = $state<HTMLElement>();

  $effect(() => { onCommands?.(a?.state !== 'ok' || a.perms.commands !== 'deny'); });
  const ctl = new AbortController();
  const load = () => {
    if (ctl.signal.aborted) return;
    const at = id;
    return getAccess(at, ctl.signal).then((x) => { if (at === id) { a = x; gone = !x; } }).catch((e) => { if (at === id && !a) { if ((e as { status?: number }).status === 404) gone = true; else a = { state: 'away', name, perms: {}, error: (e as Error).message }; } });
  };
  $effect(() => { void id; a = null; gone = false; });
  $effect(() => {
    if (!running) return;
    load();
    const timer = setInterval(() => { if (open.there && !asking && !document.hidden) load(); }, 10000);
    return () => clearInterval(timer);
  });
  onMount(() => { if (!pairedState.list) loadPaired(); });
  onDestroy(() => ctl.abort());

  // asked for from elsewhere: a refusal (its permission), or a page that links here ('there')
  $effect(() => {
    const to = ui.access;
    if (!to || !root) return;
    if (to !== 'there' && !a && !gone) return; // its row comes with the list
    ui.access = '';
    open.there = true;
    mark = to === 'there' ? '' : to;
    tick().then(() => {
      if (!root?.isConnected) return;
      const row = root.querySelector<HTMLElement>(`[data-perm="${CSS.escape(to)}"]`);
      const target = row || root.querySelector<HTMLElement>('[data-part="there"]') || root;
      if (row || target === root) target.tabIndex = -1;
      target.focus({ preventScroll: true });
      target.scrollIntoView({ block: 'center' });
    });
  });

  async function ask(perm: string) {
    asking = perm;
    try { toast(askedText(await askAccess(id, perm), name, perm)); } catch (e) { toast((e as Error).message, { error: true }); } finally { asking = ''; }
    load();
  }
</script>

{#snippet head(part: 'here' | 'there', icon: string, title: string, sub: string)}
  <button type="button" class="row head press" data-part={part} aria-expanded={open[part]} onclick={() => (open[part] = !open[part])}>
    <Icon name={icon} /><span class="grow"><b>{title}</b>{#if sub}<small>{sub}</small>{/if}</span>
    <span class="chev" class:on={open[part]}><Icon name="chevron_down" size={16} /></span>
  </button>
{/snippet}

<section class="acc" bind:this={root} aria-label={`Permissions and work: ${name}`}>
  <h3 class="label">Permissions and work</h3>
  <div class="group">
    {#if !pairedState.list}
      <div class="row head"><span class="grow">What {name} may do on {host.here}<small>Checking permissions…</small></span></div>
    {:else if paired}
      {@render head('here', 'shield', `What ${name} may do on ${host.here}`, permSummary(mine))}
      {#if open.here}
        <div class="body" transition:slide={{ duration: mark || reduced() ? 0 : 220 }}>
          <PermRows rows={mine} {name} pc onset={(perm, v) => setPerm(paired, perm, v)} />
        </div>
      {/if}
    {/if}
    {#if !gone}
    {@render head('there', 'swap', `What ${host.here} may do on ${name}`, accessLine(a, host.here))}
    {#if open.there && a?.state === 'ok'}
      <div class="body" transition:slide={{ duration: mark || reduced() ? 0 : 220 }}>
        <PermRows rows={thereRows(a, host.here)} {name} pc onask={ask} {asking} {mark} />
        <p class="hint">Only {name} can change these. Asking shows a question on its screen, and someone there answers it.</p>
      </div>
    {/if}
    {/if}
    <div class="row"><Icon name="server" /><span class="grow">Which device does the work<small>Dictation, meetings, Claude and agent jobs run on the Processing device.</small></span>
      <button type="button" class="btn sm press" onclick={() => openSheet('settings', 'voice-work')}>Processing device</button></div>
  </div>
</section>

<style>
  .label { padding: 4px 4px 6px; }
  .head { width: 100%; text-align: left; border-radius: 0; }
  button.head:hover { background: var(--raised); }
  .head b { font-weight: 500; display: block; }
  .head small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.35; }
  .head :global(.icon) { color: var(--muted); }
  .chev { display: grid; transition: transform var(--dur-smooth) var(--ease-smooth); }
  .chev.on { transform: rotate(180deg); }
  .body { padding: 0 14px 12px; }
  .hint { padding-top: 6px; }
</style>
