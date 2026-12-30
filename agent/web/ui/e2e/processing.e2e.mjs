// SPDX-License-Identifier: GPL-3.0-or-later
// End to end: the real agent binary (--demo: in-memory config, a paired laptop, a fake screen) with the built
// dashboard, driven in a real browser. Settings → Processing device, its API refusals, and the screen viewer's
// scrollbar. Run after `npm run build`: node e2e/processing.e2e.mjs (ORBIT_BIN = a built agent, else GO/go builds one).
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { chromium } from 'playwright';

const agent = new URL('../../..', import.meta.url).pathname;
const dir = mkdtempSync(join(tmpdir(), 'orbit-e2e-'));
let bin = process.env.ORBIT_BIN; // a built agent; else it's built here
if (!bin) execFileSync(process.env.GO || 'go', ['build', '-o', (bin = join(dir, 'orbit')), './cmd/orbit'], { cwd: agent, stdio: 'inherit' });
const port = await new Promise((ok) => { const s = createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); }); });
const server = spawn(bin, ['--demo', '--headless', '--dry-run', '--port', String(port)],
  { env: { ...process.env, HOME: dir, XDG_DATA_HOME: join(dir, 'data'), XDG_CONFIG_HOME: join(dir, 'config'), XDG_RUNTIME_DIR: dir }, stdio: ['ignore', 'ignore', 'pipe'] });
let browser;
const stop = async () => { await browser?.close(); server.kill(); rmSync(dir, { recursive: true, force: true }); };
const limit = setTimeout(async () => { console.error('timed out'); await stop(); process.exit(1); }, 90_000);

try {
  const url = await new Promise((ok, no) => {
    let out = '';
    server.stderr.on('data', (d) => { out += d; const m = out.match(/demo dashboard: (\S+)/); if (m) ok(m[1]); });
    server.on('exit', (c) => no(new Error(`agent left with ${c}: ${out}`)));
  });
  // headless Chromium hides scrollbars by default, which would make the scrollbar check pass whatever the CSS says
  browser = await chromium.launch({ ignoreDefaultArgs: ['--hide-scrollbars'] });
  const errors = [];
  const open = async () => {
    const page = await (await browser.newContext({ viewport: { width: 900, height: 600 } })).newPage();
    page.on('pageerror', (e) => errors.push(e.message));
    await page.goto(url);
    await page.getByRole('button', { name: 'Settings', exact: true }).waitFor();
    return page;
  };
  const call = (page, method, path, body) => page.evaluate(async ([method, path, body]) => {
    const r = await fetch(path, { method, headers: body ? { 'Content-Type': 'application/json' } : {}, body: body ? JSON.stringify(body) : undefined });
    return { status: r.status, json: await r.json().catch(() => null) };
  }, [method, path, body]);
  const processing = async (page) => {
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    await page.getByRole('searchbox', { name: 'Search settings' }).fill('processing device');
    await page.getByRole('group', { name: 'Matching settings' }).getByRole('button', { name: 'Processing device' }).last().click();
    const picker = page.getByRole('radiogroup', { name: 'Processing device' });
    await picker.waitFor();
    return picker;
  };

  // --- the one picker, found by search; per-job choices folded under Advanced
  const page = await open();
  let picker = await processing(page);
  assert.equal(await page.getByRole('radiogroup', { name: 'Processing device' }).count(), 1);
  const radios = picker.getByRole('radio');
  assert.deepEqual((await radios.allInnerTexts()).map((t) => t.split('\n')[0]), ['This computer', 'Auto (fastest reachable)', 'Laptop']);
  assert.equal(await picker.getByRole('radio', { name: /^This computer/ }).getAttribute('aria-checked'), 'true');
  assert.equal(await page.locator('#work-adv').count(), 0, 'Advanced starts closed');
  await page.getByRole('button', { name: /^Advanced/ }).click();
  const selects = page.locator('#work-adv select');
  await selects.first().waitFor();
  assert.equal(await selects.count(), 5);
  for (const s of await selects.all()) {
    assert.equal(await s.inputValue(), '');
    assert.equal(await s.locator('option:checked').innerText(), 'Same as Processing device');
  }

  // --- picking saves, is what the API says, and is there after a reload
  await picker.getByRole('radio', { name: /^Auto/ }).click();
  await picker.locator('[aria-checked="true"]', { hasText: 'Auto (fastest reachable)' }).waitFor();
  let v = (await call(page, 'GET', '/api/work/local')).json;
  assert.equal(v.device, 'auto');
  assert.deepEqual(v.kinds.map((k) => [k.id, k.where, k.effective]), ['dictation', 'meetings', 'prompts', 'jobs', 'phoneMeetings'].map((id) => [id, '', 'auto']));
  await page.getByRole('combobox', { name: /^Where to run: Dictation/ }).selectOption('here');
  await page.getByRole('button', { name: /Chosen on its own: Dictation/ }).waitFor();
  v = (await call(page, 'GET', '/api/work/local')).json;
  assert.deepEqual([v.kinds[0].where, v.kinds[0].effective, v.kinds[1].effective], ['here', '', 'auto']);
  const again = await open();
  picker = await processing(again);
  await picker.locator('[aria-checked="true"]', { hasText: 'Auto (fastest reachable)' }).waitFor();

  // --- refusals: 400 with the reason, and nothing changes
  for (const [body, why] of [
    [{ device: 'nobody' }, /not one of your paired computers/],
    [{ device: 'android-3f2a9c71d0e4b5a6' }, /not one of your paired computers/], // a phone
    [{ where: { jobs: 'nobody' } }, /not one of your paired computers/],
    [{ where: { cooking: 'auto' } }, /unknown kind/],
    [{ device: '5e6f7a8b9c0d1e2f' }, /Laptop: .+/], // paired, and not answering
  ]) {
    const r = await call(again, 'PUT', '/api/work/local', body);
    assert.equal(r.status, 400, JSON.stringify(body));
    assert.match(r.json.error, why, JSON.stringify(body));
  }
  v = (await call(again, 'GET', '/api/work/local')).json;
  assert.deepEqual([v.device, v.kinds.map((k) => k.where)], ['auto', ['here', '', '', '', '']]);
  for (const path of ['/api/work/local', '/api/presence']) assert.equal((await fetch(new URL(path, url))).status >= 401, true, `${path} without a session`);
  const idle = (await fetch(new URL('/api/x/v1/idle', url))).status;
  assert.ok(idle === 401 || idle === 403, `idle without a token: ${idle}`);

  // --- the screen viewer: 1:1 pans a picture larger than the window, with no scrollbar taking room at its edges
  const scr = await open();
  await scr.getByRole('button', { name: /^Laptop, online/ }).click();
  await scr.getByRole('complementary').getByRole('button', { name: 'Remote' }).click();
  const viewer = scr.getByRole('dialog', { name: 'Screen of Laptop' });
  await viewer.getByRole('button', { name: 'More options' }).click();
  await scr.getByRole('menuitem', { name: /Actual size/ }).click();
  const view = scr.locator('.scr .view.pan');
  await view.waitFor();
  await scr.waitForFunction(() => { const v = document.querySelector('.scr .view.pan'); return v.scrollHeight > v.clientHeight && v.scrollWidth > v.clientWidth; }, null, { timeout: 15_000 });
  const got = await view.evaluate((el) => {
    const probe = document.body.appendChild(document.createElement('div'));
    probe.style.cssText = 'width:100px;height:100px;overflow:scroll';
    const bar = probe.offsetWidth - probe.clientWidth;
    probe.remove();
    el.scrollTo(40, 30);
    return { bar, right: el.offsetWidth - el.clientWidth, bottom: el.offsetHeight - el.clientHeight, x: el.scrollLeft, y: el.scrollTop, width: getComputedStyle(el).scrollbarWidth };
  });
  assert.ok(got.bar > 0, 'this browser shows scrollbars, or the check means nothing');
  assert.deepEqual(got, { bar: got.bar, right: 0, bottom: 0, x: 40, y: 30, width: 'none' });

  assert.deepEqual(errors, []);
  console.log('processing e2e: all assertions passed');
} finally {
  clearTimeout(limit);
  await stop();
}
