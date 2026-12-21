<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The control screen (PROTOCOL 55): Orbit full screen on a small second display that stays on all day — a monitor
  // for the AI agents that work while you do something else, and a set of controls second. The agent's window
  // covers the display picked in Settings → Control screen and never takes the keyboard (server/controlscreen.go).
  //
  // On top, one line answers "does anything need me?" (CtlTop: all quiet, or who needs you and for how long). Under
  // it the layout's columns (PROTOCOL 55.2, lib/controllayout.ts; read every 2 s with the rest of the screen's state,
  // lib/control.svelte.ts), the agents first (CtlAgents: one card per session). Everything is grey but what needs
  // you: the four alert levels (done, your turn, caution, urgent; lib/controlalert.ts) own the colours, light the
  // display's edges in their own rhythm (CtlEdge) and sound (lib/controlsound.ts), until a tap anywhere says they
  // were seen (lib/controlmon.svelte.ts). On a display taller than wide the blocks stand in one column in their
  // portrait order. When a column holds more than its display has room for, the blocks that matter least give way
  // whole (data-give: the higher, the sooner), so nothing is ever cut in the middle and nothing scrolls.
  //
  // Every size is in --u, one unit that grows with the display (1280 × 720 is 80 × 45 units; never under 13 px) and
  // with the layout's density. Nobody touches it for idle.after seconds: only the clock rests there (CtlIdle), with
  // the agents' state as a row of dots under it; urgent wakes it. Calls, agents' questions and new notifications take
  // the whole screen over (CtlTakeover). The page moves a few px every other minute (lib/control.ts shift) so a
  // display that shows it all day keeps no ghost of it.
  //
  // The desk clock (PROTOCOL 55.5, CtlDesk, lib/controldesk.ts): the layout's desk.on, or a display too small for the
  // controls (under 800 × 480; 480 × 800 standing), makes the clock the screen, with the date, the next event, what
  // plays, the agents' dots and the batteries around it as they fit, dimmed to the Night theme's red in its night
  // hours. A tap brings the controls for idle.after seconds where they fit, else a row of the few that matter. In
  // the Orbit window itself (a Mac or Linux PC: session.deskHere) closing it comes back to the dashboard.
  //
  // The music mode (PROTOCOL 58.5, CtlMusic, lib/music.ts): while this PC plays music and the music screen gives
  // this screen roles, the visualizer and what plays take it over, in the mood's theme. A tap gives the
  // controls back for MUSIC_AWAY_S; a takeover (a call, a question) still comes first.
  import { onMount, untrack } from 'svelte';
  import CtlAgents from './CtlAgents.svelte';
  import CtlClock from './CtlClock.svelte';
  import CtlDeck from './CtlDeck.svelte';
  import CtlDesk from './CtlDesk.svelte';
  import CtlEdge from './CtlEdge.svelte';
  import CtlIdle from './CtlIdle.svelte';
  import CtlMedia from './CtlMedia.svelte';
  import CtlMusic from './CtlMusic.svelte';
  import CtlNotifs from './CtlNotifs.svelte';
  import CtlPhones from './CtlPhones.svelte';
  import CtlStatus from './CtlStatus.svelte';
  import CtlTakeover from './CtlTakeover.svelte';
  import CtlTop from './CtlTop.svelte';
  import CtlVoice from './CtlVoice.svelte';
  import CtlVolume from './CtlVolume.svelte';
  import { agents } from '../../lib/agentmsg.svelte';
  import { clockOptions, clockParts, closeControl, isLight, restLine, restShift, shift } from '../../lib/control';
  import { ctl, leaveDeskHere, watchControl } from '../../lib/control.svelte';
  import { AWAKE_S, MINI_MS, deskShows, fullFits, nightNow } from '../../lib/controldesk';
  import { session } from '../../lib/session.svelte';
  import { agentsLeast, attention, cards, normMonitor, sessionOf, type Ringing } from '../../lib/controlagents';
  import { filmNow, sources } from '../../lib/controlalert';
  import { GIVE, giveWay } from '../../lib/controlfit';
  import { clockFace, columnParts, densityScale, gridColumns, hasBlock, portraitOrder, resting, themeOf, themeVars, windowLook, type Block } from '../../lib/controllayout';
  import { mon, seen, tick } from '../../lib/controlmon.svelte';
  import { unlockSound } from '../../lib/controlsound';
  import { safeArt } from '../../lib/core';
  import { dndPaused } from '../../lib/dnd.svelte';
  import { loadPrivacy, priv } from '../../lib/privacy.svelte';
  import { comingUp } from '../../lib/rules';
  import { byId, live, now, players, selfId } from '../../lib/store.svelte';
  import { reduced } from '../../lib/ui.svelte';
  import { saver } from '../../lib/saver.svelte'; // Orbit power saver: a still clock, changed once a minute
  import { noSeconds, tickMs } from '../../lib/saver';
  import { MUSIC_AWAY_S } from '../../lib/music';
  import { music, watchMusic } from '../../lib/music.svelte';
  import type { Call } from '../../lib/types';

  let t = $state(new Date());
  let portrait = $state(false);
  onMount(() => {
    const stop = watchControl();
    const stopMusic = watchMusic();
    loadPrivacy(); // Privacy mode hides what notifications and agents say (the stream keeps it fresh)
    // the clock's tick, on the second (on the minute while Orbit power saver is on: the face shows no seconds then)
    let i = 0;
    const step = () => { t = new Date(); const ms = tickMs(saver.on); i = window.setTimeout(step, ms - (Date.now() % ms) + 5); };
    step();
    // a display that is turned while the screen is open: the arrangement follows at once
    const mq = matchMedia('(max-aspect-ratio: 1/1)');
    const turn = () => (portrait = mq.matches);
    turn();
    mq.addEventListener('change', turn);
    return () => { clearTimeout(i); stop(); stopMusic(); mq.removeEventListener('change', turn); };
  });

  let vw = $state(globalThis.innerWidth || 0), vh = $state(globalThis.innerHeight || 0);
  const own = $derived(!session.deskHere && !session.desk); // the control screen's own window
  const layout = $derived(own ? windowLook(ctl.layout, ctl.view?.onTop) : ctl.layout);
  // the desk clock: the layout's, or the display's when the controls don't fit it (lib/controldesk.ts)
  const fits = $derived(fullFits(vw, vh));
  const deskOn = $derived(deskShows(layout.desk.on, vw, vh));
  // night: the desk clock in the Night theme's dim red during the layout's night hours
  const night = $derived(deskOn && nightNow(layout.desk.night, t.getHours()));
  const theme = $derived(themeOf(night ? 'night' : layout.theme));
  const vars = $derived(themeVars(night ? { theme: 'night', colors: {} } : layout));
  const light = $derived(vars['--bg'] ? isLight(vars['--bg']) : !!theme.light);
  const cols = $derived(layout.columns.map((c) => columnParts(c)));
  const order = $derived(portraitOrder(layout));
  const face = $derived(clockFace(layout));
  const has = (b: Block) => hasBlock(layout, b, portrait);

  const fmt = $derived(new Intl.DateTimeFormat([], noSeconds(clockOptions(layout.clock), saver.on)));
  const clock = $derived(clockParts(fmt.formatToParts(t)));
  // the small clock on top never carries the seconds: they would only move the line about
  const small = $derived(clockParts(new Intl.DateTimeFormat([], clockOptions({ ...layout.clock, seconds: false })).formatToParts(t)));
  const date = $derived(t.toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'long' }));
  const minute = $derived(Math.floor(t.getTime() / 60000));
  const move = $derived(shift(minute));
  const art = $derived(layout.glow && !night ? safeArt(players()[0]?.media?.art) : '');

  // ---- the agents and the alerts ----
  const hidden = $derived(!!priv.v?.on);
  const monitor = $derived(normMonitor(ctl.view?.agents, ctl.view?.film));
  const nowMs = $derived(t.getTime());
  const list = $derived(cards(monitor.sessions, agents.list, nowMs));
  const call = $derived(((live.calls || []) as Call[]).find((c) => c.state === 'ringing' || c.state === 'answering'));
  const ring = $derived<(Ringing & { id: string }) | null>(call ? { id: `${call.phoneId}:${call.callId || ''}`, who: call.name || call.number || 'Unknown caller', phone: call.phoneName || 'phone' } : null);
  const loose = $derived(sources(list, agents.list, null, monitor.hush, nowMs, (m) => sessionOf(m, monitor.sessions)).filter((x) => !x.card && x.key.startsWith('msg:')));
  const att = $derived(attention(list, ring, mon.unseen, nowMs, hidden, loose));
  // what a tap on the line on top opens: the oldest question on a card, else a question of an agent without one
  const oldestAsk = $derived(list.filter((c) => c.state === 'turn' && c.ask && !c.muted).sort((a, b) => a.since - b.since)[0]?.ask?.id
    || agents.list.find((m) => m.kind === 'question' && loose.some((x) => x.key === `msg:${m.id}`))?.id || '');
  const film = $derived(filmNow(layout.alerts, monitor.film));
  const dnd = $derived(monitor.dnd || dndPaused());
  const ctx = $derived({ alerts: layout.alerts, film, dnd });
  $effect(() => {
    const at = nowMs;
    // a phone call rings on this PC by itself (the call pop-up's chime): the screen adds no second sound
    const n = { ...ctx, ringsHere: true, tried: ctl.view?.try ? { level: String(ctl.view.try.level || ''), n: Number(ctl.view.try.n) || 0 } : null,
      sources: sources(list, agents.list, ring, monitor.hush, at, (m) => sessionOf(m, monitor.sessions)) };
    untrack(() => tick(at, n)); // it reads and writes the alerts it keeps: only what is true now re-runs it
  });
  let agentsEmpty = $state(false);

  // ---- resting: the clock alone after idle.after seconds untouched; a touch or the pointer wakes it ----
  let lastTouch = $state(Date.now()), taken = $state(false), guard = $state(false), guardT = 0;
  let px = NaN, py = NaN;
  const rest = $derived(!deskOn && resting(layout.idle.after, lastTouch, nowMs, taken));
  // the desk clock shows unless a tap woke the controls (where they fit) within idle.after (AWAKE_S when never);
  // where they don't fit, a tap brings the row of controls for MINI_MS
  let wokeAt = $state(0), miniUntil = $state(0);
  const desk = $derived(deskOn && !taken && (!fits || !wokeAt || resting(layout.idle.after || AWAKE_S, lastTouch, nowMs, false)));
  const mini = $derived(desk && nowMs < miniUntil);
  // the music mode: music plays, this screen has roles, nothing takes the screen over, no tap for MUSIC_AWAY_S
  // not on the desktop clock (58.6): there the wallpaper shows through and the music would sit over the controls
  const musicOn = $derived(!session.desk && music.state.playing && !!music.state.control?.length && !taken && resting(MUSIC_AWAY_S, lastTouch, nowMs, false));
  function deskWake(e: PointerEvent) {
    if (!fits) { miniUntil = mini ? 0 : Date.now() + MINI_MS; t = new Date(); return; } // a second tap puts the row away
    wokeAt = lastTouch = Date.now();
    e.preventDefault();
    guard = true; clearTimeout(guardT); guardT = window.setTimeout(() => (guard = false), 900);
  }
  const deskMini = () => { miniUntil = Date.now() + MINI_MS; };
  const at = $derived((d: Date) => new Intl.DateTimeFormat([], clockOptions({ ...layout.clock, seconds: false })).format(d));
  const next = $derived(comingUp(byId(selfId())?.upcoming, now())[0]);
  const line = $derived(rest ? restLine(players()[0]?.media, next) : null);
  // a takeover counts as a touch: when it leaves, the layout shows for idle.after again
  $effect(() => { void taken; lastTouch = Date.now(); });
  // urgent wakes the screen
  $effect(() => { if (mon.edge?.level === 'urgent') lastTouch = Date.now(); });
  function touch(e: Event) {
    if (e.type === 'pointerdown') { unlockSound(); seen(Date.now(), ctx); }
    // the tap that wakes the screen only wakes it: the veil stays until that tap is over
    // (a hold on a button, the close one, is that button's: it must not be covered while held)
    if (rest && e.type === 'pointerdown' && !(e.target as Element | null)?.closest?.('.hold')) { guard = true; clearTimeout(guardT); guardT = window.setTimeout(() => (guard = false), 900); }
    const n = Date.now();
    if (e.type === 'pointermove') {
      // a pointer that only lies on the screen doesn't keep it awake (the browser sends a move when what is under
      // it changes): it has to go somewhere
      const { screenX: x, screenY: y } = e as PointerEvent;
      if (x === px && y === py) return;
      px = x; py = y;
      if (n - lastTouch <= 250) return;
    }
    lastTouch = n;
  }
  function veilUp(e: Event) { e.preventDefault(); e.stopPropagation(); clearTimeout(guardT); guardT = window.setTimeout(() => (guard = false), 60); }
  const fadeMs = () => (reduced() ? 0 : 400);
  // what the resting clock shows of the agents: a dot each (their level's colour when they need you) and one line
  const restAgents = $derived(list.length ? { dots: list.slice(0, 16).map((c) => ({ id: c.id, state: c.state, mark: mon.marks.get(c.id) || null })), text: att.level === 'quiet' ? att.sub || 'All quiet' : `${att.text}${att.sub ? ` · ${att.sub}` : ''}` } : null);

  // the desk clock's agents: the same dots, and only the headline (a chip has a line's width at most)
  const deskAgents = $derived(restAgents && { dots: restAgents.dots, text: att.level === 'quiet' ? att.sub || 'All quiet' : att.text });
  const close = () => { if (session.deskHere) leaveDeskHere(); else closeControl(session.desk).catch(() => {}); };
  function key(e: KeyboardEvent) { if (e.key === 'Escape' && !e.defaultPrevented) { e.preventDefault(); close(); } }
  // what gives way first when a column is too short (lib/controlfit.ts)
  const give = (b: Block | 'deck') => GIVE[b];
  // the blocks that grow into a column's spare height (and shrink to their least)
  const FLEX: Block[] = ['agents', 'media', 'shortcuts', 'home', 'notifications'];
  // re-run the give-way check when what is in the columns changes
  // portrait: the shortcuts and Home's devices share one deck, where the first of them is in the order
  const deckGroups = $derived(order.filter((x): x is 'shortcuts' | 'home' => x === 'shortcuts' || x === 'home'));
  const stackOrder = $derived(order.filter((b) => !(b === 'shortcuts' || b === 'home') || b === deckGroups[0]));
  // portrait: the agents ask for a row each before any other block keeps its place
  const agentRows = $derived(agentsLeast(list.length, portrait));
  const fitKey = $derived(`${portrait}|${JSON.stringify(layout.columns)}|${order.join()}|${list.length}|${agentsEmpty}|${layout.density}`);
</script>

<svelte:window bind:innerWidth={vw} bind:innerHeight={vh} onkeydown={key} onpointermovecapture={touch} onpointerdowncapture={touch} onwheelcapture={touch} onkeydowncapture={touch} />

{#snippet block(b: Block, tall: boolean)}
  {#if b === 'agents'}<CtlAgents {list} now={nowMs} marks={mon.marks} {hidden} {light} {tall} bind:empty={agentsEmpty} />
  {:else if b === 'clock'}
    <div class="hero" class:tall>
      <CtlClock time={clock.time} period={clock.period} {face} max={tall ? 7 : 4.6} />
      <p class="date">{date}</p>
    </div>
  {:else if b === 'status'}<CtlStatus />
  {:else if b === 'media'}<CtlMedia />
  {:else if b === 'volume'}<CtlVolume />
  {:else if b === 'voice'}<div class="bar"><CtlVoice /></div>
  {:else if b === 'phones'}<CtlPhones />
  {:else if b === 'notifications'}<CtlNotifs />
  {/if}
{/snippet}

<main class="ctl look-{theme.look.back} tile-{theme.look.tile} corner-{theme.look.corner} font-{theme.look.font}" class:ondesk={!!session.desk || (own && ctl.view?.onTop === false)} class:light class:rest class:portrait class:film
  aria-label="Control screen" style:--dens={densityScale(layout.density)}
  style:--bg={vars['--bg']} style:--surface={vars['--surface']} style:--raised={vars['--raised']} style:--raised-hover={vars['--raised-hover']}
  style:--line={vars['--line']} style:--text={vars['--text']} style:--muted={vars['--muted']} style:--faint={vars['--faint']}
  style:--accent={vars['--accent']} style:--accent-text={vars['--accent-text']}
  style:--m1={theme.look.mesh?.[0]} style:--m2={theme.look.mesh?.[1]}>
  {#if theme.look.back !== 'plain'}<div class="back" aria-hidden="true" data-fit="skip"></div>{/if}
  {#if art}<img class="glow" src={art} alt="" draggable="false" data-fit="skip" />{/if}
  <div class="frame" class:away={rest || desk} inert={rest || desk} style:--sx={`${move[0]}px`} style:--sy={`${move[1]}px`}>
    <CtlTop {att} ask={oldestAsk} time={small.time} period={small.period} {date} clock={!has('clock')} status={!has('status')} {light} onclose={close} />
    {#if portrait}
      <div class="stack" use:giveWay={fitKey}>
        {#each stackOrder as b (b)}
          <div class="slot s-{b}" data-give={give(b === 'shortcuts' || b === 'home' ? 'deck' : b)} data-flex={FLEX.includes(b) || undefined}
            style:min-height={b === 'agents' && agentRows ? `${agentRows}em` : undefined}>
            {#if b === 'shortcuts' || b === 'home'}<CtlDeck groups={deckGroups} roomy />
            {:else}{@render block(b, true)}{/if}
          </div>
        {/each}
      </div>
    {:else}
      <div class="cols" style:--cols={gridColumns(layout)}>
        {#each cols as parts, i (i)}
          <section class="col" use:giveWay={fitKey}>
            {#each parts as p (p.kind === 'deck' ? 'deck' : p.block)}
              {#if p.kind === 'deck'}<div class="slot s-deck" data-give={give('deck')} data-flex><CtlDeck groups={p.groups} /></div>
              {:else}<div class="slot s-{p.block}" data-give={give(p.block)} data-flex={FLEX.includes(p.block) || undefined}>{@render block(p.block, false)}</div>{/if}
            {/each}
          </section>
        {/each}
      </div>
    {/if}
  </div>
  {#if desk}
    <CtlDesk time={clock.time} period={clock.period} {date} {face} {at} now={nowMs} agents={deskAgents} {light} {night} {mini} {hidden}
      move={restShift(minute)} onwake={deskWake} onclose={close} onmini={deskMini} />
  {/if}
  {#if rest}
    <CtlIdle time={clock.time} period={clock.period} {date} {line} {face} agents={restAgents} {light} move={restShift(minute)} ms={fadeMs()} />
  {/if}
  {#if rest || guard}
    <button type="button" class="veil" tabindex="-1" aria-label="Show the controls" onpointerup={veilUp} onclick={veilUp}></button>
  {/if}
  {#if musicOn}<CtlMusic reduced={reduced()} onaway={() => (lastTouch = Date.now())} />{/if}
  <CtlTakeover {layout} now={nowMs} bind:taken />
  <CtlEdge edge={mon.edge} dim={mon.dim} size={layout.alerts.edge.size} {light} />
</main>

<style>
  .ctl {
    --u: calc(max(13px, min(1.25vw, 2.2222vh)) * var(--dens, 1));
    --tile: color-mix(in srgb, var(--surface) 88%, transparent);
    --edge: inset 0 0 0 1px color-mix(in srgb, var(--text) 7%, transparent);
    --wash: color-mix(in srgb, var(--text) 8%, transparent);
    --shade: color-mix(in srgb, #000 70%, transparent); /* a shadow under what floats (the art, a takeover's card) */
    --r-tile: 1.5em; --r-card: 1.4em;
    position: relative; height: 100vh; overflow: hidden; font-size: var(--u); line-height: 1.3; color: var(--text); background: var(--bg);
    user-select: none; -webkit-user-select: none; touch-action: manipulation;
  }
  /* a light theme ("paper"): the status colours of Orbit's light theme, softer shadows, tiles that read on paper */
  .ctl.light {
    color-scheme: light;
    --live: #047857; --ok: #15803d; --warn: #a16207; --danger: #dc2626;
    --tile: color-mix(in srgb, var(--surface) 92%, transparent);
    --edge: inset 0 0 0 1px color-mix(in srgb, var(--text) 9%, transparent), 0 0.1em 0.3em color-mix(in srgb, var(--text) 5%, transparent);
    --wash: color-mix(in srgb, var(--text) 7%, transparent);
    --shade: color-mix(in srgb, #3b2a1a 24%, transparent);
  }

  /* on the desktop (the desktop clock, PROTOCOL 58.6): see-through, the wallpaper behind; tiles are tinted glass and
     the words carry a soft shadow so they read on any wallpaper */
  .ctl.ondesk {
    background: transparent;
    --tile: color-mix(in srgb, #000 38%, transparent);
    --wash: color-mix(in srgb, #000 40%, transparent);
    --edge: inset 0 0 0 1px color-mix(in srgb, #fff 12%, transparent);
    --muted: color-mix(in srgb, var(--text) 88%, transparent);
    text-shadow: 0 0.05em 0.2em color-mix(in srgb, #000 70%, transparent), 0 0 1.2em color-mix(in srgb, #000 35%, transparent);
  }
  .ctl.ondesk.light { text-shadow: 0 0.05em 0.3em color-mix(in srgb, #fff 60%, transparent); }
  .ctl.ondesk .back { display: none; }
  /* a busy or bright wallpaper must never decide what can be read: a soft scrim calms it, tiles are frosted and darker,
     tracks and key circles are a light wash on the dark glass, and the small words (labels, times) step up a tone */
  .ctl.ondesk {
    --tile: color-mix(in srgb, #0b0b0e 58%, transparent);
    --wash: color-mix(in srgb, #fff 16%, transparent);
    --faint: color-mix(in srgb, var(--text) 74%, transparent);
    --edge: inset 0 0 0 1px color-mix(in srgb, #fff 14%, transparent), inset 0 1px 0 color-mix(in srgb, #fff 10%, transparent);
  }
  .ctl.ondesk.light {
    --tile: color-mix(in srgb, #fff 66%, transparent);
    --wash: color-mix(in srgb, #000 10%, transparent);
    --edge: inset 0 0 0 1px color-mix(in srgb, #000 10%, transparent), 0 0.1em 0.3em color-mix(in srgb, #000 6%, transparent);
  }
  .ctl.ondesk::before {
    content: ''; position: absolute; inset: 0; pointer-events: none;
    background: linear-gradient(180deg, color-mix(in srgb, #000 34%, transparent), color-mix(in srgb, #000 18%, transparent) 45%, color-mix(in srgb, #000 30%, transparent));
  }
  .ctl.ondesk.light::before { background: color-mix(in srgb, #fff 26%, transparent); }
  .ctl.ondesk :global(:is(.ctile, .card, .notifs li, .phones li, .vol, .vb, .att, .rest li, .k:not(.pp))) {
    backdrop-filter: blur(1.6em) saturate(1.25); -webkit-backdrop-filter: blur(1.6em) saturate(1.25);
  }
  .ctl.ondesk :global(.lbl) {
    color: color-mix(in srgb, var(--text) 86%, transparent);
    text-shadow: 0 0 0.35em color-mix(in srgb, #000 90%, transparent), 0 0 1em color-mix(in srgb, #000 60%, transparent);
  }
  .ctl.ondesk.light :global(.lbl) { color: color-mix(in srgb, var(--text) 80%, transparent); text-shadow: 0 0 0.5em #fff, 0 0 1em #fff; }
  /* "on" reads as lit, not as a pale patch of glass */
  .ctl.ondesk :global(.ctile.on) { background: color-mix(in srgb, var(--accent) 10%, var(--tile)); box-shadow: inset 0 0 0 1.5px color-mix(in srgb, var(--accent) 55%, transparent); }

  /* ---- what lies behind (the theme's look) ---- */
  .back { position: absolute; inset: 0; pointer-events: none; }
  .look-glow .back { background: radial-gradient(120% 100% at 0% 0%, color-mix(in srgb, var(--accent) 7%, transparent), transparent 62%); }
  /* two soft lights that drift very slowly (transform only: the compositor moves it) */
  .look-mesh .back {
    inset: -20%;
    background: radial-gradient(40% 45% at 18% 22%, color-mix(in srgb, var(--m1) 30%, transparent), transparent 70%),
      radial-gradient(45% 50% at 82% 78%, color-mix(in srgb, var(--m2) 26%, transparent), transparent 70%);
    animation: drift 90s ease-in-out infinite alternate;
  }
  @keyframes drift { from { transform: translate(-3%, -2%) rotate(0deg); } to { transform: translate(3%, 2%) rotate(8deg); } }
  .look-scan .back { background: repeating-linear-gradient(0deg, color-mix(in srgb, var(--text) 3.5%, transparent) 0 1px, transparent 1px 4px); }
  .look-dots .back { background: radial-gradient(color-mix(in srgb, var(--text) 9%, transparent) 1px, transparent 1.3px) 0 0 / 1.2em 1.2em; }
  .tile-glass.look-mesh .back { animation: none; } /* frosted tiles over a moving light would re-blur every frame */
  @media (prefers-reduced-motion: reduce) { .look-mesh .back { animation: none; } }

  /* ---- how the tiles are drawn ---- */
  .tile-line { --tile: transparent; --edge: inset 0 0 0 1px color-mix(in srgb, var(--text) 16%, transparent); }
  .tile-glass { --tile: color-mix(in srgb, var(--surface) 62%, transparent); --edge: inset 0 0 0 1px color-mix(in srgb, var(--text) 13%, transparent), inset 0 1px 0 color-mix(in srgb, #fff 8%, transparent); }
  .tile-glass :global(.ctile), .tile-glass :global(.card), .tile-glass :global(.notifs li), .tile-glass :global(.phones li) { backdrop-filter: blur(1.4em) saturate(1.3); -webkit-backdrop-filter: blur(1.4em) saturate(1.3); }
  .corner-soft { --r-tile: 0.9em; --r-card: 0.85em; }
  .corner-sharp { --r-tile: 0.2em; --r-card: 0.2em; }
  .font-mono { font-family: ui-monospace, 'Cascadia Mono', Consolas, monospace; letter-spacing: -0.01em; }

  /* the art, far out of focus, behind everything: the page takes the colour of what's playing */
  .glow {
    position: absolute; left: -15%; top: -15%; width: 130%; height: 130%; object-fit: cover; pointer-events: none;
    filter: blur(calc(var(--u) * 6)) saturate(1.5); opacity: 0.2;
  }
  .light .glow { opacity: 0.18; mix-blend-mode: multiply; filter: blur(calc(var(--u) * 6)) saturate(1.2); }

  .frame {
    position: relative; height: 100%; display: flex; flex-direction: column; gap: 1.3em; padding: 1.3em 1.7em 1.6em;
    transform: translate(var(--sx, 0), var(--sy, 0)); transition: transform 3s ease-in-out, opacity 400ms ease, visibility 0s;
  }
  /* resting: the layout fades out under the clock (and comes back at once on a touch) */
  .frame.away { opacity: 0; visibility: hidden; transition: transform 3s ease-in-out, opacity 400ms ease, visibility 0s linear 400ms; }
  @media (prefers-reduced-motion: reduce) { .frame, .frame.away { transition: none; } }

  /* landscape: the columns; a column's blocks top to bottom, the ones that grow share its spare height */
  .cols { flex: 1; min-height: 0; display: grid; grid-template-columns: var(--cols); gap: 1.9em; }
  .col { container-type: inline-size; display: flex; flex-direction: column; gap: 1.2em; min-width: 0; min-height: 0; overflow: hidden; }
  .col:not(:has(> .s-media, > .s-deck, > .s-notifications, > .s-agents:not(:has(:global(.empty))))) { justify-content: center; }
  /* a slot is one block: as tall as the block, or a share of the spare height for the ones that grow */
  .slot { display: flex; flex-direction: column; min-width: 0; min-height: 0; flex: none; }
  .slot.s-media, .slot.s-deck, .slot.s-notifications { flex: 1 1 0; overflow: hidden; }
  .slot.s-media { min-height: 12em; }
  .slot.s-agents:not(:has(:global(.empty))) { flex: 2 1 0; min-height: 7.5em; overflow: hidden; }
  .slot.s-deck:has(:global(.deck)) { min-height: 0; }
  /* the notifications show nothing under this height (CtlNotifs): they give way then, and their room goes to the others */
  .slot.s-notifications:has(:global(.notifs)) { min-height: 7.6em; }
  .slot :global(.agents), .slot :global(.media), .slot :global(.deck), .slot :global(.notifs) { flex: 1 1 0; }
  /* gave way (lib/controlfit.ts) */
  .slot:global([data-gone]) { display: none; }

  /* portrait: one column, the attention line and the clock on top, agents as full-width rows. The display is
     narrow and has height to spare, so the unit follows the width more closely: everything is larger and read from
     further away (a 1080 × 1920 display is 54 × 96 units) */
  .ctl.portrait { --u: calc(max(13px, min(1.85vw, 1.2vh)) * var(--dens, 1)); }
  .stack { flex: 1; min-height: 0; display: flex; flex-direction: column; gap: 1.3em; overflow: hidden; }
  .portrait .slot.s-agents:not(:has(:global(.empty))) { flex: 2 1 0; }
  /* what's playing is a card across the page, its art beside the title (CtlMedia): it takes some of the spare
     height, never most of the page */
  .portrait .slot.s-media { flex: 1 0 12em; max-height: 26em; }
  /* the deck takes the rows it likes (CtlDeck roomy) and gives them back when the page runs short: it is the only
     block here that shrinks, so the room it measures doesn't depend on what it gave back */
  .portrait .slot.s-shortcuts, .portrait .slot.s-home { flex: 0 1 auto; overflow: hidden; }

  .hero { display: flex; flex-direction: column; gap: 0.4em; min-width: 0; flex: none; }
  .date { font-size: 1.15em; color: var(--muted); }
  .hero.tall .date { font-size: 1.4em; }

  /* Listen and Record */
  .bar { display: flex; align-items: center; gap: 0.7em; min-width: 0; flex: none; }
  .ctl :global(.corner) {
    display: grid; place-items: center; flex: none; width: 3.4em; height: 3.4em; margin-left: auto; border-radius: 50%;
    background: var(--tile); box-shadow: var(--edge); color: var(--faint);
  }
  .ctl :global(.corner.slim) { width: 2.8em; height: 2.8em; }

  /* the wake veil: over the resting clock, it takes the tap that wakes the screen */
  .veil { position: absolute; inset: 0; z-index: 5; border: 0; padding: 0; background: transparent; cursor: default; touch-action: none; }

  /* ---- shared by the parts (components in this folder) ---- */
  :global(.ctl svg.icon) { width: 1.3em; height: 1.3em; } /* (unscoped: what a part sets for its own icons wins) */
  .ctl :global(.gh) { display: flex; align-items: center; height: 2.3em; flex: none; }
  .ctl :global(.lbl) { font-size: 0.76em; font-weight: 600; letter-spacing: 0.1em; text-transform: uppercase; color: var(--faint); }
  .ctl :global(.none) { font-size: 0.95em; color: var(--faint); }
  /* a tile: its icon on top, its name and its state under it */
  .ctl :global(.ctile) {
    position: relative; display: flex; flex-direction: column; justify-content: space-between; gap: 0.35em; min-width: 0; width: 100%; height: 100%;
    padding: 0.95em 1em 0.9em; border-radius: var(--r-tile); text-align: left; background: var(--tile); box-shadow: var(--edge); color: var(--text); overflow: hidden;
  }
  .ctl :global(.ctile .ico) {
    display: grid; place-items: center; flex: none; width: 2.5em; height: 2.5em; border-radius: 50%; background: var(--wash);
    transition: background-color var(--dur-snappy) ease-out, color var(--dur-snappy) ease-out;
  }
  .ctl :global(.ctile .tx) { display: grid; gap: 0.12em; min-width: 0; }
  .ctl :global(.ctile b) {
    font-size: 1.02em; font-weight: 600; line-height: 1.2; overflow: hidden; overflow-wrap: anywhere;
    display: -webkit-box; -webkit-line-clamp: 3; line-clamp: 3; -webkit-box-orient: vertical;
  }
  .ctl :global(.ctile small) { font-size: 0.84em; line-height: 1.25; color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .ctl :global(.ctile:disabled), .ctl :global(.ctile.dim) { opacity: 0.45; }
  .ctl :global(.ctile.on) { background: color-mix(in srgb, var(--accent) 15%, var(--tile)); box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent) 34%, transparent); }
  .ctl :global(.ctile.on .ico) { background: var(--accent); color: var(--accent-text); }
  .ctl :global(.ctile.on small) { color: color-mix(in srgb, var(--text) 82%, transparent); }
  .ctl :global(.ctile.bad) { background: color-mix(in srgb, var(--danger) 20%, var(--tile)); }
  .ctl :global(.ctile.bad .ico) { background: var(--danger); color: #fff; }
</style>
