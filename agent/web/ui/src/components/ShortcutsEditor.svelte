<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Shortcuts editor: order Home's shortcuts, remove them, and add more: built-ins, any device action (a PC's
  // screen, an app on a PC), or this PC's multi-step shortcuts (scenes, saved with PUT /api/scenes). Shortcuts saved
  // on your other PCs show up too; edit them there.
  import { onMount } from 'svelte';
  import { flip } from 'svelte/animate';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import { api } from '../lib/api';
  import { actLabel, capsOf, homeList, isPC, nameOf, pinOptions } from '../lib/devices';
  import { MAX_SHORTCUTS, appShortcut, codeShortcut } from '../lib/prefs';
  import { CODING_STEP_FOR, DELAYS, cleanStep, sceneDevices, stepActs } from '../lib/scenes';
  import { SCENE_ICONS, builtins, isPinned, order, pin, pinnedApps, recentApps, setOrder, shortcutList, togglePin } from '../lib/shortcuts.svelte';
  import { devices, extra, loadScenes, mods, selfId } from '../lib/store.svelte';
  import { openSheet, reduced, toast } from '../lib/ui.svelte';
  import { host } from '../lib/session.svelte';
  import type { Scene, SceneStep } from '../lib/types';

  let local = $state<Scene[] | null>(null), editing = $state(''), draft = $state<Scene | null>(null), busy = $state(false);
  const list = $derived(shortcutList());
  const devs = $derived(sceneDevices(devices(), selfId()));
  const ms = (n: number) => (reduced() ? 0 : n);

  function localScenes(r: { scenes: Scene[] | null }) {
    if (r.scenes !== null && !Array.isArray(r.scenes)) throw new Error('Couldn’t read the shortcuts.');
    return (r.scenes || []).map(s => ({ ...s, id: String(s.id), steps: Array.isArray(s.steps) ? s.steps : [] }));
  }
  let loadError = $state('');
  onMount(loadLocal);
  async function loadLocal() {
    loadError = '';
    try { const r = await api('/api/scenes?local=1'); local = localScenes(r); }
    catch (e) { loadError = (e as Error).message; }
  }

  function move(id: string, dir: number) {
    const ids = list.map((s) => s.id), i = ids.indexOf(id), j = i + dir;
    if (j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    setOrder(ids);
  }
  const unpin = (id: string) => setOrder(list.map((s) => s.id).filter((x) => x !== id));

  // ---- Add: tabs ----
  const TABS = [['built', 'Built-in'], ['device', 'Device actions'], ['multi', 'Multi-step']] as const;
  let tab = $state<'built' | 'device' | 'multi'>('device');
  function tabKey(e: KeyboardEvent) {
    const i = TABS.findIndex(([k]) => k === tab), n = TABS.length;
    const j = e.key === 'ArrowRight' ? (i + 1) % n : e.key === 'ArrowLeft' ? (i + n - 1) % n : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
    if (j < 0) return;
    e.preventDefault();
    tab = TABS[j][0];
    document.getElementById(`se-t-${tab}`)?.focus();
  }
  // device actions: pick a device, then toggle what to pin (its actions, "Open screen", apps on a PC)
  const pinDevs = $derived(homeList(devices(), selfId()).main.filter((d) => pinOptions(d, selfId()).length));
  let devId = $state('');
  const dev = $derived(pinDevs.find((d) => d.id === devId) || pinDevs[0]);
  const opts = $derived(dev ? pinOptions(dev, selfId()) : []);
  const shares = $derived(!!dev && isPC(dev, selfId()) && capsOf(dev, selfId()).has('screen'));
  const screenOn = $derived(mods().screen && mods().remote);
  let appIn = $state('');
  const apps = $derived(dev && shares ? [...new Set([...pinnedApps(dev.id), ...recentApps(dev.id)])] : []);
  // templates "Wake <PC> and open <app>" (PROTOCOL 28.4): its saved commands and the apps opened lately
  const codeApps = $derived(dev && shares && dev.id !== selfId() ? [...new Set([...(dev.customActions || []).map((c) => c.label || c.id), ...apps])].slice(0, 8) : []);
  const full = $derived(list.length >= MAX_SHORTCUTS);
  function addApp(e: SubmitEvent) {
    e.preventDefault();
    const a = appIn.trim();
    if (!a || !dev) return;
    if (pin(appShortcut(dev.id, a), `${a} on ${nameOf(dev)}`, true)) appIn = '';
  }

  const newStep = (): SceneStep => { const d = devs.find((x) => x.id === selfId()) || devs[0]; return { deviceId: d?.id || '', action: stepActs(d)[0] || '' }; };
  function edit(sc: Scene | null) {
    draft = sc ? JSON.parse(JSON.stringify(sc)) : { id: '', name: '', icon: 'moon', steps: [newStep()] };
    editing = sc?.id || 'new';
  }
  function setDev(st: SceneStep, id: string) {
    st.deviceId = id;
    const al = stepActs(devs.find((d) => d.id === id));
    if (!al.includes(st.action)) st.action = al[0] || '';
  }
  async function save(remove = false) {
    if (!draft || !local) return;
    if (!remove && !draft.name.trim()) return toast('Give the shortcut a name', { error: true });
    const rest = local.filter((s) => s.id !== draft!.id || !draft!.id);
    const next = remove ? rest : [...rest, { ...draft, name: draft.name.trim() }];
    busy = true;
    try {
      const r = await api('/api/scenes', { method: 'PUT', body: { scenes: next.map((s) => ({ id: s.id || '', name: s.name, icon: s.icon || '', steps: s.steps.filter((x) => x.deviceId && x.action).map(cleanStep) })) } });
      local = localScenes(r);
      if (remove) setOrder(order.ids.filter((x) => x !== `scene:${draft!.id}`));
      toast(remove ? 'Shortcut deleted' : 'Shortcut saved');
      editing = '';
      draft = null;
      loadScenes();
    } catch (e) { toast((e as Error).message, { error: true }); }
    busy = false;
  }
  const isLocal = (id: string) => !!local?.some((s) => `scene:${s.id}` === id);
</script>

<Sheet title="Shortcuts">
  <div class="se">
    <p class="hint">One tap on the board runs a shortcut. Keys 1–9 run the first nine. Pin any device action from here, from a device’s pin button, or from the screen viewer’s ⋯ menu.</p>
    {#if loadError}<p role="alert">{loadError} <button type="button" class="btn sm press" onclick={loadLocal}>Try again</button></p>{/if}
    <ul class="group lst">
      {#each list as s, i (s.id)}
        <li class="row" animate:flip={{ duration: ms(260) }}>
          <Icon name={s.icon} />
          <span class="grow">{s.label}<small>{[i < 9 && `Key ${i + 1}`, s.scene ? `${s.scene.steps.length} step${s.scene.steps.length === 1 ? '' : 's'}` : s.device && s.sub].filter(Boolean).join(' · ')}</small>
            {#if s.disabled}<small class="warn">{s.disabled}</small>{/if}</span>
          <button type="button" class="ib sm press" onclick={() => move(s.id, -1)} disabled={i === 0} aria-label={`Move ${s.label} left`}><Icon name="chevron_up" size={15} /></button>
          <button type="button" class="ib sm press" onclick={() => move(s.id, 1)} disabled={i === list.length - 1} aria-label={`Move ${s.label} right`}><Icon name="chevron_down" size={15} /></button>
          {#if s.scene && isLocal(s.id)}
            <button type="button" class="ib sm press" onclick={() => edit(s.scene!)} aria-label={`Edit ${s.label}`}><Icon name="edit" size={15} /></button>
          {:else if !s.scene}
            {#if s.id === 'privacy'}<button type="button" class="ib sm press" onclick={() => openSheet('settings', 'privacy')} aria-label="Privacy mode settings" title="Settings"><Icon name="settings" size={15} /></button>{/if}
            <button type="button" class="ib sm press" onclick={() => unpin(s.id)} aria-label={`Remove ${s.label}`}><Icon name="close" size={15} /></button>
          {/if}
        </li>
      {/each}
    </ul>
    <h3 class="label" id="se-add">Add to the board{#if full}<span class="full"> · The board is full ({MAX_SHORTCUTS}); remove one first</span>{/if}</h3>
    <div class="seg tabs" role="tablist" aria-labelledby="se-add">
      {#each TABS as [k, l] (k)}
        <button type="button" role="tab" id={`se-t-${k}`} aria-selected={tab === k} aria-controls="se-panel" tabindex={tab === k ? 0 : -1}
          onclick={() => (tab = k)} onkeydown={tabKey}>{l}</button>
      {/each}
    </div>
    <div class="panel" id="se-panel" role="tabpanel" aria-labelledby={`se-t-${tab}`}>
      {#if tab === 'built'}
        <p class="hint">Work across your devices.{#if builtins().some((b) => b.id === 'privacy')}{' '}Privacy mode works on {host.here}: <button type="button" class="link" onclick={() => openSheet('settings', 'privacy')}>Privacy mode settings</button>{/if}</p>
        <div class="add">
          {#each builtins() as b (b.id)}
            {@const on = isPinned(b.id)}
            <button type="button" class="tg press" aria-pressed={on} onclick={() => togglePin(b.id, b.label, true)}>
              <Icon name={b.icon} size={16} /><span>{b.label}</span><Icon name={on ? 'check' : 'plus'} size={14} />
            </button>
          {/each}
        </div>
      {:else if tab === 'device'}
        {#if !pinDevs.length}
          <p class="hint">Pair a device first: its actions show up here.</p>
        {:else}
          <label class="hint" for="se-dev">Device</label>
          <select id="se-dev" class="input" value={dev?.id} onchange={(e) => { devId = e.currentTarget.value; appIn = ''; }}>
            {#each pinDevs as d (d.id)}<option value={d.id}>{nameOf(d)}{d.online ? '' : ' (offline)'}</option>{/each}
          </select>
          {#if dev}
            <div class="add" role="group" aria-label={`Actions of ${nameOf(dev)}`}>
              {#each opts as o (o.id)}
                {@const on = isPinned(o.id)}
                <button type="button" class="tg press" aria-pressed={on} aria-label={`${o.label} · ${nameOf(dev)}`} onclick={() => togglePin(o.id, `${o.label} · ${nameOf(dev!)}`, true)}>
                  <Icon name={o.icon} size={16} /><span>{o.label}</span><Icon name={on ? 'check' : 'plus'} size={14} />
                </button>
              {/each}
            </div>
            {#if shares}
              <form class="appf" onsubmit={addApp}>
                <label class="hint" for="se-app">Open an app on {nameOf(dev)}: its window is shared when the screen opens</label>
                <div class="appr">
                  <input id="se-app" class="input" bind:value={appIn} maxlength="100" placeholder="App name, e.g. T3 Code" autocomplete="off" spellcheck="false" />
                  <button class="btn sm press" disabled={!appIn.trim()}><Icon name="pin" size={14} />Pin</button>
                </div>
              </form>
              {#if apps.length}
                <div class="add" role="group" aria-label={`Apps on ${nameOf(dev)}`}>
                  {#each apps as a (a)}
                    {@const id = appShortcut(dev.id, a)}
                    {@const on = isPinned(id)}
                    <button type="button" class="tg press" aria-pressed={on} aria-label={`${a} on ${nameOf(dev)}`} onclick={() => togglePin(id, `${a} on ${nameOf(dev!)}`, true)}>
                      <Icon name="app_window" size={16} /><span>{a}</span><Icon name={on ? 'check' : 'plus'} size={14} />
                    </button>
                  {/each}
                </div>
              {/if}
              {#if codeApps.length}
                <p class="hint">Wake {nameOf(dev)} if it sleeps, start the app there and open its window:</p>
                <div class="add" role="group" aria-label={`Wake ${nameOf(dev)} and open an app`}>
                  {#each codeApps as a (a)}
                    {@const id = codeShortcut(dev.id, a)}
                    {@const on = isPinned(id)}
                    <button type="button" class="tg press" aria-pressed={on} onclick={() => togglePin(id, `Wake ${nameOf(dev!)} and open ${a}`, true)}>
                      <Icon name="wake" size={16} /><span>Wake {nameOf(dev)} and open {a}</span><Icon name={on ? 'check' : 'plus'} size={14} />
                    </button>
                  {/each}
                </div>
              {/if}
              {#if !screenOn}<p class="hint">Screen shortcuts work once you turn on Screen view in Settings → Screen sharing.</p>{/if}
            {/if}
          {/if}
        {/if}
      {:else}
        <p class="hint">Several actions in a row, on one or more devices, e.g. “Goodnight”: sleep the PC, mute the laptop.</p>
        <button type="button" class="btn sm press" onclick={() => edit(null)} disabled={!local}><Icon name="plus" size={14} />New shortcut…</button>
      {/if}
    </div>

    {#if draft}
      <form class="group ed" onsubmit={(e) => { e.preventDefault(); save(); }} transition:slide={{ duration: ms(220) }}>
        <div class="row">
          <input class="input" bind:value={draft.name} maxlength="64" placeholder="Name, e.g. Goodnight" aria-label="Shortcut name" />
        </div>
        <div class="row icons" role="radiogroup" aria-label="Icon">
          {#each Object.entries(SCENE_ICONS) as [k, g] (k)}
            <button type="button" role="radio" class="ib sm press" class:on={draft.icon === k} aria-checked={draft.icon === k} aria-label={k} onclick={() => (draft!.icon = k)}><Icon name={g} size={16} /></button>
          {/each}
        </div>
        {#each draft.steps as st, j (j)}
          <div class="row step">
            <span class="n">{j + 1}</span>
            <select class="input" value={st.deviceId} onchange={(e) => setDev(st, e.currentTarget.value)} aria-label="Device">
              {#if !devs.some((d) => d.id === st.deviceId)}<option value={st.deviceId}>{st.deviceId ? 'Unknown device' : 'Pick a device'}</option>{/if}
              {#each devs as d (d.id)}<option value={d.id}>{nameOf(d)}</option>{/each}
            </select>
            <select class="input" bind:value={st.action} aria-label="Action">
              {#each stepActs(devs.find((d) => d.id === st.deviceId)) as a (a)}<option value={a}>{actLabel(devs.find((d) => d.id === st.deviceId), a)}</option>{/each}
            </select>
            {#if st.action === 'volume_set'}
              <input class="input num" type="number" min="0" max="100" bind:value={st.value} aria-label="Volume (0–100)" />
            {:else if st.action === 'coding_on'}<!-- Coding mode (PROTOCOL 53): how long -->
              <select class="input" value={st.value || 0} onchange={(e) => (st.value = Number(e.currentTarget.value) || undefined)} aria-label="How long">
                {#each CODING_STEP_FOR as [v, l] (v)}<option value={v}>{l}</option>{/each}
              </select>
            {:else if ['shutdown', 'restart', 'sleep', 'hibernate', 'lock', 'logoff'].includes(st.action)}
              <select class="input" value={st.delaySec || 0} onchange={(e) => (st.delaySec = Number(e.currentTarget.value))} aria-label="When">
                {#each DELAYS as [v, l] (v)}<option value={v}>{l}</option>{/each}
              </select>
            {/if}
            <button type="button" class="ib sm press" onclick={() => draft!.steps.splice(j, 1)} aria-label="Remove step"><Icon name="close" size={14} /></button>
          </div>
        {/each}
        <div class="row foot">
          <button type="button" class="btn sm press" onclick={() => draft!.steps.push(newStep())}><Icon name="plus" size={14} />Add step</button>
          <span class="grow"></span>
          {#if editing !== 'new'}<button type="button" class="btn sm danger press" onclick={() => save(true)} disabled={busy}><Icon name="trash" size={14} />Delete</button>{/if}
          <button type="button" class="btn sm press" onclick={() => { draft = null; editing = ''; }}>Cancel</button>
          <button class="btn sm primary press" disabled={busy}>Save</button>
        </div>
      </form>
    {/if}
    {#if extra.scenes && local && extra.scenes.length > local.length}<p class="hint">Shortcuts from your other PCs are edited there.</p>{/if}
  </div>
</Sheet>

<style>
  .se { display: grid; gap: 12px; padding-top: 4px !important; }
  .lst { list-style: none; padding: 0; }
  .lst :global(.icon) { color: var(--muted); }
  .add { display: flex; flex-wrap: wrap; gap: 8px; }
  .tabs { justify-self: start; max-width: 100%; overflow-x: auto; }
  .tabs [role='tab'] { min-height: 36px; }
  .tabs [role='tab'][aria-selected='true'] { background: var(--raised-hover); color: var(--text); }
  .panel { display: grid; gap: 10px; padding: 12px; border-radius: var(--r-card); background: var(--surface); }
  .panel .input { width: auto; max-width: 100%; justify-self: start; min-width: 200px; }
  .tg { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; padding: 0 12px; border-radius: var(--r-button); border: 1px solid var(--line); background: var(--bg); font-size: 13px; font-weight: 500; color: var(--text); }
  .tg:hover { background: var(--raised); }
  .tg :global(.icon:last-child) { color: var(--muted); }
  .tg[aria-pressed='true'] { border-color: color-mix(in srgb, var(--live) 55%, var(--line)); background: color-mix(in srgb, var(--live) 10%, var(--bg)); }
  .tg[aria-pressed='true'] :global(.icon:last-child) { color: var(--live); }
  .appf { display: grid; gap: 6px; }
  .appr { display: flex; gap: 8px; }
  .appr .input { flex: 1; }
  .full { color: var(--text); font-weight: 600; }
  .lst small.warn { color: var(--text); }
  .ed .row { flex-wrap: wrap; }
  .icons { gap: 4px; }
  .step { gap: 8px; }
  .step .input { flex: 1 1 120px; width: auto; }
  .step .num { flex: 0 0 80px; }
  .n { width: 20px; height: 20px; border-radius: 50%; display: grid; place-items: center; background: var(--raised); font-size: 11px; color: var(--muted); }
  .foot { gap: 8px; }
  .link { color: var(--live); font-weight: 500; }
  .link:hover { text-decoration: underline; }
</style>
