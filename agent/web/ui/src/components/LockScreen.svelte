<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // App lock (PROTOCOL 19.4): PIN pad or Windows Hello (Touch ID on a Mac, host.hello); wrong PINs back off (429 → countdown); a PIN shorter than
  // 6 digits must be replaced right after unlocking ("change" view).
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { api, type ApiError } from '../lib/api';
  import { countdown, pinShaped, validNewPin } from '../lib/core';
  import { unlockHello, unlockPin } from '../lib/lock';
  import { dead, host, session, start } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';

  let pin = $state(''), pin2 = $state(''), busy = $state(false), noHello = $state(false), helloBusy = $state(false);
  let waitUntil = $state(0), left = $state(0), shake = $state(0), input = $state<HTMLInputElement>(), input2 = $state<HTMLInputElement>();
  let padTo: 'pin' | 'pin2' = 'pin';
  const change = $derived(session.lockView === 'change');
  const msg = (m: string) => { session.lockMsg = m; };

  function wait() {
    const step = () => {
      left = (waitUntil - Date.now()) / 1000;
      if (left <= 0) { waitUntil = 0; msg(''); input?.focus(); return; }
      msg(`Too many wrong PINs. Try again in ${countdown(left)}.`);
      setTimeout(step, 1000);
    };
    step();
  }

  async function afterUnlock(r: { mustChangePin?: boolean }) {
    if (r?.mustChangePin || session.mustChangePin) {
      session.mustChangePin = true;
      session.lockView = 'change';
      msg('');
      pin = '';
      input?.focus();
      return;
    }
    start();
  }

  async function hello() {
    if (helloBusy) return;
    helloBusy = true;
    msg('');
    const r = await unlockHello();
    helloBusy = false;
    if (r.ok) return afterUnlock(r);
    if (r.noHello) noHello = true;
    if (r.dead) return dead();
    msg(r.msg);
    input?.focus();
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (Date.now() < waitUntil || busy) return;
    const p = pin.trim();
    if (change) {
      if (!validNewPin(p)) { msg('A PIN is 6–16 digits.'); shake++; return input?.focus(); }
      if (p !== pin2.trim()) { msg('The two PINs don’t match.'); shake++; return input2?.focus(); }
      busy = true;
      try {
        await api('/api/app/lock', { method: 'PUT', body: { mode: session.lockMode || 'pin', pin: p }, raw: true });
        session.mustChangePin = false;
        toast('New PIN saved');
        start();
      } catch (err) {
        if ((err as ApiError).status === 409 && session.lockMode === 'hello') {
          try {
            await api('/api/app/lock', { method: 'PUT', body: { mode: 'pin', pin: p }, raw: true });
            session.lockMode = 'pin';
            session.mustChangePin = false;
            toast(host.hello ? `New PIN saved · ${host.hello} isn’t available, so the PIN unlocks Orbithread` : 'New PIN saved · the PIN unlocks Orbithread');
            start();
          } catch (e2) { msg((e2 as Error).message); }
        } else msg((err as Error).message);
      }
      busy = false;
      return;
    }
    if (!pinShaped(p)) { msg('Enter your PIN (digits only).'); shake++; return input?.focus(); }
    busy = true;
    const r = await unlockPin(p);
    busy = false;
    if (r.ok) return afterUnlock(r);
    if (r.dead) return dead();
    pin = '';
    shake++;
    if (r.wait) { waitUntil = Date.now() + r.wait; wait(); return; }
    if (r.hello) { noHello = false; msg(r.msg); return hello(); }
    msg(r.msg);
    input?.focus();
  }

  async function lockOff() {
    try {
      await api('/api/app/lock', { method: 'PUT', body: { mode: 'off' }, raw: true });
      session.lockMode = '';
      session.mustChangePin = false;
      toast('Orbithread lock off');
      start();
    } catch (e) { msg((e as Error).message); }
  }

  function pad(dg: string) {
    const cur = padTo === 'pin2' && change ? pin2 : pin;
    const next = dg === 'back' ? cur.slice(0, -1) : cur.length < 16 ? cur + dg : cur;
    if (padTo === 'pin2' && change) pin2 = next; else pin = next;
    (padTo === 'pin2' && change ? input2 : input)?.focus();
  }

  onMount(() => {
    input?.focus();
    if (session.lockMode === 'hello' && !change && document.visibilityState === 'visible') hello();
  });
</script>

<main class="gate">
  <form class="card" onsubmit={submit} novalidate>
    <span class="logo"><Icon name="lock" size={22} /></span>
    <h1>{change ? 'Choose a new PIN' : 'Orbithread is locked'}</h1>
    <p class="muted">{change ? 'PINs now need at least 6 digits. Pick a new one to keep Orbithread locked.' : session.lockMode === 'hello' ? `Use ${host.hello}, or your PIN if ${host.helloShort} isn’t available.` : 'Enter your PIN to open Orbithread.'}</p>
    {#key shake}
      <div class="ins" class:shake={shake > 0}>
        <input bind:this={input} bind:value={pin} onfocus={() => (padTo = 'pin')} class="input mono pin" type="password" inputmode="numeric" maxlength="16"
          autocomplete="off" aria-label={change ? 'New PIN' : 'PIN'} placeholder={change ? 'New PIN (6–16 digits)' : ''} disabled={!!waitUntil} aria-describedby="lock-err" />
        {#if change}
          <input bind:this={input2} bind:value={pin2} onfocus={() => (padTo = 'pin2')} class="input mono pin" type="password" inputmode="numeric" maxlength="16"
            autocomplete="off" aria-label="Repeat the new PIN" placeholder="Repeat" />
        {/if}
      </div>
    {/key}
    <div class="pad" role="group" aria-label="PIN pad">
      {#each ['1', '2', '3', '4', '5', '6', '7', '8', '9'] as k (k)}
        <button type="button" class="press" onclick={() => pad(k)} disabled={!!waitUntil}>{k}</button>
      {/each}
      <button type="button" class="press" onclick={() => pad('back')} aria-label="Delete digit" disabled={!!waitUntil}><Icon name="chevron_left" /></button>
      <button type="button" class="press" onclick={() => pad('0')} disabled={!!waitUntil}>0</button>
      <button type="submit" class="press ok" aria-label={change ? 'Save PIN' : 'Unlock'} disabled={!!waitUntil || busy}><Icon name="check" /></button>
    </div>
    <p id="lock-err" class="err" role="alert">{session.lockMsg}</p>
    {#if !change && session.lockMode === 'hello' && !noHello}
      <button type="button" class="btn wide press" onclick={hello} disabled={helloBusy}><Icon name="scan_face" size={16} />Use {host.hello}</button>
    {/if}
    {#if change}<button type="button" class="btn wide ghost press" onclick={lockOff}>Turn the lock off instead</button>{/if}
  </form>
</main>

<style>
  .gate { min-height: 100vh; display: grid; place-items: center; padding: 24px 16px; }
  .card { width: min(320px, 100%); display: grid; justify-items: center; gap: 12px; text-align: center; }
  .logo { display: grid; place-items: center; width: 52px; height: 52px; border-radius: 18px; background: var(--surface); color: var(--live); }
  h1 { font-size: 20px; font-weight: 600; }
  .muted { font-size: 13px; }
  .ins { display: grid; gap: 8px; width: 100%; }
  .pin { text-align: center; font-size: 20px; letter-spacing: .3em; }
  .shake { animation: shake 380ms ease-out; }
  @keyframes shake { 20% { transform: translateX(-6px); } 40% { transform: translateX(6px); } 60% { transform: translateX(-4px); } 80% { transform: translateX(3px); } }
  .pad { display: grid; grid-template-columns: repeat(3, 64px); gap: 10px; }
  .pad button { height: 52px; border-radius: 16px; background: var(--surface); font-size: 20px; font-weight: 500; display: grid; place-items: center; }
  .pad button:hover:not(:disabled) { background: var(--raised); }
  .pad .ok { background: var(--accent); color: var(--accent-text); }
  .pad button:disabled { opacity: .4; }
  .err { min-height: 18px; }
</style>
