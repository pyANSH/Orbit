<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A phone's apps (GET …/mirror/apps, PROTOCOL 24): a searchable grid, recently opened first (pref mirApps), icons or
  // letter avatars, a pin for Home. Used by the whole-phone viewer's Apps (a tile opens the app on the phone's screen,
  // its window button or Ctrl+click / Ctrl+Enter in a window of its own) and by the device page's Phone apps (a tile
  // opens it in a window of its own). The list is kept per phone while the page lives (phoneAppLists).
  import { onMount } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { phoneAppShortcut, validPkg } from '../lib/prefs';
  import { host } from '../lib/session.svelte';
  import { isPinned, togglePin } from '../lib/shortcuts.svelte';
  import { appLetter, appList, type PhoneApp } from './mirror';
  import { phoneIconUrl, loadPhoneApps, notePhoneApp, phoneAppLists, phoneRecents } from './phoneapps.svelte';

  // open: a tile's click; win: "Open in its own window" (none: the tiles have no such button, open already does it)
  let { id, name, open, win, onclose }: { id: string; name: string; open: (a: PhoneApp) => void; win?: (a: PhoneApp) => void; onclose?: () => void } = $props();
  let busy = $state(false), err = $state(''), q = $state(''), noIcon = $state<Record<string, boolean>>({}), input = $state<HTMLInputElement>();
  const recent = $derived(phoneRecents(id));
  const apps = $derived(phoneAppLists[id] || null);
  const shown = $derived(apps ? appList(apps, recent, q) : []);
  async function loadApps() {
    busy = true; err = '';
    try { phoneAppLists[id] = await loadPhoneApps(id); }
    catch (e) { err = (e as Error).message; } finally { busy = false; }
  }
  const pinId = (pkg: string) => phoneAppShortcut(id, pkg);
  function pin(a: PhoneApp) {
    notePhoneApp(id, a); // keeps its name for the board’s tile
    togglePin(pinId(a.pkg), `${a.label} on ${name}`);
  }
  // Ctrl (⌘) with a click or Enter: in a window of its own
  const mod = (e: MouseEvent | KeyboardEvent) => e.ctrlKey || e.metaKey;
  function pick(a: PhoneApp, e?: MouseEvent | KeyboardEvent) { if (win && e && mod(e)) win(a); else open(a); }
  onMount(() => {
    if (!apps && !busy) loadApps();
    input?.focus();
  });
</script>

<div class="ahead">
  <input class="input" bind:this={input} bind:value={q} placeholder={`Search ${name}’s apps`} aria-label="Search apps" autocomplete="off" spellcheck="false"
    onkeydown={(e) => { if (e.key === 'Enter' && shown[0]) { e.preventDefault(); pick(shown[0], e); } }} />
  <button type="button" class="ib sm" disabled={busy} onclick={loadApps} title="Load the list again" aria-label="Load the list again"><Icon name="refresh" size={14} /></button>
  {#if onclose}<button type="button" class="ib sm" onclick={onclose} aria-label="Close"><Icon name="close" size={15} /></button>{/if}
</div>
{#if busy && !apps}
  <p class="muted small"><span class="spin"></span> Asking {name} for its apps…</p>
{:else if err}
  <p class="bad small" role="alert">{err}</p>
{:else if apps && !shown.length}
  <p class="muted small">{q ? 'No app matches.' : 'No apps to open.'}</p>
{:else if win && shown.length}
  <p class="muted small tip">{host.mac ? '⌘' : 'Ctrl'}+click or {host.mac ? '⌘' : 'Ctrl'}+Enter opens an app in its own window.</p>
{/if}
<div class="agrid" role="list">
  {#each shown as a (a.pkg)}
    <div class="atile" role="listitem">
      <button type="button" class="aopen" onclick={(e) => pick(a, e)} onkeydown={(e) => { if (e.key === 'Enter' && mod(e)) { e.preventDefault(); pick(a, e); } }}
        title={win ? `${a.label} · ${a.pkg}` : `Open ${a.label} in its own window · ${a.pkg}`}>
        {#if noIcon[a.pkg]}<span class="letter" aria-hidden="true">{appLetter(a.label)}</span>
        {:else}<img src={phoneIconUrl(id,a.pkg)} alt="" width="40" height="40" loading="lazy" onerror={() => { noIcon[a.pkg] = true; }} />{/if}
        <span class="al">{a.label}</span>
        {#if recent.includes(a.pkg) && !q}<span class="rec" aria-label="Recently opened"></span>{/if}
      </button>
      {#if win}
        <button type="button" class="awin ib sm" onclick={() => win(a)} aria-label={`Open ${a.label} in its own window`} title="Open in its own window">
          <Icon name="app_window" size={12} /></button>
      {/if}
      {#if validPkg(a.pkg)}
        <button type="button" class="apin ib sm" class:on={isPinned(pinId(a.pkg))} onclick={() => pin(a)}
          aria-label={isPinned(pinId(a.pkg)) ? `Remove ${a.label} from the board` : `Pin ${a.label} to the board`} title={isPinned(pinId(a.pkg)) ? 'On the board' : 'Pin to the board'}>
          <Icon name={isPinned(pinId(a.pkg)) ? 'pin' : 'pin_off'} size={12} /></button>
      {/if}
    </div>
  {/each}
</div>

<style>
  .ahead { display: flex; gap: 6px; align-items: center; }
  .ahead .input { flex: 1; min-width: 0; }
  .small { font-size: 12px; }
  .bad { color: var(--bad); }
  .tip { margin: 0; }
  .agrid { display: grid; grid-template-columns: repeat(auto-fill, minmax(92px, 1fr)); gap: 4px; overflow: auto; min-height: 0; }
  .atile { position: relative; }
  .aopen { position: relative; width: 100%; display: flex; flex-direction: column; align-items: center; gap: 6px; padding: 10px 4px 8px; border-radius: 12px; background: none; color: inherit; }
  .aopen:hover, .aopen:focus-visible { background: var(--bg); }
  .aopen img, .letter { width: 40px; height: 40px; border-radius: 12px; }
  .letter { display: grid; place-items: center; background: color-mix(in srgb, var(--accent) 22%, var(--bg)); font-weight: 600; font-size: 17px; }
  .al { width: 100%; font-size: 11.5px; text-align: center; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .rec { position: absolute; top: 8px; left: 8px; width: 6px; height: 6px; border-radius: 50%; background: var(--accent); }
  .apin { position: absolute; top: 2px; right: 2px; opacity: 0; }
  .awin { position: absolute; top: 2px; left: 2px; opacity: .45; }
  .atile:hover .apin, .apin:focus-visible, .apin.on, .atile:hover .awin, .awin:focus-visible { opacity: 1; }
  .atile:hover .rec { opacity: 0; }
</style>
