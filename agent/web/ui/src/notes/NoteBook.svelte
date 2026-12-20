<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A note read as a book: two pages side by side in a wide window, one in a narrow one, and a page that turns over the
  // spine (it follows the finger on a touch screen). With less motion wanted the pages fade instead.
  // How it stays quick on a long note: the whole text is laid out once, unseen, in columns the size of a page
  // (.flow); that tells which blocks are on which page. A page then holds copies of its own few blocks only, put at the
  // same height in the same columns, so it breaks where the whole text did. Keys: ← → PageUp PageDown Space Home End, C
  // contents, Esc closes. The place is kept per note (lib/book.ts).
  import '../lib/md.css';
  import { onMount, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { bookSize, lastSpread, loadPlace, pageOf, pageRange, pagesText, placeAt, savePlace, spreadOf, turnTo, type Place, type Size, type Span } from '../lib/book';
  import { markBroken } from '../lib/notepdf';
  import { reduced } from '../lib/ui.svelte';

  let { title, html, path, onclose, onclick }: { title: string; html: string; path: string; onclose: () => void; onclick: (e: MouseEvent) => void } = $props();

  const GAP = 48; // between the columns of the unseen text
  let root: HTMLElement, stage: HTMLElement, flow: HTMLElement, left = $state<HTMLElement>(), right: HTMLElement, leaf: HTMLElement, front: HTMLElement, back: HTMLElement;
  let size = $state.raw<Size>({ two: false, w: 400, h: 560, px: 28, py: 28 });
  let pages = $state(1), cur = $state(0), toc = $state(false), ready = $state(false), turning = $state(false);
  let heads = $state.raw<{ text: string; level: number; page: number }[]>([]);
  let spans: Span[] = [], place: Place | null = null;
  const inW = $derived(size.w - size.px * 2), inH = $derived(size.h - size.py * 2 - 14);
  const at = $derived(heads.findLast((h) => h.page <= cur + (size.two ? 1 : 0)));

  // ---- laying the text out ----
  // build: the note's blocks in the unseen columns. Long lists are cut in pieces of 30 so that a page copies little.
  function build() {
    flow.innerHTML = html;
    if (flow.firstElementChild?.tagName !== 'H1') { const h = document.createElement('h1'); h.textContent = title; flow.prepend(h); }
    for (const l of [...flow.querySelectorAll<HTMLElement>(':scope > ul, :scope > ol')]) {
      const li = [...l.children], n0 = Number(l.getAttribute('start') || 1);
      if (li.length <= 40) continue;
      let after: Element = l;
      for (let i = 30; i < li.length; i += 30) {
        const part = l.cloneNode(false) as HTMLElement;
        if (l.tagName === 'OL') part.setAttribute('start', String(n0 + i));
        part.append(...li.slice(i, i + 30));
        after.classList.add('cut');
        after.after(part);
        after = part;
      }
    }
    for (const e of flow.querySelectorAll<HTMLElement>('.base-embed')) { e.className = 'bk-base'; e.textContent = 'A table or board is here: it shows in Read.'; }
    for (const i of flow.querySelectorAll('img')) i.loading = 'eager'; // its height is needed before its page is opened
  }
  function measure() {
    if (!flow || !stage) return;
    settle();
    size = bookSize(stage.clientWidth, stage.clientHeight);
    flow.style.cssText = cols();
    const o = flow.getBoundingClientRect(), step = inW + GAP, h = inH;
    const col = (r: DOMRect) => Math.max(0, Math.floor((r.left - o.left + 1) / step));
    let prev = 0;
    spans = [...flow.children].map((b) => {
      const rs = b.getClientRects(), a = rs[0], z = rs[rs.length - 1];
      if (!a) return { from: prev, to: prev, y: 0 };
      const from = Math.max(prev, col(a)), y = Math.max(0, Math.min(h - 1, Math.floor(a.top - o.top)));
      prev = Math.max(from, col(z));
      return { from, to: prev, y };
    });
    pages = prev + 1;
    heads = [...flow.querySelectorAll('h1, h2, h3')].map((x) => ({ text: x.textContent?.trim() || '', level: Number(x.tagName[1]), page: col(x.getBoundingClientRect()) })).filter((x) => x.text);
    cur = spreadOf(Math.min(pageOf(spans, place), pages - 1), size.two);
    show();
    ready = true;
  }
  const cols = () => `width:${inW}px;height:${inH}px;column-width:${inW}px;column-gap:${GAP}px;--ph:${inH}px`;

  // fill: page p on a sheet of paper (nothing past the end).
  function fill(sheet: HTMLElement | undefined, p: number) {
    if (!sheet) return;
    const body = sheet.querySelector<HTMLElement>('.body')!, num = sheet.querySelector<HTMLElement>('.num')!;
    const r = p >= 0 && p < pages ? pageRange(spans, p) : null;
    num.textContent = p >= 0 && p < pages ? String(p + 1) : '';
    if (!r) { body.replaceChildren(); return; }
    const first = spans[r[0]], m = document.createElement('div'), pad = document.createElement('div');
    m.className = 'md bkmd';
    m.style.cssText = `${cols()};margin-left:${-(p - first.from) * (inW + GAP)}px`;
    pad.style.height = `${first.y}px`;
    m.append(pad);
    for (let i = r[0]; i <= r[1]; i++) m.append(flow.children[i].cloneNode(true));
    (m.children[1] as HTMLElement).style.marginTop = '0';
    body.replaceChildren(m);
    // Tab stays on this page: not to a link of a column beside it
    const b = body.getBoundingClientRect();
    if (p === cur || p === cur + 1) for (const f of m.querySelectorAll<HTMLElement>('a, button, input, audio')) {
      const x = f.offsetParent ? f.getBoundingClientRect() : null;
      if (!x || (sheet !== front && sheet !== back && (x.left < b.left - 2 || x.left > b.left + inW))) f.tabIndex = -1;
    }
  }
  function show() {
    fill(left, size.two ? cur : -1);
    fill(right, size.two ? cur + 1 : cur);
  }

  // ---- turning ----
  // One page (the leaf) stands over the spine: t 0 = flat on the right, 1 = flat on the left. A turn back runs it the
  // other way. set() draws one moment; the time comes from frames, or from a finger.
  let turn: { to: number; fwd: boolean; t: number } | null = null, raf = 0;
  function set(t: number) {
    if (!turn) return;
    turn.t = t;
    const a = turn.fwd ? t : 1 - t, up = Math.sin(a * Math.PI);
    leaf.style.transform = `rotateY(${-180 * a}deg) skewY(${(-1.6 * up * (a < .5 ? 1 : -1)).toFixed(3)}deg)`;
    leaf.style.setProperty('--fs', String((a * 1.1).toFixed(3))); // the light leaves the side that turns away
    leaf.style.setProperty('--bs', String(((1 - a) * 1.1).toFixed(3)));
    stage.style.setProperty('--cr', String((up * (1 - a * .6)).toFixed(3))); // its shadow on the page under it
    stage.style.setProperty('--cl', String((up * (.4 + a * .6)).toFixed(3)));
  }
  function begin(to: number) {
    const fwd = to > cur, two = size.two, old = cur;
    turn = { to, fwd, t: 0 };
    fill(front, fwd ? (two ? old + 1 : old) : two ? to + 1 : to);
    fill(back, two ? (fwd ? to : old) : -1);
    if (two) fill(left, fwd ? old : to);
    fill(right, two ? (fwd ? to + 1 : old + 1) : fwd ? to : old);
    turning = true;
    set(0);
  }
  // settle: whatever is turning has turned.
  function settle(done = true) {
    cancelAnimationFrame(raf);
    if (!turn) return;
    if (done) { cur = turn.to; keep(); }
    turn = null; turning = false;
    show();
  }
  function run(to: 0 | 1, ms: number) {
    const from = turn!.t, t0 = performance.now(), d = Math.max(120, ms * Math.abs(to - from));
    const ease = (x: number) => (from ? 1 - (1 - x) ** 3 : x < .5 ? 4 * x ** 3 : 1 - (-2 * x + 2) ** 3 / 2);
    const step = (now: number) => {
      const x = Math.min(1, Math.max(0, (now - t0) / d));
      set(from + (to - from) * ease(x));
      if (x < 1) raf = requestAnimationFrame(step); else settle(to === 1);
    };
    cancelAnimationFrame(raf);
    raf = requestAnimationFrame(step);
  }
  function go(p: number, fast = false) {
    const busy = !!turn;
    settle();
    const to = spreadOf(Math.max(0, Math.min(p, pages - 1)), size.two);
    if (to === cur) return;
    if (reduced()) {
      cur = to; show(); keep();
      stage.querySelector('.book')?.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 160, easing: 'ease-out' });
      return;
    }
    if (busy && fast) { cur = to; show(); keep(); return; } // a key held down
    begin(to);
    run(1, busy ? 380 : 720);
  }
  const next = (n: 1 | -1, fast = false) => go(turnTo(turn ? turn.to : cur, n, pages, size.two), fast);
  function keep() { place = placeAt(spans, cur); savePlace(path, place); }

  // a finger drags the page over
  let drag: { x: number; y: number; id: number; at: number; on: boolean } | null = null, dragged = false;
  function down(e: PointerEvent) { dragged = false; if (e.pointerType !== 'mouse' && e.isPrimary && !(e.target as HTMLElement).closest('audio')) drag = { x: e.clientX, y: e.clientY, id: e.pointerId, at: e.timeStamp, on: false }; }
  function move(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
    if (!drag.on) {
      if (Math.abs(dx) < 10 && Math.abs(dy) < 10) return;
      const to = turnTo(turn ? turn.to : cur, dx < 0 ? 1 : -1, pages, size.two);
      if (Math.abs(dy) > Math.abs(dx)) { drag = null; return; }
      settle();
      if (to === cur) { drag = null; return; }
      drag.on = dragged = true; drag.x = e.clientX;
      stage.setPointerCapture(e.pointerId);
      if (!reduced()) begin(to);
    } else if (turn) set(Math.max(0, Math.min(.98, (turn.fwd ? -1 : 1) * (e.clientX - drag.x) / (size.w * (size.two ? 1.7 : .95)))));
  }
  function up(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    const d = drag, dx = e.clientX - d.x, quick = Math.abs(dx) / Math.max(1, e.timeStamp - d.at) > .35;
    drag = null;
    if (!d.on) return;
    if (reduced()) { if (Math.abs(dx) > 24) next(dx < 0 ? 1 : -1); return; }
    if (!turn) return;
    const far = turn.t > .35 || (quick && (dx < 0) === turn.fwd && Math.abs(dx) > 12);
    run(e.type !== 'pointercancel' && far ? 1 : 0, 520);
  }
  let wheelAt = 0;
  function wheel(e: WheelEvent) {
    if (e.ctrlKey || toc) return;
    const d = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY, quiet = e.timeStamp - wheelAt > 260;
    if (Math.abs(d) < 8) return;
    wheelAt = e.timeStamp; // one turn per push, however long it runs on
    if (quiet) next(d > 0 ? 1 : -1);
  }
  function click(e: MouseEvent) { if (dragged) { dragged = false; e.preventDefault(); return; } onclick(e); }

  function key(e: KeyboardEvent) {
    e.stopPropagation(); // the notes' own keys wait under the book
    if (e.isComposing || (e.target as HTMLElement).closest('audio')) return;
    const k = e.key, plain = !e.ctrlKey && !e.metaKey && !e.altKey;
    if (k === 'Escape') { e.preventDefault(); if (toc) { toc = false; root.focus(); } else onclose(); return; }
    if (k === 'Tab') { // stays in the book
      const f = [...root.querySelectorAll<HTMLElement>('button, a[href], input, audio')].filter((x) => x.tabIndex >= 0 && !(x as HTMLButtonElement).disabled && x.offsetParent && !x.closest('[inert]'));
      const a = document.activeElement, end = e.shiftKey ? f[0] : f[f.length - 1];
      if (f.length && (a === end || (e.shiftKey && a === root))) { e.preventDefault(); (e.shiftKey ? f[f.length - 1] : f[0]).focus(); }
      return;
    }
    if (!plain) { if ((e.ctrlKey || e.metaKey) && k.toLowerCase() === 'e') { e.preventDefault(); onclose(); } return; }
    if (k.toLowerCase() === 'c' && !e.shiftKey && heads.length) { e.preventDefault(); toc = !toc; return; }
    if (toc) return;
    const n = k === 'ArrowRight' || k === 'PageDown' || (k === ' ' && !e.shiftKey) ? 1 : k === 'ArrowLeft' || k === 'PageUp' || (k === ' ' && e.shiftKey) ? -1 : 0;
    if (k === ' ' && (e.target as HTMLElement).closest('button, input, a')) return;
    if (n) { e.preventDefault(); next(n as 1 | -1, e.repeat); }
    else if (k === 'Home') { e.preventDefault(); go(0); }
    else if (k === 'End') { e.preventDefault(); go(lastSpread(pages, size.two)); }
  }

  let later = 0;
  const soon = () => { clearTimeout(later); later = window.setTimeout(measure, 90); };
  onMount(() => {
    const from = document.activeElement as HTMLElement | null, home = root.closest('.notes') || document.body;
    home.append(root); // over the whole Notes window, whatever holds the note
    root.focus({ preventScroll: true });
    const ro = new ResizeObserver(soon);
    ro.observe(stage);
    document.fonts?.ready.then(soon);
    return () => { clearTimeout(later); cancelAnimationFrame(raf); ro.disconnect(); root.remove(); if (from?.isConnected) from.focus({ preventScroll: true }); };
  });
  $effect(() => { void html; void title; const p = path; untrack(() => { place = loadPlace(p); build(); measure(); }); });
</script>

{#snippet paper(cls: string)}
  <div class="in"><div class="body"></div><div class="num" aria-hidden="true"></div></div>
  <i class="shade {cls}" aria-hidden="true"></i>
{/snippet}

<div class="bk" role="dialog" aria-modal="true" aria-label={`${title}, as a book`} tabindex="-1" bind:this={root} onkeydown={key}>
  <header>
    <button type="button" class="ib sm press" class:on={toc} onclick={() => (toc = !toc)} disabled={!heads.length} aria-expanded={toc} aria-controls="bk-toc" aria-label="Contents" title="Contents · C"><Icon name="list" size={17} /></button>
    <div class="tt"><strong>{title}</strong>{#if at && at.text !== title}<small>{at.text}</small>{/if}</div>
    <span class="pn" role="status">{pagesText(cur, pages, size.two)}</span>
    <button type="button" class="ib sm press" onclick={onclose} aria-label="Close the book" title="Close · Esc"><Icon name="close" size={17} /></button>
  </header>
  <div class="prog" aria-hidden="true"><i style:width={`${pages > 1 ? Math.min(100, ((cur + (size.two ? 2 : 1)) / pages) * 100) : 100}%`}></i></div>

  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="stage" bind:this={stage} onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={up} onwheel={wheel}>
    <div class="flow md bkmd" bind:this={flow} aria-hidden="true" inert onloadcapture={soon} onerrorcapture={(e) => { if (e.target instanceof HTMLImageElement) { markBroken(e.target); soon(); } }}></div>
    <div class="book" class:two={size.two} class:ready class:turning style:--w={`${size.w}px`} style:--h={`${size.h}px`} style:--px={`${size.px}px`} style:--py={`${size.py}px`} onclick={click}>
      <div class="pg l" class:off={!size.two} bind:this={left}>{@render paper('cast')}</div>
      <div class="pg r" bind:this={right}>{@render paper('cast')}</div>
      <div class="leaf" bind:this={leaf} inert aria-hidden="true">
        <div class="pg r face" bind:this={front}>{@render paper('side')}</div>
        <div class="pg l face flip" bind:this={back}>{@render paper('side')}</div>
      </div>
    </div>
    <button type="button" class="edge prev" onclick={() => next(-1)} disabled={cur <= 0} aria-label="Previous page"><Icon name="chevron_left" size={20} /></button>
    <button type="button" class="edge next" onclick={() => next(1)} disabled={cur >= lastSpread(pages, size.two)} aria-label="Next page"><Icon name="chevron_right" size={20} /></button>
    {#if toc}
      <nav class="toc" id="bk-toc" aria-label="Contents">
        <h3 class="label">Contents</h3>
        {#each heads as h, i (i)}
          <button type="button" class="press l{h.level}" aria-current={h === at ? 'true' : undefined} onclick={() => { toc = false; root.focus(); go(h.page); }}><span>{h.text}</span><small>{h.page + 1}</small></button>
        {/each}
      </nav>
    {/if}
  </div>
</div>

<style>
  .bk { --paper: color-mix(in srgb, var(--surface) 88%, #fff6e6); --desk: color-mix(in srgb, var(--bg) 90%, #6b5a45); position: fixed; inset: 0; z-index: 48; display: flex; flex-direction: column; background: var(--desk); outline: none; animation: bkin 180ms ease-out; }
  @keyframes bkin { from { opacity: 0; } }
  header { display: flex; align-items: center; gap: 10px; padding: 8px 12px; }
  .tt { flex: 1; min-width: 0; display: flex; align-items: baseline; gap: 8px; font-size: 13px; white-space: nowrap; }
  .tt strong { font-weight: 600; overflow: hidden; text-overflow: ellipsis; }
  .tt small { color: var(--muted); overflow: hidden; text-overflow: ellipsis; }
  @media (max-width: 560px) { .tt small { display: none; } }
  .pn { color: var(--muted); font-size: 12px; font-variant-numeric: tabular-nums; white-space: nowrap; }
  .prog { height: 2px; background: color-mix(in srgb, var(--text) 8%, transparent); }
  .prog i { display: block; height: 100%; background: var(--live); transition: width 300ms ease-out; }
  .stage { flex: 1; min-height: 0; position: relative; display: grid; place-items: center; overflow: hidden; perspective: 2200px; touch-action: pan-y pinch-zoom; --cl: 0; --cr: 0; }
  .flow { position: absolute; left: 0; top: 0; visibility: hidden; pointer-events: none; }

  .book { position: relative; width: var(--w); height: var(--h); transform-style: preserve-3d; opacity: 0; }
  .book.ready { opacity: 1; }
  .book.two { width: calc(var(--w) * 2); }
  .pg { position: absolute; top: 0; width: var(--w); height: var(--h); --line: color-mix(in srgb, var(--text) 15%, var(--paper)); background: var(--paper); }
  .pg.l { left: 0; border-radius: 10px 2px 2px 10px; }
  .pg.r { right: 0; border-radius: 2px 10px 10px 2px; }
  .pg.off { display: none; }
  .book > .pg { box-shadow: 0 1px 0 var(--line), 0 24px 50px -26px #0009, 0 0 0 1px color-mix(in srgb, var(--text) 9%, transparent); }
  /* the edges of the pages below */
  .book.two > .pg.l { box-shadow: -3px 2px 0 -1px color-mix(in srgb, var(--paper) 86%, #000), -5px 4px 0 -2px color-mix(in srgb, var(--paper) 76%, #000), 0 24px 50px -26px #0009; }
  .book.two > .pg.r { box-shadow: 3px 2px 0 -1px color-mix(in srgb, var(--paper) 86%, #000), 5px 4px 0 -2px color-mix(in srgb, var(--paper) 76%, #000), 0 24px 50px -26px #0009; }
  /* the fold */
  .two .pg.l .in { background: linear-gradient(to left, #0000002e, #00000010 3%, transparent 11%); }
  .two .pg.r .in { background: linear-gradient(to right, #0000002e, #00000010 3%, transparent 11%); }
  .in { position: absolute; inset: 0; border-radius: inherit; }
  .body { position: absolute; left: var(--px); right: var(--px); top: var(--py); bottom: calc(var(--py) + 14px); overflow: hidden; overflow: clip; }
  .num { position: absolute; bottom: calc(var(--py) * .5); left: var(--px); right: var(--px); color: var(--faint); font-size: 11.5px; font-variant-numeric: tabular-nums; }
  .pg.r .num { text-align: right; }
  .book:not(.two) .num { text-align: center; }

  .leaf { position: absolute; top: 0; right: 0; width: var(--w); height: var(--h); transform-origin: left center; transform-style: preserve-3d; display: none; will-change: transform; }
  .turning .leaf { display: block; }
  .face { inset: 0; backface-visibility: hidden; -webkit-backface-visibility: hidden; box-shadow: 0 0 0 1px color-mix(in srgb, var(--text) 8%, transparent); }
  .face.flip { transform: rotateY(180deg); }
  .shade { position: absolute; inset: 0; border-radius: inherit; pointer-events: none; }
  .face.r .side { background: linear-gradient(to right, #00000075, #0000001f 45%, #ffffff14 70%, #00000030); opacity: var(--fs, 0); }
  .face.l .side { background: linear-gradient(to left, #00000075, #0000001f 45%, #ffffff14 70%, #00000030); opacity: var(--bs, 0); }
  .pg.l .cast { background: linear-gradient(to left, #0000006b, #0000001c 60%, transparent); opacity: var(--cl); }
  .pg.r .cast { background: linear-gradient(to right, #0000006b, #0000001c 60%, transparent); opacity: var(--cr); }
  .book:not(.turning) .cast { opacity: 0; }

  .edge { position: absolute; top: 0; bottom: 0; width: 44px; display: grid; place-items: center; color: var(--muted); opacity: .55; transition: opacity 140ms ease-out, background-color 140ms ease-out; }
  .edge.prev { left: 0; }
  .edge.next { right: 0; }
  .edge:hover:not(:disabled), .edge:focus-visible { opacity: 1; background: color-mix(in srgb, var(--text) 5%, transparent); }
  .edge:disabled { opacity: 0; }
  @media (max-width: 560px) { .edge { width: 30px; } .edge :global(svg) { opacity: 0; } .edge:focus-visible :global(svg) { opacity: 1; } }

  .toc { position: absolute; z-index: 4; left: 12px; top: 10px; width: min(320px, calc(100% - 24px)); max-height: calc(100% - 20px); overflow: auto; padding: 12px 8px; border-radius: 14px; background: var(--raised); border: 1px solid var(--line); box-shadow: 0 24px 50px -20px #000a; display: grid; gap: 1px; }
  .toc h3 { padding: 0 8px 6px; }
  .toc button { display: flex; align-items: baseline; gap: 10px; padding: 7px 8px; border-radius: 8px; text-align: left; font-size: 13px; color: var(--text); }
  .toc button span { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .toc button small { color: var(--faint); font-variant-numeric: tabular-nums; }
  .toc button:hover { background: color-mix(in srgb, var(--text) 6%, transparent); }
  .toc button[aria-current] { background: color-mix(in srgb, var(--live) 14%, transparent); }
  .toc .l1 { font-weight: 620; }
  .toc .l2 { padding-left: 20px; }
  .toc .l3 { padding-left: 34px; color: var(--muted); }

  /* the text in pages: a book face, and nothing cut where it needn't be */
  .bk :global(.bkmd) { column-fill: auto; font-family: 'Iowan Old Style', 'Palatino Linotype', Palatino, Charter, Georgia, serif; font-size: 16.5px; line-height: 1.62; orphans: 2; widows: 2; }
  @media (max-width: 560px) { .bk :global(.bkmd) { font-size: 15.5px; } }
  .bk :global(.bkmd > *) { max-width: 100%; }
  .bk :global(.bkmd :is(h1, h2, h3, h4, h5, h6)) { break-after: avoid; break-inside: avoid; }
  .bk :global(.bkmd p) { hyphens: auto; }
  .bk :global(.bkmd > .cut) { margin-bottom: 0; }
  .bk :global(.bkmd :is(pre, .tbl, .pic, .snd, blockquote.callout, tr, img)) { break-inside: avoid; }
  .bk :global(.bkmd pre) { overflow: visible; white-space: pre-wrap; overflow-wrap: anywhere; background: color-mix(in srgb, var(--text) 5%, var(--paper)); -webkit-box-decoration-break: clone; box-decoration-break: clone; }
  .bk :global(.bkmd pre code) { font-size: 12.5px; }
  .bk :global(.bkmd .tbl) { overflow: visible; }
  .bk :global(.bkmd table) { font-size: .82em; }
  .bk :global(.bkmd :is(th, td)) { white-space: normal; overflow-wrap: anywhere; padding: 6px 9px; }
  .bk :global(.bkmd th) { background: color-mix(in srgb, var(--text) 5%, var(--paper)); }
  .bk :global(.bkmd tr:first-child > :first-child) { border-top-left-radius: 11px; }
  .bk :global(.bkmd tr:first-child > :last-child) { border-top-right-radius: 11px; }
  .bk :global(.bkmd img) { max-height: calc(var(--ph) * .62); width: auto; object-fit: contain; }
  .bk :global(.bk-base) { margin: 0 0 1em; padding: 12px 14px; border: 1px dashed var(--line); border-radius: 12px; color: var(--muted); font: 13px var(--font); }
</style>
