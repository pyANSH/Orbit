<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Icon from './Icon.svelte';
  import Menu, { type Item } from './Menu.svelte';
  import BoardStart from './BoardStart.svelte';
  import BoardLost from './BoardLost.svelte';
  import Widget from './board/Widget.svelte';
  import { add, arrange, columns, move, remove, resize, step, update, type Board, type BoardItem, type Spot } from '../lib/board';
  import { board, boardDevices, deviceFor, optionsFor, selectedOption } from '../lib/board.svelte';
  import { firstUnusedDevice, styleNames, widget, widgetState, concealed } from '../lib/widgets';
  import { nameOf } from '../lib/devices';
  import { featureOn } from '../lib/features.svelte';
  import { watchRoutines } from '../lib/routinelog.svelte';
  import { priv } from '../lib/privacy.svelte';
  import { saver } from '../lib/saver.svelte';
  import { openCustomise, openDevice, openSheet, reduced, ui } from '../lib/ui.svelte';

  let { active }: { active: boolean } = $props();
  let main: HTMLElement, grid: HTMLElement;
  let width = $state(0), height = $state(0), available = $state(false), said = $state('');
  const cols = $derived(columns(width)), tray = $derived(cols === 4);
  const gap = $derived(tray ? 10 : 12), pad = $derived(tray ? 12 : 16);
  const rows = $derived(Math.max(2,Math.floor((height-pad+gap)/152)));
  const dx = $derived((width-2*pad+gap)/cols), dy = $derived(tray ? 156 : Math.min(180,Math.max(152,(height-pad+gap)/rows)));
  const saved = $derived(arrange(board.current,cols,rows));
  const running = $derived(active && available);
  const gallery = $derived(ui.edit ? import('./board/Gallery.svelte') : null);
  let preview = $state.raw<Spot[]>();
  const spots = $derived(preview || saved);
  const bottom = $derived(Math.max(0,...spots.map(s => s.y+s.h))*dy+pad);
  let menu = $state.raw<{ anchor: HTMLElement; item: BoardItem }>();
  const title = (i: BoardItem) => (i.type === 'device' && nameOf(deviceFor(i.option))) || widget(i.type).name;
  const find = (id: string) => grid.querySelector<HTMLElement>('[data-widget="'+CSS.escape(id)+'"]');
  const focus = (id?: string) => {
    const el = (id && find(id)) || document.querySelector<HTMLElement>('[data-bar="customise"]');
    el?.focus({ preventScroll: true });
    el?.scrollIntoView({ block: 'nearest' });
  };
  function announce(i: BoardItem, at: Spot[]) {
    const s = at.find(s => s.id === i.id)!;
    said = title(i)+', column '+(s.x+1)+', row '+(s.y+1)+', '+s.w+' by '+s.h;
  }
  function commit(i: BoardItem, next: Spot[]) {
    if (next.every((p,j) => { const q = saved[j]; return q.x === p.x && q.y === p.y && p.w === q.w && p.h === q.h; })) return;
    const a = saved.find(p => p.id === i.id)!, b = next.find(p => p.id === i.id)!;
    if (!lift && !reduced() && (a.w !== b.w || a.h !== b.h)) {
      // Keyboard / menu resize. Animate the old footprint into the new one without measuring the DOM.
      const transform = `translate(${pad+a.x*dx}px,${a.y*dy}px) scale(${(a.w*dx-gap)/(b.w*dx-gap)},${(a.h*dy-gap)/(b.h*dy-gap)})`;
      tick().then(() => find(i.id)?.animate([{ transform }, { transform: `translate(${pad+b.x*dx}px,${b.y*dy}px)` }],
        { duration: 200, easing: 'ease-out' }));
    }
    board.apply(update(board.current,cols,next));
    announce(i,next);
  }
  function discard(i: BoardItem) {
    const list = [...saved].sort((a,b) => a.y-b.y || a.x-b.x);
    const at = list.findIndex(p => p.id === i.id);
    board.apply(remove(update(board.current,cols,saved),i.id));
    said = title(i)+' removed';
    tick().then(() => focus((list[at+1] || list[at-1])?.id));
  }
  function added(next: Board) {
    board.apply(next);
    const it = next.items.at(-1)!;
    said = title(it)+' added';
    tick().then(() => focus(it.id));
  }
  function nextDevice() {
    const shown = board.current.items.filter(i=>i.type==='device').map(i=>deviceFor(i.option)?.id);
    return firstUnusedDevice(boardDevices().map(d=>d.id),shown);
  }
  function withWidget(type:string) {
    // An editor added after removing another must never inherit the old one's unsent text.
    const id = type === 'note' || type === 'claude' ? type+'-'+crypto.randomUUID() : undefined;
    return add(board.current,type,cols,rows,type === 'device' ? nextDevice() : undefined,undefined,id);
  }
  function addNew(type: string) {
    if (suppress) return;
    added(withWidget(type));
  }
  function modify(i: BoardItem, changes: Partial<BoardItem>) {
    board.apply({...board.current,items:board.current.items.map(it => it.id === i.id ? {...it,...changes} : it)});
    said = title(i)+' updated';
  }
  function options(i: BoardItem): Item[] {
    const def = widget(i.type), { min, normal: [w,h] } = def.sizes, now = saved.find(p => p.id === i.id)!;
    const seen = new Set<string>();
    const sizes = ([['Small',min[0],min[1]],['Medium',w,h],['Tall',w,h+1],['Wide',Math.max(8,w),h],['Large',Math.max(8,w),h+1]] as const).flatMap(([label,a,b]) => {
      const p = resize(saved,i,a,b,cols,true).find(p => p.id === i.id)!, key = p.w+'x'+p.h;
      return seen.has(key) ? [] : (seen.add(key), [{label,a,b,on:p.w === now.w && p.h === now.h}]);
    });
    return [
      ...(def.styles.length > 1 ? def.styles.map((style,n) => ({
        head: n ? '' : 'Style', label: (i.type==='device' ? ['Picture','Ring','Bar'][n] : '') || styleNames[style] || style[0].toUpperCase()+style.slice(1),
        icon: style === i.style ? 'check' : '', run: () => modify(i,{style}),
      })) : []),
      ...sizes.map(({label,a,b,on},n) => ({label,head:n ? '' : 'Size',icon:on ? 'check' : '',run:() => commit(i,resize(saved,i,a,b,cols,true))})),
      ...(concealed(def,priv.v?.on) ? [] : optionsFor(i.type)).map((d,n) => ({
        label:d.name,head:n ? '' : 'Shows',icon:selectedOption(i.type,i.option) === d.id ? 'check' : '',run:() => modify(i,{option:d.id}),
      })),
      {label:'Remove from the board',icon:'trash',sep:true,run:() => discard(i)},
    ];
  }
  function destination(i: BoardItem) {
    const def = widget(i.type);
    if (!def.opens || widgetState(def,priv.v?.on,saver.on) !== 'ready' || def.feature && !featureOn(def.feature)) return;
    if (def.opens === 'device' && !deviceFor(i.option)) return;
    return def.opens;
  }
  function open(i: BoardItem) {
    if (ui.edit || suppress) return;
    const to = destination(i);
    if (to === 'device') openDevice(deviceFor(i.option)!.id);
    else if (to) openSheet(to);
  }
  function key(e: KeyboardEvent, i: BoardItem, p: Spot) {
    if (e.target !== e.currentTarget || e.defaultPrevented || e.altKey || e.metaKey || e.ctrlKey) return;
    if (!ui.edit) { if (e.key === 'Enter') open(i); return; }
    const delta: Record<string,[number,number]> = { ArrowUp:[0,-1], ArrowDown:[0,1], ArrowLeft:[-1,0], ArrowRight:[1,0] };
    if (e.key === 'Backspace' || e.key === 'Delete') discard(i);
    else if (e.key === 'Enter' || e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10')) menu = { anchor: e.currentTarget as HTMLElement,item:i };
    else if (Object.hasOwn(delta,e.key)) {
      const [x,y] = delta[e.key];
      commit(i,e.shiftKey ? resize(saved,i,p.w+x*(p.w > 4 || x > 0 && p.w === 4 ? 4 : 2),p.h+y,cols) : step(saved,i.id,x,y,cols));
      tick().then(() => focus(i.id));
    } else return;
    e.preventDefault(); e.stopPropagation();
  }

  // Preview from the original arrangement each frame. Only pointerup commits and creates an undo entry.
  type Drag = { pointer: number; el: HTMLElement; id: string; kind: 'move'|'size'|'add'; base: Spot[]; model: Board;
    x: number; y: number; startX: number; startY: number; scroll: number; bounds: DOMRect; top: number; moved: boolean };
  let drag = $state.raw<Drag>(), frame = 0, cancelHold: (() => void) | undefined, suppress = false;
  let lift = $state.raw<{ id: string; x: number; y: number; kind: Drag['kind'] }>();
  const ghost = $derived(lift && spots.find(p => p.id === lift!.id));
  function begin(e: PointerEvent, i?: BoardItem, type?: string) {
    if (drag || e.button || !e.isPrimary || !active) return;
    const target = e.target as HTMLElement, el = e.currentTarget as HTMLElement;
    const grip = target.closest('[data-resize]');
    if (!type && !grip && target.closest('button,input,textarea,select,a,[contenteditable]')) return;
    const start = () => {
      cancelHold = undefined;
      if (!el.isConnected || !active) return;
      const bounds = main.getBoundingClientRect();
      const model = type ? withWidget(type) : board.current;
      const id = i?.id || model.items.at(-1)!.id;
      drag = { pointer:e.pointerId, el, id, kind:type ? 'add' : grip ? 'size' : 'move', model,
        base: type ? model.spots[cols]! : saved, startX:e.clientX,startY:e.clientY,x:e.clientX,y:e.clientY,
        scroll:main.scrollTop,bounds,top:grid.getBoundingClientRect().top,moved:false };
      el.setPointerCapture(e.pointerId);
      if (!ui.edit) { ui.edit = true; suppress = true; }
      if (i) el.focus({preventScroll:true});
    };
    if (ui.edit) start();
    else {
      const stop = () => { clearTimeout(hold); cancelHold = undefined; window.removeEventListener('pointermove',check); window.removeEventListener('pointerup',stop); window.removeEventListener('pointercancel',stop); };
      const check = (ev: PointerEvent) => { if (Math.hypot(ev.clientX-e.clientX,ev.clientY-e.clientY) > 6) stop(); };
      window.addEventListener('pointermove',check); window.addEventListener('pointerup',stop); window.addEventListener('pointercancel',stop);
      cancelHold = stop;
      const hold = window.setTimeout(() => { stop(); start(); },420);
    }
  }
  function movePointer(e: PointerEvent) {
    if (!drag || drag.pointer !== e.pointerId) return;
    drag.x = e.clientX; drag.y = e.clientY;
    if (!frame) frame = requestAnimationFrame(draw);
  }
  function draw() {
    frame = 0;
    const d = drag;
    if (!d) return;
    const x = d.x-d.startX, y = d.y-d.startY+main.scrollTop-d.scroll;
    if (!d.moved && Math.hypot(x,y) < 4) return;
    d.moved = true;
    const p = d.base.find(p => p.id === d.id)!;
    const it = d.model.items.find(i => i.id === d.id)!;
    lift = { id:d.id, kind:d.kind, x:d.kind === 'add' ? d.x : x, y:d.kind === 'add' ? d.y : y };
    if (d.kind === 'add') {
      if (d.y >= d.bounds.bottom || d.y < d.bounds.top) { preview = undefined; return; }
      preview = move(d.base,d.id,(d.x-d.bounds.left-pad)/dx-p.w/2,(d.y-d.top+main.scrollTop-d.scroll)/dy-.5,cols);
    } else if (d.kind === 'move') preview = move(d.base,d.id,p.x+x/dx,p.y+y/dy,cols);
    else preview = resize(d.base,it,p.w+x/dx,p.h+y/dy,cols);
    const edge = d.y > d.bounds.bottom-50 ? 14 : d.y < d.bounds.top+40 ? -14 : 0;
    if (edge) {
      const old = main.scrollTop;
      main.scrollTop += edge;
      if (old !== main.scrollTop) frame = requestAnimationFrame(draw);
    }
  }
  function stop(cancel = true) {
    cancelHold?.();
    if (!drag) return;
    const d = drag;
    if (frame && !cancel) { cancelAnimationFrame(frame); draw(); }
    cancelAnimationFrame(frame); frame = 0;
    drag = undefined;
    if (d.el.hasPointerCapture(d.pointer)) d.el.releasePointerCapture(d.pointer);
    if (d.moved || suppress) { suppress = true; setTimeout(() => { suppress = false; },0); }
    if (!cancel && ui.edit && active && preview) {
      if (d.kind === 'add') added(update(d.model,cols,preview));
      else commit(d.model.items.find(i => i.id === d.id)!,preview);
    }
    lift = undefined; preview = undefined;
  }
  function escape(e: KeyboardEvent) {
    if (drag && (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z') {
      e.preventDefault(); e.stopImmediatePropagation(); stop(); return;
    }
    if ((drag || cancelHold) && e.key === 'Escape') { e.preventDefault(); e.stopImmediatePropagation(); stop(); }
  }
  // Read here once: Hub shows Needs you and Automations only when they have something to show.
  const auto = $derived(featureOn('automation'));
  $effect(() => { if (auto && running) return watchRoutines(); });
  $effect(() => {
    if (!active || !ui.edit) { stop(); menu = undefined; }
  });
  onMount(() => {
    const vis = () => { available = document.visibilityState === 'visible'; if (!available) stop(); };
    vis();
    const lost = (e: PointerEvent) => { if (drag?.pointer === e.pointerId) stop(); };
    document.addEventListener('visibilitychange',vis);
    window.addEventListener('keydown',escape,true);
    window.addEventListener('lostpointercapture',lost);
    return () => {
      stop();
      document.removeEventListener('visibilitychange',vis);
      window.removeEventListener('keydown',escape,true);
      window.removeEventListener('lostpointercapture',lost);
    };
  });
</script>

<svelte:window onpointermove={movePointer} onpointerup={e => { if (drag?.pointer === e.pointerId) stop(false); }}
  onpointercancel={e => { if (drag?.pointer === e.pointerId) stop(); }} onresize={() => stop()} onblur={() => stop()} />

<div class="board" bind:clientWidth={width} bind:clientHeight={height} inert={!active} style:--board-pad={pad+'px'}>
  <main data-board-scroll bind:this={main}>
    <BoardStart active={running} />
    <BoardLost active={running} />
    <div class="grid" bind:this={grid} style:height={bottom+'px'} data-cols={cols}>
      {#each board.current.items as i (i.id)}
        {@const p = spots.find(p => p.id === i.id)!}
        {@const l = lift?.id === i.id ? lift : undefined}
        {@const start = l ? saved.find(q => q.id === i.id)! : p}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (keyboard-editable widget group) -->
        <section data-widget={i.id} data-type={i.type} class="widget" class:lift={!!l} class:editing={ui.edit}
          aria-label={title(i)} tabindex={ui.edit || destination(i) ? 0 : -1} aria-describedby={ui.edit ? 'board-keys' : undefined}
          style:width={p.w*dx-gap+'px'} style:height={p.h*dy-gap+'px'}
          style:transform={'translate('+(pad+start.x*dx+(l?.kind === 'move' ? l.x : 0))+'px,'+(start.y*dy+(l?.kind === 'move' ? l.y : 0))+'px)'}
          onpointerdown={e => begin(e,i)} onkeydown={e => key(e,i,p)}
          onclick={e => { if (!(e.target as HTMLElement).closest('button,a,input,select,textarea,label,[role=slider],[role=menu],.kr')) open(i); }}>
          <Widget item={i} spot={p} active={running} />
          {#if ui.edit}
            <button class="remove" type="button" aria-label={'Remove '+title(i)} onclick={() => discard(i)}><Icon name="close" size={14}/></button>
            <button class="options" type="button" aria-label={'Options for '+title(i)} onclick={e => menu = {anchor:e.currentTarget,item:i}}><Icon name="ellipsis" size={17}/></button>
            <button class="grip" type="button" data-resize aria-label={'Resize '+title(i)} title="Drag to resize, or choose a size"
              onclick={e => { if (!suppress) menu = {anchor:e.currentTarget,item:i}; }}></button>
          {/if}
        </section>
      {:else}
        <button class="empty" type="button" onclick={openCustomise}>Add a widget</button>
      {/each}
      {#if ghost}
        <div class="ghost" style:width={ghost.w*dx-gap+'px'} style:height={ghost.h*dy-gap+'px'}
          style:transform={'translate('+(pad+ghost.x*dx)+'px,'+ghost.y*dy+'px)'}></div>
      {/if}
    </div>
  </main>
  {#if gallery}
    {#await gallery then m}
      <m.default {cols} {rows} add={addNew} begin={(e,type) => begin(e,undefined,type)} say={s => said = s} />
    {/await}
  {/if}
  {#each menu ? [menu] : [] as entry (entry)}
    <Menu anchor={entry.anchor} items={options(entry.item)} onclose={() => menu = undefined} />
  {/each}
  {#if lift?.kind === 'add' && drag}
    <div class="fly" style:transform={'translate('+lift.x+'px,'+lift.y+'px)'}>{title(drag.model.items.at(-1)!)}</div>
  {/if}
  <p class="sr" id="board-keys">Arrow keys move. Shift and arrows resize. Enter opens options. Delete removes.</p>
  <p class="sr" role="status">{said}</p>
</div>

<style>
  .board { display: flex; flex-direction: column; flex: 1; min-height: 0; }
  main { flex: 1; min-height: 0; overflow: auto; overflow-anchor: none; scrollbar-width: thin; }
  .grid { position: relative; isolation: isolate; margin-top: 8px; }
  .widget, .ghost { position: absolute; inset: 0 auto auto 0; border-radius: 20px; }
  .widget { box-shadow: inset 0 0 0 1px color-mix(in srgb,var(--line) 55%,transparent); contain: layout paint; container-type: size; transform-origin: top left; background: var(--surface); }
  .widget[data-type=ask]:has(:global(.needs article.board)) { background:var(--amber); }
  .widget:focus-visible { outline: 2px solid var(--live); outline-offset: -2px; }
  .editing :global(.content) { contain: layout paint; }
  .editing { contain: layout; touch-action: none; user-select: none; cursor: grab; }
  .editing > button { position: absolute; z-index: 2; top: -5px; display: grid; place-content: center; width: 26px; height: 26px;
    border-radius: 50%; box-shadow: 0 2px 8px #0002; background: var(--accent); color: var(--accent-text); }
  .remove { left: -4px; }
  .options { right: -4px; }
  .editing > :is(.options,.remove)::before { content:''; position:absolute; inset:-5px -5px -13px -13px; }
  .editing > .remove::before { inset:-5px -13px -13px -5px; }
  .editing .grip { top: auto; bottom: 0; right: 0; width: 38px; height: 38px; cursor: nwse-resize; background: transparent; box-shadow: none; }
  .grip::before { content: ''; width: 15px; height: 15px; border-radius: 0 0 14px; border: 0 solid var(--text); border-width: 0 3px 3px 0; }
  .widget.lift { z-index: 4; cursor: grabbing; box-shadow: 0 10px 42px #0004; opacity: .9; }
  .ghost { pointer-events: none; background: color-mix(in srgb,var(--live) 14%,transparent); outline: 2px dashed var(--live); z-index: -1; }
  .fly { position: fixed; left: 0; top: 0; translate: -50% -50%; padding: 16px; background: var(--raised); border-radius: 14px; pointer-events: none; z-index: 70; }
  .empty { display: block; margin: 40px auto; padding: 20px; }
  @media (prefers-reduced-motion: no-preference) {
    .editing:not(.lift) { transition: transform .22s cubic-bezier(.22,.9,.24,1); }
  }
</style>
