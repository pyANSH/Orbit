// SPDX-License-Identifier: GPL-3.0-or-later
// Orbit Notes (docs/NOTES.md): a small Markdown → HTML renderer for the reading view. Everything from the note is
// escaped; the only markup is what this file writes. Links allow http(s) and mailto only; anything without a scheme
// is a link inside the vault. Obsidian extras: [[wiki links]], ![[embeds]], #tags, ==highlights==, - [ ] tasks.
import { fileKind, soundPlayer } from './fileview';

export interface MdOpts {
  resolve?: (target: string) => string | null; // a link target → its vault path (null: no such note yet)
  fileUrl?: (path: string) => string; // a vault path → the URL of its bytes
  dir?: string; // the note's folder: a picture the resolver doesn't know is looked for there ("" = the vault root)
  print?: boolean; // for Download as PDF: pictures load at once, links inside the vault are plain text, countLine
}

const IMG = /\.(png|jpe?g|gif|webp|avif|bmp|svg)$/i;
export const isImagePath = (p: string) => IMG.test(p) && !/\.svg$/i.test(p); // SVG is downloaded, never shown

export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);
}

// splitFrontMatter: the YAML block (without its --- lines) and the body. No block: fm = null.
export function splitFrontMatter(src: string): { fm: string | null; body: string } {
  const s = src.replace(/^﻿/, '');
  const m = /^---\r?\n([\s\S]*?)\r?\n(?:---|\.\.\.)[ \t]*(?:\r?\n|$)/.exec(s);
  if (!m) {
    if (/^---\r?\n(?:---|\.\.\.)[ \t]*(?:\r?\n|$)/.test(s)) return { fm: '', body: s.replace(/^---\r?\n(?:---|\.\.\.)[ \t]*(?:\r?\n|$)/, '') };
    return { fm: null, body: src };
  }
  return { fm: m[1], body: s.slice(m[0].length) };
}

// relPath joins a link target written relative to a note's folder (with ./ and ../) to that folder: a vault
// path, or null when it would leave the vault. The server resolves links the same way (vault/vault.go inVault).
export function relPath(dir: string, target: string): string | null {
  const out: string[] = [];
  const t = target.replace(/\\/g, '/');
  for (const part of (t.startsWith('/') ? t : `${dir}/${t}`).split('/')) { // "/x": from the vault root
    if (part === '..') { if (!out.length) return null; out.pop(); }
    else if (part && part !== '.') out.push(part);
  }
  return out.length ? out.join('/') : null;
}

// picture: a picture from the vault, shown in place. The caption (alt text) goes under it; a picture that can't
// be loaded shows its caption instead (NoteView marks it .broken). A click opens it large (data-path).
function picture(url: string, path: string, caption: string, o: MdOpts): string {
  const cap = caption.trim();
  return `<span class="pic"><img src="${esc(url)}" alt="${esc(cap || path.slice(path.lastIndexOf('/') + 1))}" data-path="${esc(path)}"${o.print ? '' : ' loading="lazy"'}>${cap ? `<span class="cap">${esc(cap)}</span>` : ''}</span>`;
}

// vaultLink: a link to a note or file in the vault; plain text in a PDF (it means nothing outside Orbit).
function vaultLink(target: string, path: string | null, inner: string, o: MdOpts): string {
  if (o.print) return `<span class="wl">${inner}</span>`;
  return `<a href="#" class="wl${path ? '' : ' missing'}" data-target="${esc(target)}"${path ? ` data-path="${esc(path)}"` : ''}>${inner}</a>`;
}

// fileNextToNote: a link to a file Notes opens in place (sound, video, PDF, text, a picture) that the resolver
// doesn't know is looked for next to the note, as pictures are; null for anything else (a missing note).
function fileNextToNote(t: string, o: MdOpts): string | null {
  const k = fileKind(t);
  return o.dir !== undefined && k !== 'note' && k !== 'other' ? relPath(o.dir, t) : null;
}

// sound: a small player right after a link to a sound file, so a meeting's recording plays in place.
function sound(path: string | null, label: string, fileUrl: (p: string) => string, o: MdOpts): string {
  return path && !o.print && fileKind(path) === 'sound' ? soundPlayer(fileUrl(path), label.trim() || path.slice(path.lastIndexOf('/') + 1), esc) : '';
}

export function safeHref(u: string): string | null {
  const t = u.trim();
  if (/^(https?:|mailto:)/i.test(t)) return t;
  return null;
}

const FENCE = /^\s{0,3}(`{3,}|~{3,})\s*([\w+#.-]*)/;
const LIST = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;
const TABLE_SEP = /^\s*\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)*\|?\s*$/;

// ---- inline ------------------------------------------------------------------------------------------------

function inline(text: string, o: MdOpts): string {
  const out: string[] = [];
  const parts = text.replace(/\u0000/g, '').split(/(`+[^`]*?`+)/);
  for (const part of parts) {
    if (/^`+[^`]*?`+$/.test(part) && part.length > 1) {
      const ticks = /^`+/.exec(part)![0].length;
      out.push(`<code>${esc(part.slice(ticks, part.length - ticks).trim() || part.slice(ticks, part.length - ticks))}</code>`);
    } else out.push(spans(part, o));
  }
  return out.join('');
}

function spans(text: string, o: MdOpts): string {
  const held: string[] = [];
  const hold = (html: string) => `\u0000${held.push(html) - 1}\u0000`;
  const fileUrl = o.fileUrl || ((p: string) => `/api/vault/file?path=${encodeURIComponent(p)}`);
  let s = text;
  // backslash escapes
  s = s.replace(/\\([\\`*_{}[\]()#+\-.!|~=<>])/g, (_, c) => hold(esc(c)));
  // ![[embed]] and [[wiki|label]]
  s = s.replace(/(!?)\[\[([^\[\]|#\n]*)(#[^\[\]|\n]*)?(?:\|([^\[\]\n]*))?\]\]/g, (_, bang, target: string, head: string | undefined, alias: string | undefined) => {
    const t = target.trim();
    const path = t ? o.resolve?.(t) ?? null : null;
    if (bang && isImagePath(path || t)) return hold(picture(fileUrl(path || t), path || t, /^\d+(x\d+)?$/.test((alias ?? '').trim()) ? '' : alias ?? '', o)); // ![[a.png|300]]: a width, not a caption
    const label = (alias ?? '').trim() || (t ? t.replace(/\.md$/i, '') + (head || '') : (head || '').slice(1));
    if (!t) return hold(`<span class="wl">${esc(label)}</span>`);
    return hold(vaultLink(t, path, esc(label), o) + sound(path, label, fileUrl, o));
  });
  // ![alt](src), [text](href) and the same with the target in angle brackets: (<a path with spaces>)
  s = s.replace(/(!?)\[([^\]\n]*)\]\(\s*(?:<([^<>\n]+)>|([^)\s<>]+))(?:\s+"[^"]*")?\s*\)/g, (_, bang, label: string, angled: string | undefined, plain: string | undefined) => {
    const href = (angled ?? plain ?? '').trim();
    const ext = safeHref(href);
    if (bang) {
      if (ext) return hold(`<a href="${esc(ext)}" target="_blank" rel="noopener noreferrer">${esc(label || ext)}</a>`); // remote images aren't loaded
      if (/^[a-z][\w+.-]*:/i.test(href)) return hold(esc(label));
      const t = safeDecode(href.split('#')[0]);
      const p = o.resolve?.(t) ?? (o.dir !== undefined ? relPath(o.dir, t) : t);
      return p && isImagePath(p) ? hold(picture(fileUrl(p), p, label, o)) : hold(esc(label));
    }
    const inner = spans(label, o);
    if (ext) return hold(`<a href="${esc(ext)}" target="_blank" rel="noopener noreferrer">${inner}</a>`);
    if (/^[a-z][\w+.-]*:/i.test(href) || href.startsWith('#')) return hold(inner); // javascript:, data:… and anchors: text only
    const t = safeDecode(href.split('#')[0]);
    const p = o.resolve?.(t) ?? fileNextToNote(t, o);
    return hold(vaultLink(t, p, inner, o) + sound(p, label, fileUrl, o));
  });
  // <https://autolinks> (anything else in angle brackets stays text)
  s = s.replace(/<(https?:\/\/[^\s<>\u0000]+|mailto:[^\s<>\u0000]+)>/gi, (_, u: string) => hold(`<a href="${esc(u)}" target="_blank" rel="noopener noreferrer">${esc(u.replace(/^mailto:/i, ''))}</a>`));
  // bare URLs
  s = s.replace(/\bhttps?:\/\/[^\s<>()\u0000]*[^\s<>().,;:!?'"\u0000]/g, (u) => hold(`<a href="${esc(u)}" target="_blank" rel="noopener noreferrer">${esc(u)}</a>`));
  s = esc(s);
  s = s.replace(/\*\*(?=\S)([\s\S]*?\S)\*\*/g, '<strong>$1</strong>')
    .replace(/(^|[^\w])__(?=\S)([\s\S]*?\S)__(?!\w)/g, '$1<strong>$2</strong>')
    .replace(/(^|[^\w*])\*(?=\S)([\s\S]*?\S)\*(?!\*)/g, '$1<em>$2</em>')
    .replace(/(^|[^\w])_(?=\S)([\s\S]*?\S)_(?!\w)/g, '$1<em>$2</em>')
    .replace(/~~(?=\S)([\s\S]*?\S)~~/g, '<del>$1</del>')
    .replace(/==(?=\S)([\s\S]*?\S)==/g, '<mark>$1</mark>')
    .replace(/(^|[\s(,;])#([\p{L}\p{N}_][\p{L}\p{N}_/-]*)/gu, (m, pre: string, tag: string) =>
      /^\d+$/.test(tag) ? m : o.print ? `${pre}<span class="tag">#${tag}</span>` : `${pre}<a href="#" class="tag" data-tag="${tag}">#${tag}</a>`);
  return s.replace(/\u0000(\d+)\u0000/g, (_, i) => held[Number(i)]);
}

function safeDecode(s: string): string {
  try { return decodeURIComponent(s); } catch { return s; }
}

// ---- blocks ------------------------------------------------------------------------------------------------

interface Ctx { o: MdOpts; task: number }

export function renderMarkdown(src: string, o: MdOpts = {}): string {
  const { body } = splitFrontMatter(src);
  return blocks(body.replace(/\r\n?/g, '\n').split('\n'), { o, task: 0 }, true);
}

// A ```base block (an Obsidian base written in the note, docs/NOTES.md 9) at the top level of a note is a
// placeholder: NoteView cuts the HTML there (splitEmbeds) and shows the base's live view in its place. Inside a
// quote or a list, and on paper, it stays a code block.
const EMBED = /<div class="base-embed" data-base="([^"]*)"><\/div>/g;
const unesc = (s: string) => s.replace(/&(amp|lt|gt|quot|#39);/g, (_, e: string) => ({ amp: '&', lt: '<', gt: '>', quot: '"', '#39': "'" })[e]!);
export type Part = { html: string; base?: undefined } | { base: string; html?: undefined };
// splitEmbeds: rendered HTML → its pieces: HTML, and the source of each ```base block between them.
export function splitEmbeds(html: string): Part[] {
  const out: Part[] = [];
  let last = 0;
  for (const m of html.matchAll(EMBED)) {
    if (m.index > last) out.push({ html: html.slice(last, m.index) });
    out.push({ base: unesc(m[1]) });
    last = m.index + m[0].length;
  }
  if (last < html.length || !out.length) out.push({ html: html.slice(last) });
  return out;
}

function blocks(lines: string[], c: Ctx, top = false): string {
  const out: string[] = [];
  let i = 0;
  const para: string[] = [];
  const flush = () => {
    if (para.length) out.push(`<p>${para.map((l) => inline(l.trim(), c.o)).join('<br>')}</p>`);
    para.length = 0;
  };
  while (i < lines.length) {
    const line = lines[i];
    const f = FENCE.exec(line);
    if (f) {
      flush();
      const mark = f[1], lang = f[2];
      const code: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trimStart().startsWith(mark)) code.push(lines[i++]);
      i++;
      if (top && !c.o.print && lang.toLowerCase() === 'base') { out.push(`<div class="base-embed" data-base="${esc(code.join('\n'))}"></div>`); continue; }
      out.push(`<pre${lang ? ` data-lang="${esc(lang)}"` : ''}><code${lang ? ` class="lang-${esc(lang)}"` : ''}>${esc(code.join('\n'))}</code></pre>`);
      continue;
    }
    if (!line.trim()) { flush(); i++; continue; }
    const h = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line);
    if (h) { flush(); out.push(`<h${h[1].length}>${inline(h[2], c.o)}</h${h[1].length}>`); i++; continue; }
    if (/^\s{0,3}([-*_])(\s*\1){2,}\s*$/.test(line)) { flush(); out.push('<hr>'); i++; continue; }
    if (/^\s{0,3}>/.test(line)) {
      flush();
      const q: string[] = [];
      while (i < lines.length && /^\s{0,3}>/.test(lines[i])) q.push(lines[i++].replace(/^\s{0,3}>\s?/, ''));
      const callout = /^\[!(\w+)\][-+]?\s*(.*)$/.exec(q[0] || '');
      if (callout) {
        const kind = callout[1].toLowerCase().replace(/[^a-z]/g, '');
        const title = callout[2] || callout[1].charAt(0).toUpperCase() + callout[1].slice(1).toLowerCase();
        out.push(`<blockquote class="callout c-${kind}"><p class="ct">${inline(title, c.o)}</p>${blocks(q.slice(1), c)}</blockquote>`);
      } else out.push(`<blockquote>${blocks(q, c)}</blockquote>`);
      continue;
    }
    if (line.includes('|') && i + 1 < lines.length && TABLE_SEP.test(lines[i + 1]) && lines[i + 1].includes('-')) {
      flush();
      const head = cells(line);
      const align = cells(lines[i + 1]).map((x) => (/^:-+:$/.test(x) ? 'center' : /-:$/.test(x) ? 'right' : ''));
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) rows.push(cells(lines[i++]));
      const td = (tag: string, x: string, j: number) => `<${tag}${align[j] ? ` class="a-${align[j]}"` : ''}>${inline(x, c.o)}</${tag}>`;
      out.push(`<div class="tbl"><table><thead><tr>${head.map((x, j) => td('th', x, j)).join('')}</tr></thead><tbody>${rows
        .map((r) => `<tr>${head.map((_, j) => td('td', r[j] ?? '', j)).join('')}</tr>`).join('')}</tbody></table></div>`);
      continue;
    }
    if (LIST.test(line)) {
      flush();
      const items: string[] = [];
      const head = LIST.exec(line)!, ord = /\d/.test(head[2]);
      const other = (l: string) => { const m = LIST.exec(l); return !!m && m[1].length <= head[1].length && /\d/.test(m[2]) !== ord; }; // ul ↔ ol: a new list
      while (i < lines.length && !(items.length && other(lines[i])) && (LIST.test(lines[i]) || (lines[i].trim() && /^\s+/.test(lines[i]) && items.length) || (!lines[i].trim() && i + 1 < lines.length && (LIST.test(lines[i + 1]) || /^\s+\S/.test(lines[i + 1])) && items.length))) items.push(lines[i++]);
      out.push(list(items, c));
      continue;
    }
    para.push(line);
    i++;
  }
  flush();
  return out.join('\n');
}

function cells(line: string): string[] {
  let t = line.trim();
  if (t.startsWith('|')) t = t.slice(1);
  if (t.endsWith('|') && !t.endsWith('\\|')) t = t.slice(0, -1);
  return t.split(/(?<!\\)\|/).map((x) => x.trim().replace(/\\\|/g, '|'));
}

function list(lines: string[], c: Ctx): string {
  const first = LIST.exec(lines[0])!;
  const base = first[1].length;
  const ordered = /\d/.test(first[2]);
  const start = ordered ? parseInt(first[2], 10) : 1;
  const items: { text: string; sub: string[] }[] = [];
  for (const l of lines) {
    const m = LIST.exec(l);
    if (m && m[1].length <= base + 1) items.push({ text: m[3], sub: [] });
    else if (items.length) items[items.length - 1].sub.push(l.slice(Math.min(base + 2, l.length - l.trimStart().length)));
  }
  const lis = items.map((it) => {
    const task = /^\[([ xX])\]\s+(.*)$/.exec(it.text);
    const sub = it.sub.some((s) => s.trim()) ? blocks(it.sub, c) : '';
    if (task) {
      const n = c.task++;
      const done = task[1] !== ' ';
      return `<li class="task${done ? ' done' : ''}"><input type="checkbox" data-task="${n}"${done ? ' checked' : ''} aria-label="Done">${'<span>'}${inline(task[2], c.o)}</span>${sub}</li>`;
    }
    return `<li>${inline(c.o.print ? countLine(it.text) ?? it.text : it.text, c.o)}${sub}</li>`;
  });
  return ordered ? `<ol${start !== 1 ? ` start="${start}"` : ''}>${lis.join('')}</ol>` : `<ul>${lis.join('')}</ul>`;
}

// countLine: a list item that is a label with a count and a folder followed only by links, as a meeting's
// "Screenshots (69, in shots/): [00:02](…) [00:12](…) …", on paper: "69 screenshots, in shots/". The links lead
// nowhere outside Orbit. null for any other item.
export function countLine(text: string): string | null {
  const m = /^([^\[\]()]+?) \((\d+), in ([^()\[\]]+)\):(?:\s*\[[^\[\]\n]*\]\([^()\n]*\))+\s*$/.exec(text.trim());
  if (!m) return null;
  const label = m[1].trim().toLowerCase();
  return `${m[2]} ${m[2] === '1' ? label.replace(/s$/, '') : label}, in ${m[3].trim()}`;
}

// toggleTask flips the n-th "- [ ]" task of the note (in reading order, code blocks skipped) and returns the new
// source; the source unchanged when there is no such task.
export function toggleTask(src: string, n: number): string {
  const lines = src.split('\n');
  const { fm } = splitFrontMatter(src);
  let i = 0;
  if (fm !== null) { i = 1; while (i < lines.length && !/^(---|\.\.\.)\s*\r?$/.test(lines[i])) i++; i++; }
  let k = 0, fence = '';
  for (; i < lines.length; i++) {
    const f = FENCE.exec(lines[i]);
    if (fence) { if (lines[i].trimStart().startsWith(fence)) fence = ''; continue; }
    if (f) { fence = f[1]; continue; }
    const m = /^(\s*(?:>\s?)*\s*(?:[-*+]|\d{1,9}[.)])\s+)\[([ xX])\](\s)/.exec(lines[i]);
    if (!m) continue;
    if (k++ === n) {
      lines[i] = m[1] + (m[2] === ' ' ? '[x]' : '[ ]') + lines[i].slice(m[1].length + 3);
      return lines.join('\n');
    }
  }
  return src;
}

// excerpt: the note's text as one plain line (for lists).
export function excerpt(src: string, n = 140): string {
  const t = splitFrontMatter(src).body
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/!?\[\[([^\]|]*)(?:\|([^\]]*))?\]\]/g, (_, a, b) => b || a)
    .replace(/[#>*_`~=|-]+/g, ' ')
    .replace(/\s+/g, ' ').trim();
  return t.length > n ? t.slice(0, n - 1).trimEnd() + '…' : t;
}

// ---- editor helpers --------------------------------------------------------------------------------------------

export interface TextEdit { from: number; to: number; insert: string; caret?: number } // caret: where it ends up (default: after the insert)

// continueList: Enter in a list item starts the next one ("- ", "3. " → "4. ", "- [x] " → "- [ ] "); in an empty
// item it ends the list instead. null = not in a list: a plain new line.
export function continueList(text: string, pos: number): TextEdit | null {
  const start = text.lastIndexOf('\n', pos - 1) + 1;
  let end = text.indexOf('\n', pos);
  if (end < 0) end = text.length;
  const m = /^(\s*(?:>\s?)*)([-*+]|\d{1,9}[.)])(\s+)(\[[ xX]\]\s+)?/.exec(text.slice(start, end));
  if (!m || pos < start + m[0].length) return null;
  if (!text.slice(start + m[0].length, end).trim()) return { from: start, to: end, insert: '' }; // an empty item: leave the list
  const num = /^(\d+)([.)])$/.exec(m[2]);
  const marker = num ? `${Number(num[1]) + 1}${num[2]}` : m[2];
  return { from: pos, to: pos, insert: `\n${m[1]}${marker}${m[3]}${m[4] ? '[ ] ' : ''}` };
}

// wrapSelection: **bold** / *italic* around the selection (or taken away when it is already there).
export function wrapSelection(text: string, from: number, to: number, mark: string): TextEdit {
  const n = mark.length, sel = text.slice(from, to);
  if (text.slice(from - n, from) === mark && text.slice(to, to + n) === mark) return { from: from - n, to: to + n, insert: sel };
  if (sel.length >= 2 * n && sel.startsWith(mark) && sel.endsWith(mark)) return { from, to, insert: sel.slice(n, -n) };
  return { from, to, insert: `${mark}${sel}${mark}`, caret: sel ? undefined : from + n };
}

// indentLines: Tab / Shift+Tab on the selected lines (two spaces).
export function indentLines(text: string, from: number, to: number, out: boolean): TextEdit {
  const start = text.lastIndexOf('\n', from - 1) + 1;
  let end = text.indexOf('\n', Math.max(from, to - (to > from && text[to - 1] === '\n' ? 1 : 0)));
  if (end < 0) end = text.length;
  const lines = text.slice(start, end).split('\n');
  return { from: start, to: end, insert: lines.map((l) => (out ? l.replace(/^( {1,2}|\t)/, '') : `  ${l}`)).join('\n') };
}

// wordCount: the words of a note's text (front matter aside).
export function wordCount(src: string): number {
  return (splitFrontMatter(src).body.match(/[\p{L}\p{N}][\p{L}\p{N}'’_-]*/gu) || []).length;
}
