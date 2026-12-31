<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The Meetings page (PROTOCOL 49.9, lib/meetings.ts): what is happening now (Start a meeting, or the meeting on with
  // Pause / Resume and End: the island's state and calls), then every meeting newest first by day, with search, and
  // one meeting opened beside the list (wide) or in its place (narrow): its notes, transcript, pictures and sound, and
  // what can be done to it. The meetings stay in Orbit Notes (Meetings/ and its database); Open in Notes edits them
  // there. The gear opens Meetings' settings. Live: the list again every few seconds while something happens to a
  // meeting (a meeting on, a reading, notes being written), else now and then and on each vault change. Meeting
  // routines (PROTOCOL 66, lib/meetroutines.ts): Add a recording, Start a test session, the Routines panel, each row's
  // kind and hand-off, and Hand to routine in a meeting's menu; all hidden while Orbit has no routines (an older one).
  import '../lib/md.css';
  import { onDestroy, onMount, tick, untrack } from 'svelte';
  import Ask from '../notes/Ask.svelte';
  import GatedButton from './GatedButton.svelte'; // needs this computer's microphone permission (lib/gate.ts)
  import { openMacPermission, osNeed } from '../lib/gate.svelte';
  import Icon from './Icon.svelte';
  import MeetContext from './MeetContext.svelte';
  import Menu, { type Item } from './Menu.svelte';
  import MeetingAdd from './MeetingAdd.svelte';
  import MeetingRoutines from './MeetingRoutines.svelte';
  import Sheet from './Sheet.svelte';
  import { ApiError } from '../lib/api';
  import { esc, renderMarkdown } from '../lib/markdown';
  import { deleteMeeting, deleteSound, notesNow, readAgain, readingAll, writeNotes } from '../lib/meetnotes';
  import { byDay, clock, firstLine, getMeeting, getMeetings, lengthWords, longDate, matches, nowWords, rowState, setLine, soundDate,
    whichMeeting, withWords, type Meeting, type RowState } from '../lib/meetings';
  import { cancelJob, cancellable, getRoutines, handTo, kindBadges, linkLabel, routineChip, routineChoices, settleActs, settleJob, settleSaid, type Routine, type Settle } from '../lib/meetroutines';
  import { hereWay, markBroken, paperHtml, savePdf } from '../lib/notepdf';
  import { nextSpeed, soundPlayer, speedLabel } from '../lib/fileview';
  import { fileUrl, parentOf, shownProps, vault, vaultLive, type Note } from '../lib/notes.svelte';
  import { featureOn } from '../lib/features.svelte';
  import { openSheet, toast, ui } from '../lib/ui.svelte';
  import { getVoice, pauseMeeting, recordMeeting, setMeeting, type VoiceSettings } from '../lib/voice';

  let { arg = '' }: { arg?: string } = $props();

  type Tab = 'notes' | 'transcript' | 'pictures' | 'sound';
  let list = $state<Meeting[]>([]), more = $state(false), model = $state({ id: '', name: '' }), loaded = $state(false), loadErr = $state('');
  let voice = $state<VoiceSettings | null>(null), now = $state(Date.now());
  let q = $state(''), selId = $state(''), one = $state<Meeting | null>(null), tab = $state<Tab>('notes');
  let doc = $state<Note | null>(null), docErr = $state(''), busy = $state(''), menuBtn = $state<HTMLElement>(), menu = $state(false);
  let big = $state(-1); // the picture shown large (index in pictures; -1 none)
  let asking = $state<{ title: string; text: string; ok: string; done: (v: string | null) => void } | null>(null);
  let listEl = $state<HTMLElement>(), searchEl = $state<HTMLInputElement>(), limit = 300;
  let timer: ReturnType<typeof setTimeout> | undefined, gone = false, armed = !!untrack(() => arg);
  const way = hereWay();
  let routines = $state<Routine[]>([]), routinesOn = $state(false), adding = $state<'import' | 'test' | null>(null), routinesOpen = $state(false);

  const shown = $derived(list.filter((m) => matches(m, q)));
  const days = $derived(byDay(shown, new Date(now)));
  const reading = $derived(list.map((m) => m.reading).filter((r) => !!r && !r.ended) as NonNullable<Meeting['reading']>[]);
  const all = $derived(readingAll(reading));
  const cur = $derived(selId ? (one?.id === selId ? { ...one, ...pick(list.find((m) => m.id === selId)) } : list.find((m) => m.id === selId) ?? null) : null);
  const meet = $derived(voice?.meeting.on ? nowWords(voice.meeting, now) : null);
  const set = $derived(voice ? setLine(voice.meeting, voice.claude.enabled) : '');
  const tabs = $derived(cur ? ([cur.notes && cur.note ? 'notes' : '', cur.transcript && cur.folder ? 'transcript' : '', cur.shots && cur.folder ? 'pictures' : '',
    cur.sound.length && cur.folder ? 'sound' : ''].filter(Boolean) as Tab[]) : []);
  const notesHere = $derived(featureOn('notes'));
  const narrowOne = $derived(!ui.wide && !!cur);
  const curSt = $derived(cur ? rowState(cur, list) : null);

  // pick: the list's live fields of a meeting (its pictures come only with the one)
  function pick(m: Meeting | undefined): Partial<Meeting> {
    if (!m) return {};
    const { pictures: _p, ...rest } = m;
    return rest;
  }

  // load reads the list (and the meeting on); again soon while something happens to a meeting, else now and then.
  async function load() {
    clearTimeout(timer);
    if (gone) return;
    if (!document.hidden) {
      const [l, v] = await Promise.allSettled([getMeetings(limit), getVoice()]);
      if (l.status === 'fulfilled') { list = l.value.meetings; more = l.value.more; model = l.value.model; loadErr = ''; }
      else if (!loaded) loadErr = (l.reason as Error).message;
      if (v.status === 'fulfilled') voice = v.value;
      loaded = true;
      now = Date.now();
      if (armed) { armed = false; const id = whichMeeting(list, arg); if (id) open(id); }
    }
    const lively = !!voice?.meeting.on || list.some((m) => m.recording || m.writing || (m.reading && !m.reading.ended));
    if (!gone) timer = setTimeout(load, lively ? 3000 : 20000);
  }
  // the routines: for Hand to routine and the dialogs; none (and no routine buttons) from an Orbit without them
  async function loadRoutines() {
    try { routines = (await getRoutines()).routines; routinesOn = true; } catch (e) { if ((e as ApiError).status === 404) routinesOn = false; }
  }
  onMount(() => { loadRoutines(); });
  onMount(() => { load(); const vis = () => { if (!document.hidden) load(); }; document.addEventListener('visibilitychange', vis); return () => document.removeEventListener('visibilitychange', vis); });
  onDestroy(() => { gone = true; clearTimeout(timer); });
  // a vault change (notes written, a meeting renamed, deleted elsewhere): the list and the meeting open again
  let seen = vaultLive.tick, vt = 0;
  $effect(() => {
    const t = vaultLive.tick;
    if (t === seen) return;
    seen = t;
    clearTimeout(vt);
    vt = window.setTimeout(() => untrack(() => { load(); if (selId) loadOne(); }), 400);
  });
  onDestroy(() => clearTimeout(vt));

  // ---- one meeting ----
  async function open(id: string) {
    if (selId !== id) { selId = id; one = null; doc = null; docErr = ''; big = -1; tab = 'notes'; }
    await loadOne();
    if (!ui.wide) await tick(), document.querySelector<HTMLElement>('.one h2')?.focus({ preventScroll: true });
  }
  async function loadOne() {
    const id = selId;
    try { const m = await getMeeting(id); if (selId === id) one = m; } catch (e) {
      if (selId === id && (e as ApiError).status === 404) { selId = ''; one = null; } // deleted meanwhile
    }
  }
  function back() {
    const id = selId;
    selId = ''; one = null; doc = null; big = -1;
    tick().then(() => listEl?.querySelector<HTMLElement>(`[data-id="${CSS.escape(id)}"]`)?.focus());
  }
  // the tab shown: the one asked for, else the first there is
  const at = $derived(tabs.includes(tab) ? tab : tabs[0] ?? null);
  const docPath = $derived(!cur ? '' : at === 'notes' ? cur.note : at === 'transcript' ? `${cur.folder}/transcript.md` : '');
  let docT = 0;
  $effect(() => {
    const p = docPath; void vaultLive.tick;
    if (!p) { doc = null; return; }
    untrack(() => {
      const t = ++docT;
      vault.note(p).then((n) => { if (t === docT) { doc = n; docErr = ''; } }).catch((e) => { if (t === docT) { doc = null; docErr = (e as Error).message; } });
    });
  });
  const linkMap = $derived(new Map((doc?.links || []).map((l) => [l.target, l.path || null])));
  const md = (print = false) => (doc ? renderMarkdown(doc.content, { resolve: (t) => linkMap.get(t) ?? null, dir: parentOf(doc.path), print }) : '');
  const html = $derived(doc && doc.path === docPath ? md() : '');
  const pics = $derived(cur?.folder ? cur.pictures.map((n) => `${cur.folder}/shots/${n}`) : []);

  // clicks in the notes: a sound's speed, a picture large, a link into the vault opens it in Notes
  function click(e: MouseEvent) {
    const t = e.target as HTMLElement;
    const rate = t.closest<HTMLButtonElement>('.snd .rate');
    if (rate) {
      const au = rate.parentElement?.querySelector('audio');
      if (au) { au.playbackRate = nextSpeed(au.playbackRate); rate.textContent = speedLabel(au.playbackRate); rate.setAttribute('aria-label', `Playback speed ${speedLabel(au.playbackRate)}`); }
      return;
    }
    const img = t.closest<HTMLImageElement>('.pic img');
    if (img?.dataset.path) { e.preventDefault(); const i = pics.indexOf(img.dataset.path); if (i >= 0) big = i; else if (notesHere) openSheet('notes', img.dataset.path); return; }
    const a = t.closest<HTMLAnchorElement>('a');
    if (a?.dataset.path && notesHere) { e.preventDefault(); openSheet('notes', a.dataset.path); }
  }

  // ---- actions ----
  function ask(title: string, text: string, ok: string): Promise<boolean> {
    return new Promise((done) => { asking = { title, text, ok, done: (v) => { asking = null; done(v !== null); } }; });
  }
  async function act(key: string, f: () => Promise<unknown>, said: string) {
    busy = key;
    try { await f(); if (said) toast(said); } catch (e) { toast((e as Error).message, { error: true }); }
    busy = '';
    await load();
    if (selId) loadOne();
  }
  const write = async (m: Meeting) => {
    if (m.notes && !(await ask('Write the notes again?', 'Claude writes them again from the transcript. The notes you have now go to the vault’s .trash folder first.', 'Write again'))) return;
    act(`notes:${m.id}`, () => writeNotes(m.id, m.notes), 'Claude is writing the meeting’s notes');
  };
  const again = (m: Meeting) => act(`again:${m.id}`, () => readAgain(m.id), m.kept ? 'Going on reading the meeting' : 'Reading the meeting again: the transcript is replaced when it’s done');
  const stop = (m: Meeting) => act(`now:${m.id}`, () => notesNow(m.id), m.reading?.again ? 'Stopped: what was read is kept for the next time' : 'The notes are written from what is read');
  async function dropSound(m: Meeting) {
    if (!(await ask('Delete the sound?', 'Both recordings of this meeting move to the vault’s .trash folder. The notes, transcript and pictures stay. Read again needs the sound.', 'Delete the sound'))) return;
    act(`sound:${m.id}`, () => deleteSound(m.id), 'Sound deleted');
  }
  async function drop(m: Meeting) {
    if (!(await ask(`Delete “${m.title}”?`, 'Its notes, transcript, pictures and sound move to the vault’s .trash folder on this PC, and are deleted on your other PCs.', 'Delete'))) return;
    busy = `del:${m.id}`;
    try { await deleteMeeting(m.id); toast('Meeting deleted'); if (selId === m.id) back(); } catch (e) { toast((e as Error).message, { error: true }); }
    busy = '';
    load();
  }
  async function pdf() {
    if (!doc || !way || !cur || busy) return;
    busy = 'pdf';
    try {
      const r = await savePdf({ title: cur.title, html: paperHtml(shownProps(doc), doc.tags, doc.content, md(true)), way });
      if (r.saved) toast(`Saved to Downloads: ${r.saved}`);
    } catch (e) { toast((e as Error).message || 'Couldn’t make the PDF', { error: true }); }
    busy = '';
  }
  const rowAct = (m: Meeting, s: RowState) => {
    if (s.act === 'notes') write(m);
    else if (s.act === 'continue' || s.act === 'again') again(m);
    else if (s.act === 'stop' || s.act === 'now') stop(m);
  };
  const actLabel: Record<NonNullable<RowState['act']>, string> = { notes: 'Write notes', continue: 'Continue', stop: 'Stop', now: 'Write notes now', again: 'Read again' };
  const hand = (m: Meeting, r: Routine) => act(`hand:${m.id}`, () => handTo(m.id, r.id), `Handed to ‘${r.name}’`);
  const cancelHand = (m: Meeting) => m.routine && act(`hand:${m.id}`, () => cancelJob(m.routine!.id), 'Hand-off cancelled');
  const settleHand = (m: Meeting, how: Settle) => m.routine && act(`hand:${m.id}`, () => settleJob(m.routine!.id, how), settleSaid[how]);
  // Hand to routine: every routine, those off too (the server hands to any routine chosen by hand)
  const handable = $derived(cur && routinesOn && !cur.recording && cur.notes ? routineChoices(routines) : []);
  const menuItems = $derived<Item[]>(cur ? [
    ...handable.map((c, i) => ({ label: c.label, icon: 'send', head: i === 0 ? 'Hand to routine' : undefined, run: () => hand(cur!, routines.find((r) => r.id === c.id)!) })),
    ...(cur.routine && cancellable(cur.routine.state) ? [{ label: 'Cancel the hand-off', icon: 'close', sep: handable.length > 0, run: () => cancelHand(cur!) }] : []),
    ...(cur.sound.length && !cur.recording ? [{ label: 'Delete the sound', icon: 'mic_off', sep: handable.length > 0 || !!cur.routine, run: () => dropSound(cur!) }] : []),
    ...(!cur.recording ? [{ label: 'Delete the meeting', icon: 'trash', danger: true, sep: cur.sound.length > 0, run: () => drop(cur!) }] : []),
  ] : []);

  // the meeting on: the island's calls
  const nowAct = async (f: () => Promise<VoiceSettings | unknown>, key: string) => {
    busy = key;
    try { const v = await f(); if (v && typeof v === 'object' && 'meeting' in v) voice = v as VoiceSettings; } catch (e) { toast((e as Error).message, { error: true }); }
    busy = '';
    load();
  };
  const start = () => nowAct(() => setMeeting(true), 'start');

  // ---- keys: ↑ ↓ move in the list, Enter opens (the row's button), Esc goes back ----
  function rows(): HTMLElement[] { return [...(listEl?.querySelectorAll<HTMLElement>('button.open') ?? [])]; }
  function listKey(e: KeyboardEvent) {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
    const r = rows();
    if (!r.length) return;
    const i = r.indexOf(document.activeElement as HTMLElement);
    const j = e.key === 'Home' ? 0 : e.key === 'End' ? r.length - 1 : e.key === 'ArrowDown' ? Math.min(r.length - 1, i + 1) : Math.max(0, i - 1);
    e.preventDefault();
    r[j].focus();
    r[j].scrollIntoView({ block: 'nearest' });
  }
  function searchKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') { e.preventDefault(); rows()[0]?.focus(); }
  }
  // Esc: a picture shown large first, then the meeting open, then the search typed; else the page closes (App)
  function escKey(e: KeyboardEvent) {
    if (document.querySelector('.pal, .ap, [data-peek], [role=menu]') || e.key !== 'Escape' || asking || menu || adding || routinesOpen || e.defaultPrevented) return;
    if (big >= 0) { big = -1; }
    else if (selId) back();
    else if (q && document.activeElement === searchEl) q = '';
    else return;
    e.preventDefault();
    e.stopPropagation();
  }
  function bigKey(e: KeyboardEvent) {
    if (big < 0) return;
    if (e.key === 'ArrowRight') { e.preventDefault(); big = (big + 1) % pics.length; }
    else if (e.key === 'ArrowLeft') { e.preventDefault(); big = (big - 1 + pics.length) % pics.length; }
  }
  $effect(() => {
    addEventListener('keydown', escKey, true);
    return () => removeEventListener('keydown', escKey, true);
  });
</script>

<svelte:window onkeydown={bigKey} />

<Sheet title="Meetings" full onback={narrowOne ? back : undefined}>
  {#snippet tools()}
    {#if routinesOn}<button type="button" class="ib press" onclick={() => (routinesOpen = true)} aria-label="Routines" title="Routines: hand meetings to a coding agent"><Icon name="list_checks" /></button>{/if}
    <button type="button" class="ib press" onclick={() => openSheet('settings', 'voice-meeting')} aria-label="Meetings settings" title="Meetings settings"><Icon name="settings" /></button>
  {/snippet}
  <div class="mp" class:split={ui.wide && list.length > 0}>
    {#if !narrowOne}
      <section class="side" aria-label="Meetings">
        {#if !osNeed('screen').ok && osNeed('mic').ok}
          <p class="hint">Screen Recording is off. Only your microphone will be recorded.
            <button type="button" class="btn sm press" onclick={() => openMacPermission('screen', 'Screen Recording')}>Open settings</button>
          </p>
        {/if}
        {#if voice}
          <div class="now" class:on={!!meet}>
            {#if meet && voice.meeting.on}
              <span class="dot" class:rec={voice.meeting.recording === 'on' && !voice.meeting.paused} class:held={voice.meeting.paused} aria-hidden="true"></span>
              <span class="grow"><strong>{meet.title}</strong><small>{meet.line}</small></span>
              <span class="nb">
                {#if voice.meeting.recording === 'asking'}<GatedButton gate={osNeed('mic')} class="btn sm primary press" disabled={!!busy} onclick={() => nowAct(() => recordMeeting(true), 'rec')}>Start recording</GatedButton>{/if}
                <button type="button" class="btn sm press" disabled={!!busy} onclick={() => nowAct(() => pauseMeeting(!voice!.meeting.paused), 'hold')}><Icon name={voice.meeting.paused ? 'play' : 'pause'} size={15} />{voice.meeting.paused ? 'Resume' : 'Pause'}</button>
                <button type="button" class="btn sm press" disabled={!!busy} onclick={() => nowAct(() => setMeeting(false), 'end')}><Icon name="stop" size={15} />End</button>
              </span>
            {:else}
              <GatedButton gate={osNeed('mic')} class="btn primary press" disabled={!!busy} onclick={start}><Icon name="mic" size={16} />Start a meeting</GatedButton>
              {#if set}<small class="set">{set}</small>{/if}
            {/if}
          </div>
        {/if}
        {#if routinesOn}
          <div class="adds">
            <button type="button" class="btn sm press" disabled={!!busy || !!voice?.meeting.on} onclick={() => (adding = 'test')} title="Talk while you test an app: issues are noted with screenshots"><Icon name="monitor" size={15} />Start a test session</button>
            <button type="button" class="btn sm press" disabled={!!busy} onclick={() => (adding = 'import')} title="A recording of a meeting, or of someone testing"><Icon name="upload" size={15} />Add a recording</button>
            <button type="button" class="btn sm ghost press" onclick={() => (routinesOpen = true)}><Icon name="list_checks" size={15} />Routines</button>
          </div>
        {/if}
        {#if voice?.meeting.supported && voice.claude.enabled}<MeetContext on={voice.meeting.on} />{/if}
        {#if all}<p class="all" role="status"><Icon name="list_checks" size={14} />{all}</p>{/if}

        {#if list.length}
          <label class="find"><Icon name="search" size={16} /><input class="input" type="search" placeholder="Search meetings, people, summaries" aria-label="Search meetings"
            bind:value={q} bind:this={searchEl} onkeydown={searchKey} spellcheck="false" autocomplete="off" /></label>
        {/if}

        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div class="list" bind:this={listEl} onkeydown={listKey}>
          {#each days as d (d.day)}
            <h3 class="label day">{d.day}</h3>
            <div class="group">
              {#each d.items as m (m.id)}
                {@const st = rowState(m, list)}
                <div class="mrow" class:sel={m.id === selId}>
                  <button type="button" class="open press" data-id={m.id} aria-current={m.id === selId ? 'true' : undefined} onclick={() => open(m.id)}>
                    <span class="when"><b>{clock(m.start)}</b>{#if m.secs}<small>{lengthWords(m.secs)}</small>{/if}</span>
                    <span class="what">
                      <span class="tl"><strong>{m.title}</strong>{#each kindBadges(m) as b (b)}<span class="badge">{b}</span>{/each}</span>
                      {#if m.with.length}<small class="who">with {withWords(m.with)}</small>{/if}
                      {#if m.summary}<span class="sum">{firstLine(m.summary)}</span>{/if}
                      {#if st}<span class="st {st.tone}">{#if st.tone === 'busy'}<span class="spin" aria-hidden="true"></span>{/if}{st.text}</span>{/if}
                      {#if m.routine}{@const c = routineChip(m.routine)}<span class="rchip {c.tone}" title={m.routine.routineName}><Icon name="send" size={12} />{c.text}{#if m.routine.routineName}<small>{m.routine.routineName}</small>{/if}</span>{/if}
                    </span>
                  </button>
                  {#if st?.act}<button type="button" class="btn sm press act" disabled={!!busy} onclick={() => rowAct(m, st)}>{actLabel[st.act]}</button>{/if}
                </div>
              {/each}
            </div>
          {/each}
        </div>

        {#if loaded && !list.length}
          <div class="empty">
            <Icon name="users" size={34} stroke={1.5} />
            <p>{loadErr || 'No meetings yet. Start one, and its notes land here.'}</p>
            {#if !voice}<GatedButton gate={osNeed('mic')} class="btn primary press" disabled={!!busy} onclick={start}><Icon name="mic" size={16} />Start a meeting</GatedButton>{/if}
          </div>
        {:else if list.length && !shown.length}
          <p class="none">No meeting matches “{q}”.</p>
        {/if}
        {#if more && !q}<button type="button" class="btn sm ghost press moreb" onclick={() => { limit += 300; load(); }}>Show older meetings</button>{/if}
      </section>
    {/if}

    {#if cur}
      <article class="one" aria-label={cur.title}>
        <header class="oh">
          <div class="grow">
            <h2 tabindex="-1">{cur.title}</h2>
            <p class="meta">{#each kindBadges(cur) as b (b)}<span class="badge">{b}</span>{/each}{longDate(cur.start)}{#if cur.secs}{` · ${lengthWords(cur.secs)}`}{/if}{#if cur.with.length}{` · with ${withWords(cur.with)}`}{/if}</p>
          </div>
          {#if menuItems.length}
            <button type="button" class="ib press" bind:this={menuBtn} onclick={() => (menu = !menu)} aria-label="More" title="More" aria-haspopup="menu" aria-expanded={menu}><Icon name="ellipsis" /></button>
          {/if}
        </header>

        {#if curSt}<p class="st big {curSt.tone}">{#if curSt.tone === 'busy'}<span class="spin" aria-hidden="true"></span>{/if}<span class="grow">{curSt.text}</span>
          {#if curSt.act && curSt.act !== 'notes'}<button type="button" class="btn sm press" disabled={!!busy} onclick={() => rowAct(cur!, curSt!)}>{actLabel[curSt.act]}</button>{/if}</p>{/if}

        {#if cur.routine}
          {@const r = cur.routine}{@const c = routineChip(r)}
          <div class="hand">
            <p class="hl"><Icon name="send" size={15} /><span class="grow">Handed to <b>{r.routineName || 'a routine'}</b></span><span class="rchip {c.tone}">{c.text}</span>
              {#if cancellable(r.state)}<button type="button" class="btn sm ghost press" disabled={!!busy} onclick={() => cancelHand(cur!)}>Cancel</button>{/if}</p>
            {#if r.summary}<p class="hs">{r.summary}</p>{/if}
            {#if settleActs(r).length}<p class="hx">{#each settleActs(r) as a (a.do)}<button type="button" class="btn sm press" class:ghost={a.do !== 'done'} disabled={!!busy} onclick={() => settleHand(cur!, a.do)}>{a.label}</button>{/each}</p>{/if}
            {#if r.links.length}<p class="hk">{#each r.links as l (l)}<a href={l} target="_blank" rel="noopener noreferrer"><Icon name="external" size={13} />{linkLabel(l)}</a>{/each}</p>{/if}
          </div>
        {/if}

        <div class="acts">
          {#if cur.recorded && cur.transcript && !cur.recording && !(cur.reading && !cur.reading.ended) && !cur.writing}
            <button type="button" class="btn sm press" class:primary={!cur.notes} disabled={!!busy} onclick={() => write(cur!)}><Icon name="sparkles" size={15} />{cur.notes ? 'Write again' : 'Write notes'}</button>
          {/if}
          {#if cur.sound.length && !cur.recording && !(cur.reading && !cur.reading.ended) && !cur.kept}
            <button type="button" class="btn sm press" disabled={!!busy} onclick={() => again(cur!)} title="Reads the sound again for a new transcript, then new notes">
              <Icon name="refresh" size={15} />Read again{#if model.name}<span class="mdl">with {model.name}</span>{/if}</button>
          {/if}
          {#if at === 'notes' && doc && way}
            <button type="button" class="btn sm press" disabled={!!busy} onclick={pdf}><Icon name="download" size={15} />{busy === 'pdf' ? 'Making the PDF…' : 'Download as PDF'}</button>
          {/if}
          {#if notesHere && (cur.note || cur.folder)}
            <button type="button" class="btn sm ghost press" onclick={() => openSheet('notes', cur!.note || `${cur!.folder}/transcript.md`)}><Icon name="note" size={15} />Open in Notes</button>
          {/if}
        </div>

        {#if tabs.length > 1}
          <div class="seg tabs" role="group" aria-label="Show">
            {#each tabs as t (t)}
              <button type="button" aria-pressed={at === t} onclick={() => { tab = t; big = -1; }}>
                {t === 'notes' ? 'Notes' : t === 'transcript' ? 'Transcript' : t === 'pictures' ? `Pictures · ${cur.shots}` : 'Sound'}</button>
            {/each}
          </div>
        {/if}

        <div class="pane">
          {#if !tabs.length}
            <p class="none">{cur.recorded && !cur.folder ? 'This meeting is in Orbithread’s own folder, not in Orbithread Notes, so it can’t be shown here.' : cur.recording ? 'It’s being recorded. The transcript and notes come when it ends.' : 'Nothing to show yet.'}</p>
          {:else if at === 'notes' || at === 'transcript'}
            {#if docErr}<p class="none">{docErr}</p>
            {:else if !html}<div class="sk" aria-hidden="true"></div>
            {:else}
              <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
              <div class="md doc" class:tr={at === 'transcript'} onclick={click} onerrorcapture={(e) => { if (e.target instanceof HTMLImageElement) markBroken(e.target); }}>{@html html}</div>
            {/if}
          {:else if at === 'pictures'}
            <div class="pics">
              {#each pics as p, i (p)}
                <button type="button" class="pic press" onclick={() => (big = i)} aria-label={`Picture ${i + 1} of ${pics.length}`}><img src={fileUrl(p)} alt="" loading="lazy" /></button>
              {/each}
            </div>
          {:else if at === 'sound'}
            <div class="snds">
              {#each cur.sound as s (s)}
                <div class="sndrow"><span class="lbl">{s === 'audio-me.wav' ? 'My microphone' : 'The PC’s sound'}</span>
                  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                  <span onclick={click}>{@html soundPlayer(fileUrl(`${cur.folder}/${s}`), s === 'audio-me.wav' ? 'My microphone' : 'The PC’s sound', esc)}</span></div>
              {/each}
              <p class="hint">{cur.soundUntil ? `The sound is deleted on ${soundDate(cur.soundUntil)}; the notes and the transcript stay.` : 'The sound is kept until you delete it.'}</p>
            </div>
          {/if}
        </div>
      </article>
    {:else if ui.wide && list.length}
      <div class="pick"><Icon name="note" size={30} stroke={1.5} /><p>Choose a meeting to read its notes.</p></div>
    {/if}
  </div>
</Sheet>

{#if adding}<MeetingAdd mode={adding} {routines} ondone={(said, id) => { adding = null; if (said) { toast(said); load().then(() => { if (id && list.some((m) => m.id === id)) open(id); }); } }} />{/if}
{#if routinesOpen}<MeetingRoutines onclose={(changed) => { routinesOpen = false; loadRoutines(); if (changed) load(); }} />{/if}
{#if menu && menuBtn}<Menu anchor={menuBtn} items={menuItems} onclose={() => (menu = false)} />{/if}
{#if asking}<Ask title={asking.title} text={asking.text} ok={asking.ok} danger field={false} onanswer={asking.done} />{/if}
{#if big >= 0 && pics[big]}
  <div class="lb" role="dialog" aria-modal="true" aria-label={`Picture ${big + 1} of ${pics.length}`}>
    <button type="button" class="ib press x" onclick={() => (big = -1)} aria-label="Close" title="Close · Esc"><Icon name="close" /></button>
    {#if pics.length > 1}<button type="button" class="ib press prev" onclick={() => (big = (big - 1 + pics.length) % pics.length)} aria-label="Previous picture"><Icon name="chevron_left" /></button>{/if}
    <img src={fileUrl(pics[big])} alt={`Picture ${big + 1} of ${pics.length}`} />
    {#if pics.length > 1}<button type="button" class="ib press next" onclick={() => (big = (big + 1) % pics.length)} aria-label="Next picture"><Icon name="chevron_right" /></button>{/if}
    <span class="cnt">{big + 1} of {pics.length}</span>
  </div>
{/if}

<style>
  .mp { display: block; }
  .mp:not(.split) .side { max-width: 640px; margin: 0 auto; }
  .mp.split { display: grid; grid-template-columns: minmax(320px, 420px) minmax(0, 1fr); gap: 32px; align-items: start; }
  .split .side { position: sticky; top: 0; max-height: calc(var(--page-height) - 70px); overflow: auto; padding-right: 4px; scrollbar-width: thin; }
  .side { display: grid; gap: 10px; align-content: start; padding-top: 4px; }

  .now { display: flex; align-items: center; flex-wrap: wrap; gap: 10px 12px; padding: 14px; border-radius: var(--r-card); background: var(--surface); }
  .now > :global(.btn.primary), .now > :global(.gated) > :global(.btn) { min-height: 40px; }
  .now .set { flex-basis: 100%; color: var(--muted); font-size: var(--fs-meta); }
  .now.on { background: color-mix(in srgb, var(--live) 9%, var(--surface)); }
  .now .grow { flex: 1; min-width: 140px; display: grid; gap: 2px; }
  .now strong { font-weight: 600; font-size: 15px; }
  .now small { color: var(--muted); font-size: var(--fs-meta); }
  .nb { display: flex; flex-wrap: wrap; gap: 6px; }
  .dot { width: 10px; height: 10px; border-radius: 50%; background: var(--live); box-shadow: 0 0 0 4px color-mix(in srgb, var(--live) 20%, transparent); flex: none; }
  .dot.rec { background: var(--danger); box-shadow: 0 0 0 4px color-mix(in srgb, var(--danger) 20%, transparent); animation: beat 1.6s ease-in-out infinite; }
  .dot.held { background: var(--faint); box-shadow: none; animation: none; }
  @keyframes beat { 50% { opacity: .45; } }
  @media (prefers-reduced-motion: reduce) { .dot.rec { animation: none; } }
  .all { display: flex; align-items: center; gap: 8px; color: var(--muted); font-size: 13px; padding: 0 4px; }

  .find { position: relative; display: block; }
  .find :global(.icon) { position: absolute; left: 12px; top: 50%; translate: 0 -50%; color: var(--faint); pointer-events: none; }
  .find .input { width: 100%; padding-left: 36px; }
  .day { margin: 10px 4px 2px; }
  .list { display: grid; gap: 4px; }
  .mrow { display: flex; align-items: center; gap: 8px; padding-right: 10px; }
  .mrow + .mrow { border-top: 1px solid var(--line); }
  .mrow.sel { background: var(--raised); }
  .open { flex: 1; min-width: 0; display: flex; gap: 14px; align-items: flex-start; text-align: left; padding: 12px 4px 12px 14px; border-radius: 0; }
  .open:hover { background: color-mix(in srgb, var(--raised) 60%, transparent); }
  .open:focus-visible { outline: 2px solid color-mix(in srgb, var(--live) 70%, transparent); outline-offset: -2px; }
  /* the time and the length: a long length ("under a minute") wraps in its column, never over the title or "Recording now" beside it */
  .when { display: grid; gap: 2px; width: 66px; flex: none; padding-top: 1px; min-width: 0; }
  .when b { font-weight: 500; font-size: 13px; font-variant-numeric: tabular-nums; white-space: nowrap; }
  .when small { color: var(--faint); font-size: 12px; line-height: 1.3; overflow-wrap: anywhere; }
  .what { display: grid; gap: 3px; min-width: 0; }
  .what strong { font-weight: 600; font-size: 14px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .tl { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .badge { flex: none; font-size: 11px; font-weight: 500; line-height: 1; padding: 3px 6px; border-radius: 6px; color: var(--muted); background: var(--raised); }
  .meta .badge { margin-right: 6px; vertical-align: 1px; }
  .rchip { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; color: var(--muted); justify-self: start; }
  .rchip small { color: var(--faint); font-size: 12px; }
  .rchip small::before { content: '· '; }
  .rchip.busy { color: var(--text); }
  .rchip.warn { color: var(--warn); }
  .rchip.ok { color: var(--ok); }
  .adds { display: flex; flex-wrap: wrap; gap: 6px; }
  .hand { display: grid; gap: 6px; padding: 10px 12px; border-radius: 12px; background: var(--surface); font-size: 13px; }
  .hl { display: flex; align-items: center; gap: 8px; }
  .hl .grow { flex: 1; min-width: 0; }
  .hl b { font-weight: 600; }
  .hs { color: var(--muted); line-height: 1.45; white-space: pre-line; }
  .hk { display: flex; flex-wrap: wrap; gap: 6px 14px; }
  .hx { display: flex; flex-wrap: wrap; gap: 6px; }
  .hk a { display: inline-flex; align-items: center; gap: 5px; color: var(--live); text-decoration: none; }
  .hk a:hover { text-decoration: underline; }
  .who { color: var(--muted); font-size: 12px; }
  .sum { color: var(--muted); font-size: 13px; line-height: 1.45; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
  .st { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--muted); }
  .st.busy { color: var(--text); }
  .st.warn { color: var(--warn); }
  .st.live { color: var(--danger); }
  .act { flex: none; }
  .spin { width: 10px; height: 10px; border-radius: 50%; border: 2px solid color-mix(in srgb, currentColor 25%, transparent); border-top-color: currentColor; animation: turn 0.9s linear infinite; flex: none; }
  @keyframes turn { to { rotate: 1turn; } }
  @media (prefers-reduced-motion: reduce) { .spin { animation: none; } }
  .empty { display: grid; justify-items: center; gap: 10px; padding: 48px 16px; text-align: center; color: var(--muted); }
  .empty :global(.icon) { color: var(--faint); }
  .empty p { max-width: 340px; font-size: 14px; line-height: 1.5; }
  .none { color: var(--muted); font-size: 14px; padding: 20px 4px; }
  .moreb { justify-self: center; }
  .pick { display: grid; justify-items: center; gap: 10px; padding: 120px 16px; color: var(--muted); text-align: center; }
  .pick :global(.icon) { color: var(--faint); }

  .one { min-width: 0; padding-top: 4px; display: grid; gap: 14px; align-content: start; }
  .oh { display: flex; align-items: flex-start; gap: 6px; }
  .oh .grow { flex: 1; min-width: 0; }
  .oh h2 { font-size: var(--fs-hero); line-height: 1.15; font-weight: 650; letter-spacing: -.02em; outline: none; text-wrap: balance; }
  .meta { color: var(--muted); font-size: 13px; margin-top: 6px; }
  .st.big { font-size: 13px; padding: 10px 12px; border-radius: 12px; background: var(--surface); display: flex; gap: 10px; }
  .st.big .grow { flex: 1; }
  .acts { display: flex; flex-wrap: wrap; gap: 6px; }
  .mdl { color: var(--muted); font-weight: 400; margin-left: 2px; }
  .tabs { justify-self: start; }
  .pane { min-width: 0; padding: 4px 0 24px; }
  .doc { max-width: 110ch; } /* the pane is wide on a PC (Sheet full): notes use it, still a readable line */
  .doc > :global(h1:first-child) { display: none; } /* the title is the page's own */
  .doc.tr { font-size: 15px; }
  .sk { height: 220px; border-radius: 14px; background: linear-gradient(90deg, var(--surface), var(--raised), var(--surface)); background-size: 200% 100%; animation: sh 1.4s ease-in-out infinite; }
  @keyframes sh { to { background-position: -200% 0; } }
  .pics { display: grid; grid-template-columns: repeat(auto-fill, minmax(180px, 1fr)); gap: 10px; }
  .pic { border-radius: 12px; overflow: hidden; background: var(--surface); aspect-ratio: 16 / 10; padding: 0; }
  .pic img { width: 100%; height: 100%; object-fit: cover; display: block; }
  .snds { display: grid; gap: 12px; max-width: 560px; }
  .sndrow { display: grid; gap: 6px; padding: 12px 14px; border-radius: var(--r-card); background: var(--surface); }
  .sndrow .lbl { font-size: 13px; font-weight: 500; }
  .sndrow :global(.snd) { display: flex; align-items: center; gap: 8px; }
  .sndrow :global(audio) { flex: 1; min-width: 0; height: 36px; }
  .sndrow :global(.rate) { min-width: 40px; height: 30px; border-radius: 9px; font-size: 12px; background: var(--raised); }

  .lb { position: fixed; inset: 0; z-index: 60; background: color-mix(in srgb, #000 82%, transparent); display: grid; place-items: center; padding: 56px 16px; }
  .lb img { max-width: 100%; max-height: calc(100vh - 112px); border-radius: 10px; object-fit: contain; }
  .lb .ib { position: absolute; color: #fff; background: #ffffff1a; }
  .lb .x { top: 14px; right: 14px; }
  .lb .prev { left: 14px; top: 50%; translate: 0 -50%; }
  .lb .next { right: 14px; top: 50%; translate: 0 -50%; }
  .lb .cnt { position: absolute; bottom: 18px; left: 50%; translate: -50% 0; color: #fffc; font-size: 13px; }
</style>
