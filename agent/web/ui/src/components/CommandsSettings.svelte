<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Commands (feature "commands", PROTOCOL 57): commands saved on this computer that an allowed phone starts
  // by id. Pasting is the main path: the paste field suggests a name and where the text runs; the rest is optional.
  // Every route used here is this computer's dashboard only (lib/commands.ts); a phone never sends a command's text.
  import { onDestroy, onMount, tick } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { master, onPage, feats } from '../lib/features.svelte'; // on its feature's page, the page's top switch is this switch
  import { host } from '../lib/session.svelte';
  import { openSheet, toast } from '../lib/ui.svelte';
  import { applyConfig, live } from '../lib/store.svelte';
  import { partsOff } from '../lib/features';
  import {
    ICONS, SHELL_LINE, SHELL_NAME, TIMEOUTS, copyName, createCommand, deleteCommand, draftOf, draftProblem, emptyDraft, getCommands, getRun, getShells,
    guessShell, orderCommands, phonesLine, pcsLine, runLine, runTone, runWord, sameDraft, setCommandsOn, stopRun, suggestName, testCommand, textPreview, timeoutText,
    tookText, updateCommand, whereText, type CommandList, type Distro, type Draft, type Run, type SavedCommand, type Shell,
  } from '../lib/commands';

  let list = $state<CommandList | null>(null), failed = $state(''), busy = $state(false);
  let now = $state(Date.now());
  const shells = $derived<Shell[]>(list?.shells?.length ? list.shells : ['sh']);

  function took(l: CommandList) {
    list = l; failed = '';
    // the feature's switch lives in this list: every dashboard part that asks "is Commands on" follows it
    const off = [...partsOff(live.config)].filter((x) => x !== 'commands');
    applyConfig({ offFeatures: l.on ? off : [...off, 'commands'] });
  }
  const load = () => getCommands().then(took).catch((e) => { if (!list) failed = (e as Error).message; });
  let poll = 0;
  onMount(() => { load(); poll = window.setInterval(() => { now = Date.now(); if (!busy && !document.hidden) load(); }, 4000); });
  onDestroy(() => { clearInterval(poll); clearTimeout(watchT); });

  // ---- the feature's switch, and what the person reads the first time ----
  // Turning the feature on from its switch opens this page (lib/features.ts setup): the first time it asks, later it
  // just turns on.
  let asking = $state(false), opened = false;
  $effect(() => {
    if (!list || opened || feats.reveal !== 'commands') return;
    opened = true;
    if (list.on) feats.reveal = ''; else if (list.warned) turn(true); else asking = true;
  });
  async function turn(on: boolean, understood = false) {
    busy = true;
    try { took(await setCommandsOn(on, understood)); asking = false; if (on) feats.reveal = ''; toast(on ? 'Commands on' : 'Commands off'); }
    catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  const flip = () => { if (!list) return; if (list.on) turn(false); else if (list.warned) turn(true); else asking = true; };
  master('commands', () => list && { on: list.on, disabled: busy, flip });

  // ---- a new command: paste, and Orbit fills in the rest until the person changes it ----
  let fresh = $state<Draft>(emptyDraft('sh')), picked = $state({ shell: false, name: false }), more = $state(false);
  const guess = $derived(guessShell(fresh.text, shells));
  function pasted() {
    if (!picked.shell) fresh.shell = guess.shell;
    if (!picked.name) fresh.name = suggestName(fresh.text, list?.maxName);
    if (fresh.shell === 'wsl') wantDistros();
  }
  function clearFresh() { fresh = emptyDraft(guessShell('', shells).shell); picked = { shell: false, name: false }; more = false; }
  $effect(() => { if (list && !fresh.text && !picked.shell) fresh.shell = guessShell('', shells).shell; });

  // ---- the WSL distributions, asked once the editor needs them ----
  let distros = $state<Distro[] | null>(null), distrosAsked = false;
  function wantDistros() {
    if (distrosAsked || !shells.includes('wsl')) return;
    distrosAsked = true;
    getShells().then((r) => (distros = r.distros || [])).catch(() => (distros = []));
  }

  // ---- editing a saved command ----
  let edit = $state<Draft | null>(null);
  const editing = $derived(edit?.id || '');
  function open(c: SavedCommand) {
    if (editing === c.id) { edit = null; return; }
    edit = draftOf(c);
    if (c.shell === 'wsl') wantDistros();
  }
  const saved = (id: string) => list?.commands.find((c) => c.id === id);
  const changed = $derived(!!edit && !!saved(editing) && !sameDraft(edit, draftOf(saved(editing)!)));

  async function act<T>(fn: () => Promise<T>, done?: (v: T) => void): Promise<boolean> {
    busy = true;
    try { const v = await fn(); done?.(v); return true; }
    catch (e) { toast((e as Error).message, { error: true }); load(); return false; }
    finally { busy = false; }
  }
  async function saveNew(test: boolean) {
    const d = { ...fresh }, before = new Set(list?.commands.map((c) => c.id));
    if (!(await act(() => createCommand(d), took))) return;
    const made = list?.commands.find((c) => !before.has(c.id));
    clearFresh();
    toast(`“${d.name.trim()}” saved`);
    if (made) { edit = draftOf(made); if (test) run(made.id); await tick(); document.getElementById(`cmd-${made.id}`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }); }
  }
  async function saveEdit(test = false) {
    if (!edit) return;
    const d = { ...edit };
    if (changed && !(await act(() => updateCommand(d), took))) return;
    if (changed) toast(`“${d.name.trim()}” saved`);
    if (test && d.id) run(d.id);
  }
  const setPhones = (c: SavedCommand) => act(() => updateCommand({ ...draftOf(c), phones: !c.phones }), (l) => {
    took(l);
    if (edit?.id === c.id) edit.phones = !c.phones;
    toast(c.phones ? `Phones can’t run “${c.name}” any more` : `Phones can run “${c.name}”`);
  });
  async function duplicate(c: SavedCommand) {
    if (!list) return;
    const d = { ...draftOf(c), id: undefined, phones: false, agents: false, name: copyName(c.name, list.commands.map((x) => x.name), list.maxName) };
    const at = list.commands.findIndex((x) => x.id === c.id) + 1;
    if (await act(() => createCommand(d, at), took)) toast(`“${d.name}” added. Phones can’t run a copy until you allow it.`);
  }
  async function remove(c: SavedCommand) {
    if (!list) return;
    const at = list.commands.findIndex((x) => x.id === c.id), back = draftOf(c);
    if (!(await act(() => deleteCommand(c.id), took))) return;
    if (editing === c.id) edit = null;
    if (watch?.command === c.id) watch = null;
    toast(`“${c.name}” deleted`, { undo: { until: Date.now() + 8000, run: async () => { took(await createCommand(back, at)); return `“${c.name}” is back`; } } });
  }
  function move(c: SavedCommand, by: number) {
    if (!list) return;
    const ids = list.commands.map((x) => x.id), i = ids.indexOf(c.id), j = i + by;
    if (j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    act(() => orderCommands(ids), took);
  }

  // ---- a test run on this computer, with its output as it comes ----
  let watch = $state<Run | null>(null), watchT = 0, out = $state<HTMLElement | null>(null);
  async function run(id: string) {
    clearTimeout(watchT);
    try { watch = await testCommand(id); follow(); load(); }
    catch (e) { toast((e as Error).message, { error: true }); }
  }
  function follow() {
    clearTimeout(watchT);
    if (!watch || watch.state !== 'running') return;
    const id = watch.id;
    watchT = window.setTimeout(async () => {
      try {
        const r = await getRun(id);
        if (watch?.id !== id) return;
        const stick = !out || out.scrollHeight - out.scrollTop - out.clientHeight < 24;
        watch = r;
        if (stick) tick().then(() => out && (out.scrollTop = out.scrollHeight));
        if (r.state !== 'running') load();
      } catch { /* the next try may work */ }
      follow();
    }, 350);
  }
  const stop = () => watch && stopRun(watch.id).catch((e) => toast((e as Error).message, { error: true }));
  const copyOut = () => watch && navigator.clipboard?.writeText(watch.output).then(() => toast('Output copied')).catch(() => toast('Couldn’t copy', { error: true }));

  const rowsOf = (text: string, min: number) => Math.min(14, Math.max(min, text.split('\n').length + (text.length > 240 ? 1 : 0)));
  const dirHint = (s: Shell) => (s === 'wsl' ? 'Your Linux home folder' : 'Your home folder');
  const dirExample = (s: Shell) => (s === 'wsl' ? '/home/you/project' : s === 'sh' ? '/home/you/project' : 'C:\\Projects\\app');
  const here = $derived(live.devices?.find?.((d: { source?: string }) => d.source === 'self')?.name || '');
</script>

<!-- the fields of one command: a new one (fresh) and a saved one being edited share them -->
{#snippet fields(d: Draft, isNew: boolean)}
  <div class="f2">
    <label class="fl"><span>Name</span>
      <input class="input" type="text" maxlength={list?.maxName} bind:value={d.name} placeholder="What your phone shows" oninput={() => isNew && (picked.name = true)} /></label>
    <div class="fl"><span>Icon</span>
      <div class="icons" role="radiogroup" aria-label="Icon">
        {#each ICONS as ic (ic)}<button type="button" role="radio" aria-checked={d.icon === ic} aria-label={ic} title={ic} onclick={() => (d.icon = ic)}><Icon name={ic} size={16} /></button>{/each}
      </div></div>
  </div>
  <div class="fl"><span>Runs in</span>
    <div class="where">
      <div class="seg" role="radiogroup" aria-label="Runs in">
        {#each [...new Set([...shells, d.shell])] as s (s)}
          <button type="button" role="radio" aria-checked={d.shell === s} onclick={() => { d.shell = s; if (isNew) picked.shell = true; if (s === 'wsl') wantDistros(); }}>{SHELL_NAME[s]}</button>
        {/each}
      </div>
      {#if d.shell === 'wsl' && d.distro}<!-- the default distribution unless one was picked -->
        <select class="input sel" aria-label="WSL distribution" bind:value={d.distro}>
          <option value="">{distros?.find((x) => x.default) ? `Default (${distros.find((x) => x.default)?.name})` : 'Default distribution'}</option>
          {#each distros || [] as x (x.name)}<option value={x.name}>{x.name}</option>{/each}
          {#if d.distro && !(distros || []).some((x) => x.name === d.distro)}<option value={d.distro}>{d.distro}</option>{/if}
        </select>
      {/if}
    </div>
    <small class="note">{isNew && !picked.shell && guess.why ? guess.why : SHELL_LINE[d.shell]}{#if d.shell === 'wsl' && distros && !distros.length}{' '}Orbithread found no WSL distribution on this PC.{/if}</small>
  </div>
  <div class="f2">
    <label class="fl"><span>Folder</span>
      <input class="input mono" type="text" bind:value={d.dir} placeholder={dirHint(d.shell)} spellcheck="false" autocomplete="off" />
      <small class="note">Where it starts. Empty: {d.shell === 'wsl' ? 'your Linux home folder' : 'your home folder'}. Example: {dirExample(d.shell)}</small></label>
  </div>
  <div class="opts">
    <div class="opt"><span class="grow">Phones can run this<small>Off: only you, here, with Test run.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={d.phones} aria-label="Phones can run this" onclick={() => (d.phones = !d.phones)}></button></div>
    <div class="opt" class:dim={!d.phones}><span class="grow">Safe to run with one tap<small>Off: the phone asks for a hold first, so a touch in a pocket runs nothing.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={d.oneTap} aria-label="Safe to run with one tap" disabled={!d.phones} onclick={() => (d.oneTap = !d.oneTap)}></button></div>
    <div class="opt"><span class="grow">Agents on your other computers can run this<small>Off: none can. It needs a folder, and “Run its agents’ jobs here” for that computer in Permissions.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={d.agents} aria-label="Agents on your other computers can run this" onclick={() => (d.agents = !d.agents)}></button></div>
    {#if d.agents || d.pull}
    <div class="opt"><span class="grow">Get the newest code first<small>Runs git pull --ff-only in the folder before the command. If that fails, the command doesn’t run.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={d.pull} aria-label="Get the newest code first" onclick={() => (d.pull = !d.pull)}></button></div>
    {/if}
    {#if d.several}<!-- only where it was turned on -->
    <div class="opt"><span class="grow">Allow several runs at once<small>Off: a second start waits until the first has ended.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={d.several} aria-label="Allow several runs at once" onclick={() => (d.several = !d.several)}></button></div>
    {/if}
  </div>
{/snippet}

{#snippet pill(c: SavedCommand)}
  {@const r = watch && watch.command === c.id ? watch : c.last}
  <span class="pill {runTone(r)}"><i></i>{runLine(r, now, here)}</span>
{/snippet}

{#snippet console(r: Run)}
  <div class="con {runTone(r)}" transition:slide={{ duration: 160 }}>
    <div class="conh"><i></i><b>{runWord(r)}</b><span>{r.state === 'running' ? `for ${tookText(Math.max(r.ms, now - Date.parse(r.startedAt)))}` : `after ${tookText(r.ms)}`}</span>
      <span class="grow"></span>
      {#if r.output}<button type="button" class="btn sm ghost press" onclick={copyOut}><Icon name="copy" size={14} />Copy</button>{/if}
      {#if r.state === 'running'}<button type="button" class="btn sm press" onclick={stop}><Icon name="stop" size={14} />Stop</button>{/if}
      <button type="button" class="ib sm press" aria-label="Close the output" onclick={() => { clearTimeout(watchT); watch = null; }}><Icon name="close" size={15} /></button></div>
    <pre class="mono" bind:this={out} aria-label="Output">{r.error ? r.error : r.output || (r.state === 'running' ? 'Waiting for output…' : 'It printed nothing.')}</pre>
  </div>
{/snippet}

{#if failed}
  <p class="hint lead" role="alert">Orbithread couldn’t load your commands: {failed}</p>
{:else if list}
  {#if !onPage('commands')}
    <div class="group"><div class="row" id="s-cmd-on"><Icon name="terminal" /><span class="grow">Commands<small>Save commands on {host.here} and run them from your phone.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={list.on} aria-label="Commands" disabled={busy} onclick={flip}></button></div></div>
  {/if}

  {#if asking && !list.on}
    <div class="warnbox" role="alertdialog" aria-labelledby="cmd-warn-h" transition:slide={{ duration: 180 }}>
      <Icon name="shield" size={22} />
      <div>
        <h3 id="cmd-warn-h">Before you turn this on</h3>
        <p>Anyone holding a phone you allowed can run these commands on {host.here}, as you, without being at it.</p>
        <ul>
          <li>A phone only picks a command from your list. It can’t type one, change one or see its text.</li>
          <li>Each command has its own “Phones can run this” switch, and each phone needs “Run saved commands” in Permissions.</li>
          <li>Orbithread writes every run to its log with the phone’s name, and shows it on {host.here} while it runs.</li>
        </ul>
        <div class="wb">
          <button type="button" class="btn primary press" disabled={busy} onclick={() => turn(true, true)}>I understand, turn on Commands</button>
          <button type="button" class="btn ghost press" disabled={busy} onclick={() => { asking = false; feats.reveal = ''; }}>Not now</button>
        </div>
      </div>
    </div>
  {:else if !list.on}
    <p class="offnote"><Icon name="lock" size={15} />Commands is off: no phone can run anything.</p>
  {/if}

  <h3 class="label first" id="s-cmd-new">New command</h3>
  <div class="new" class:filled={!!fresh.text.trim()}>
    <textarea class="paste mono" rows={rowsOf(fresh.text, 3)} maxlength={list.maxText} bind:value={fresh.text} oninput={pasted} spellcheck="false" autocomplete="off" autocapitalize="off"
      aria-label="Paste a command" placeholder={'Paste a command or a short script here.\nOrbit suggests a name and where it runs. Nothing runs until you test it or a phone asks.'}></textarea>
    {#if fresh.text.trim()}
      {@const why = draftProblem(fresh, list)}
      <div class="quick" transition:slide={{ duration: 160 }}>
        {#if more}
          <div class="form" transition:slide={{ duration: 160 }}>{@render fields(fresh, true)}</div>
        {:else}
          <div class="sum">
            <input class="input name" type="text" maxlength={list.maxName} bind:value={fresh.name} placeholder="Name" aria-label="Name" oninput={() => (picked.name = true)} />
            <span class="in">runs in <b>{SHELL_NAME[fresh.shell]}</b>{#if guess.why && !picked.shell}<small>{guess.why}</small>{/if}</span>
          </div>
        {/if}
        <div class="foot">
          <button type="button" class="btn sm ghost press" onclick={() => { more = !more; if (fresh.shell === 'wsl') wantDistros(); }}><Icon name={more ? 'chevron_up' : 'chevron_down'} size={14} />{more ? 'Fewer options' : 'Where it runs, folder, time limit, phones'}</button>
          <span class="grow">{#if why}<small class="why">{why}</small>{/if}</span>
          <button type="button" class="btn sm ghost press" onclick={clearFresh}>Clear</button>
          <button type="button" class="btn sm press" disabled={busy || !!why || list.commands.length >= list.maxCount} onclick={() => saveNew(true)}><Icon name="play" size={14} />Save and test</button>
          <button type="button" class="btn sm primary press" disabled={busy || !!why || list.commands.length >= list.maxCount} onclick={() => saveNew(false)}>Save command</button>
        </div>
        {#if list.commands.length >= list.maxCount}<small class="why">Orbithread keeps {list.maxCount} commands at most. Delete one first.</small>{/if}
      </div>
    {/if}
  </div>

  <h3 class="label" id="s-cmd-list">Your commands{#if list.commands.length}<small>{list.commands.length} of {list.maxCount}</small>{/if}</h3>
  {#if !list.commands.length}
    <div class="empty"><Icon name="terminal" size={20} /><p>No commands yet. Paste one above: a build, a backup, a restart, anything you would type in a terminal.</p></div>
  {:else}
    <ul class="cmds">
      {#each list.commands as c, i (c.id)}
        {@const openNow = editing === c.id && edit}
        <li id="cmd-{c.id}" class:open={!!openNow}>
          <div class="head">
            <span class="tile" class:on={c.phones}><Icon name={c.icon || 'terminal'} size={18} /></span>
            <button type="button" class="main" aria-expanded={!!openNow} onclick={() => open(c)}>
              <b>{c.name}</b><code>{textPreview(c.text)}</code>
              <span class="meta"><span class="wh">{whereText(c)}</span>{@render pill(c)}</span>
            </button>
            {#if !openNow}<!-- the open row has this switch among its options -->
              <label class="ph" title={c.phones ? 'Phones can run this' : 'Only you, here'}><span>Phones</span>
                <button type="button" class="switch" role="switch" aria-checked={!!c.phones} aria-label={`Phones can run ${c.name}`} disabled={busy} onclick={() => setPhones(c)}></button></label>
            {/if}
            <button type="button" class="ib press" aria-label={`Test run ${c.name}`} title="Test run here" disabled={watch?.command === c.id && watch.state === 'running'} onclick={() => run(c.id)}><Icon name="play" size={17} /></button>
            <button type="button" class="ib press" aria-label={`Edit ${c.name}`} title="Edit" onclick={() => open(c)}><Icon name={openNow ? 'chevron_up' : 'edit'} size={17} /></button>
          </div>
          {#if watch && watch.command === c.id}{@render console(watch)}{/if}
          {#if openNow}
            {@const d = openNow}
            {@const why = draftProblem(d, list)}
            <div class="body" transition:slide={{ duration: 180 }}>
              <textarea class="paste mono" rows={rowsOf(d.text, 2)} maxlength={list.maxText} bind:value={d.text} spellcheck="false" autocomplete="off" autocapitalize="off" aria-label="The command"></textarea>
              <div class="form">{@render fields(d, false)}</div>
              <div class="foot">
                <button type="button" class="ib sm press" aria-label="Move up" title="Move up" disabled={busy || i === 0} onclick={() => move(c, -1)}><Icon name="chevron_up" size={15} /></button>
                <button type="button" class="ib sm press" aria-label="Move down" title="Move down" disabled={busy || i === list.commands.length - 1} onclick={() => move(c, 1)}><Icon name="chevron_down" size={15} /></button>
                <button type="button" class="btn sm ghost press" disabled={busy || list.commands.length >= list.maxCount} onclick={() => duplicate(c)}><Icon name="copy" size={14} />Duplicate</button>
                <button type="button" class="btn sm ghost danger press" disabled={busy} onclick={() => remove(c)}><Icon name="trash" size={14} />Delete</button>
                <span class="grow">{#if why}<small class="why">{why}</small>{/if}</span>
                <button type="button" class="btn sm press" disabled={busy || !!why} onclick={() => saveEdit(true)}><Icon name="play" size={14} />{changed ? 'Save and test' : 'Test run'}</button>
                <button type="button" class="btn sm primary press" disabled={busy || !!why || !changed} onclick={() => saveEdit()}>{changed ? 'Save changes' : 'Saved'}</button>
              </div>
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}

  <h3 class="label" id="s-cmd-phones">Who can run them</h3>
  <div class="group">
    <div class="row"><Icon name="phone" /><span class="grow">{phonesLine(list.allowed, list.asking)}
      <small>A phone needs “Run saved commands” in Permissions, and the command’s own “Phones” switch.</small></span>
      <button type="button" class="btn sm press" onclick={() => openSheet('settings', 'perms')}>Permissions</button></div>
    <div class="row"><Icon name="terminal" /><span class="grow">{pcsLine(list.allowedPCs, list.askingPCs)}
      <small>Coding agents there see the marked commands’ names and folders, never their text, and get what a run prints. Off for every computer until you allow it.</small></span></div>
    <div class="row"><Icon name="clock" /><span class="grow">What a run keeps
      <small>The first 64 KB of what it prints and its last 5 results, in memory until Orbithread quits. At most 4 commands run at once.</small></span></div>
  </div>
{/if}

<style>
  .label { padding: 18px 4px 6px; scroll-margin-top: 8px; display: flex; align-items: baseline; gap: 8px; }
  .label.first { padding-top: 4px; }
  .label small { color: var(--muted); font-weight: 400; font-size: var(--fs-meta); }
  .lead { padding: 8px 4px; }

  .warnbox { display: flex; gap: 14px; padding: 16px 18px; margin: 2px 0 8px; border-radius: var(--r-card); background: color-mix(in srgb, var(--warn) 9%, var(--surface)); border: 1px solid color-mix(in srgb, var(--warn) 38%, var(--line)); }
  .warnbox > :global(svg) { color: var(--warn); flex: none; margin-top: 2px; }
  .warnbox h3 { font-size: 15px; font-weight: 600; margin: 0 0 4px; }
  .warnbox p { margin: 0 0 8px; line-height: 1.45; }
  .warnbox ul { margin: 0 0 12px; padding-left: 18px; display: grid; gap: 4px; color: var(--muted); font-size: 13px; line-height: 1.45; }
  .wb { display: flex; gap: 8px; flex-wrap: wrap; }
  .offnote { display: flex; align-items: center; gap: 8px; margin: 2px 0 6px; padding: 9px 12px; border-radius: 12px; background: var(--surface); color: var(--muted); font-size: 13px; }

  .new { border-radius: var(--r-card); background: var(--surface); border: 1px dashed color-mix(in srgb, var(--muted) 45%, var(--line)); transition: border-color .15s; }
  .new:focus-within, .new.filled { border-style: solid; border-color: color-mix(in srgb, var(--live) 55%, var(--line)); }
  .paste { display: block; width: 100%; resize: vertical; min-height: 84px; padding: 14px 16px; border: 0; outline: 0; background: transparent; color: var(--text); line-height: 1.55; tab-size: 2; white-space: pre; overflow-x: auto; }
  .paste::placeholder { color: var(--muted); white-space: pre-wrap; font-family: inherit; }
  .quick { border-top: 1px solid var(--line); padding: 12px 14px; display: grid; gap: 12px; }
  .sum { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
  .sum .name { max-width: 260px; min-height: 34px; padding: 5px 10px; font-weight: 500; }
  .sum .in { color: var(--muted); font-size: 13px; }
  .sum .in b { color: var(--text); font-weight: 500; }
  .sum .in small { display: inline; margin-left: 8px; color: var(--muted); font-size: var(--fs-meta); }
  .foot { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  .foot .grow { flex: 1; min-width: 0; }
  .why { color: var(--warn); font-size: var(--fs-meta); }

  .form { display: grid; gap: 14px; }
  .f2 { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 14px 18px; }
  .fl { display: grid; gap: 5px; align-content: start; min-width: 0; }
  .fl > span { font-size: var(--fs-meta); color: var(--muted); font-weight: 500; }
  .fl .input { min-height: 34px; padding: 5px 10px; font-size: 13px; }
  .note { color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .sel { width: auto; max-width: 100%; }
  .where { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
  .icons { display: flex; flex-wrap: wrap; gap: 2px; }
  .icons button { width: 30px; height: 30px; display: grid; place-items: center; border-radius: 9px; color: var(--muted); }
  .icons button:hover { background: var(--raised); color: var(--text); }
  .icons button[aria-checked='true'] { background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--live); }
  .opts { display: grid; border-radius: 12px; background: var(--bg); border: 1px solid var(--line); }
  .opt { display: flex; align-items: center; gap: 12px; padding: 9px 12px; font-size: 13px; }
  .opt + .opt { border-top: 1px solid var(--line); }
  .opt .grow { flex: 1; min-width: 0; }
  .opt small { display: block; color: var(--muted); font-size: var(--fs-meta); }
  .opt.dim .grow { opacity: .55; }
  .switch:disabled { opacity: .5; cursor: default; }

  .empty { display: flex; align-items: center; gap: 12px; padding: 18px 16px; border-radius: var(--r-card); background: var(--surface); color: var(--muted); }
  .empty p { margin: 0; font-size: 13px; line-height: 1.45; }

  .cmds { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; }
  .cmds > li { border-radius: var(--r-card); background: var(--surface); border: 1px solid transparent; overflow: hidden; }
  .cmds > li.open { border-color: color-mix(in srgb, var(--live) 40%, var(--line)); }
  .head { display: flex; align-items: center; gap: 10px; padding: 10px 10px 10px 12px; }
  .tile { flex: none; width: 38px; height: 38px; border-radius: 11px; display: grid; place-items: center; background: var(--raised); color: var(--muted); }
  .tile.on { background: color-mix(in srgb, var(--live) 14%, var(--raised)); color: var(--live); }
  .main { flex: 1; min-width: 0; display: grid; gap: 2px; text-align: left; padding: 2px 4px; border-radius: 8px; }
  .main b { font-weight: 600; font-size: 14px; overflow-wrap: anywhere; }
  .main code { font-family: ui-monospace, 'Cascadia Mono', Consolas, monospace; font-size: 12px; color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .meta { display: flex; align-items: center; gap: 10px; min-width: 0; margin-top: 3px; font-size: var(--fs-meta); color: var(--muted); }
  .wh { padding: 1px 7px; border-radius: 6px; background: var(--raised); white-space: nowrap; min-width: 0; flex: 0 1 auto; overflow: hidden; text-overflow: ellipsis; }
  .pill { flex: none; white-space: nowrap; display: inline-flex; align-items: center; gap: 6px; }
  .pill i, .conh i { width: 7px; height: 7px; border-radius: 50%; background: var(--muted); flex: none; }
  .pill.none i { opacity: .4; }
  .ok i { background: var(--live); }
  .bad i { background: var(--bad); }
  .warn i { background: var(--warn); }
  .live i { background: var(--live); animation: pulse 1.1s ease-in-out infinite; }
  .pill.bad, .pill.warn { color: var(--text); }
  @keyframes pulse { 50% { opacity: .25; } }
  @media (prefers-reduced-motion: reduce) { .live i { animation: none; } }
  .ph { display: flex; align-items: center; gap: 8px; font-size: var(--fs-meta); color: var(--muted); padding: 0 4px; }

  .con { margin: 0 12px 12px; border-radius: 12px; background: var(--bg); border: 1px solid var(--line); overflow: hidden; }
  .conh { display: flex; align-items: center; gap: 8px; padding: 6px 6px 6px 12px; font-size: 13px; border-bottom: 1px solid var(--line); }
  .conh b { font-weight: 600; }
  .conh > span { color: var(--muted); }
  .conh .grow { flex: 1; }
  .con.bad .conh b { color: var(--bad); }
  .con.warn .conh b { color: var(--warn); }
  .con pre { margin: 0; padding: 10px 12px; max-height: 260px; min-height: 44px; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; font-size: 12.5px; line-height: 1.5; user-select: text; }

  .body { border-top: 1px solid var(--line); padding: 0 14px 12px; display: grid; gap: 12px; }
  .body .paste { margin: 10px 0 0; padding: 10px 12px; border-radius: 12px; background: var(--bg); border: 1px solid var(--line); min-height: 60px; }
  .body .paste:focus { border-color: color-mix(in srgb, var(--live) 60%, var(--line)); }
  @media (max-width: 620px) { .f2 { grid-template-columns: 1fr; } .ph span { display: none; } .meta { flex-wrap: wrap; } .pill { white-space: normal; flex: 0 1 auto; align-items: flex-start; } .pill i { margin-top: 5px; } }
</style>
