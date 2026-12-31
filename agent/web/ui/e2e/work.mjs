// SPDX-License-Identifier: GPL-3.0-or-later
// End-to-end check of "Heavy work runs on" (PROTOCOL 61) in a real browser against `vite` with the mock agent: a PC that
// Tailscale reaches only through a relay is a choice like any other. Run: node e2e/work.mjs
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const root = fileURLToPath(new URL('..', import.meta.url));
const port = await new Promise((ok) => { const s = createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); }); });
const vite = spawn(process.execPath, ['node_modules/vite/bin/vite.js', '--port', String(port), '--strictPort', '--host', '127.0.0.1'],
  { cwd: root, env: { ...process.env, ORBIT_MOCK_BAR: 'done', ORBIT_MOCK_OPEN: 'settings:voice', ORBIT_MOCK_OS: '' }, stdio: 'ignore' });
const url = `http://127.0.0.1:${port}`;
let browser, code = 1;
try {
  for (let i = 0; ; i++) {
    try { if ((await fetch(url)).ok) break; } catch { /* not yet */ }
    if (i > 150 || vite.exitCode !== null) throw new Error('vite did not start');
    await new Promise((r) => setTimeout(r, 200));
  }
  browser = await chromium.launch();
  const page = await (await browser.newContext({ viewport: { width: 1100, height: 900 } })).newPage();
  page.setDefaultTimeout(15000);
  const thrown = [], sent = [];
  page.on('pageerror', (e) => thrown.push(String(e)));
  // The mock's PC, as the agent reports one that is reached through a relay (server/work_view.go).
  await page.route('**/api/work/local', async (r) => {
    if (r.request().method() === 'PUT') sent.push(r.request().postDataJSON());
    const answer = await r.fetch(), w = await answer.json();
    Object.assign(w.devices[0], { id: 'far-pc', name: 'R', via: 'tailscale', rtt: 53, relay: true });
    await r.fulfill({ response: answer, json: w });
  });
  await page.goto(url);
  const row = page.locator('.row.dev').filter({ hasText: 'R' }).first(), line = row.locator('small');
  await line.scrollIntoViewIfNeeded();
  const text = await line.innerText();
  assert.match(text, /Tailscale, 53 ms · goes through a relay, may be slower$/);
  assert.doesNotMatch(text, /nothing is sent/);
  assert.equal(await line.evaluate((e) => e.classList.contains('err')), false, 'it is shown as an error');
  assert.equal(await page.getByText('nothing is sent to it').count(), 0);
  for (const what of ['dictation', 'meetings']) {
    const pick = page.getByLabel(`Where ${what} runs`), option = pick.locator('option[value="far-pc"]');
    assert.equal(await option.isDisabled(), false, `it can't be chosen for ${what}`);
    const put = page.waitForResponse((r) => r.url().endsWith('/api/work/local') && r.request().method() === 'PUT');
    await pick.selectOption('far-pc');
    assert.equal((await put).status(), 200);
    assert.deepEqual(sent.at(-1), { where: { [what]: 'far-pc' } });
    await page.waitForFunction((l) => document.querySelector(`[aria-label="${l}"]`)?.value === 'far-pc', `Where ${what} runs`);
  }
  await page.getByText('the relay can’t read them; it may only be slower').waitFor();
  assert.deepEqual(thrown, [], 'errors in the page');
  console.log('ok   a PC behind a relay is offered, chosen and said to be slower\n1 of 1 passed');
  code = 0;
} catch (e) {
  console.log(`FAIL ${e.stack}`);
} finally {
  await browser?.close();
  vite.kill();
}
process.exit(code);
