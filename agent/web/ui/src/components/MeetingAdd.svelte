<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The Meetings page's two ways in besides a live meeting (PROTOCOL 66, lib/meetroutines.ts): Add a recording (an
  // audio or video file: a meeting, or someone testing an app; Orbithread reads it, writes its notes or test report,
  // and hands it to the routine chosen) and Start a test session (talk while you test; spoken issues and the Orbit
  // shortcut mark issues with screenshots). A small dialog over the page, like notes/Ask.svelte.
  import { onMount } from 'svelte';
  import { fade, fly } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { getRoutines, getTestWindows, importRecording, RECORDING_ACCEPT, RECORDING_TYPES, recordingOk, routineChoices, routineFor, startTest, testWindowLabel, titleFromFile,
    type MeetingKind, type Routine, type TestWindow } from '../lib/meetroutines';
  import { reduced } from '../lib/ui.svelte';

  let { mode, routines, ondone }: { mode: 'import' | 'test'; routines: Routine[]; ondone: (said: string | null, id?: string) => void } = $props();
  const ms = (n: number) => (reduced() ? 0 : n);
  // every routine, the ones off too (the page's list, read again when this opens): a routine chosen here gets the
  // hand-off on or off, whatever its earlier hand-offs are doing
  let fresh = $state<Routine[] | null>(null);
  const choices = $derived(routineChoices(fresh ?? routines));

  let box = $state<HTMLElement>(), picker = $state<HTMLInputElement>(), titleEl = $state<HTMLInputElement>();
  let file = $state<File | null>(null), title = $state(''), kind = $state<MeetingKind>('meeting'), routine = $state('');
  let busy = $state(false), part = $state(0), err = $state('');
  // the app to test (a test session): one of the open windows, or none (the front window that isn't a coding tool's)
  let wins = $state<TestWindow[]>([]), win = $state('');
  let ctl: AbortController | null = null;

  onMount(() => {
    const from = document.activeElement as HTMLElement | null;
    (mode === 'test' ? titleEl : box)?.focus({ preventScroll: true });
    return () => { ctl?.abort(); if (from?.isConnected) from.focus({ preventScroll: true }); };
  });
  // a test session or a test recording goes to the first routine for test sessions, unless one was chosen
  let chose = false;
  function pickRoutineFor(k: MeetingKind) {
    if (chose || routine) return;
    routine = routineFor(fresh ?? routines, k);
  }
  onMount(() => {
    getRoutines().then((r) => { fresh = r.routines; if (routine && !r.routines.some((x) => x.id === routine)) routine = ''; pickRoutineFor(mode === 'test' ? 'test' : kind); }, () => {});
    if (mode !== 'test') return;
    pickRoutineFor('test');
    getTestWindows().then((l) => (wins = l), () => {}); // none where windows can't be listed: the picker stays hidden
  });

  function picked(f: File | undefined) {
    err = '';
    if (!f) return;
    if (!recordingOk(f.name)) { err = `Orbithread reads ${RECORDING_TYPES.join(', ')} files.`; return; }
    file = f;
    if (!title.trim()) title = titleFromFile(f.name);
  }
  function setKind(k: MeetingKind) { kind = k; pickRoutineFor(k); }

  function key(e: KeyboardEvent) {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); cancel(); }
  }
  function cancel() { ctl?.abort(); ondone(null); }
  async function submit(e: Event) {
    e.preventDefault();
    if (busy) return;
    err = '';
    busy = true;
    try {
      if (mode === 'import') {
        if (!file) { err = 'Choose a file first.'; return; }
        ctl = new AbortController();
        const r = await importRecording(file, { title, kind, routine, signal: ctl.signal, onp: (p) => (part = p) });
        ondone(kind === 'test' ? 'Added. Orbithread reads it, then writes the test report.' : 'Added. Orbithread reads it, then writes the notes.', r.id);
      } else {
        await startTest({ routine, title, app: wins.find((w) => w.id === win) ?? null });
        ondone('Test session started. Say what’s wrong as you go, or press the Orbithread shortcut to mark an issue.');
      }
    } catch (x) {
      if (!(x as { cancelled?: boolean }).cancelled) err = (x as Error).message;
    } finally { busy = false; ctl = null; }
  }
</script>

<div class="ask" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget && !busy) cancel(); }} transition:fade={{ duration: ms(140) }}>
  <div class="box" role="dialog" aria-modal="true" aria-label={mode === 'import' ? 'Add a recording' : 'Start a test session'} tabindex="-1" bind:this={box} onkeydown={key}
    transition:fly={{ y: 16, duration: ms(220), opacity: 0 }}>
    <form class="fm" onsubmit={submit}>
      <h3>{mode === 'import' ? 'Add a recording' : 'Start a test session'}</h3>
      {#if mode === 'import'}
        <p class="hint">A recording of a meeting, or a screen recording of someone testing. Orbithread reads it and writes the notes, or a test report for a test.</p>
        <input type="file" accept={RECORDING_ACCEPT} hidden bind:this={picker} onchange={(e) => { picked(e.currentTarget.files?.[0]); e.currentTarget.value = ''; }} />
        <button type="button" class="btn sm press file" disabled={busy} onclick={() => picker?.click()}>
          <Icon name="upload" size={15} /><span>{file ? file.name : 'Choose a file'}</span></button>
        <label class="fl"><span>Title</span><input class="input" bind:value={title} placeholder="The file’s name" disabled={busy} spellcheck="false" autocomplete="off" maxlength="120" /></label>
        <div class="fl"><span id="ma-kind">It is</span>
          <span class="seg" role="group" aria-labelledby="ma-kind">
            <button type="button" aria-pressed={kind === 'meeting'} disabled={busy} onclick={() => setKind('meeting')}>A meeting</button>
            <button type="button" aria-pressed={kind === 'test'} disabled={busy} onclick={() => setKind('test')}>Someone testing</button>
          </span></div>
      {:else}
        <p class="hint">Use the app and talk. Say what’s wrong (“this button is broken”, “the total is wrong”), or press the Orbithread shortcut to mark an issue. Orbithread keeps screenshots of the screen around each issue. Only your microphone is recorded. End it like a meeting.</p>
        <label class="fl"><span>Title</span><input class="input" bind:this={titleEl} bind:value={title} placeholder="Test session" disabled={busy} spellcheck="false" autocomplete="off" maxlength="120" /></label>
        {#if wins.length}
          <label class="fl"><span>App to test</span>
            <select class="input" bind:value={win} disabled={busy}>
              <option value="">The window in front (not a coding tool or terminal)</option>
              {#each wins as w (w.id)}<option value={w.id}>{testWindowLabel(w)}</option>{/each}
            </select></label>
        {/if}
      {/if}
      <label class="fl"><span>Hand to</span>
        <select class="input" bind:value={routine} disabled={busy} onchange={() => (chose = true)}>
          <option value="">{choices.length ? 'No routine' : 'No routine (add one in Routines)'}</option>
          {#each choices as r (r.id)}<option value={r.id}>{r.label}</option>{/each}
        </select></label>
      {#if busy && mode === 'import'}
        <div class="bar" role="progressbar" aria-label="Sending the file" aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(part * 100)}><span style:width={`${Math.round(part * 100)}%`}></span></div>
      {/if}
      {#if err}<p class="err" role="alert">{err}</p>{/if}
      <div class="acts">
        <button type="button" class="btn sm ghost press" onclick={cancel}>Cancel</button>
        <button type="submit" class="btn sm primary press" disabled={busy || (mode === 'import' && !file)}>
          {#if busy}<span class="spin" aria-hidden="true"></span>{/if}{mode === 'import' ? (busy ? 'Sending…' : 'Add') : 'Start'}</button>
      </div>
    </form>
  </div>
</div>

<style>
  .ask { position: fixed; inset: 0; z-index: 70; background: color-mix(in srgb, var(--bg) 55%, transparent); backdrop-filter: blur(4px); display: flex; align-items: center; justify-content: center; padding: 16px; }
  .box { width: min(460px, 100%); max-height: calc(100vh - 32px); overflow: auto; padding: 18px; border-radius: 18px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 30px 70px -20px #000c; outline: none; }
  .fm { display: grid; gap: 12px; }
  h3 { font-size: 15px; font-weight: 600; }
  .fl { display: grid; gap: 6px; font-size: 13px; }
  .fl > span:first-child { color: var(--muted); font-size: var(--fs-meta); }
  .fl .seg { justify-self: start; }
  .file { justify-self: start; max-width: 100%; }
  .file span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .bar { height: 6px; border-radius: 3px; background: var(--raised); overflow: hidden; }
  .bar span { display: block; height: 100%; background: var(--live); transition: width .2s; }
  .err { color: var(--danger); font-size: 13px; }
  .acts { display: flex; justify-content: flex-end; gap: 8px; margin-top: 4px; }
  .spin { width: 12px; height: 12px; }
</style>
