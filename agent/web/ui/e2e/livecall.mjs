// SPDX-License-Identifier: GPL-3.0-or-later
// End-to-end check of live calls in a real browser against `vite` with the mock agent (mock/livecall.ts): the card on
// the board and in the Inbox, the full page, both directions, the end, the setting. Run: node e2e/livecall.mjs
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const root = fileURLToPath(new URL('..', import.meta.url));
let browser, vite, code = 1, passed = 0;
const ok = (what) => { passed++; console.log(`ok   ${what}`); };

async function serve(env) {
  const port = await new Promise((done) => { const s = createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => done(port)); }); });
  vite = spawn(process.execPath, ['node_modules/vite/bin/vite.js', '--port', String(port), '--strictPort', '--host', '127.0.0.1'],
    { cwd: root, env: { ...process.env, ORBIT_MOCK_BAR: 'done', ORBIT_MOCK_QUIET: '1', ORBIT_MOCK_OPEN: '', ORBIT_MOCK_OS: '', ...env }, stdio: 'ignore' });
  const url = `http://127.0.0.1:${port}`;
  for (let i = 0; ; i++) {
    try { if ((await fetch(url)).ok) return url; } catch { /* not yet */ }
    if (i > 150 || vite.exitCode !== null) throw new Error('vite did not start');
    await new Promise((r) => setTimeout(r, 200));
  }
}
const post = (url, path, body = {}) => fetch(url + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
const get = async (url, path) => (await fetch(url + path)).json();

async function run(width, height) {
  const at = `${width} px: `, url = await serve({ ORBIT_MOCK_LIVE: 'ring' });
  const page = await (await browser.newContext({ viewport: { width, height } })).newPage();
  page.setDefaultTimeout(10000);
  const thrown = [], sent = [];
  page.on('pageerror', (e) => thrown.push(String(e)));
  page.on('request', (r) => { if (/\/live\/[^/]+\/lines$/.test(r.url())) sent.push(r.postDataJSON()); });
  const fits = async (loc) => {
    const b = await loc.boundingBox();
    assert.ok(b && b.x >= 0 && b.x + b.width <= width + 1, `${at}it is wider than the window: ${JSON.stringify(b)}`);
    assert.ok(await loc.evaluate((e) => e.scrollWidth <= e.clientWidth + 1), `${at}something sticks out of the card`);
  };
  const lines = (loc) => loc.locator('.line').evaluateAll((l) => l.map((e) => Number(e.dataset.seq)));
  const field = (loc) => loc.getByRole('textbox', { name: 'Say something to Claude Code' });

  await page.goto(url);
  const card = page.locator('.board').getByRole('region', { name: 'Live call with Claude Code' });
  await card.getByText('Ringing your phone').waitFor();
  await card.getByText('May I change the layout file?').waitFor();
  assert.equal(await page.locator('.askbar').count(), 0, 'the opening is also shown as an ordinary question');
  await fits(card);
  ok(`${at}a ringing call is on the board`);

  await field(card).fill('Yes, but keep phones as they are');
  await field(card).press('Enter');
  await card.getByText('Text chat').waitFor();
  await card.locator('.line.user').getByText('Yes, but keep phones as they are').waitFor();
  assert.equal(await field(card).inputValue(), '');
  ok(`${at}typing joins the call`);

  await card.getByText('Should I run the browser tests').waitFor();
  await card.getByText('not read yet').waitFor({ state: 'detached' });
  await card.getByRole('button', { name: 'Run them' }).click();
  await card.locator('.line.user').getByText('Run them').waitFor();
  assert.equal(await card.getByRole('button', { name: 'Skip them' }).count(), 0, 'the answered options are still there');
  ok(`${at}the agent's line arrives live and its button answers`);

  const tap = card.getByRole('button', { name: /Needs your tap/ });
  await field(card).pressSequentially('Yes, ');
  await tap.waitFor();
  assert.equal(await page.getByRole('dialog').count(), 0, 'the permission request took the screen from someone typing');
  await field(card).pressSequentially('allow it');
  await field(card).press('Enter');
  await card.getByText('that command still needs your tap').waitFor();
  const asked = (await get(url, '/api/agent/messages')).messages.find((m) => m.tool);
  assert.equal(asked.state, 'open', 'typing answered the permission request');
  await card.locator('.line.user').getByText('Yes, allow it').waitFor();
  await tap.click();
  const dialog = page.locator('.ap'); // the full page of an agent message
  await dialog.getByRole('heading', { name: 'Run npm run e2e?' }).waitFor();
  assert.equal(await dialog.getByRole('button', { name: /Allow/ }).count(), 1);
  await dialog.getByRole('button', { name: /Allow/ }).click();
  await dialog.waitFor({ state: 'detached' });
  await tap.waitFor({ state: 'detached' });
  ok(`${at}typing never answers a permission request, its own page does`);

  // no answer at all: the words stay with the error; sent again, they arrive once
  await page.route('**/lines', (r) => r.abort());
  sent.length = 0;
  await field(card).fill('Did this get lost?');
  await field(card).press('Enter');
  await card.getByRole('alert').getByText('Can’t reach Orbithread').waitFor();
  assert.equal(await field(card).inputValue(), 'Did this get lost?');
  await page.unroute('**/lines');
  let drop = true;
  await page.route('**/lines', async (r) => { if (!drop) return r.continue(); drop = false; await r.fetch(); await r.abort(); }); // it arrived, its answer didn't
  await field(card).press('Enter');
  await page.waitForFunction(() => !document.querySelector('.lc textarea').value);
  await page.unroute('**/lines');
  assert.equal(new Set(sent.map((s) => s.cid)).size, 1, 'a retry has a new id');
  assert.equal(await card.locator('.line.user').getByText('Did this get lost?').count(), 1);
  assert.equal(await card.getByRole('alert').count(), 0);
  ok(`${at}a lost line stays in the box and is added once`);

  // more lines than an event carries, and text that looks like HTML
  await card.getByText('Understood').first().waitFor();
  await post(url, '/api/dev/livecall', { do: 'flood' });
  await card.getByText('Line 60 of many').waitFor();
  await page.waitForFunction(() => document.querySelectorAll('.lc .line').length > 60);
  const all = await lines(card);
  assert.deepEqual(all, all.map((_, i) => i + 1), 'a line is missing, doubled or out of order');
  const log = card.getByRole('log');
  await page.waitForFunction(() => { const l = document.querySelector('.lc .log'); return l.scrollHeight - l.scrollTop - l.clientHeight < 4; });
  await log.evaluate((l) => { l.scrollTop = 0; });
  await card.getByRole('button', { name: 'Newest' }).waitFor();
  await post(url, '/api/dev/livecall', { do: 'say', text: '<img src=x onerror="window.hacked=1"><b>bold</b>' });
  await card.getByText('<b>bold</b>').waitFor({ state: 'attached' });
  assert.equal(await log.evaluate((l) => l.scrollTop), 0, 'the transcript jumped while reading back');
  assert.equal(await card.locator('.log img, .log b').count(), 0);
  await card.getByRole('button', { name: 'Newest' }).click();
  await page.waitForFunction(() => { const l = document.querySelector('.lc .log'); return l.scrollHeight - l.scrollTop - l.clientHeight < 4; });
  await fits(card);
  ok(`${at}no line is missing, the newest is in view, text stays text`);

  await page.reload();
  await card.getByText('Line 60 of many').waitFor();
  await page.locator('[data-bar="inbox"]').click();
  const inbox = page.locator('.pages').getByRole('region', { name: 'Live call with Claude Code' });
  await inbox.getByText('Text chat').waitFor();
  assert.equal(await page.locator('.pages article').count(), 0, 'the Inbox shows an answer form for the call');
  await fits(inbox);
  await field(inbox).fill('half a th');
  await inbox.getByRole('button', { name: 'Open the call' }).click();
  await dialog.getByRole('heading', { name: 'The blank header on tablets' }).waitFor();
  assert.equal(await field(dialog).inputValue(), 'half a th', 'the draft is lost');
  await field(dialog).fill('first');
  await field(dialog).press('Shift+Enter');
  await field(dialog).pressSequentially('second 1');
  await field(dialog).press('Enter');
  await dialog.locator('.line.user').getByText('first\nsecond 1').waitFor();
  await fits(dialog.locator('.lc'));
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });
  ok(`${at}the Inbox and the full page show the same call`);

  await inbox.getByRole('button', { name: 'End', exact: true }).click();
  await inbox.getByText('Ended: you hung up').waitFor();
  assert.equal(await field(inbox).count(), 0);
  await inbox.getByRole('button', { name: 'Close' }).click();
  await inbox.waitFor({ state: 'detached' });
  await page.locator('.pages .it').getByText('Live call').waitFor();
  ok(`${at}End ends it and says so`);

  // a phone holds the voice: typing works and leaves it there
  await post(url, '/api/dev/livecall', { do: 'voice', now: true });
  await dialog.getByText('Talking on Pixel 8').waitFor();
  await field(dialog).fill('I am typing meanwhile');
  await field(dialog).press('Enter');
  await dialog.locator('.line.user').getByText('I am typing meanwhile').waitFor();
  await dialog.getByText('Talking on Pixel 8').waitFor();
  await dialog.getByRole('button', { name: 'End', exact: true }).click();
  await dialog.getByText('Ended: you hung up').waitFor();
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });
  ok(`${at}typing works while a phone holds the voice`);

  assert.deepEqual(thrown, [], 'errors in the page');
  assert.equal(await page.evaluate(() => window.hacked), undefined);
  await page.context().close();
  vite.kill();
}

async function settings() {
  const url = await serve({ ORBIT_MOCK_OPEN: 'settings:n-live' });
  const page = await (await browser.newContext({ viewport: { width: 1100, height: 900 } })).newPage();
  page.setDefaultTimeout(10000);
  const thrown = [];
  page.on('pageerror', (e) => thrown.push(String(e)));
  await page.goto(url);
  const sw = page.getByRole('switch', { name: 'Live calls' });
  assert.equal(await sw.getAttribute('aria-checked'), 'true');
  const put = page.waitForRequest((r) => r.url().endsWith('/api/agent/settings') && r.method() === 'PUT');
  await sw.click();
  assert.deepEqual((await put).postDataJSON(), { live: false });
  await page.waitForFunction(() => document.querySelector('[aria-label="Live calls"]').getAttribute('aria-checked') === 'false');
  // an Orbithread without live calls
  await page.route('**/api/agent/settings', async (r) => { const a = await r.fetch(), s = await a.json(); delete s.live; await r.fulfill({ response: a, json: s }); });
  await page.reload();
  await page.getByRole('switch', { name: 'Agents can call me' }).waitFor();
  assert.equal(await sw.count(), 0, 'an older Orbithread shows the switch');
  assert.deepEqual(thrown, [], 'errors in the page');
  ok('the Live calls switch, and no switch on an older Orbithread');
  vite.kill();
}

try {
  browser = await chromium.launch();
  await run(1100, 900);
  await run(420, 800);
  await settings();
  console.log(`${passed} passed`);
  code = 0;
} catch (e) {
  console.log(`FAIL ${e.stack}`);
  const page = browser?.contexts().at(-1)?.pages()[0];
  if (page && process.env.ORBIT_E2E_SHOT) await page.screenshot({ path: process.env.ORBIT_E2E_SHOT }).catch(() => {});
} finally {
  await browser?.close();
  vite?.kill();
}
process.exit(code);
