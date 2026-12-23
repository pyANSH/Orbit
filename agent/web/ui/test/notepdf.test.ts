// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { countLine, relPath, renderMarkdown } from '../src/lib/markdown';
import { paperHtml, paperProps, pdfMenuItem, pdfWay, underTitle, waitImages } from '../src/lib/notepdf';
import { propText } from '../src/lib/notes.svelte';

// A recorded meeting's note: pictures and links relative to its folder (docs/NOTES.md 1).
const NOTE_DIR = 'Meetings';
const files: Record<string, string> = {
  '2026-12-09 — Pricing review/shots/0007.jpg': 'Meetings/2026-12-09 — Pricing review/shots/0007.jpg',
  '2026-12-09 — Pricing review/transcript.md': 'Meetings/2026-12-09 — Pricing review/transcript.md',
};
const resolve = (t: string) => files[t] ?? null; // what the server resolved (Note.links)
const md = (s: string, o: { print?: boolean } = {}) => renderMarkdown(s, { resolve, dir: NOTE_DIR, ...o });

describe('relative paths', () => {
  it('joins to the note’s folder', () => {
    expect(relPath('Meetings', 'pic.png')).toBe('Meetings/pic.png'); // same folder
    expect(relPath('Meetings', 'Pricing/shots/1.jpg')).toBe('Meetings/Pricing/shots/1.jpg'); // a sub folder
    expect(relPath('Meetings', './pic.png')).toBe('Meetings/pic.png');
    expect(relPath('Meetings/2026', '../pic.png')).toBe('Meetings/pic.png');
    expect(relPath('', 'pic.png')).toBe('pic.png'); // a note at the vault root
    expect(relPath('Meetings', '/Shared/logo.png')).toBe('Shared/logo.png'); // from the vault root
  });
  it('never leaves the vault', () => {
    expect(relPath('Meetings', '../../etc/passwd')).toBeNull();
    expect(relPath('', '../x.png')).toBeNull();
    expect(relPath('Meetings', '..')).toBeNull();
    expect(relPath('Meetings', 'a/../../../x.png')).toBeNull();
  });
});

describe('pictures in a note', () => {
  it('shows a picture written relative to the note in place, with its caption', () => {
    const h = md('Before\n\n![Pricing slide](2026-12-09%20—%20Pricing%20review/shots/0007.jpg)\n\nAfter');
    expect(h).toContain('<span class="pic"><img src="/api/vault/file?path=Meetings%2F2026-12-09%20%E2%80%94%20Pricing%20review%2Fshots%2F0007.jpg" alt="Pricing slide" data-path="Meetings/2026-12-09 — Pricing review/shots/0007.jpg" loading="lazy"><span class="cap">Pricing slide</span></span>');
    expect(h.indexOf('Before')).toBeLessThan(h.indexOf('class="pic"'));
    expect(h.indexOf('class="pic"')).toBeLessThan(h.indexOf('After'));
  });
  it('reads %20, encoded brackets and <…>', () => {
    const r = (t: string) => ({ 'a (1)#x.png': 'Meetings/a (1)#x.png', 'my pic.png': 'Meetings/my pic.png' } as Record<string, string>)[t] ?? null;
    expect(renderMarkdown('![x](a%20%281%29%23x.png)', { resolve: r, dir: 'Meetings' })).toContain('data-path="Meetings/a (1)#x.png"');
    expect(renderMarkdown('![x](<my pic.png>)', { resolve: r, dir: 'Meetings' })).toContain('data-path="Meetings/my pic.png"');
    expect(renderMarkdown('[t](<my pic.png> "title")', { resolve: r, dir: 'Meetings' })).toContain('data-path="Meetings/my pic.png"');
  });
  it('a picture the server didn’t resolve is looked for next to the note, never outside the vault', () => {
    expect(md('![](new.png)')).toContain('data-path="Meetings/new.png"');
    expect(md('![](../../x.png)')).not.toContain('<img');
  });
  it('no caption without alt text; the file name stays the alt', () => {
    const h = md('![](2026-12-09%20—%20Pricing%20review/shots/0007.jpg)');
    expect(h).toContain('alt="0007.jpg"');
    expect(h).not.toContain('class="cap"');
  });
  it('wiki embeds: an alias is the caption, a size isn’t', () => {
    const r = (t: string) => (t === 'a.png' ? 'Files/a.png' : null);
    expect(renderMarkdown('![[a.png|The chart]]', { resolve: r })).toContain('<span class="cap">The chart</span>');
    expect(renderMarkdown('![[a.png|300]]', { resolve: r })).not.toContain('class="cap"');
  });
  it('web pictures are still not loaded', () => {
    expect(md('![x](https://example.com/a.png)')).not.toContain('<img');
  });
  it('captions are escaped', () => {
    expect(md('![<b>"x"</b>](a.png)')).not.toMatch(/<b>|"x"/);
  });
  it('links relative to the note open it', () => {
    const h = md('[Transcript](2026-12-09%20—%20Pricing%20review/transcript.md)');
    expect(h).toContain('data-path="Meetings/2026-12-09 — Pricing review/transcript.md"');
    expect(h).toContain('class="wl"');
  });
});

describe('the PDF’s markup', () => {
  it('loads pictures at once and keeps only web links as links', () => {
    const h = md('![s](2026-12-09%20—%20Pricing%20review/shots/0007.jpg) [[Other]] [t](2026-12-09%20—%20Pricing%20review/transcript.md) [web](https://example.com) #tag', { print: true });
    expect(h).not.toContain('loading="lazy"');
    expect(h).toContain('<img src=');
    expect(h).not.toContain('href="#"');
    expect(h).toContain('<span class="wl">Other</span>');
    expect(h).toContain('<span class="tag">#tag</span>');
    expect(h).toContain('<a href="https://example.com"');
  });
});

// A meeting note's shape (voice_notes.go notesFile): properties that repeat the date and the summary, a title, the
// summary right under it, a Recording section with a long line of screenshot links.
const SUMMARY = 'Stock app work. Priya showed that the duplicate check on import misses existing items. I will message Priya by 3:00.';
const MEETING = `---\ndate: 2026-12-09T10:30\nmeeting: 2026-12-09T10:30\n---\n\n# Duplicate check on import\n\n${SUMMARY}\n\n## Discussion\n\n- Point\n\n`
  + '## Recording\n\n- [Transcript](transcript.md)\n- [My microphone](me.wav)\n- Screenshots (3, in shots/): [00:02](shots/0001.jpg) [00:12](shots/0002.jpg) [00:42](shots/0003.jpg)\n';
const PROPS: [string, unknown][] = [['date', '2026-12-09T10:30'], ['meeting', '2026-12-09T10:30'], ['summary', SUMMARY], ['with', ['Priya Nair', 'Sam']]];

describe('a meeting’s screenshots on paper', () => {
  it('prints the line of links as its count', () => {
    expect(countLine('Screenshots (69, in shots/): [00:02](shots/0001.jpg) [00:12](shots/0002.jpg)')).toBe('69 screenshots, in shots/');
    expect(countLine('Screenshots (1, in shots/): [00:02](shots/0001.jpg)')).toBe('1 screenshot, in shots/');
    expect(countLine('Screenshots (2, in shots/): [00:02](2026-12-09%20%E2%80%94%20Review/shots/0001.jpg) [00:12](x/shots/0002.jpg)')).toBe('2 screenshots, in shots/');
  });
  it('leaves every other item as it is', () => {
    expect(countLine('[Transcript](transcript.md)')).toBeNull();
    expect(countLine('Screenshots (69, in shots/): see the folder')).toBeNull(); // no links to fold
    expect(countLine('Screenshots (2, in shots/): [00:02](a.jpg) and more [00:12](b.jpg)')).toBeNull(); // text between links
    expect(countLine('No screenshots: the screen was locked')).toBeNull();
  });
  it('only on paper: the reading view keeps the links', () => {
    const paper = renderMarkdown(MEETING, { resolve: () => null, dir: 'Meetings', print: true });
    expect(paper).toContain('<li>3 screenshots, in shots/</li>');
    expect(paper).not.toContain('00:12');
    expect(paper).toContain('<li><span class="wl">Transcript</span></li>'); // plain text (print.css: not in the link colour)
    const read = renderMarkdown(MEETING, { resolve: () => null, dir: 'Meetings' });
    expect(read).toContain('>00:12</a>');
    expect(read).not.toContain('3 screenshots');
  });
});

describe('properties on paper', () => {
  it('says each thing once: no summary the note repeats under its title, one of two equal dates', () => {
    expect(paperProps(PROPS, ['meeting', 'meeting-notes'], MEETING)).toEqual([
      ['date', 'Dec 9, 2026, 10:30'], ['with', 'Priya Nair, Sam'], ['tags', '#meeting #meeting-notes'],
    ]);
  });
  it('keeps a summary the text doesn’t repeat, and short values that happen to be in it', () => {
    const src = '# Title\n\nSomething else entirely, written by hand.\n';
    expect(paperProps([['summary', SUMMARY], ['status', 'else']], [], src)).toEqual([['summary', SUMMARY], ['status', 'else']]);
  });
  it('finds the paragraph under the title, or the first one without a title', () => {
    expect(underTitle(MEETING)).toBe(SUMMARY);
    expect(underTitle('First **line**\nand `more`\n\nNext')).toBe('First line and more');
    expect(underTitle('# Title\n\n- a list\n')).toBe('');
    expect(paperProps([['summary', 'First line and more']], [], 'First **line**\nand `more`\n')).toEqual([]);
  });
  it('prints yes and no, leaves empty ones out', () => {
    expect(paperProps([['done', true], ['paid', false], ['note', ''], ['list', []]], [], '')).toEqual([['done', 'yes'], ['paid', 'no']]);
  });
  it('dates read as the reading view shows them, with the year on paper', () => {
    const y = new Date().getFullYear();
    expect(propText(`${y}-03-04`)).toBe('Mar 4');
    expect(propText(`${y}-03-04T09:05`, true)).toBe(`Mar 4, ${y}, 09:05`);
    expect(propText('2026-12-09 notes')).toBe('2026-12-09 notes'); // not only a date
    expect(propText(42)).toBe('42');
  });
});

describe('the page that is printed', () => {
  it('puts the properties under the title, as quiet lines', () => {
    const body = renderMarkdown(MEETING, { print: true });
    const h = paperHtml(PROPS, ['meeting'], MEETING, body);
    expect(h.startsWith('<div class="md"><h1>Duplicate check on import</h1><dl class="meta"><dt>date</dt><dd>Dec 9, 2026, 10:30</dd>')).toBe(true);
    expect(h).not.toContain('class="props"');
    expect(h.indexOf('</dl>')).toBeLessThan(h.indexOf(`<p>${SUMMARY}</p>`));
  });
  it('at the top when the note has no title; nothing when it has no properties', () => {
    expect(paperHtml([['who', 'A']], [], 'Hello', '<p>Hello</p>')).toBe('<div class="md"><dl class="meta"><dt>who</dt><dd>A</dd></dl><p>Hello</p></div>');
    expect(paperHtml([], [], '# T', '<h1>T</h1>')).toBe('<div class="md"><h1>T</h1></div>');
  });
  it('escapes names and values', () => {
    expect(paperHtml([['<b>', '<img src=x onerror=alert(1)>']], [], '', '')).not.toMatch(/<b>|<img/);
  });
  it('paints the page margins white itself (Orbithread’s window paints them in its dark background otherwise)', () => {
    const css = readFileSync(new URL('../src/lib/print.css', import.meta.url), 'utf8');
    expect(css).toMatch(/@page\s*{[^}]*background:\s*#fff/);
  });
});

describe('Download as PDF', () => {
  it('the Orbithread window on Windows saves it; browsers print; the Mac window has none', () => {
    expect(pdfWay(['Not A(Brand', 'Microsoft Edge', 'Microsoft Edge WebView2', 'Chromium'], 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0')).toBe('window');
    expect(pdfWay(['Microsoft Edge', 'Chromium'], 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0')).toBe('print');
    expect(pdfWay([], 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15')).toBe('print'); // Safari
    expect(pdfWay([], 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)')).toBeNull(); // Orbit's Mac window
    expect(pdfWay(['Google Chrome'], 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36')).toBe('print');
    expect(pdfWay([], 'Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0')).toBe('print');
  });
  it('is in the More menu only where it works', () => {
    expect(pdfMenuItem('window')).toEqual([{ id: 'pdf', label: 'Download as PDF', icon: 'download' }]);
    expect(pdfMenuItem('print')).toHaveLength(1);
    expect(pdfMenuItem(null)).toEqual([]);
  });
  it('waits for every picture, loaded or failed', async () => {
    const img = (complete: boolean) => {
      const on: Record<string, () => void> = {};
      return { complete, on, addEventListener: (t: 'load' | 'error', f: () => void) => { on[t] = f; } };
    };
    const a = img(false), b = img(false), c = img(true);
    let done = false;
    const p = waitImages([a, b, c]).then(() => { done = true; });
    await Promise.resolve();
    a.on.load();
    await Promise.resolve();
    expect(done).toBe(false);
    b.on.error();
    await p;
    expect(done).toBe(true);
  });
  it('gives up waiting after a while', async () => {
    vi.useFakeTimers();
    const p = waitImages([{ complete: false, addEventListener: () => {} }], 1000);
    vi.advanceTimersByTime(1000);
    await p;
    vi.useRealTimers();
  });
});
