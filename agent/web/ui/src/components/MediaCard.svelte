<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Now playing on one device (PROTOCOL 22): art, title, previous / play-pause / next, a seek bar (click or
  // arrows when the track can seek) and where it plays: one menu with this
  // computer's speakers, then the other devices ("Play on Pixel 8": a phone link, PROTOCOL 29).
  import { waitFor } from '../lib/access';
  import Icon from './Icon.svelte';
  import Menu, { type Item } from './Menu.svelte';
  import { fmtMs, mediaPos, safeArt, seekTo } from '../lib/core';
  import { saver } from '../lib/saver.svelte'; // Orbit power saver (PROTOCOL 18)
  import { isAcc, isSelf, nameOf } from '../lib/devices';
  import { api, enc, post } from '../lib/api';
  import { LINK_OFF, active, linkBody, linkStateOf, linkStep, type LinkKind } from '../lib/medialink';
  import { visibleMedia } from '../lib/privacy';
  import { priv } from '../lib/privacy.svelte';
  import { host } from '../lib/session.svelte';
  import { devices, extra, live, media, selfId } from '../lib/store.svelte';
  import { toast } from '../lib/ui.svelte';
  import type { Device } from '../lib/types';

  let { d, outputOnly = false, big = false, showDevice = false, running = true }: { d: Device; outputOnly?:boolean; big?: boolean; showDevice?: boolean; running?: boolean } = $props();

  const m = $derived(visibleMedia(d?.media || {},priv.v?.on !== false));
  const playing = $derived(m.state === 'playing');
  const art = $derived(saver.on ? '' : safeArt(m.art)); // Orbit power saver: no cover art
  // the big card shows the cover in full (22.1), or the small one while it can't be had
  let noCover = $state('');
  const pic = $derived(big && art && m.cover && noCover !== m.cover ? `/api/devices/${enc(d.id)}/media/cover?v=${enc(m.cover)}` : art);
  const dur = $derived(Number(m.durationMs) || 0);
  // position: extrapolated from the sample while playing (server clock), ticking once a second
  const pos = $derived.by(() => { if (running && playing) void extra.tick; return mediaPos(m, Date.now() - live.skew); });
  const title = $derived(String(m.title || m.app || 'Playing'));
  const sub = $derived([m.artist, showDevice ? nameOf(d) : m.title && m.app ? m.app : ''].filter(Boolean).join(' · '));

  function seekClick(e: MouseEvent) {
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const v = r.width ? seekTo(m, (e.clientX - r.left) / r.width) : null;
    if (v != null) media(d, 'seek', { positionMs: v });
  }
  function seekKey(e: KeyboardEvent) {
    const to = ({ ArrowLeft: pos - 10000, ArrowDown: pos - 10000, ArrowRight: pos + 10000, ArrowUp: pos + 10000, Home: 0, End: dur - 1000 } as Record<string, number>)[e.key];
    const v = to == null || !dur ? null : seekTo(m, to / dur);
    if (v == null) return;
    e.preventDefault();
    if (!e.repeat) media(d, 'seek', { positionMs: v });
  }

  // ---- where it plays ----
  type Out = { id: string; name: string; default?: boolean };
  let menu = $state<Item[] | null>(null), outBtn = $state<HTMLElement>(), opening = $state(false);
  const own = $derived(isSelf(d, selfId()));
  const fail = (e: unknown) => toast((e as Error).message, { error: true });
  const linkOn = (id: string, k: LinkKind) => api(`/api/devices/${enc(id)}/link`, { timeout: 4000 }).then((r) => active(linkStep(LINK_OFF, { t: 'server', info: linkStateOf(r).links[k], phone: '', kind: k }))).catch(() => false);
  const link = (id: string, k: LinkKind, on: boolean) => on
    ? post(`/api/devices/${enc(id)}/link`, linkBody(k, 'start'), { timeout: 15000 }) : api(`/api/devices/${enc(id)}/link/${k}`, { method: 'DELETE' });

  async function output() {
    if (opening) return;
    opening = true;
    try { menu = d.source === 'report' ? await phoneMenu() : await pcMenu(); }
    catch (e) { fail(e); }
    opening = false;
    if (menu && !menu.length) { menu = null; toast(`No outputs to choose on ${nameOf(d)}`, { error: true }); }
  }
  // a phone's music: on this computer, or whatever the phone itself offers
  async function phoneMenu(): Promise<Item[]> {
    const here = await linkOn(d.id, 'speakers');
    return [
      { head: host.Here, label: `${host.Here}’s speakers`, icon: here ? 'check' : 'speaker', run: () => { if (!here) link(d.id, 'speakers', true).then(() => toast(`Allow it on ${nameOf(d)}`)).catch(fail); } },
      { head: nameOf(d), label: here ? `Play on ${nameOf(d)}` : 'Choose on the phone', icon: here ? 'phone' : 'external', run: () => { if (here) link(d.id, 'speakers', false).catch(fail); else media(d, 'output_picker'); } },
    ];
  }
  // a computer's music: its speakers, then (for this one) the paired phones that are online
  async function pcMenu(): Promise<Item[]> {
    const phones = own ? devices().filter((x) => x.kind === 'phone' && x.os !== 'ios' && x.source === 'report' && x.online && !isAcc(x)) : [];
    const [r, on] = await Promise.all([api(own ? '/api/audio/outputs' : `/api/devices/${enc(d.id)}/audio/outputs`, { timeout: waitFor(host.win, d, 10000) }), Promise.all(phones.map((p) => linkOn(p.id, 'listen')))]);
    const outs: Out[] = (Array.isArray(r.outputs) ? r.outputs : []).filter((o: { id?: unknown }) => typeof o.id === 'string');
    const away = phones.filter((_, i) => on[i]);
    const here = async (o: Out) => {
      try {
        await Promise.all(away.map((p) => link(p.id, 'listen', false)));
        await api(own ? '/api/audio/output' : `/api/devices/${enc(d.id)}/audio/output`, { method: 'PUT', body: { id: o.id }, timeout: waitFor(host.win, d, 10000) });
        toast(`Plays on ${o.name || nameOf(d)}`);
      } catch (e) { fail(e); }
    };
    return [
      ...outs.map((o, i) => ({ ...(i ? {} : { head: own ? host.Here : nameOf(d) }), label: o.name || o.id, icon: o.default && !away.length ? 'check' : 'speaker', run: () => here(o) })),
      ...phones.map((p, i) => ({ ...(i ? {} : { head: 'Other devices' }), label: `Play on ${nameOf(p)}`, icon: on[i] ? 'check' : 'phone',
        run: () => { if (!on[i]) link(p.id, 'listen', true).then(() => toast(`Starting on ${nameOf(p)}`)).catch(fail); } })),
    ];
  }
</script>

{#if d.os !== 'ios'}
<div class="mc" class:outputOnly class:big class:on={playing} role="group" aria-roledescription="player"
  aria-label={`${title}${m.artist ? ` by ${m.artist}` : ''} on ${nameOf(d)}, ${playing ? 'playing' : 'paused'}`}>
  {#if !outputOnly}
  <span class="art">
    {#if pic}<img src={pic} alt="" draggable="false" onerror={() => { if (pic !== art) noCover = m.cover || ''; }} />{:else}<Icon name="music" size={big ? 30 : 18} />{/if}
    {#if playing && !big && !saver.on}<span class="eq" aria-hidden="true"><i></i><i></i><i></i></span>{/if}
  </span>
  <div class="tx">
    <b>{title}</b>
    <small>{sub || nameOf(d)}</small>
  </div>
  <div class="ctl">
    <button type="button" class="ib press" disabled={!m.canPrev} onclick={() => media(d, 'previous')} aria-label="Previous"><Icon name="previous" size={big ? 20 : 17} /></button>
    <button type="button" class="pp press" onclick={() => media(d, 'play_pause')} aria-label={playing ? 'Pause' : 'Play'}><Icon name={playing ? 'pause' : 'play'} size={big ? 22 : 17} /></button>
    <button type="button" class="ib press" disabled={!m.canNext} onclick={() => media(d, 'next')} aria-label="Next"><Icon name="next" size={big ? 20 : 17} /></button>
  </div>
  {#if dur > 0}
    <div class="tl">
      <span>{fmtMs(pos)}</span>
      <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_static_element_interactions, a11y_click_events_have_key_events -->
      <div class="bar" class:seek={!!m.canSeek} onclick={seekClick} onkeydown={seekKey} tabindex={m.canSeek ? 0 : -1}
        role={m.canSeek ? 'slider' : undefined} aria-label="Position" aria-valuemin={0} aria-valuemax={Math.round(dur / 1000)}
        aria-valuenow={Math.round(pos / 1000)} aria-valuetext={`${fmtMs(pos)} of ${fmtMs(dur)}`}>
        <i style:--p={Math.min(1, pos / dur)}></i>
      </div>
      <span>{fmtMs(dur)}</span>
    </div>
  {/if}
  {/if}
  {#if big || m.output || outputOnly}
    <button type="button" class="out press" bind:this={outBtn} onclick={output} aria-haspopup="menu" aria-expanded={!!menu} aria-busy={opening} title="Where it plays">
      <Icon name="speaker" size={13} /><span>{m.output || 'Output'}</span><Icon name="chevron_down" size={12} />
    </button>
  {/if}
</div>
{#if menu && outBtn}
  <Menu anchor={outBtn} onclose={() => (menu = null)} items={menu} />
{/if}

{/if}

<style>
  .mc { display: grid; grid-template-columns: auto 1fr auto; align-items: center; gap: 4px 12px; padding: 10px; border-radius: var(--r-card); background: var(--raised); }
  .art { position: relative; width: 44px; height: 44px; border-radius: 10px; background: var(--surface); display: grid; place-items: center; overflow: hidden; color: var(--muted); }
  .art img { width: 100%; height: 100%; object-fit: cover; }
  .tx { display: grid; min-width: 0; }
  .tx b, .tx small { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .tx b { font-weight: 600; font-size: 14px; }
  .tx small { color: var(--muted); font-size: var(--fs-meta); }
  .ctl { display: flex; align-items: center; gap: 2px; }
  .pp { display: grid; place-items: center; width: 36px; height: 36px; border-radius: 50%; background: var(--accent); color: var(--accent-text); }
  .tl { grid-column: 1 / -1; display: grid; grid-template-columns: auto 1fr auto; align-items: center; gap: 10px; font-size: 11px; color: var(--muted); }
  .bar { position: relative; height: 16px; display: flex; align-items: center; border-radius: 4px; }
  .bar::before { content: ''; position: absolute; left: 0; right: 0; height: 4px; border-radius: 2px; background: var(--line); }
  .bar i { position: absolute; left: 0; right: 0; height: 4px; border-radius: 2px; background: var(--text); transform: scaleX(var(--p)); transform-origin: left; transition: transform 1s linear; }
  .bar.seek { cursor: pointer; }
  .bar.seek:hover::before, .bar.seek:hover i { height: 6px; }
  .out { grid-column: 1 / -1; justify-self: start; display: inline-flex; align-items: center; gap: 6px; font-size: 11px; color: var(--muted); padding: 3px 8px; border-radius: 999px; background: var(--surface); max-width: 100%; }
  .out span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .out:hover { color: var(--text); }
  .eq { position: absolute; inset: auto 0 0 0; height: 14px; display: flex; gap: 2px; align-items: flex-end; justify-content: center; padding-bottom: 3px; background: linear-gradient(transparent, #0008); }
  .eq i { width: 3px; height: 100%; background: #fff; border-radius: 1px; transform-origin: bottom; animation: eq .9s ease-in-out infinite alternate; }
  .eq i:nth-child(2) { animation-delay: -.3s; }
  .eq i:nth-child(3) { animation-delay: -.6s; }
  @keyframes eq { from { transform: scaleY(.25); } to { transform: scaleY(1); } }

  .big { grid-template-columns: 1fr; justify-items: center; text-align: center; padding: 18px; gap: 12px; background: transparent; }
  .big .art { width: min(220px, 60vw); height: auto; aspect-ratio: 1; border-radius: 22px; box-shadow: 0 24px 50px -20px #000; }
  .big .tx b { font-size: 18px; }
  .big .tx small { font-size: 13px; }
  .big .ctl { gap: 14px; }
  .big .pp { width: 56px; height: 56px; }
  .big .tl { width: 100%; }
  .mc.outputOnly { display:block; background:none; padding:0; }
  .big .out { justify-self: center; }
</style>
