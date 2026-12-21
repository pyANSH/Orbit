<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Add a phone or PC (PROTOCOL 19.2, 20.1b): a one-time code + QR for 5 minutes. The phone scans it (Orbit → Add →
  // Scan QR); on the home network an Android phone or another PC can type the 16-character code (lanCode) instead,
  // which the PC returns whenever its home network listener runs. While it shows, the paired list is watched and the
  // new device celebrated. Without a way in (no confirmed home network, no Tailscale) it says so in home network
  // words, with the button that marks this network as home (5.1).
  import { onMount } from 'svelte';
  import { scale } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { api, post, type ApiError } from '../lib/api';
  import { countdown } from '../lib/core';
  import { loadPaired, pairedState } from '../lib/paired.svelte';
  import { host } from '../lib/session.svelte';
  import { loadDevices } from '../lib/store.svelte';
  import { reduced, toast } from '../lib/ui.svelte';
  import { away, answerHome, loadAway } from '../lib/away.svelte';
  import { askLine } from '../lib/homefirst';

  let { auto = false, onpaired }: { auto?: boolean; onpaired?: (name: string) => void } = $props();

  let code = $state<{ display: string; qr?: string; expiresAt: string; host?: string; dns?: string; lanCode?: string } | null>(null);
  let err = $state(''), busy = $state(false), left = $state(0), total = $state(300), done = $state(''), noWay = $state(false);
  let tick = 0, poll = 0, seen = new Set<string>();

  async function make() {
    busy = true;
    err = '';
    done = '';
    noWay = false;
    try {
      await loadPaired();
      seen = new Set((pairedState.list || []).map((p) => p.id));
      code = await post('/api/pair/code', {});
      total = Math.max(1, (Date.parse(code!.expiresAt) - Date.now()) / 1000);
      run();
    } catch (e) {
      code = null;
      // 503: no way in yet (no confirmed home network, no Tailscale): home network words, the "this is my home
      // network" button, Tailscale as the other way in half a line (5.1)
      noWay = (e as ApiError).status === 503;
      err = noWay ? `Connect ${host.here} to your home Wi-Fi first.` : (e as Error).message;
      if (noWay) loadAway();
    }
    busy = false;
  }
  function run() {
    clearInterval(tick);
    clearTimeout(poll);
    const step = () => {
      left = code ? (Date.parse(code.expiresAt) - Date.now()) / 1000 : 0;
      if (left <= 0) clearInterval(tick);
    };
    step();
    tick = window.setInterval(step, 1000);
    const watch = async () => {
      if (!code || left <= 0) return;
      const list = await loadPaired();
      const fresh = list.find((p) => !seen.has(p.id));
      if (fresh) {
        code = null;
        done = fresh.name;
        toast(`${fresh.name} paired`);
        loadDevices(true);
        onpaired?.(fresh.name);
        return;
      }
      poll = window.setTimeout(watch, 2000);
    };
    poll = window.setTimeout(watch, 2000);
  }
  function cancel() {
    code = null;
    clearInterval(tick);
    clearTimeout(poll);
    api('/api/pair/code', { method: 'DELETE' }).catch(() => {});
  }
  onMount(() => {
    if (auto) make();
    return () => { clearInterval(tick); clearTimeout(poll); };
  });
  const qrOk = (s?: string) => !!s && /^data:image\/png;base64,[A-Za-z0-9+/=]+$/.test(s);
  async function markHome() {
    if (!away.ask) return;
    busy = true;
    const e = await answerHome(away.ask.tag, true);
    busy = false;
    if (e) { err = e; return; }
    setTimeout(make, 1500); // the listener starts, then the code carries the home network
  }
</script>

<div class="pc">
  {#if done}
    <div class="ok" in:scale={{ start: 0.8, duration: reduced() ? 0 : 320 }}>
      <span class="badge"><Icon name="check" size={22} stroke={3} /></span>
      <p><b>{done}</b> is paired.</p>
      <button type="button" class="btn sm press" onclick={make}>Pair another</button>
    </div>
  {:else if code && left > 0}
    <div class="code" in:scale={{ start: 0.94, duration: reduced() ? 0 : 260 }}>
      {#if qrOk(code.qr)}<img class="qr" src={code.qr} alt={`Pairing QR code for ${code.display}`} width="200" height="200" />{/if}
      {#if !code.lanCode}<p class="mono big" aria-label={`Pairing code ${code.display.split('').join(' ')}`}>{code.display}</p>{/if}
      <div class="ttl" aria-hidden="true"><i style:--f={Math.max(0, Math.min(1, left / Math.max(total, 300)))}></i></div>
      <p class="hint">Expires in {countdown(left)} · works once</p>
      <p class="hint">Scan it with Orbithread on your phone: Orbithread → <b>Add</b> → <b>Scan QR</b> (iPhone: the Camera app works too).</p>
      {#if code.lanCode}
        <!-- the home network code (PROTOCOL 20.1b): Android phones and other PCs type it; the iPhone scans only -->
        <div class="typed" id="pair-lancode">
          <small>Or type this code in Orbithread on your Android phone, or on another PC</small>
          <p class="mono lan" aria-label={`Home network code ${code.lanCode.replace(/-/g, '').split('').join(' ')}`}>
            {#each code.lanCode.split('-') as g, k (k)}<span>{g}</span>{/each}
          </p>
        </div>
      {/if}
      {#if code.dns || code.host}<p class="hint">Away from home, type <span class="mono">{code.display}</span> and this PC’s address <span class="mono">{code.dns || code.host}</span>.</p>{/if}
      <button type="button" class="btn sm press" onclick={cancel}><Icon name="close" size={14} />Cancel</button>
    </div>
  {:else}
    <div class="start">
      <span class="qi"><Icon name="qr" size={26} /></span>
      <p class="hint">{code ? 'The code expired. Codes work for 5 minutes and only once.' : 'Show a one-time code, then scan it with Orbithread on your phone, or type it on your phone or another PC.'}</p>
      {#if noWay && away.ask}
        <p role="alert"><b>{askLine(away.ask)}</b> Orbithread pairs your phone over it.</p>
        <button type="button" class="btn primary press" onclick={markHome} disabled={busy}>{#if busy}<span class="spin"></span>{/if}Yes, it’s my home network</button>
      {:else if err}<p class="err" role="alert">{err}</p>{/if}
      {#if noWay}<p class="hint">Or add Tailscale to pair from anywhere (Settings → Connections → Away from home).</p>{/if}
      <button type="button" class="btn press" class:primary={!(noWay && away.ask)} onclick={make} disabled={busy}>{#if busy && !noWay}<span class="spin"></span>{:else}<Icon name="qr" size={16} />{/if}{code ? 'New code' : noWay ? 'Try again' : 'Add a phone'}</button>
    </div>
  {/if}
</div>

<style>
  .pc { padding: 16px; display: grid; justify-items: center; text-align: center; }
  .code, .start, .ok { display: grid; justify-items: center; gap: 10px; }
  .qr { border-radius: 16px; background: #fff; padding: 10px; image-rendering: pixelated; }
  .big { font-size: 26px; letter-spacing: .12em; font-weight: 600; }
  .typed { display: grid; justify-items: center; gap: 4px; padding: 8px 12px; border-radius: 12px; background: var(--raised); }
  .typed small { color: var(--muted); font-size: var(--fs-meta); }
  .lan { display: flex; gap: 10px; flex-wrap: wrap; justify-content: center; font-size: 20px; font-weight: 600; letter-spacing: .08em; user-select: all; }
  .ttl { width: 200px; height: 4px; border-radius: 2px; background: var(--line); overflow: hidden; }
  .ttl i { display: block; height: 100%; background: var(--live); transform-origin: left; transform: scaleX(var(--f)); transition: transform 1s linear; }
  .qi { display: grid; place-items: center; width: 56px; height: 56px; border-radius: 18px; background: var(--raised); color: var(--live); }
  .badge { display: grid; place-items: center; width: 52px; height: 52px; border-radius: 50%; background: var(--live); color: var(--accent-text); }
</style>
