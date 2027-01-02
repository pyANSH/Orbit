<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // In-dashboard call card: mirrors the native call island (docs/REDESIGN.md 6.1) from `call` events — one surface
  // that morphs through ringing → answering → active → ended. The call's audio stays on the phone.
  import Icon from './Icon.svelte';
  import { fmtMs, initialOf } from '../lib/core';
  import { callAct, extra, now } from '../lib/store.svelte';
  import type { Call } from '../lib/types';

  let { call, compact = false, privateMode = false }: { compact?:boolean; call: Call & { endedAt?: number }; privateMode?: boolean } = $props();

  const who = $derived(privateMode ? 'Phone call' : call.name || call.number || 'Unknown caller');
  const since = $derived(Date.parse(call.since || ''));
  const elapsed = $derived(Number.isFinite(since) ? fmtMs(Math.max(0, (call.endedAt ?? extra.tick) - since - (call.endedAt ? 0 : Date.now() - now()))) : '');
  const state = $derived(call.endedAt ? 'ended' : call.state);
  const line = $derived(
    state === 'ringing' ? `Incoming call · ${privateMode ? 'phone' : call.phoneName || 'phone'}`
      : state === 'answering' ? 'Answering…'
        : state === 'ended' ? `Call ended${elapsed ? ` · ${elapsed}` : ''}`
          : `${elapsed} · on ${privateMode ? 'phone' : call.phoneName || 'phone'}`,
  );
</script>

<section class="call s-{state}" class:compact aria-label={privateMode ? 'Phone call' : 'Call with '+who} aria-live="polite">
  <div class="av" class:sweep={state === 'answering'}>
    <span>{initialOf(who)}</span>
  </div>
  <div class="tx">
    <b>{who}</b>
    <small>{line}</small>
  </div>
  <div class="acts">
    {#if state === 'ringing'}
      <button type="button" class="btn sm danger press" onclick={() => callAct(call.phoneId, 'decline')}><Icon name="call_end" size={15} />Decline</button>
      <button type="button" class="btn sm answer press" onclick={() => callAct(call.phoneId, 'answer')}>
        <Icon name="call" size={15} />{compact ? 'Answer' : 'Answer on phone'}
      </button>
    {:else if state === 'ended'}
      {#if call.number}<button type="button" class="btn sm press" onclick={() => callAct(call.phoneId, 'dial', { number: call.number })}><Icon name="call" size={15} />Call back</button>{/if}
    {:else}
      <button type="button" class="ib sm end press" onclick={() => callAct(call.phoneId, 'hangup')} aria-label="End call" title="End call"><Icon name="call_end" size={16} /></button>
    {/if}
  </div>
</section>

<style>
  .call {
    display: flex; flex-wrap: wrap; align-items: center; gap: 12px; padding: 10px 10px 10px 12px; border-radius: var(--r-island);
    background: var(--raised); border: 1px solid var(--line); box-shadow: 0 12px 30px -16px #000;
  }
  .compact { flex-wrap:nowrap; gap:8px; padding:5px 8px; }
  .compact .tx { flex:1; }
  .compact .tx small { white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
  .compact .acts { flex:none; }
  @media (width<510px) {
    .compact .av { display:none; }
    .compact .btn { gap:3px; padding-inline:7px; }
  }
  .s-ringing { border-color: color-mix(in srgb, var(--live) 45%, var(--line)); }
  .s-ended { opacity: .75; }
  .av { position: relative; display: grid; place-items: center; width: 40px; height: 40px; border-radius: 50%; background: var(--surface); font-weight: 600; flex: none; }
  .av::after { content: ''; position: absolute; inset: -3px; border-radius: 50%; border: 2px solid var(--live); opacity: 0; }
  .s-ringing .av::after { animation: pulse 1.4s ease-out infinite; }
  .s-active .av::after { opacity: .8; }
  .av.sweep::after { opacity: 1; border-color: var(--live) transparent transparent transparent; animation: spin .9s linear infinite; }
  @keyframes pulse { 0% { transform: scale(.9); opacity: .9; } 100% { transform: scale(1.35); opacity: 0; } }
  @keyframes spin { to { transform: rotate(360deg); } }
  .tx { flex: 1 1 150px; min-width: 0; display: grid; }
  .tx b { font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .tx small { color: var(--muted); font-size: var(--fs-meta); }
  .acts { display: flex; flex: 1 0 auto; justify-content: flex-end; align-items: center; gap: 6px; }
  .answer { background: var(--live); color: var(--accent-text); }
  .end { background: var(--danger); color: #fff; }
  .end:hover:not(:disabled) { background: color-mix(in srgb, var(--danger) 85%, #000); color: #fff; }
</style>
