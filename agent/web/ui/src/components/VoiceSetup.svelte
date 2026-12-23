<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One-click voice setup on a Mac (docs/PROTOCOL.md 49.1), in Settings → Voice commands and on setup's permissions
  // page: one button downloads the speech model, asks for the microphone, picks the Mac's own microphone, tests the
  // model on a sample and turns voice on, with a line per step. A failed step says why and retries on its own (and
  // shows the System Settings button when the microphone was turned down). Once ready: where Claude Code is, and
  // Screen & System Audio Recording for meetings, asked only on a click here.
  import { onDestroy, onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { enc, post, api } from '../lib/api';
  import { normOSPerms } from '../lib/perms';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';
  import { mb } from '../lib/voice';
  import { claudeSetupLine, fixLabel, getVoiceSetup, runVoiceSetup, setupShown, setupStarted, type VoiceWithSetup } from '../lib/voicesetup';

  // heading: on setup's permissions page the card comes with a heading of its own
  let { onchange, heading = '' }: { onchange?: () => void; heading?: string } = $props();
  let v = $state<VoiceWithSetup | null>(null), busy = $state(false), screen = $state<boolean | null>(null);
  let timer: ReturnType<typeof setInterval> | undefined;
  let wasRunning = false;

  const load = () => getVoiceSetup().then((x) => {
    v = x;
    const running = !!x.setup?.running;
    if (wasRunning && !running) { onchange?.(); if (x.setup?.ready) loadScreen(); }
    wasRunning = running;
  }).catch(() => {});
  const loadScreen = () => api('/api/os/perms').then((r) => {
    screen = normOSPerms(r.perms).find((p) => p.id === 'screen')?.granted ?? null;
  }).catch(() => {});
  onMount(() => {
    load().then(() => { if (v?.setup?.ready) loadScreen(); });
    timer = setInterval(() => { if (!document.hidden && v?.setup?.running) load(); }, 1000);
  });
  onDestroy(() => clearInterval(timer));

  const s = $derived(v?.setup);

  async function run(step?: string) {
    busy = true;
    try { v = await runVoiceSetup(step); wasRunning = true; } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  async function openPerm(id: string) {
    try { await post(`/api/os/perms/${enc(id)}/open`, {}); } catch (e) { toast((e as Error).message, { error: true }); }
    if (id === 'screen') setTimeout(loadScreen, 1500);
  }
</script>

{#if setupShown(v, host.mac) && s}
  {#if heading}<h2>{heading}</h2>{/if}
  <div class="vs" class:card={!!heading} aria-live="polite">
    {#if s.ready}
      <p class="ok"><Icon name="check" size={14} stroke={3} /> {s.line}</p>
    {:else}
      <p class="t"><Icon name="mic" size={16} /> <b>Set up voice</b></p>
      <small>Say “Orbit, pause” to control {host.here}. One click downloads the speech model ({mb(v!.downloadBytes)}, once), asks
        for the microphone, picks the Mac’s own microphone and tests it. Recognition runs offline; nothing you say leaves {host.here}.</small>
    {/if}
    {#if setupStarted(s)}
      <ol>
        {#each s.steps as st (st.id)}
          <li data-state={st.state}>
            <span class="mk" aria-hidden="true">
              {#if st.state === 'running'}<span class="spin"></span>
              {:else if st.state === 'done'}<Icon name="check" size={12} stroke={3} />
              {:else if st.state === 'failed'}<Icon name="close" size={12} stroke={3} />
              {:else}<span class="dot"></span>{/if}
            </span>
            <span class="grow">{st.label}{#if st.detail}<small class:err={st.state === 'failed'}>{st.detail}</small>{/if}</span>
            {#if st.state === 'failed'}
              {#if st.fix}<button type="button" class="btn sm ghost press" onclick={() => openPerm(st.fix!)}>{fixLabel(st.fix, host.mac)}</button>{/if}
              <button type="button" class="btn sm press" disabled={busy || s.running} onclick={() => run(st.id)}>Retry</button>
            {/if}
          </li>
        {/each}
      </ol>
    {/if}
    {#if !s.ready && !setupStarted(s)}
      <div class="bt"><button type="button" class="btn sm primary press" disabled={busy} onclick={() => run()}>Set up voice</button></div>
    {/if}
    {#if s.ready}
      <div class="opt">
        <span class="grow">Ask Claude<small>{claudeSetupLine(s.claude)}</small></span>
      </div>
      <div class="opt">
        <span class="grow">Meetings<small>Orbithread hears both sides of a call through Screen & System Audio Recording. macOS asks for it the first time you start a meeting.</small></span>
        {#if screen === false}<button type="button" class="btn sm ghost press" onclick={() => openPerm('screen')}>Allow now</button>{/if}
      </div>
    {/if}
  </div>
{/if}

<style>
  .vs { display: grid; gap: 8px; padding: 12px 14px; text-align: left; }
  .t { display: flex; align-items: center; gap: 6px; }
  .ok { display: flex; align-items: center; gap: 6px; color: var(--ok); font-weight: 600; }
  small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; overflow-wrap: anywhere; }
  small.err { color: var(--bad); }
  ol { list-style: none; display: grid; gap: 6px; margin: 0; padding: 0; }
  li, .opt { display: flex; align-items: center; gap: 8px; }
  .grow { flex: 1; min-width: 0; }
  .mk { width: 20px; height: 20px; flex: none; display: grid; place-items: center; border-radius: 50%; color: var(--muted); }
  .mk .spin { width: 12px; height: 12px; }
  li[data-state='done'] .mk { background: var(--ok); color: var(--accent-text); }
  li[data-state='failed'] .mk { background: color-mix(in srgb, var(--bad) 22%, transparent); color: var(--bad); }
  .dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
  .bt { display: flex; justify-content: flex-end; }
  h2 { font-size: var(--fs-label); font-weight: 600; text-align: left; }
  .card { border-radius: var(--r-card); background: var(--surface); }
</style>
