<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Permissions and work, on another Windows PC's page: what that PC may do here (set here), what this one may do there
  // (that PC decides; this one can ask), and which device does each feature's work (PROTOCOL 65, 61). The one place for
  // all three: Voice, Meetings and Permissions link here (openAccess).
  import { onDestroy, onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import PermRows from './PermRows.svelte';
  import WorkSettings from './WorkSettings.svelte';
  import { accessLine, askAccess, askedText, getAccess, thereRows, type Access } from '../lib/access';
  import { nameOf } from '../lib/devices';
  import { loadPaired, pairedState, setPerm } from '../lib/paired.svelte';
  import { permNames, permRows, permSummary } from '../lib/perms';
  import { host } from '../lib/session.svelte';
  import { reduced, toast, ui } from '../lib/ui.svelte';
  import type { Device } from '../lib/types';

  let { d }: { d: Device } = $props();
  const id = $derived(d.id), name = $derived(nameOf(d) || 'the other PC');
  const paired = $derived(pairedState.list?.find((p) => p.id === d.id));
  const mine = $derived(paired ? permRows(permNames(pairedState.perms, paired.perms), paired.perms, { pc: true, here: host.here, win: true }) : []);
  let a = $state<Access | null>(null), gone = $state(false), asking = $state(''), mark = $state('');
  let open = $state({ here: false, there: false, work: true });
  let root = $state<HTMLElement>(), timer: ReturnType<typeof setInterval> | undefined;

  const load = () => {
    const at = id;
    return getAccess(at).then((x) => { if (at === id) { a = x; gone = !x; } }).catch((e) => { if (at === id && !a) { if ((e as { status?: number }).status === 404) gone = true; else a = { state: 'away', name, perms: {}, error: (e as Error).message }; } });
  };
  $effect(() => { void id; a = null; gone = false; load(); });
  onMount(() => { if (!pairedState.list) loadPaired(); timer = setInterval(() => { if (open.there && !asking && !document.hidden) load(); }, 10000); });
  onDestroy(() => clearInterval(timer));

  // asked for from elsewhere: a refusal (its permission), or a page that links here ('work', 'there')
  $effect(() => {
    const to = ui.access;
    if (!to || !root) return;
    if (to !== 'work' && to !== 'there' && !a && !gone) return; // its row comes with the list
    ui.access = '';
    const part = to === 'work' ? 'work' : 'there';
    open[part] = true;
    mark = part === to ? '' : to;
    setTimeout(() => (root?.querySelector(`[data-perm="${CSS.escape(to)}"]`) ?? root?.querySelector(`[data-part="${part}"]`))?.scrollIntoView({ block: 'center', behavior: reduced() ? 'auto' : 'smooth' }), 260);
  });

  async function ask(perm: string) {
    asking = perm;
    try { toast(askedText(await askAccess(id, perm), name, perm)); } catch (e) { toast((e as Error).message, { error: true }); } finally { asking = ''; }
    load();
  }
</script>

{#snippet head(part: 'here' | 'there' | 'work', icon: string, title: string, sub: string)}
  <button type="button" class="row head press" data-part={part} aria-expanded={open[part]} onclick={() => (open[part] = !open[part])}>
    <Icon name={icon} /><span class="grow"><b>{title}</b>{#if sub}<small>{sub}</small>{/if}</span>
    <span class="chev" class:on={open[part]}><Icon name="chevron_down" size={16} /></span>
  </button>
{/snippet}

<section class="acc" bind:this={root} aria-label={`Permissions and work: ${name}`}>
  <h3 class="label">Permissions and work</h3>
  <div class="group">
    {#if paired}
      {@render head('here', 'shield', `What ${name} may do on ${host.here}`, permSummary(mine))}
      {#if open.here}
        <div class="body" transition:slide={{ duration: reduced() ? 0 : 220 }}>
          <PermRows rows={mine} {name} pc onset={(perm, v) => setPerm(paired, perm, v)} />
        </div>
      {/if}
    {/if}
    {#if !gone}
    {@render head('there', 'swap', `What ${host.here} may do on ${name}`, accessLine(a, host.here))}
    {#if open.there && a?.state === 'ok'}
      <div class="body" transition:slide={{ duration: reduced() ? 0 : 220 }}>
        <PermRows rows={thereRows(a, host.here)} {name} pc onask={ask} {asking} {mark} />
        <p class="hint">Only {name} can change these. Asking shows a question on its screen, and someone there answers it.</p>
      </div>
    {/if}
    {/if}
    {@render head('work', 'server', 'Which device does the work', '')}
    {#if open.work}<div class="body" transition:slide={{ duration: reduced() ? 0 : 220 }}><WorkSettings at="device" /></div>{/if}
  </div>
</section>

<style>
  .label { padding: 4px 4px 6px; }
  .head { width: 100%; text-align: left; border-radius: 0; }
  .head:hover { background: var(--raised); }
  .head b { font-weight: 500; display: block; }
  .head small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.35; }
  .head :global(.icon) { color: var(--muted); }
  .chev { display: grid; transition: transform var(--dur-smooth) var(--ease-smooth); }
  .chev.on { transform: rotate(180deg); }
  .body { padding: 0 14px 12px; }
  .hint { padding-top: 6px; }
</style>
