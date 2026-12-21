<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Clipboard history (docs/PROTOCOL.md 27.1): the last 50 clips of this PC and your devices, newest first, pinned
  // ones on top. Click a clip to copy it here (not synced again); pin, send to a device, delete. Kept by the agent
  // (encrypted for this user), so the flyout, the window and the palette show the same list. Image clips
  // (PROTOCOL 41) show a thumbnail.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import Menu, { type Item } from './Menu.svelte';
  import Sheet from './Sheet.svelte';
  import { clearClips, clipLabel, clipSub, copyClip, deleteClip, fetchClips, pinClip, sendClipTo, sendTargets, setClipSettings, type Clip, type Clips } from '../lib/clips';
  import { kindIcon, nameOf } from '../lib/devices';
  import { host } from '../lib/session.svelte';
  import { devices, selfId } from '../lib/store.svelte';
  import { toast, ui } from '../lib/ui.svelte';

  let q = $state(ui.sheetArg), st = $state<Clips | null>(null), err = $state('');
  let sendFor = $state<{ c: Clip; at: HTMLElement } | null>(null);
  let t = 0, ac: AbortController | null = null;
  const targets = $derived(sendTargets(devices(), selfId()));
  const pins = $derived(st ? st.items.filter((c) => c.pinned).length : 0);

  async function load() {
    ac?.abort();
    const mine = (ac = new AbortController());
    try { st = await fetchClips(q, mine.signal); err = ''; } catch (e) { if (!mine.signal.aborted) err = (e as Error).message; }
  }
  onMount(() => { load(); const iv = setInterval(load, 5000); return () => { clearInterval(iv); ac?.abort(); }; });
  function search() { clearTimeout(t); t = window.setTimeout(load, 150); }

  const run = async (f: () => Promise<unknown>, msg: string) => {
    try { const m = await f(); toast(typeof m === 'string' ? m : msg); } catch (e) { toast((e as Error).message, { error: true }); }
    load();
  };
  const copy = (c: Clip) => run(() => copyClip(c), c.image ? 'Image copied' : c.truncated ? `Copied (${Math.round(c.size / 1024)} KB)` : 'Copied');
  const pin = (c: Clip) => run(() => pinClip(c, !c.pinned), c.pinned ? 'Unpinned' : 'Pinned');
  const remove = (c: Clip) => run(() => deleteClip(c), 'Deleted');
  const sendItems = (c: Clip): Item[] => targets.length
    ? targets.map((d) => ({ label: nameOf(d), icon: kindIcon(d), run: () => run(() => sendClipTo(c, d), 'Sent') }))
    : [{ label: 'No device to send to', icon: 'other', run: () => {} }];
  async function setOn(on: boolean) {
    try { await setClipSettings({ history: on }); toast(on ? 'Clipboard history on' : 'Clipboard history off · forgotten'); } catch (e) { toast((e as Error).message, { error: true }); }
    load();
  }
</script>

<Sheet title="Clipboard history">
  {#snippet tools()}
    {#if st?.on && st.items.length}<button type="button" class="btn sm ghost press" onclick={() => run(() => clearClips(false), pins ? 'Cleared · pinned clips kept' : 'Cleared')}>Clear</button>{/if}
  {/snippet}
  <div class="ch">
    {#if err}<p class="err" role="alert">{err}</p>{/if}
    {#if st && !st.on}
      <div class="group"><div class="row"><Icon name="clipboard" /><span class="grow">Clipboard history is off<small>Turn it on to keep your last {st.max} clips from {host.here} and your devices.</small></span>
        <button type="button" class="btn sm primary press" onclick={() => setOn(true)}>Turn on</button></div></div>
    {:else}
      <!-- svelte-ignore a11y_autofocus -->
      <input class="input" type="search" placeholder="Search clips" aria-label="Search clips" bind:value={q} oninput={search} autofocus />
      {#if st && !st.items.length}
        <p class="hint">{q ? `No clip matches “${q}”.` : `Copy something on ${host.here} or a device: it shows up here. Passwords from password managers are never kept.`}</p>
      {/if}
      <ul class="group" aria-label="Clips">
        {#each st?.items || [] as c (c.id)}
          <li class="row">
            <button type="button" class="clip press" class:pic={!!c.image} onclick={() => copy(c)} title="Copy to the clipboard">
              {#if c.image}<img src={c.image.thumb} alt="" width="48" height="48" />{/if}
              <b>{clipLabel(c, 220)}</b><small>{clipSub(c, host.Here)}</small>
            </button>
            <button type="button" class="ib sm press" class:on={c.pinned} aria-label={c.pinned ? 'Unpin' : 'Pin'} title={c.pinned ? 'Unpin' : pins >= (st?.pinMax || 10) ? `At most ${st?.pinMax} pins` : 'Pin: kept beyond the last 50'}
              onclick={() => pin(c)}><Icon name={c.pinned ? 'pin_off' : 'pin'} size={16} /></button>
            <button type="button" class="ib sm press" aria-label="Send to a device" title="Send to a device" onclick={(e) => (sendFor = { c, at: e.currentTarget as HTMLElement })}><Icon name="send" size={16} /></button>
            <button type="button" class="ib sm press" aria-label="Delete" title="Delete" onclick={() => remove(c)}><Icon name="trash" size={16} /></button>
          </li>
        {/each}
      </ul>
      {#if st}<p class="hint">{st.stored ? 'Kept encrypted for your account on this computer.' : 'Kept in memory only: gone when Orbithread quits.'} Selected text: copy it, then “Send clipboard to…” in the tray or Ctrl+K. <button type="button" class="link" onclick={() => setOn(false)}>Turn off</button></p>{/if}
    {/if}
  </div>
</Sheet>
{#if sendFor}<Menu anchor={sendFor.at} items={sendItems(sendFor.c)} onclose={() => (sendFor = null)} />{/if}

<style>
  .ch { display: grid; gap: 12px; padding-top: 8px !important; }
  ul { list-style: none; padding: 0; margin: 0; }
  .row { gap: 4px; padding: 6px 8px 6px 4px; }
  .clip { flex: 1; min-width: 0; display: grid; text-align: left; padding: 6px 10px; border-radius: 10px; background: none; border: 0; color: inherit; cursor: pointer; }
  .clip:hover { background: var(--raised); }
  .clip.pic { grid-template-columns: 48px 1fr; column-gap: 10px; align-items: center; }
  .clip.pic img { grid-row: span 2; width: 48px; height: 48px; object-fit: cover; border-radius: 6px; background: var(--raised); }
  .clip b { font-weight: 500; font-size: 14px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .err { color: var(--danger); }
  .link { background: none; border: 0; padding: 0; color: var(--live); cursor: pointer; font: inherit; }
</style>
