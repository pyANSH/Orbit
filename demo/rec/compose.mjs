// Builds demo/Orbit-demo.mp4 from storyboard.mjs: feature cards (parsed from docs/FEATURES.md) and recorded
// clips (dashboard scenes from record.mjs, phone/watch MP4s), framed on a 1920×1080 stage.
import { chromium } from 'playwright';
import { execFileSync } from 'child_process';
import fs from 'fs';
import path from 'path';
import { storyboard } from './storyboard.mjs';

const ROOT = path.resolve(import.meta.dirname, '../..');
const OUT = path.join(ROOT, 'demo/build');
const FONT = path.join(ROOT, 'agent/web/static/fonts/geist.woff2');
const W = 1920, H = 1080, FPS = 30;
fs.mkdirSync(OUT, { recursive: true });

// --- features.md → {title: [{text, tags}]}
const sections = {};
let cur = null;
for (const line of fs.readFileSync(path.join(ROOT, 'docs/FEATURES.md'), 'utf8').split('\n')) {
  if (line.startsWith('## ')) sections[cur = line.slice(3).trim()] = [];
  else if (cur && line.startsWith('- ')) {
    const m = line.slice(2).match(/^(.*?)\s*(?:\[([^\]]+)\])?$/);
    sections[cur].push({ text: m[1], tags: m[2] || '' });
  }
}

const esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
const md = s => esc(s).replace(/\*\*(.+?)\*\*/g, '<b>$1</b>').replace(/`(.+?)`/g, '<code>$1</code>');
const CSS = `
@font-face{font-family:Geist;src:url(data:font/woff2;base64,${fs.readFileSync(FONT).toString("base64")}) format("woff2");font-weight:100 900}
*{box-sizing:border-box;margin:0;padding:0}
html,body{width:${W}px;height:${H}px;overflow:hidden;font-family:Geist,system-ui,sans-serif;color:#fafafa;-webkit-font-smoothing:antialiased}
body.bg{background:radial-gradient(1200px 800px at 15% 0%,#1b1b22 0%,#09090b 60%) #09090b}
body.fg{background:transparent}
.k{font-size:20px;letter-spacing:.18em;text-transform:uppercase;color:#a1a1aa;font-weight:500}
h1{font-size:72px;font-weight:650;letter-spacing:-.025em;line-height:1.05}
h2{font-size:58px;font-weight:620;letter-spacing:-.02em;line-height:1.08}
p.sub{font-size:28px;color:#a1a1aa;line-height:1.4}
ul.b{list-style:none;display:flex;flex-direction:column;gap:18px}
ul.b li{font-size:27px;line-height:1.35;color:#d4d4d8;padding-left:30px;position:relative}
ul.b li:before{content:"";position:absolute;left:4px;top:15px;width:8px;height:8px;border-radius:50%;background:#22c55e}
code{font-family:ui-monospace,Consolas,monospace;font-size:.88em;background:#18181b;border:1px solid #27272a;border-radius:6px;padding:1px 7px}
.tag{display:inline-block;font-size:15px;color:#a1a1aa;border:1px solid #27272a;border-radius:99px;padding:2px 10px;margin-left:10px;vertical-align:3px;white-space:nowrap}
.logo{width:64px;height:64px;border-radius:18px;background:#fafafa;display:grid;place-items:center}
`;
const LOGO = `<div class="logo"><svg width="40" height="40" viewBox="0 0 24 24" fill="none" stroke="#09090b" stroke-width="1.8">
<circle cx="12" cy="12" r="3.2" fill="#09090b"/><ellipse cx="12" cy="12" rx="10" ry="4.6" transform="rotate(-30 12 12)"/></svg></div>`;

// Stage geometry for each media kind (video box on the right).
const BOX = {
  pc: { w: 560, h: 960, x: 1210, y: 76, r: 12, bar: 34 },
  phone: { w: 440, h: 978, x: 1270, y: 51, r: 44, bar: 0 },
  watch: { w: 520, h: 520, x: 1230, y: 280, r: 260, bar: 0 },
};

function sceneHTML(kind, s, layer) {
  const b = BOX[kind];
  const text = `<div style="position:absolute;left:150px;top:0;bottom:0;width:${b.x - 260}px;display:flex;flex-direction:column;justify-content:center;gap:30px">
    <div class="k">${esc(s.kicker || '')}</div><h2>${md(s.title)}</h2>
    ${s.bullets?.length ? `<ul class="b">${s.bullets.map(t => `<li>${md(t)}</li>`).join('')}</ul>` : ''}</div>`;
  if (layer === 'bg') {
    return `<body class="bg">${text}<div style="position:absolute;left:${b.x - 2}px;top:${b.y - b.bar - 2}px;width:${b.w + 4}px;height:${b.h + b.bar + 4}px;
      border-radius:${b.r + 2}px;box-shadow:0 40px 120px rgba(0,0,0,.65),0 0 0 1px #27272a;background:#09090b"></div></body>`;
  }
  // fg: window chrome + bezel; the video area itself stays transparent (outline trick keeps corners rounded).
  const bar = b.bar ? `<div style="position:absolute;left:${b.x}px;top:${b.y - b.bar}px;width:${b.w}px;height:${b.bar}px;background:#18181b;
      border-radius:${b.r}px ${b.r}px 0 0;border-bottom:1px solid #27272a;display:flex;align-items:center;padding:0 14px;gap:10px;font-size:15px;color:#a1a1aa">
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#fafafa" stroke-width="2"><circle cx="12" cy="12" r="3" fill="#fafafa"/><ellipse cx="12" cy="12" rx="10" ry="4.6" transform="rotate(-30 12 12)"/></svg>
      Orbithread<span style="margin-left:auto;letter-spacing:22px">–□✕</span></div>` : '';
  const radius = b.bar ? `0 0 ${b.r}px ${b.r}px` : `${b.r}px`;
  const ring = kind === 'phone' ? 'box-shadow:0 0 0 14px #1c1c20,0 0 0 15px #3f3f46' : kind === 'watch' ? 'box-shadow:0 0 0 22px #1c1c20,0 0 0 24px #3f3f46' : '';
  if (layer === 'mask') return `<body style="background:#000"><div style="width:${b.w}px;height:${b.h}px;border-radius:${radius};background:#fff"></div></body>`;
  return `<body class="fg">${bar}<div style="position:absolute;left:${b.x}px;top:${b.y}px;width:${b.w}px;height:${b.h}px;border-radius:${radius};${ring}"></div></body>`;
}

function cardHTML(c) {
  if (c.type === 'title') {
    return `<body class="bg"><div style="position:absolute;inset:0;display:flex;flex-direction:column;justify-content:center;padding-left:150px;gap:34px">
      <div style="display:flex;align-items:center;gap:22px">${LOGO}<div class="k">${esc(c.kicker)}</div></div>
      <h1 style="font-size:104px">${c.title}</h1><p class="sub" style="max-width:1300px">${c.sub}</p>
      ${c.chips ? `<div style="display:flex;gap:14px;flex-wrap:wrap;max-width:1500px">${c.chips.map(t => `<span class="tag" style="font-size:22px;margin:0;padding:8px 18px;color:#d4d4d8">${esc(t)}</span>`).join('')}</div>` : ''}
    </div></body>`;
  }
  // feature list card: all items of one FEATURES.md section, 1 or 2 columns.
  const items = sections[c.section];
  if (!items) throw new Error('no section ' + c.section);
  const two = items.length > 7;
  const size = items.length > 24 ? 20 : items.length > 18 ? 22 : items.length > 10 ? 25 : 28;
  return `<body class="bg"><div style="position:absolute;inset:70px 120px;display:flex;flex-direction:column;gap:30px">
    <div style="display:flex;align-items:baseline;gap:24px"><div class="k">${esc(c.kicker || 'Features')}</div><div class="k" style="color:#52525b">${items.length} items</div></div>
    <h2>${esc(c.title || c.section)}</h2>
    <ul class="b" style="display:grid;grid-template-columns:${two ? '1fr 1fr' : '1fr'};column-gap:70px;row-gap:${size > 22 ? 18 : 12}px;align-content:start">
      ${items.map(i => `<li style="font-size:${size}px;padding-left:26px">${md(i.text)}${i.tags ? `<span class="tag">${esc(i.tags)}</span>` : ''}</li>`).join('')}
    </ul></div></body>`;
}

const run = (args) => execFileSync('ffmpeg', ['-loglevel', 'error', '-y', ...args], { stdio: 'inherit' });
const enc = ['-c:v', 'libx264', '-preset', 'slow', '-crf', '18', '-pix_fmt', 'yuv420p', '-r', String(FPS)];

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: W, height: H } });
async function png(html, file, transparent = false) {
  await page.setContent(`<!doctype html><html><head><style>${CSS}</style></head>${html}</html>`);
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: file, omitBackground: transparent });
}

const scenes = Object.fromEntries(JSON.parse(fs.readFileSync(path.join(ROOT, 'demo/clips/pc/scenes.json'), 'utf8')).map(s => [s.name, s]));
const parts = [];
const only = process.argv[2]; // optional: build a single item by index
for (const [i, item] of storyboard.entries()) {
  const id = String(i).padStart(3, '0');
  const out = path.join(OUT, `${id}.mp4`);
  parts.push(out);
  if (only != null && String(i) !== only) continue;
  if (item.type === 'title' || item.type === 'features') {
    const img = path.join(OUT, `${id}.png`);
    await png(cardHTML(item), img);
    const d = item.seconds ?? (item.type === 'features' ? Math.min(4 + sections[item.section].length * 0.45, 13) : 5);
    run(['-loop', '1', '-t', String(d), '-i', img, '-vf', `fade=t=in:d=0.35,fade=t=out:st=${d - 0.35}:d=0.35`, ...enc, out]);
  } else {
    const kind = item.kind || 'pc';
    const b = BOX[kind];
    const bg = path.join(OUT, `${id}-bg.png`), fg = path.join(OUT, `${id}-fg.png`);
    await png(sceneHTML(kind, item, 'bg'), bg);
    await png(sceneHTML(kind, item, 'fg'), fg, true);
    const mask = path.join(OUT, `${id}-mask.png`);
    await page.setViewportSize({ width: b.w, height: b.h });
    await png(sceneHTML(kind, item, 'mask'), mask);
    await page.setViewportSize({ width: W, height: H });
    let input, dur;
    if (kind === 'pc') {
      const sc = scenes[item.scene];
      if (!sc) throw new Error('no recorded scene ' + item.scene);
      input = ['-f', 'concat', '-safe', '0', '-i', path.join(ROOT, 'demo/clips/pc', item.scene, 'list.txt')];
      dur = sc.seconds;
    } else {
      const f = path.join(ROOT, 'demo/clips', item.file);
      input = ['-i', f];
      dur = +execFileSync('ffprobe', ['-v', 'error', '-show_entries', 'format=duration', '-of', 'csv=p=0', f]).toString().trim();
    }
    if (item.trim) dur = Math.min(dur, item.trim);
    const fit = kind === 'watch' ? `scale=${b.w}:${b.h}:force_original_aspect_ratio=increase,crop=${b.w}:${b.h}`
      : `scale=${b.w}:${b.h}:flags=lanczos`;
    run(['-loop', '1', '-i', bg, ...input, '-loop', '1', '-i', fg, '-loop', '1', '-i', mask, '-filter_complex',
      `[1:v]fps=${FPS},${fit},setsar=1,format=rgba[v0];[3:v]format=gray[m];[v0][m]alphamerge[v];[0:v][v]overlay=${b.x}:${b.y}:shortest=1[a];[a][2:v]overlay=0:0,` +
      `trim=duration=${dur},fade=t=in:d=0.35,fade=t=out:st=${Math.max(dur - 0.35, 0)}:d=0.35[o]`,
      '-map', '[o]', ...enc, '-t', String(dur), out]);
  }
  console.log('built', id, item.type, item.title || item.section || item.scene || item.file);
}
await browser.close();
if (only == null) {
  fs.writeFileSync(path.join(OUT, 'parts.txt'), parts.map(p => `file '${p}'`).join('\n') + '\n');
  run(['-f', 'concat', '-safe', '0', '-i', path.join(OUT, 'parts.txt'), '-c', 'copy', '-movflags', '+faststart', path.join(ROOT, 'demo/Orbit-demo.mp4')]);
  console.log('→ demo/Orbit-demo.mp4');
}
