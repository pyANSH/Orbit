<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // First-run setup, page 1 (docs/NOTES.md 5.1): the AI coding agents found on this PC that Orbit's hooks aren't in yet
  // (GET /api/setup/agents), each pre-checked, and one "Yes, connect" (POST /api/setup/agents). That button is the
  // only thing that writes an agent's settings file: Continue and Later never do. Nothing found: nothing shows.
  import { onMount } from 'svelte';
  import { api, post } from '../../lib/api';

  type Agent = { id: string; name: string; connected: boolean };
  type Result = { id: string; name: string; ok: boolean; message: string };
  let agents = $state<Agent[]>([]), on = $state<Record<string, boolean>>({});
  let busy = $state(false), err = $state(''), results = $state<Result[] | null>(null);
  const todo = $derived(agents.filter((a) => !a.connected));
  const picked = $derived(todo.filter((a) => on[a.id]).map((a) => a.id));
  onMount(() => {
    api<{ agents: Agent[] }>('/api/setup/agents').then((r) => {
      agents = r.agents || [];
      for (const a of agents) if (!a.connected) on[a.id] = true;
    }).catch(() => {});
  });
  async function connect() {
    busy = true;
    err = '';
    try { results = (await post<{ results: Result[] }>('/api/setup/agents', { agents: picked })).results; } catch (e) { err = (e as Error).message; }
    busy = false;
  }
</script>

{#if todo.length || results}
  <section class="agents" id="setup-agents">
    <h2>AI coding agents</h2>
    <div class="card">
      {#if results}
        {#each results as r (r.id)}
          <p class="res" class:bad={!r.ok}><b>{r.name}</b> {r.ok ? 'connected' : 'not connected'}<small>{r.message}</small></p>
        {/each}
      {:else}
        <p class="why">Orbithread found these on this PC. Connect them and they can ask you, call your phone and tell you when they finish. Orbithread adds its hooks to each one's settings file and keeps a copy of the old one.</p>
        {#each todo as a (a.id)}
          <label class="row"><input type="checkbox" bind:checked={on[a.id]} /> {a.name}</label>
        {/each}
        <div class="go">
          <button type="button" class="btn sm primary press" disabled={busy || !picked.length} onclick={connect}>{busy ? 'Connecting…' : 'Yes, connect'}</button>
          <small>Or later: Settings → AI agents.</small>
        </div>
        {#if err}<p class="err" role="alert">{err}</p>{/if}
      {/if}
    </div>
  </section>
{/if}

<style>
  .agents { width: 100%; display: grid; gap: 8px; text-align: left; }
  h2 { font-size: var(--fs-label); font-weight: 600; }
  .card { width: 100%; border-radius: var(--r-card); background: var(--surface); padding: 12px 14px; display: grid; gap: 8px; }
  .why, small { color: var(--muted); font-size: 12.5px; line-height: 1.5; }
  .row { display: flex; gap: 10px; align-items: center; cursor: pointer; }
  .go { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; }
  .res { display: grid; gap: 2px; }
  .res.bad b { color: var(--bad, #e5484d); }
  .err { color: var(--bad, #e5484d); font-size: 12.5px; }
</style>
