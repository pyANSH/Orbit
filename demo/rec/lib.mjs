// Recording helpers: a Chromium page sized like the Orbit window, a drawn cursor (headless has none),
// and per-scene CDP screencasts saved as JPEG frames + an ffmpeg concat list with real timings.
import { chromium } from 'playwright';
import fs from 'fs';
import path from 'path';

const CURSOR = `
(() => {
  const add = () => {
    if (document.getElementById('__cur')) return;
    const c = document.createElement('div');
    c.id = '__cur';
    c.innerHTML = '<svg width="22" height="22" viewBox="0 0 24 24"><path d="M4 2l15 9.5-6.6 1.4L9.2 19z" fill="#fafafa" stroke="#09090b" stroke-width="1.6" stroke-linejoin="round"/></svg>';
    Object.assign(c.style, { position: 'fixed', left: '-40px', top: '-40px', zIndex: 2147483647, pointerEvents: 'none',
      transform: 'translate(-3px,-2px)', filter: 'drop-shadow(0 1px 2px rgba(0,0,0,.6))' });
    document.documentElement.appendChild(c);
    addEventListener('mousemove', e => { c.style.left = e.clientX + 'px'; c.style.top = e.clientY + 'px'; }, true);
    addEventListener('mousedown', e => {
      const r = document.createElement('div');
      Object.assign(r.style, { position: 'fixed', left: e.clientX - 14 + 'px', top: e.clientY - 14 + 'px', width: '28px', height: '28px',
        borderRadius: '50%', border: '2px solid rgba(250,250,250,.85)', zIndex: 2147483646, pointerEvents: 'none',
        transition: 'transform .45s ease-out, opacity .45s ease-out' });
      document.documentElement.appendChild(r);
      requestAnimationFrame(() => { r.style.transform = 'scale(1.8)'; r.style.opacity = '0'; });
      setTimeout(() => r.remove(), 500);
    }, true);
  };
  if (document.readyState === 'loading') addEventListener('DOMContentLoaded', add); else add();
})();`;

export async function open({ url, out, width = 420, height = 720, scale = 2 }) {
  fs.mkdirSync(out, { recursive: true });
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: scale, colorScheme: 'dark' });
  await ctx.addInitScript(CURSOR);
  const page = await ctx.newPage();
  const cdp = await ctx.newCDPSession(page);
  let mouse = { x: width / 2, y: height / 2 };
  let rec = null;
  const sjson = path.join(out, 'scenes.json');
  const scenes = fs.existsSync(sjson) ? JSON.parse(fs.readFileSync(sjson, 'utf8')) : [];
  cdp.on('Page.screencastFrame', async f => {
    cdp.send('Page.screencastFrameAck', { sessionId: f.sessionId }).catch(() => {});
    if (!rec) return;
    const file = path.join(rec.dir, String(rec.frames.length).padStart(5, '0') + '.jpg');
    fs.writeFileSync(file, Buffer.from(f.data, 'base64'));
    rec.frames.push({ file, t: f.metadata.timestamp });
  });

  const api = {
    page, browser,
    wait: ms => page.waitForTimeout(ms),
    async move(x, y, steps = 18) {
      const sx = mouse.x, sy = mouse.y;
      for (let i = 1; i <= steps; i++) {
        const k = i / steps, e = k < .5 ? 2 * k * k : 1 - (-2 * k + 2) ** 2 / 2;
        await page.mouse.move(sx + (x - sx) * e, sy + (y - sy) * e);
        await page.waitForTimeout(12);
      }
      mouse = { x, y };
    },
    async to(target) {
      const loc = typeof target === 'string' ? page.locator(target).filter({ visible: true }).first() : target;
      await loc.scrollIntoViewIfNeeded({ timeout: 5000 });
      const b = await loc.boundingBox();
      if (!b) throw new Error('no box for ' + target);
      await api.move(b.x + b.width / 2, b.y + b.height / 2);
      return loc;
    },
    async click(target, pause = 650) {
      await api.to(target);
      await page.waitForTimeout(140);
      await page.mouse.down(); await page.waitForTimeout(70); await page.mouse.up();
      await page.waitForTimeout(pause);
    },
    async hold(target, ms = 900, pause = 600) {
      await api.to(target);
      await page.mouse.down(); await page.waitForTimeout(ms); await page.mouse.up();
      await page.waitForTimeout(pause);
    },
    async type(text, delay = 85) { await page.keyboard.type(text, { delay }); },
    async key(k, pause = 400) { await page.keyboard.press(k); await page.waitForTimeout(pause); },
    async scroll(dy, steps = 30, sel = null) {
      for (let i = 0; i < steps; i++) {
        await page.evaluate(([d, s]) => (s ? document.querySelector(s) : document.scrollingElement).scrollBy(0, d), [dy / steps, sel]);
        await page.waitForTimeout(16);
      }
    },
    // scene records everything fn does; caption is stored for the compositor.
    async scene(name, caption, fn) {
      const dir = path.join(out, name);
      fs.rmSync(dir, { recursive: true, force: true });
      fs.mkdirSync(dir, { recursive: true });
      rec = { dir, frames: [] };
      await cdp.send('Page.startScreencast', { format: 'jpeg', quality: 92, everyNthFrame: 1,
        maxWidth: width * scale, maxHeight: height * scale });
      await page.waitForTimeout(300);
      await page.mouse.move(mouse.x, mouse.y); // force a first frame
      try { await fn(api); } finally {
        await page.waitForTimeout(500);
        await cdp.send('Page.stopScreencast');
      }
      const fr = rec.frames; rec = null;
      if (!fr.length) throw new Error('no frames in ' + name);
      const end = fr.at(-1).t + 0.6;
      const lines = fr.map((f, i) => `file '${f.file}'\nduration ${Math.max(((fr[i + 1]?.t ?? end) - f.t), 0.001).toFixed(4)}`);
      lines.push(`file '${fr.at(-1).file}'`);
      fs.writeFileSync(path.join(dir, 'list.txt'), lines.join('\n') + '\n');
      const entry = { name, ...caption, seconds: +(end - fr[0].t).toFixed(2) };
      const at = scenes.findIndex(s => s.name === name);
      if (at >= 0) scenes[at] = entry; else scenes.push(entry);
      fs.writeFileSync(path.join(out, 'scenes.json'), JSON.stringify(scenes, null, 2));
      console.log(`scene ${name}: ${fr.length} frames, ${(end - fr[0].t).toFixed(1)} s`);
    },
  };
  return api;
}
