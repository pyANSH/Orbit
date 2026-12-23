<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Notes read as a book: two pages side by side in a wide window, one in a narrow one, and a page that turns over the
  // spine (it follows the finger on a touch screen). With less motion wanted the pages fade instead. The book is one note
  // (NoteView) or a folder of them (FolderBook): the last page of a chapter turns to the first of the next.
  // How it stays quick on a long text: a chapter is laid out once, unseen, in columns the size of a page (a "lay"); that
  // tells which blocks are on which page. A page then holds copies of its own few blocks only, put at the same height in
  // the same columns, so it breaks where the whole text did. Only the chapter being read and its neighbours are laid out.
  // Bookmarks and highlights are places in a chapter's text (lib/folderbook.ts), kept by the caller. Keys: ← → PageUp
  // PageDown Space Home End, C contents, B bookmark, H highlight what is selected, M bookmarks and highlights, Esc closes.
  // The place is kept per note (lib/book.ts).
  import '../lib/md.css';
  import { onMount, tick, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { bookSize, lastSpread, loadPlace, pageOf, pageRange, pagesText, placeAt, savePlace, spreadOf, turnTo, type Place, type Size, type Span } from '../lib/book';
  import { COLORS, findMark, MAX_QUOTE, shareRead, sortMarks, type Chapter, type Mark, type NewMark } from '../lib/folderbook';
  import { markBroken } from '../lib/notepdf';
  import { reduced, toast } from '../lib/ui.svelte';

  let { title, chapters, load, at: startAt = '', marks = [], onmark, onat, onclose, onclick }: {
    title: string; chapters: Chapter[]; load: (path: string) => string | Promise<string>; // a chapter's text as HTML
    at?: string; // the chapter to open at
    marks?: Mark[]; onmark?: (set: NewMark[], del: string[]) => void; onat?: (path: string) => void; // onat: this chapter is open now
    onclose: () => void; onclick: (e: MouseEvent, path: string) => void;
  } = $props();

  interface Head { text: string; level: number; page: number }
  interface Lay { path: string; ver: string; flow: HTMLElement; spans: Span[]; pages: number; heads: Head[]; text: string; starts: number[]; on: Map<string, number> } // starts: where each block begins in text; on: mark id → page
  interface Spot { c: string; p: number } // a chapter and a page of it

  const GAP = 48; // between the columns of the unseen text
  let root: HTMLElement, stage: HTMLElement, shelf: HTMLElement, left = $state<HTMLElement>(), right = $state<HTMLElement>(), leaf: HTMLElement, front: HTMLElement, back: HTMLElement;
  let size = $state.raw<Size>({ two: false, w: 400, h: 560, px: 28, py: 28 });
  let ch = $state(''), pages = $state(1), cur = $state(0), ready = $state(false), turning = $state(false), fail = $state('');
  let side = $state<'' | 'toc' | 'marks'>(''), heads = $state.raw<Head[]>([]), on = $state.raw(new Map<string, number>()), openUnits = $state<Record<string, boolean>>({});
  const lays = new Map<string, Lay>(), loading = new Map<string, Promise<Lay | null>>();
  let place: Place | null = null, gone = false;
  const inW = $derived(size.w - size.px * 2), inH = $derived(size.h - size.py * 2 - 14);
  const many = $derived(chapters.length > 1);
  const idx = $derived(Math.max(0, chapters.findIndex((c) => c.path === ch)));
  const step = $derived(size.two ? 2 : 1);
  const head = $derived(heads.findLast((h) => h.page <= cur + step - 1));
  const chTitle = $derived(chapters[idx]?.title || title);
  const share = $derived(pages > 0 ? Math.min(1, (cur + step) / pages) : 0);
  const read = $derived(many ? shareRead(chapters, idx, share) : pages > 1 ? share : 1);
  const list = $derived(sortMarks(marks, chapters));
  const here = $derived(marks.filter((m) => m.kind === 'bookmark' && m.path === ch && (on.get(m.id) ?? -1) >= cur && (on.get(m.id) ?? -1) < cur + step));
  // the contents: a unit's name before its first chapter
  const units = $derived.by(() => {
    const out: { name: string; items: { c: Chapter; i: number; sub: string }[] }[] = [];
    let sub = '';
    chapters.forEach((c, i) => {
      const name = c.units[0] || '', deep = c.units.slice(1).join(' / ');
      if (!out.length || out[out.length - 1].name !== name) { out.push({ name, items: [] }); sub = ''; }
      out[out.length - 1].items.push({ c, i, sub: deep !== sub ? deep : '' });
      sub = deep;
    });
    return out;
  });
  const chapterOf = (p: string) => chapters.find((c) => c.path === p);
  const beside = (p: string, n: number) => chapters[chapters.findIndex((c) => c.path === p) + n]?.path;

  // ---- laying the text out ----
  // build: a chapter's blocks in the unseen columns. Long lists are cut in pieces of 30 so that a page copies little.
  function build(c: Chapter, html: string): Lay {
    const flow = document.createElement('div');
    flow.className = 'flow md bkmd';
    flow.innerHTML = html;
    if (flow.firstElementChild?.tagName !== 'H1') { const h = document.createElement('h1'); h.textContent = c.title; flow.prepend(h); }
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
    shelf.append(flow);
    const lay: Lay = { path: c.path, ver: c.ver, flow, spans: [], pages: 1, heads: [], text: '', starts: [], on: new Map() };
    paint(lay);
    return lay;
  }
  const cols = () => `width:${inW}px;height:${inH}px;column-width:${inW}px;column-gap:${GAP}px;--ph:${inH}px`;
  function measure(l: Lay) {
    const flow = l.flow;
    flow.style.cssText = cols();
    const o = flow.getBoundingClientRect(), w = inW + GAP, h = inH;
    const col = (r: DOMRect) => Math.max(0, Math.floor((r.left - o.left + 1) / w));
    let prev = 0;
    l.spans = [...flow.children].map((b) => {
      const rs = b.getClientRects(), a = rs[0], z = rs[rs.length - 1];
      if (!a) return { from: prev, to: prev, y: 0 };
      const from = Math.max(prev, col(a)), y = Math.max(0, Math.min(h - 1, Math.floor(a.top - o.top)));
      prev = Math.max(from, col(z));
      return { from, to: prev, y };
    });
    l.pages = prev + 1;
    l.heads = [...flow.querySelectorAll('h1, h2, h3')].map((x) => ({ text: x.textContent?.trim() || '', level: Number(x.tagName[1]), page: col(x.getBoundingClientRect()) })).filter((x) => x.text);
    l.on = new Map();
    for (const m of marks) {
      if (m.path !== l.path) continue;
      const f = findMark(l.text, m);
      if (f) l.on.set(m.id, pageAt(l, f.at, o.left, w));
    }
  }
  // ensure: a chapter laid out, from its note when it wasn't yet or has changed. null = it couldn't be read.
  function ensure(p: string): Promise<Lay | null> {
    const c = chapterOf(p), l = lays.get(p);
    if (!c || gone) return Promise.resolve(null);
    if (l && l.ver === c.ver) return Promise.resolve(l);
    const key = `${p}|${c.ver}`, busy = loading.get(key);
    if (busy) return busy;
    const job = (async () => {
      try {
        const got = load(p), html = typeof got === 'string' ? got : await got;
        if (gone || chapterOf(p)?.ver !== c.ver) return null;
        const n = build(c, html);
        measure(n);
        lays.get(p)?.flow.remove();
        lays.set(p, n);
        return n;
      } catch (e) { fail = (e as Error).message || 'Couldn’t open this chapter'; return null; }
      finally { loading.delete(key); }
    })();
    loading.set(key, job);
    return job;
  }
  // tidy: the chapters beside this one are laid out ahead, the others go.
  let ahead = 0;
  function tidy() {
    const want = [ch, beside(ch, 1), beside(ch, -1)].filter(Boolean) as string[];
    for (const [p, l] of lays) if (!want.includes(p)) { l.flow.remove(); lays.delete(p); }
    clearTimeout(ahead);
    ahead = window.setTimeout(async () => { for (const p of want) await ensure(p); }, 60);
  }
  // take: this chapter is the one open now, at page p.
  function take(l: Lay, p: number) {
    const other = ch !== l.path;
    ch = l.path; pages = l.pages; heads = l.heads; on = l.on; fail = '';
    cur = spreadOf(Math.max(0, Math.min(p, l.pages - 1)), size.two);
    if (other) { tidy(); onat?.(ch); }
  }
  // relay: the window's size, a font or a picture changed: everything is laid out again, the place stays.
  function relay() {
    if (!stage || gone) return;
    settle();
    closePop();
    size = bookSize(stage.clientWidth, stage.clientHeight);
    for (const l of lays.values()) measure(l);
    const l = lays.get(ch);
    if (!l) return;
    take(l, pageOf(l.spans, place));
    show();
    ready = true;
  }

  // fill: a page on a sheet of paper (nothing past the end).
  function fill(sheet: HTMLElement | undefined, s: Spot | null) {
    if (!sheet) return;
    const l = s && lays.get(s.c), p = s?.p ?? -1;
    const body = sheet.querySelector<HTMLElement>('.body')!, num = sheet.querySelector<HTMLElement>('.num')!;
    const r = l && p >= 0 && p < l.pages ? pageRange(l.spans, p) : null;
    num.textContent = l && p >= 0 && p < l.pages ? String(p + 1) : '';
    sheet.classList.toggle('marked', !!l && marks.some((m) => m.kind === 'bookmark' && m.path === l.path && l.on.get(m.id) === p));
    if (!l || !r) { body.replaceChildren(); return; }
    const first = l.spans[r[0]], m = document.createElement('div'), pad = document.createElement('div');
    m.className = 'md bkmd';
    m.style.cssText = `${cols()};margin-left:${-(p - first.from) * (inW + GAP)}px`;
    pad.style.height = `${first.y}px`;
    m.append(pad);
    for (let i = r[0]; i <= r[1]; i++) { const b = l.flow.children[i].cloneNode(true) as HTMLElement; b.dataset.b = String(i); m.append(b); }
    (m.children[1] as HTMLElement).style.marginTop = '0';
    body.replaceChildren(m);
    // Tab stays on this page: not to a link of a column beside it
    const b = body.getBoundingClientRect();
    if (s!.c === ch && (p === cur || p === cur + 1)) for (const f of m.querySelectorAll<HTMLElement>('a, button, input, audio')) {
      const x = f.offsetParent ? f.getBoundingClientRect() : null;
      if (!x || (sheet !== front && sheet !== back && (x.left < b.left - 2 || x.left > b.left + inW))) f.tabIndex = -1;
    }
  }
  function show() {
    fill(left, size.two ? { c: ch, p: cur } : null);
    fill(right, { c: ch, p: size.two ? cur + 1 : cur });
  }

  // ---- turning ----
  // One page (the leaf) stands over the spine: t 0 = flat on the right, 1 = flat on the left. A turn back runs it the
  // other way. set() draws one moment; the time comes from frames, or from a finger.
  let turn: { to: Spot; fwd: boolean; t: number } | null = null, raf = 0;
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
  const after = (s: Spot, n = 1): Spot => ({ c: s.c, p: s.p + n });
  const same = (a: Spot, b: Spot) => a.c === b.c && a.p === b.p;
  const now = (): Spot => ({ c: ch, p: cur });
  function begin(to: Spot) {
    const old = now(), a = chapters.findIndex((c) => c.path === to.c), two = size.two;
    const fwd = a === idx ? to.p > cur : a > idx;
    closePop();
    turn = { to, fwd, t: 0 };
    fill(front, fwd ? (two ? after(old) : old) : two ? after(to) : to);
    fill(back, two ? (fwd ? to : old) : null);
    if (two) fill(left, fwd ? old : to);
    fill(right, two ? (fwd ? after(to) : after(old)) : fwd ? to : old);
    turning = true;
    set(0);
  }
  // land: page to is open.
  function land(to: Spot) { const l = lays.get(to.c); if (l) take(l, to.p); show(); keep(); }
  // settle: whatever is turning has turned.
  function settle(done = true) {
    cancelAnimationFrame(raf);
    if (!turn) return;
    const to = turn.to;
    turn = null; turning = false;
    if (done) land(to); else show();
  }
  function run(to: 0 | 1, ms: number) {
    const from = turn!.t, t0 = performance.now(), d = Math.max(120, ms * Math.abs(to - from));
    const ease = (x: number) => (from ? 1 - (1 - x) ** 3 : x < .5 ? 4 * x ** 3 : 1 - (-2 * x + 2) ** 3 / 2);
    const frame = (t: number) => {
      const x = Math.min(1, Math.max(0, (t - t0) / d));
      set(from + (to - from) * ease(x));
      if (x < 1) raf = requestAnimationFrame(frame); else settle(to === 1);
    };
    cancelAnimationFrame(raf);
    raf = requestAnimationFrame(frame);
  }
  // go: to a page of a chapter that is laid out.
  function go(s: Spot, fast = false) {
    const busy = !!turn;
    settle();
    closePop();
    const l = lays.get(s.c);
    if (!l) return;
    const to = { c: s.c, p: spreadOf(Math.max(0, Math.min(s.p, l.pages - 1)), size.two) };
    if (same(to, now())) return;
    if (reduced()) {
      land(to);
      stage.querySelector('.book')?.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 160, easing: 'ease-out' });
      return;
    }
    if (busy && fast) { land(to); return; } // a key held down
    begin(to);
    run(1, busy ? 380 : 720);
  }
  // onward: what a turn of n (1 next, -1 back) leads to; past the chapter's end, the one beside it. page -1 = its last.
  function onward(n: 1 | -1): Spot | null {
    const s = turn ? turn.to : now(), l = lays.get(s.c);
    if (!l) return null;
    const p = turnTo(s.p, n, l.pages, size.two);
    if (p !== s.p) return { c: s.c, p };
    const c = beside(s.c, n);
    return c ? { c, p: n > 0 ? 0 : -1 } : null;
  }
  const lastOf = (s: Spot): Spot => (s.p >= 0 ? s : { c: s.c, p: lastSpread(lays.get(s.c)?.pages || 1, size.two) });
  let asked = 0; // the last page asked for wins when a chapter takes a moment
  async function next(n: 1 | -1, fast = false) {
    const to = onward(n);
    if (!to) return;
    const mine = ++asked;
    const l = lays.get(to.c);
    if (!(l && l.ver === chapterOf(to.c)?.ver) && (!(await ensure(to.c)) || mine !== asked)) { if (fail) toast(fail, { error: true }); return; }
    go(lastOf(to), fast);
  }
  // open: a chapter at a page (the page may need its layout: a function of it).
  export async function open(path: string, page: (l: Lay) => number = () => 0) {
    const mine = ++asked, l = await ensure(path);
    if (mine !== asked) return;
    if (l) go({ c: path, p: page(l) }); else if (fail) toast(fail, { error: true });
  }
  function keep() {
    const l = lays.get(ch);
    if (!l) return;
    place = placeAt(l.spans, cur);
    savePlace(ch, place);
  }
  const first = $derived(cur <= 0 && idx <= 0), last = $derived(cur >= lastSpread(pages, size.two) && idx >= chapters.length - 1);

  // ---- bookmarks and highlights ----
  // A chapter's text is its blocks' text with a line break between them; places are counted in it.
  function textNodes(e: Node): Text[] {
    const w = document.createTreeWalker(e, NodeFilter.SHOW_TEXT), out: Text[] = [];
    while (w.nextNode()) out.push(w.currentNode as Text);
    return out;
  }
  // paint: the chapter's highlights on its unseen text, which the pages copy.
  function paint(l: Lay) {
    for (const h of l.flow.querySelectorAll('mark.hl')) h.replaceWith(...h.childNodes);
    l.flow.normalize();
    const texts = [...l.flow.children].map((b) => b.textContent || '');
    l.starts = []; l.text = texts.join('\n');
    let n = 0;
    for (const t of texts) { l.starts.push(n); n += t.length + 1; }
    for (const m of marks) {
      const f = m.kind === 'highlight' && m.path === l.path ? findMark(l.text, m) : null;
      if (!f) continue;
      for (let b = blockAt(l, f.at); b < l.starts.length && l.starts[b] < f.end; b++) {
        let at = l.starts[b];
        for (const t of textNodes(l.flow.children[b])) {
          const from = Math.max(0, f.at - at), to = Math.min(t.length, f.end - at);
          at += t.length;
          if (to <= from || /^(TABLE|THEAD|TBODY|TR|UL|OL)$/.test(t.parentElement!.tagName)) continue;
          const part = from ? t.splitText(from) : t;
          if (to - from < part.length) part.splitText(to - from);
          const w = document.createElement('mark');
          w.className = `hl ${m.color || 'yellow'}${m.note ? ' noted' : ''}`;
          w.dataset.hl = m.id;
          part.replaceWith(w);
          w.append(part);
        }
      }
    }
  }
  function blockAt(l: Lay, at: number): number { let b = 0; while (b + 1 < l.starts.length && l.starts[b + 1] <= at) b++; return b; }
  // pageAt: the page a place in the text is on.
  function pageAt(l: Lay, at: number, x0: number, w: number): number {
    const b = blockAt(l, at);
    let n = at - l.starts[b];
    for (const t of textNodes(l.flow.children[b])) {
      if (n >= t.length) { n -= t.length; continue; }
      const r = document.createRange();
      for (let i = n; i < Math.min(t.length, n + 40); i++) {
        r.setStart(t, i); r.setEnd(t, i + 1);
        const q = r.getClientRects()[0];
        if (q?.width) return Math.max(0, Math.floor((q.left - x0 + 1) / w));
      }
      break;
    }
    return l.spans[b]?.from ?? 0;
  }
  // firstOn: where page p begins in the text.
  function firstOn(l: Lay, p: number): number {
    const r = pageRange(l.spans, p);
    if (!r) return 0;
    const w = inW + GAP, x0 = l.flow.getBoundingClientRect().left;
    let b = r[0];
    if (l.spans[b].from < p) { // begun on an earlier page: the first of its characters that is on this one
      let lo = l.starts[b], hi = lo + (l.flow.children[b].textContent || '').length;
      const end = hi;
      while (lo < hi) { const m = (lo + hi) >> 1; if (pageAt(l, m, x0, w) < p) lo = m + 1; else hi = m; }
      if (lo < end) return lo;
      if (b < r[1]) b++;
    }
    return l.starts[b];
  }
  function bookmark() {
    const l = lays.get(ch);
    if (!l || !onmark || turn) return;
    if (here.length) { onmark([], here.map((m) => m.id)); return; }
    const at = firstOn(l, cur), end = (l.starts[blockAt(l, at) + 1] ?? l.text.length + 1) - 1;
    onmark([{ path: ch, kind: 'bookmark', at, quote: l.text.slice(at, Math.min(end, at + 120)) }], []);
  }

  // pop: the small menu at a selection (new: what would be marked) or at a highlight
  let pop = $state<{ x: number; y: number; below: boolean; fresh?: { at: number; len: number; quote: string; say: string }; id?: string; note: string; edit: boolean } | null>(null), noteEl = $state<HTMLTextAreaElement>();
  const picked = $derived(pop?.id ? marks.find((m) => m.id === pop!.id) : undefined);
  function putPop(r: DOMRect, o: { fresh?: { at: number; len: number; quote: string; say: string }; id?: string; note?: string; edit?: boolean }) {
    const s = stage.getBoundingClientRect(), below = r.top - s.top < 60 || !!o.id;
    pop = { x: Math.max(120, Math.min(s.width - 120, r.left + r.width / 2 - s.left)), y: Math.max(8, Math.min(s.height - (o.id ? 190 : 52), (below ? r.bottom + 8 : r.top - 8) - s.top)), below, fresh: o.fresh, id: o.id, note: o.note || '', edit: !!o.edit };
  }
  // closePop: a remark being written is kept
  function closePop() { if (pop) { saveNote(); pop = null; } }
  function saveNote() { if (picked && pop && pop.note.trim() !== (picked.note || '')) onmark?.([{ ...picked, note: pop.note.trim() }], []); }
  // selected: what is selected on the open pages, as a place in the text
  function selected(): { at: number; end: number; rect: DOMRect; say: string } | null {
    const s = getSelection(), l = lays.get(ch);
    if (!l || !s || s.isCollapsed || !s.rangeCount || turn) return null;
    const r = s.getRangeAt(0), el = (n: Node) => (n instanceof Element ? n : n.parentElement);
    if (!el(r.commonAncestorContainer)?.closest('.book')) return null;
    const blocks = [left, right].flatMap((p) => (p ? [...p.querySelectorAll<HTMLElement>('[data-b]')] : [])).filter((b) => r.intersectsNode(b));
    if (!blocks.length) return null;
    const spot = (n: Node, o: number, start: boolean) => {
      const b = blocks.find((x) => x.contains(n)), q = document.createRange();
      if (!b) { const x = blocks[start ? 0 : blocks.length - 1], i = Number(x.dataset.b); return l.starts[i] + (start ? 0 : (x.textContent || '').length); }
      q.setStart(b, 0); q.setEnd(n, o);
      return l.starts[Number(b.dataset.b)] + q.toString().length;
    };
    let at = spot(r.startContainer, r.startOffset, true), end = spot(r.endContainer, r.endOffset, false);
    while (at < end && /\s/.test(l.text[at])) at++;
    while (end > at && /\s/.test(l.text[end - 1])) end--;
    const word = (i: number) => /[\p{L}\p{N}]/u.test(l.text[i] || ''); // whole words, also when the mouse began inside one
    if (end > at) { while (at > 0 && word(at - 1) && word(at)) at--; while (end < l.text.length && word(end - 1) && word(end)) end++; }
    const rs = [...r.getClientRects()].filter((q) => q.width > 1), box = stage.getBoundingClientRect(), seen = rs.filter((q) => q.left < box.right && q.right > box.left);
    return end > at ? { at, end, rect: seen[seen.length - 1] || r.getBoundingClientRect(), say: s.toString() } : null;
  }
  let selT = 0;
  function selChange() {
    if (!onmark || pop?.id) return;
    clearTimeout(selT);
    selT = window.setTimeout(() => {
      const s = pressed ? null : selected();
      if (s) putPop(s.rect, { fresh: { at: s.at, len: s.end - s.at, quote: lays.get(ch)!.text.slice(s.at, s.end), say: s.say } });
      else if (!pressed && pop?.fresh) pop = null;
    }, 140);
  }
  let pressed = false; // the mouse is still selecting
  function highlight(color: string, withNote = false) {
    const f = pop?.fresh;
    if (!f || !onmark) return;
    if (f.quote.length > MAX_QUOTE) { toast('That is too much for one highlight. Select a shorter part.', { error: true }); return; }
    const id = crypto.getRandomValues(new Uint32Array(2)).reduce((s, n) => s + n.toString(16).padStart(8, '0'), '');
    onmark([{ id, path: ch, kind: 'highlight', at: f.at, len: f.len, quote: f.quote, color }], []);
    getSelection()?.removeAllRanges();
    pop = null;
    if (withNote) tick().then(() => edit(id, true));
  }
  function edit(id: string, write = false) {
    const m = marks.find((x) => x.id === id), el = [left, right].flatMap((p) => (p ? [...p.querySelectorAll<HTMLElement>(`[data-hl="${id}"]`)] : []))
      .find((x) => { const b = x.closest('.body')!.getBoundingClientRect(), r = x.getBoundingClientRect(); return r.left >= b.left - 2 && r.left < b.right; });
    if (!m || !el) return;
    const rs = el.getClientRects();
    putPop(rs[rs.length - 1] || el.getBoundingClientRect(), { id, note: m.note, edit: write || !!m.note });
    if (write) tick().then(() => noteEl?.focus());
  }
  async function copy(text: string) {
    try { await navigator.clipboard.writeText(text); toast('Copied', { ms: 1200 }); } catch { toast('Couldn’t copy', { error: true }); }
  }
  function toMark(m: Mark) {
    side = '';
    root.focus();
    open(m.path, (l) => l.on.get(m.id) ?? 0);
  }
  // marks changed (here, on another PC): the texts are painted again
  $effect(() => { void marks; untrack(() => {
    if (!ready) return;
    settle();
    for (const l of lays.values()) { paint(l); measure(l); }
    const l = lays.get(ch);
    if (l) { take(l, pageOf(l.spans, place)); show(); }
  }); });

  // a finger drags the page over
  let drag: { x: number; y: number; id: number; at: number; on: boolean } | null = null, dragged = false;
  function down(e: PointerEvent) {
    dragged = false;
    const t = e.target as HTMLElement;
    if (t.closest('.pop')) return;
    if (pop?.id) closePop();
    if (e.pointerType === 'mouse') { pressed = !!t.closest('.book'); return; }
    if (e.isPrimary && !t.closest('audio, .toc')) drag = { x: e.clientX, y: e.clientY, id: e.pointerId, at: e.timeStamp, on: false };
  }
  function move(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
    if (!drag.on) {
      if (Math.abs(dx) < 10 && Math.abs(dy) < 10) return;
      if (Math.abs(dy) > Math.abs(dx) || !getSelection()?.isCollapsed) { drag = null; return; } // scrolling, or the ends of a selection
      const to = onward(dx < 0 ? 1 : -1);
      settle();
      if (!to || !lays.has(to.c)) { drag = null; if (to) ensure(to.c); return; }
      drag.on = dragged = true; drag.x = e.clientX;
      stage.setPointerCapture(e.pointerId);
      if (!reduced()) begin(lastOf(to));
    } else if (turn) set(Math.max(0, Math.min(.98, (turn.fwd ? -1 : 1) * (e.clientX - drag.x) / (size.w * (size.two ? 1.7 : .95)))));
  }
  function up(e: PointerEvent) {
    if (pressed) { pressed = false; selChange(); }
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
    if (e.ctrlKey || side || (e.target as HTMLElement).closest('.pop')) return;
    const d = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY, quiet = e.timeStamp - wheelAt > 260;
    if (Math.abs(d) < 8) return;
    wheelAt = e.timeStamp; // one turn per push, however long it runs on
    if (quiet) next(d > 0 ? 1 : -1);
  }
  function click(e: MouseEvent) {
    if (dragged) { dragged = false; e.preventDefault(); return; }
    const t = e.target as HTMLElement, h = t.closest<HTMLElement>('mark.hl');
    if (h && !t.closest('a, input, button') && getSelection()?.isCollapsed) { edit(h.dataset.hl!); return; }
    onclick(e, ch);
  }

  function panel(s: 'toc' | 'marks') {
    closePop();
    side = side === s ? '' : s;
    if (side === 'toc') { openUnits = { [chapters[idx]?.units[0] || '']: true }; tick().then(() => root.querySelector('.toc [aria-current]')?.scrollIntoView({ block: 'center' })); }
    if (!side) root.focus();
  }
  function key(e: KeyboardEvent) {
    e.stopPropagation(); // the notes' own keys wait under the book
    const t = e.target as HTMLElement;
    if (e.isComposing || t.closest('audio')) return;
    const k = e.key, plain = !e.ctrlKey && !e.metaKey && !e.altKey;
    if (k === 'Escape') { e.preventDefault(); if (pop) { closePop(); getSelection()?.removeAllRanges(); root.focus(); } else if (side) { side = ''; root.focus(); } else onclose(); return; }
    if (t.closest('textarea')) { if (k === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); closePop(); root.focus(); } if (k !== 'Tab') return; }
    if (k === 'Tab') { // stays in the book
      const f = [...root.querySelectorAll<HTMLElement>('button, a[href], input, audio, textarea')].filter((x) => x.tabIndex >= 0 && !(x as HTMLButtonElement).disabled && x.offsetParent && !x.closest('[inert]'));
      const a = document.activeElement, end = e.shiftKey ? f[0] : f[f.length - 1];
      if (f.length && (a === end || (e.shiftKey && a === root))) { e.preventDefault(); (e.shiftKey ? f[f.length - 1] : f[0]).focus(); }
      return;
    }
    if (!plain) { if ((e.ctrlKey || e.metaKey) && k.toLowerCase() === 'e') { e.preventDefault(); onclose(); } return; }
    const c = e.shiftKey ? '' : k.toLowerCase();
    if (c === 'c' && (many || heads.length)) { e.preventDefault(); panel('toc'); return; }
    if (c === 'm' && onmark) { e.preventDefault(); panel('marks'); return; }
    if (side) return;
    if (c === 'b' && onmark) { e.preventDefault(); if (!e.repeat) bookmark(); return; }
    if (c === 'h' && pop?.fresh) { e.preventDefault(); highlight('yellow'); return; }
    const n = k === 'ArrowRight' || k === 'PageDown' || (k === ' ' && !e.shiftKey) ? 1 : k === 'ArrowLeft' || k === 'PageUp' || (k === ' ' && e.shiftKey) ? -1 : 0;
    if (k === ' ' && t.closest('button, input, a')) return;
    if (e.shiftKey && k.startsWith('Arrow')) return; // lengthens a selection
    if (n) { e.preventDefault(); next(n as 1 | -1, e.repeat); }
    else if (k === 'Home') { e.preventDefault(); go({ c: ch, p: 0 }); }
    else if (k === 'End') { e.preventDefault(); go({ c: ch, p: pages - 1 }); }
  }

  let later = 0;
  const soon = () => { clearTimeout(later); later = window.setTimeout(relay, 90); };
  async function start() {
    fail = '';
    const p = chapterOf(ch) ? ch : chapterOf(startAt) ? startAt : chapters[0]?.path;
    if (!p) return;
    size = bookSize(stage.clientWidth, stage.clientHeight);
    const l = await ensure(p);
    if (!l || lays.get(p) !== l) return;
    settle();
    if (ch !== p) place = loadPlace(p);
    take(l, pageOf(l.spans, place));
    show();
    ready = true;
  }
  onMount(() => {
    const from = document.activeElement as HTMLElement | null, home = root.closest('.notes') || document.body;
    home.append(root); // over the whole Notes window, whatever holds the note
    root.focus({ preventScroll: true });
    const ro = new ResizeObserver(soon);
    ro.observe(stage);
    document.fonts?.ready.then(soon);
    document.addEventListener('selectionchange', selChange);
    return () => {
      closePop();
      gone = true;
      document.removeEventListener('selectionchange', selChange);
      clearTimeout(later); clearTimeout(ahead); clearTimeout(selT); cancelAnimationFrame(raf); ro.disconnect(); root.remove(); if (from?.isConnected) from.focus({ preventScroll: true });
    };
  });
  // the chapters: at first, and when one was edited, added or removed meanwhile (the place stays)
  const sig = $derived(chapters.map((c) => `${c.path}|${c.ver}`).join('\n'));
  $effect(() => { void sig; untrack(() => { start().then(() => { if (ready) tidy(); }); }); });
</script>

{#snippet paper(cls: string)}
  <div class="in"><div class="body"></div><div class="num" aria-hidden="true"></div></div>
  <i class="shade {cls}" aria-hidden="true"></i>
{/snippet}

<div class="bk" role="dialog" aria-modal="true" aria-label={`${title}, as a book`} tabindex="-1" bind:this={root} onkeydown={key}>
  <header>
    <button type="button" class="ib sm press" class:on={side === 'toc'} onclick={() => panel('toc')} disabled={!many && !heads.length} aria-expanded={side === 'toc'} aria-controls="bk-toc" aria-label="Contents" title="Contents · C"><Icon name="list" size={17} /></button>
    <div class="tt"><strong>{title}</strong>{#if many}<small>{chTitle}</small>{:else if head && head.text !== title}<small>{head.text}</small>{/if}</div>
    <span class="pn" role="status">{pagesText(cur, pages, size.two)}{#if many}<span class="pc">{`\u00a0· ${Math.round(read * 100)}% of the book`}</span>{/if}</span>
    {#if onmark}
      <button type="button" class="ib sm press" class:marked={here.length} onclick={bookmark} disabled={!ready} aria-pressed={!!here.length} aria-label="Bookmark this page" title={`${here.length ? 'Remove the bookmark' : 'Bookmark this page'} · B`}><Icon name={here.length ? 'bookmark_on' : 'bookmark'} size={17} /></button>
      <button type="button" class="ib sm press" class:on={side === 'marks'} onclick={() => panel('marks')} aria-expanded={side === 'marks'} aria-controls="bk-marks" aria-label="Bookmarks and highlights" title="Bookmarks and highlights · M"><Icon name="highlighter" size={17} /></button>
    {/if}
    <button type="button" class="ib sm press" onclick={onclose} aria-label="Close the book" title="Close · Esc"><Icon name="close" size={17} /></button>
  </header>
  <div class="prog" aria-hidden="true"><i style:width={`${read * 100}%`}></i></div>

  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="stage" bind:this={stage} onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={up} onwheel={wheel}>
    <div class="shelf" bind:this={shelf} aria-hidden="true" inert onloadcapture={soon} onerrorcapture={(e) => { if (e.target instanceof HTMLImageElement) { markBroken(e.target); soon(); } }}></div>
    <div class="book" class:two={size.two} class:ready class:turning style:--w={`${size.w}px`} style:--h={`${size.h}px`} style:--px={`${size.px}px`} style:--py={`${size.py}px`} onclick={click}>
      <div class="pg l" class:off={!size.two} bind:this={left}>{@render paper('cast')}</div>
      <div class="pg r" bind:this={right}>{@render paper('cast')}</div>
      <div class="leaf" bind:this={leaf} inert aria-hidden="true">
        <div class="pg r face" bind:this={front}>{@render paper('side')}</div>
        <div class="pg l face flip" bind:this={back}>{@render paper('side')}</div>
      </div>
    </div>
    {#if fail && !ready}
      <div class="nempty fail" role="alert"><Icon name="alert" size={30} stroke={1.5} /><strong>Can’t open this chapter</strong><p>{fail}</p><div class="acts"><button type="button" class="btn sm press" onclick={start}>Try again</button></div></div>
    {/if}
    <button type="button" class="edge prev" onclick={() => next(-1)} disabled={first} aria-label="Previous page"><Icon name="chevron_left" size={20} /></button>
    <button type="button" class="edge next" onclick={() => next(1)} disabled={last} aria-label="Next page"><Icon name="chevron_right" size={20} /></button>

    {#if pop}
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="pop" class:up={!pop.below} style:left={`${pop.x}px`} style:top={`${pop.y}px`} onmousedown={(e) => { if (!(e.target as HTMLElement).closest('textarea')) e.preventDefault(); }}>
        <div class="pr" role="toolbar" aria-label="Highlight">
          {#each COLORS as c (c)}
            <button type="button" class="sw {c}" class:on={picked?.color === c} onclick={() => { if (picked) onmark?.([{ ...picked, color: c, note: pop!.note.trim() }], []); else highlight(c); }} aria-label={`Highlight ${c}`} title={c[0].toUpperCase() + c.slice(1)}></button>
          {/each}
          {#if !pop.edit}<button type="button" class="ib sm press" onclick={() => { if (pop!.id) { pop!.edit = true; tick().then(() => noteEl?.focus()); } else highlight('yellow', true); }} aria-label="Add a note" title="Add a note"><Icon name="pen" size={15} /></button>{/if}
          <button type="button" class="ib sm press" onclick={() => copy(pop!.fresh?.say || picked?.quote || '')} aria-label="Copy" title="Copy"><Icon name="copy" size={15} /></button>
          {#if picked}<button type="button" class="ib sm press" onclick={() => { const id = picked!.id; pop = null; onmark?.([], [id]); root.focus(); }} aria-label="Remove the highlight" title="Remove"><Icon name="trash" size={15} /></button>{/if}
        </div>
        {#if pop.id && pop.edit}<textarea bind:this={noteEl} bind:value={pop.note} rows="3" maxlength="5000" placeholder="Your note" aria-label="Your note on this highlight"></textarea>{/if}
      </div>
    {/if}

    {#if side === 'toc'}
      <nav class="toc" id="bk-toc" aria-label="Contents">
        <h3 class="label">Contents</h3>
        {#if many}
          {#each units as u, n (n)}
            {@const isOpen = !u.name || !!openUnits[u.name]}
            {#if u.name}<button type="button" class="press un" class:in={chapters[idx]?.units[0] === u.name} aria-expanded={isOpen} onclick={() => (openUnits[u.name] = !openUnits[u.name])}><i class:open={isOpen}><Icon name="chevron_right" size={13} /></i><span>{u.name}</span><small>{u.items.length}</small></button>{/if}
            {#if isOpen}
              {#each u.items as { c, sub }(c.path)}
                {#if sub}<p class="sub">{sub}</p>{/if}
                <button type="button" class="press ch" class:deep={!!u.name} aria-current={c.path === ch ? 'true' : undefined} onclick={() => { side = ''; root.focus(); open(c.path); }}><span>{c.title}</span></button>
                {#if c.path === ch}
                  {#each heads.filter((h) => h.level === 2) as h, i (i)}
                    <button type="button" class="press l3" class:deep={!!u.name} onclick={() => { side = ''; root.focus(); go({ c: ch, p: h.page }); }}><span>{h.text}</span><small>{h.page + 1}</small></button>
                  {/each}
                {/if}
              {/each}
            {/if}
          {/each}
        {:else}
          {#each heads as h, i (i)}
            <button type="button" class="press l{h.level}" aria-current={h === head ? 'true' : undefined} onclick={() => { side = ''; root.focus(); go({ c: ch, p: h.page }); }}><span>{h.text}</span><small>{h.page + 1}</small></button>
          {/each}
        {/if}
      </nav>
    {:else if side === 'marks'}
      <div class="toc marks" id="bk-marks" role="region" aria-label="Bookmarks and highlights">
        <h3 class="label">Bookmarks and highlights</h3>
        {#each list as m, i (m.id)}
          {#if many && list[i - 1]?.path !== m.path}<p class="sub">{chapterOf(m.path)?.title}</p>{/if}
          <div class="mk">
            <button type="button" class="press" onclick={() => toMark(m)}>
              <i class="{m.kind} {m.color || ''}">{#if m.kind === 'bookmark'}<Icon name="bookmark_on" size={14} />{/if}</i>
              <span>{(m.quote || '').replace(/\s+/g, ' ').trim() || 'A page'}{#if m.note}<em>{m.note}</em>{/if}{#if m.path === ch && !on.has(m.id)}<em>These words aren’t in the chapter anymore.</em>{/if}</span>
            </button>
            <button type="button" class="ib sm press" onclick={() => onmark?.([], [m.id])} aria-label={`Remove this ${m.kind}`} title="Remove"><Icon name="trash" size={14} /></button>
          </div>
        {:else}
          <p class="none">Nothing yet. Press <kbd>B</kbd> to bookmark a page. Select words to highlight them or add a note.</p>
        {/each}
      </div>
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
  @media (max-width: 560px) { .tt small, .pc { display: none; } }
  .pn { color: var(--muted); font-size: 12px; font-variant-numeric: tabular-nums; white-space: nowrap; }
  .prog { height: 2px; background: color-mix(in srgb, var(--text) 8%, transparent); }
  .prog i { display: block; height: 100%; background: var(--live); transition: width 300ms ease-out; }
  .stage { flex: 1; min-height: 0; position: relative; display: grid; place-items: center; overflow: hidden; perspective: 2200px; touch-action: pan-y pinch-zoom; --cl: 0; --cr: 0; }
  .shelf { position: absolute; left: 0; top: 0; visibility: hidden; pointer-events: none; }
  .shelf :global(.flow) { position: absolute; left: 0; top: 0; }
  .fail { position: absolute; }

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
  .toc .un { font-weight: 620; gap: 6px; }
  .toc .un i { display: grid; place-items: center; align-self: center; color: var(--faint); transition: transform 140ms ease-out; }
  .toc .un i.open { transform: rotate(90deg); }
  .toc .un.in > span { color: var(--live); }
  .toc .ch.deep { padding-left: 27px; }
  .toc .l3.deep { padding-left: 42px; }
  .toc .sub { padding: 8px 8px 3px; color: var(--faint); font-size: 12px; overflow-wrap: anywhere; }
  .toc.marks { left: auto; right: 12px; width: min(360px, calc(100% - 24px)); }
  .mk { display: flex; align-items: flex-start; gap: 2px; }
  .mk > button:first-child { flex: 1; min-width: 0; align-items: stretch; }
  .mk span { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 6; line-clamp: 6; overflow: hidden; line-height: 1.45; }
  .mk em { display: block; margin-top: 3px; color: var(--muted); font-style: normal; white-space: pre-line; }
  .mk i { width: 14px; flex: none; color: var(--live); }
  .mk i.highlight { width: 4px; margin: 2px 5px; border-radius: 3px; background: var(--hl); }
  .mk > .ib { flex: none; margin-top: 2px; padding: 0; justify-content: center; align-items: center; color: var(--faint); }
  .none { padding: 4px 8px 8px; color: var(--muted); font-size: 13px; line-height: 1.55; }
  .ib.marked { color: var(--live); }

  .bk :global(.yellow) { --hl: #f5c518; }
  .bk :global(.green) { --hl: #45b86b; }
  .bk :global(.blue) { --hl: #4a9df0; }
  .bk :global(.pink) { --hl: #ec6aa8; }
  .bk :global(mark.hl) { margin: 0; padding: 0; border-radius: 2px; color: inherit; font: inherit; background: color-mix(in srgb, var(--hl) 36%, transparent); -webkit-box-decoration-break: clone; box-decoration-break: clone; cursor: pointer; }
  .bk :global(mark.hl.noted) { box-shadow: inset 0 -2px 0 var(--hl); }
  .pop { position: absolute; z-index: 5; transform: translateX(-50%); display: grid; gap: 6px; padding: 5px; border-radius: 12px; background: var(--raised); border: 1px solid var(--line); box-shadow: 0 16px 36px -14px #000a; }
  .pop.up { transform: translate(-50%, -100%); }
  .pr { display: flex; align-items: center; gap: 2px; }
  .sw { position: relative; width: 28px; height: 28px; border-radius: 8px; }
  .sw::before { content: ''; position: absolute; inset: 5px; border-radius: 50%; background: var(--hl); }
  .sw:hover { background: color-mix(in srgb, var(--text) 8%, transparent); }
  .sw.on::before { box-shadow: 0 0 0 2px var(--raised), 0 0 0 4px var(--hl); }
  .pop textarea { width: 230px; resize: none; padding: 7px 9px; border-radius: 8px; border: 1px solid var(--line); background: var(--surface); color: var(--text); font: 13px/1.45 var(--font); }
  /* a bookmarked page has a ribbon */
  .pg:global(.marked) .in::after { content: ''; position: absolute; top: -3px; right: calc(var(--px) * .5); width: 13px; height: 30px; background: var(--live); clip-path: polygon(0 0, 100% 0, 100% 100%, 50% 76%, 0 100%); }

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
