<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Keyboard shortcuts: every shortcut Orbit has, on one page (lib/keys.ts). The ones that work from any app
  // can be changed, each through the endpoint that always held it; a choice another shortcut has is named and can't be
  // picked. The ones inside this window, and the one that brings a shared mouse back, are fixed.
  import { onDestroy, onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import LauncherOpens from './LauncherOpens.svelte'; // the shortcut opens the search box, or voice (PROTOCOL 49.20)
  import { api } from '../lib/api';
  import { setClaudeKey, type ClaudeKeyAction } from '../lib/claudekeys';
  import { dictOf, getDictation, putDictation, type Dictation } from '../lib/dictate';
  import { offNow } from '../lib/features.svelte';
  import { keyGroups, usedBy, type FixedKey, type KeyRow } from '../lib/keys';
  import { setMeetKey, type MeetKeyAction } from '../lib/meetkeys';
  import { setQuickKey } from '../lib/palette.svelte';
  import { host } from '../lib/session.svelte';
  import { backKeys, jumpKeys, normShare, type Share } from '../lib/sharemouse';
  import { toast } from '../lib/ui.svelte';
  import { getVoice, hotkeyHint, putVoice, type VoiceSettings } from '../lib/voice';

  let shell = $state<any>(null), d = $state<Dictation | null>(null), v = $state<VoiceSettings | null>(null), share = $state<Share | null>(null), busy = $state(false);
  let alive = true;
  onMount(() => {
    const keep = (set: () => void) => { if (alive) set(); };
    api('/api/app/shell').then((r) => keep(() => (shell = r))).catch(() => {});
    getDictation().then((r) => keep(() => (d = dictOf(r)))).catch(() => {});
    getVoice().then((r) => keep(() => (v = r))).catch(() => {});
    api('/api/sharemouse').then((r) => keep(() => (share = normShare(r)))).catch(() => {});
  });
  onDestroy(() => (alive = false));

  const off = $derived(offNow());
  const groups = $derived(keyGroups(shell, d, off));
  const fixed = $derived<FixedKey[]>([
    ...(share?.can && !off.has('sharemouse') ? [{ keys: backKeys(share.back), what: 'Bring the shared mouse back', global: true },
      ...(share.how === 'keys' ? [{ keys: [...jumpKeys(share.back), 'Arrow'], what: 'Move the mouse to the device on that side', global: true }] : [])] : []),
    { keys: [host.mod, 'K'], what: 'Search and run anything' },
    { keys: [host.mod, 'Shift', 'V'], what: 'Clipboard history, while searching' },
    { keys: ['1', '–', '9'], what: 'Run a shortcut on the board' },
    { keys: ['N'], what: 'Notifications' },
    { keys: [host.mod, 'Z'], what: 'Undo' },
    { keys: ['/'], what: 'Search settings' },
    { keys: ['Esc'], what: 'Back' },
  ]);

  async function pick(r: KeyRow, id: string) {
    busy = true;
    try {
      let err = '', now = r.options.find((o) => o.id === id)?.name ?? '';
      if (r.via === 'dictate') {
        d = dictOf(await putDictation({ [r.what]: id }));
        err = (r.what === 'hold' ? d?.holdError : d?.toggleError) ?? '';
      } else {
        const put = (body: Record<string, unknown>) => api('/api/app/shell', { method: 'PUT', body });
        shell = r.via === 'meet' ? await setMeetKey(r.what as MeetKeyAction, id) : r.via === 'claude' ? await setClaudeKey(r.what as ClaudeKeyAction, id)
          : r.via === 'flyout' ? await put({ hotkeyOn: id !== '' }) : await put(id === 'off' ? { launcherOn: false } : { launcherOn: true, launcherKey: id });
        const row = keyGroups(shell, d, new Set()).flatMap((g) => g.rows).find((x) => x.via === r.via && x.what === r.what);
        if (row?.error) err = row.hint;
        if (r.via === 'launcher') { setQuickKey(shell); now = row?.now || now; }
      }
      toast(err || `${r.label}: ${now}`, { error: !!err });
    } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  async function answers() {
    if (!v) return;
    busy = true;
    try { v = await putVoice({ meeting: { hotkey: !v.meeting.hotkey } }); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
</script>

{#snippet keyCaps(keys: string[])}<span class="kb">{#each keys as x, i (i)}{#if x === '–'}<span aria-hidden="true">–</span>{:else}<kbd>{x}</kbd>{/if}{/each}</span>{/snippet}

<div id="s-keys">
  {#each groups as g (g.title)}
    <h3 class="label">{g.title}</h3>
    <div class="group">
      {#each g.rows as r (r.via + r.what)}
        {@const clash = r.now ? usedBy(r.now, r, groups, fixed) : ''}
        <div class="row"><span class="grow">{r.label}<small class:err={r.error}>{r.hint}</small>
            {#if clash}<small class="err">“{clash}” has the same keys. Change one of them.</small>{/if}
            {#if r.suggest && !usedBy(r.suggest.name, r, groups, fixed)}<button type="button" class="btn sm ghost press sug" disabled={busy} onclick={() => pick(r, r.suggest!.id)}>Use {r.suggest.name}</button>{/if}</span>
          <select class="input" aria-label="{r.label} shortcut" value={r.id} disabled={busy} onchange={(e) => pick(r, (e.currentTarget as HTMLSelectElement).value)}>
            {#each r.options as o (o.id)}
              {@const by = o.id && o.id !== 'off' && o.id !== r.id ? usedBy(o.name, r, groups, fixed) : ''}
              <option value={o.id} disabled={!!by}>{o.name}{by ? ` (${by})` : o.id === '' && r.via === 'launcher' && r.id === '' && r.now ? ` (${r.now})` : ''}</option>
            {/each}
          </select></div>
      {/each}
      {#if g.title === 'Orbithread' && shell?.launcher?.on && !off.has('quick-search')}<LauncherOpens />{/if}
      {#if g.title === 'Meetings' && v?.meeting.supported}
        <div class="row"><span class="grow">The Quick search shortcut answers in a meeting<small>{hotkeyHint(v.meeting)}</small></span>
          <button type="button" class="switch" role="switch" aria-checked={v.meeting.hotkey} aria-label="The Quick search shortcut answers in a meeting" disabled={busy} onclick={answers}></button></div>
      {/if}
    </div>
  {/each}
  {#if fixed.some((f) => f.global)}
    <h3 class="label">Shared mouse</h3>
    <div class="group">{#each fixed.filter((f) => f.global) as f (f.what)}<div class="row"><span class="grow">{f.what}<small>From any app. Can’t be changed.</small></span>{@render keyCaps(f.keys)}</div>{/each}</div>
  {/if}
  <h3 class="label">In this window</h3>
  <div class="group">{#each fixed.filter((f) => !f.global) as f (f.what)}<div class="row"><span class="grow">{f.what}</span>{@render keyCaps(f.keys)}</div>{/each}</div>
</div>

<style>
  .label { padding: 14px 4px 2px; }
  .label:first-child { padding-top: 2px; }
  .kb { display: inline-flex; align-items: center; gap: 4px; flex: none; }
  .sug { align-self: flex-start; margin-top: 4px; }
  small.err { color: var(--bad, var(--err)); }
  .row > select.input { flex: 0 0 230px; width: auto; min-width: 0; }
  @media (max-width: 480px) { .row > select.input { flex-basis: 182px; padding-left: 10px; } }
</style>
