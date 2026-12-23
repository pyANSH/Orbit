<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Agents on other machines (docs/PROTOCOL.md 46): a server, cloud VM or second laptop of your tailnet runs
  // `orbit mcp --remote <this PC>` and reaches you through this Orbit. Add one (a one-time code), switch what it may
  // do, remove it (its token stops working at once).
  import { onDestroy, onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import HoldButton from './HoldButton.svelte';
  import { ago } from '../lib/devices';
  import { hookCommand, mcpCommand, remoteAgents, scopeLine, type RemoteList } from '../lib/remoteagents';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';
  import { away, watchAway } from '../lib/away.svelte'; // 5.1: agent machines reach this PC through Tailscale only
  import { NEEDS_TS } from '../lib/homefirst';

  let list = $state<RemoteList | null>(null), busy = $state(false), adding = $state(false), ring = $state(false), notes = $state(false);
  let poll = 0;
  const load = () => remoteAgents.list().then((l) => (list = l)).catch(() => { /* an older Orbit */ });
  onMount(() => { load(); watchAway(); });
  const tsOff = $derived(away.on === false);
  onDestroy(() => clearInterval(poll));
  // while a code is shown, look for the machine that uses it
  $effect(() => {
    clearInterval(poll);
    if (list?.code) poll = window.setInterval(load, 2000);
  });
  async function run(f: () => Promise<unknown>, msg = '') {
    busy = true;
    try { await f(); if (msg) toast(msg); await load(); } catch (e) { toast((e as Error).message, { error: true }); }
    finally { busy = false; }
  }
  const copy = (v: string) => navigator.clipboard.writeText(v).then(() => toast('Copied'), () => toast('Couldn’t copy. Select the command and copy it by hand.', { error: true }));
  const showCode = () => run(async () => { await remoteAgents.code(ring, notes); adding = false; });
</script>

<div class="row col" id="s-n-remote"><Icon name="server" /><span class="grow">Agents on other machines<small>An agent on a server, cloud VM, laptop or Raspberry Pi on your Tailscale network can reach you through {host.here}.</small>{#if tsOff}<small class="nt">{NEEDS_TS}: turn on Away from home in Settings → Connections.</small>{/if}<small>That machine needs only the <span class="mono">orbit</span> program and your Tailscale account. Its token works only from there, and only for messages{list?.agents.length ? '' : `. It can’t control ${host.here}, its files or your phone`}.</small></span>
  {#if !list?.code && !adding}
    <button type="button" class="btn sm press" disabled={busy || !list || list.agents.length >= list.max || tsOff} title={tsOff ? NEEDS_TS : undefined} onclick={() => (adding = true)}><Icon name="plus" size={14} />Add a machine</button>
  {/if}
  {#if adding}
    <div class="box">
      <label class="ck"><input type="checkbox" bind:checked={ring} /> Can ring my phone (<span class="mono">call_me</span>)</label>
      <label class="ck"><input type="checkbox" bind:checked={notes} /> Can read and write Orbithread Notes</label>
      <small>Messages, questions, reports, alerts, island cards and hook approvals are always allowed. It never gets {host.here}’s files, screen, clipboard, texts or devices.</small>
      <div class="acts"><button type="button" class="btn sm primary press" disabled={busy} onclick={showCode}>Show the code</button><button type="button" class="btn sm press" onclick={() => (adding = false)}>Cancel</button></div>
    </div>
  {:else if list?.code}
    {@const c = list.code}
    <div class="box">
      <small>Run this on the other machine. The code works once, for 10 minutes.</small>
      <div class="cmd"><code class="mono">{c.command}</code><button type="button" class="ib sm press" aria-label="Copy the command" title="Copy" onclick={() => copy(c.command)}><Icon name="copy" size={15} /></button></div>
      <small>{scopeLine(c)}</small>
      <div class="acts"><button type="button" class="btn sm press" disabled={busy} onclick={() => run(remoteAgents.dropCode)}>Cancel</button></div>
    </div>
  {/if}
  {#each list?.agents || [] as a (a.id)}
    <div class="ra">
      <div class="top"><Icon name="server" size={16} /><span class="grow"><b>{a.name}</b><small>{[a.lastUsed ? `used ${ago(a.lastUsed)}` : 'not used yet', a.host].filter(Boolean).join(' · ')}</small></span>
        <HoldButton cls="ib sm" label={`remove ${a.name}`} onconfirm={() => run(() => remoteAgents.remove(a.id), `${a.name} removed`)}><Icon name="trash" size={15} /></HoldButton></div>
      <div class="sw"><span class="grow">Can ring my phone</span>
        <button type="button" class="switch" role="switch" aria-checked={a.ring} aria-label={`${a.name} may ring my phone`} disabled={busy} onclick={() => run(() => remoteAgents.patch(a.id, { ring: !a.ring }))}></button></div>
      <div class="sw"><span class="grow">Can use Orbithread Notes</span>
        <button type="button" class="switch" role="switch" aria-checked={a.notes} aria-label={`${a.name} may use Orbithread Notes`} disabled={busy} onclick={() => run(() => remoteAgents.patch(a.id, { notes: !a.notes }))}></button></div>
      {#if list?.host}<small class="hint">There: <span class="mono">{mcpCommand(list.host)}</span> · <span class="mono">{hookCommand(list.host)}</span></small>{/if}
    </div>
  {/each}
</div>

<style>
  .nt { color: var(--muted); font-weight: 500; }
  .row.col { flex-wrap: wrap; }
  .box, .ra { flex: 1 1 100%; display: grid; gap: 6px; padding: 8px 0 4px 32px; }
  .ck { display: flex; align-items: center; gap: 8px; font-size: 13px; }
  .acts { display: flex; gap: 6px; }
  .cmd { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .cmd code { flex: 1; min-width: 0; overflow-wrap: anywhere; font-size: 12.5px; padding: 6px 8px; border-radius: 8px; background: var(--fill, rgba(127, 127, 127, .12)); }
  .top, .sw { display: flex; align-items: center; gap: 10px; min-width: 0; }
  .top .grow small { display: block; color: var(--muted); }
  .sw { padding-left: 26px; font-size: 13px; }
  .hint { padding-left: 26px; color: var(--muted); overflow-wrap: anywhere; }
  .switch:disabled { opacity: .5; cursor: default; }
</style>
