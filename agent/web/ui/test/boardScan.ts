// SPDX-License-Identifier: GPL-3.0-or-later
// In a Vite mock dashboard, run (await import('/test/boardScan.ts')).scanBoard()
// after the board has settled. Repeat with the inner scrollers at the end. The
// scan reads geometry only. It doesn't move a scroller or trigger an action.
// For a device page, check the full scrollable body. Its viewport and the
// horizontal strip are user scroll positions, not fixed widget cutoffs.
export function scanBoard(device = false) {
  const errors = new Set<string>();
  let n = 0;
  for (const box of document.querySelectorAll<HTMLElement>(device ? '.board-page.device' : '[data-widget]')) {
    const content = box.querySelector<HTMLElement>(device ? '.dv' : '.content')!;
    const rect = content.getBoundingClientRect(), style = getComputedStyle(content);
    const hidden = (el: Element) => el.closest('.sr,[hidden],svg,[aria-hidden=true]') || getComputedStyle(el).visibility === 'hidden';
    const report = (type: string, el: Element, detail = '') =>
      errors.add([box.dataset.widget, type, el.classList[0] || el.localName, detail].join(' ').trim());

    const scroller = box.querySelector('.dv-scroll');
    if (scroller && scroller.scrollWidth > scroller.clientWidth+1) report('wide',scroller);
    const masked = style.maskImage !== 'none';
    const head = masked ? parseFloat(style.getPropertyValue('--head')) || 0 : 0;
    const foot = masked ? parseFloat(style.getPropertyValue('--foot')) || 0 : 0;
    const remaining = content.scrollHeight - content.clientHeight - content.scrollTop;
    if (masked && ((remaining <= 1 && (foot > 0 || content.scrollTop <= 1)) || (content.scrollTop <= 1 && head > 0))) {
      report('stale-fade',content);
    }
    if (content.scrollWidth > content.clientWidth + 1) report('wide',content,String(content.scrollWidth - content.clientWidth));

    function check(r: DOMRect, el: Element, control: boolean) {
      if (r.width < 1 || r.height < 2) return;
      let { left, right, top, bottom } = rect;
      if (device) {
        top = -Infinity;
        bottom = Infinity;
      }
      let ellipsis = false;
      for (let a: Element | null = el; a && a !== box; a = a.parentElement) {
        if (device && (a === content || a === scroller || a.matches('.strip'))) continue;
        const s = getComputedStyle(a), b = a.getBoundingClientRect();
        if (s.overflowX !== 'visible') {
          left = Math.max(left,b.left);
          right = Math.min(right,b.right);
          if (s.textOverflow === 'ellipsis' || (s.webkitLineClamp && s.webkitLineClamp !== 'none')) ellipsis = true;
        }
        if (s.overflowY !== 'visible') {
          top = Math.max(top,b.top);
          bottom = Math.min(bottom,b.bottom);
        }
      }
      // Whole rows outside a scroller or fully behind its mask are fine.
      // A partial row is still a failure, even if it overlaps the fade.
      if (r.bottom <= top + 1 || r.top >= bottom - 1 || r.left >= right - 1 || r.right <= left + 1) return;
      if (!device && (r.top >= rect.bottom - foot - .5 || r.bottom <= rect.top + head + .5)) return;
      n++;
      const label = el.textContent?.trim().slice(0,20);
      const kind = control ? 'control' : 'line';
      if (r.top < top - 1 || r.bottom > bottom + 1) report(kind + '-vertical',el,label);
      if ((control || !ellipsis) && (r.left < left - 1 || r.right > right + 1)) report(kind + '-horizontal',el,label);
      if (!control && ellipsis && right-left < parseFloat(getComputedStyle(el).fontSize)*1.8 && r.width > right-left+3)
        report('narrow-label',el,label);
    }
    for (const el of content.querySelectorAll('button,textarea,input,select,[role=slider],[role=switch],a')) {
      if (!hidden(el)) check(el.getBoundingClientRect(),el,true);
    }
    const walk = document.createTreeWalker(content,NodeFilter.SHOW_TEXT);
    for (let t; (t = walk.nextNode());) {
      const el = t.parentElement!;
      if (!t.textContent?.trim() || hidden(el)) continue;
      const range = new Range();
      range.selectNodeContents(t);
      // One text node can have several fragments on one line, including spaces.
      const widths = new Map<number,number>();
      for (const r of range.getClientRects()) {
        widths.set(r.top,(widths.get(r.top) || 0) + r.width);
        check(r,el,false);
      }
      if (widths.size >= 3 && [...widths.values()].every(w=>w <= parseFloat(getComputedStyle(el).fontSize)*1.1))
        report('letter-column',el,t.textContent.slice(0,14));
    }
  }
  return { n, errors:[...errors] };
}
