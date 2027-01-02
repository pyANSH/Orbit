// SPDX-License-Identifier: GPL-3.0-or-later
// End-to-end check of Settings → Glass shell and of the quick launcher's first report, in a real browser against
// `vite` with the mock agent. One server per case of ORBIT_MOCK_GLASS. Run: node e2e/glassshell.mjs
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const root = fileURLToPath(new URL('..', import.meta.url));
const NAMES = ['Off', 'A Float', 'B Bar and island', 'C Rail and sidecar', 'D Nothing, then the hub'];
const IDS = ['off', 'float', 'bar', 'rail', 'hub'];

const freePort = () => new Promise((ok) => { const s = createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); }); });

async function serve(env) {
  const port = await freePort();
  const p = spawn(process.execPath, ['node_modules/vite/bin/vite.js', '--port', String(port), '--strictPort', '--host', '127.0.0.1'],
    { cwd: root, env: { ...process.env, ORBIT_MOCK_BAR: 'done', ORBIT_MOCK_GLASS: '', ORBIT_MOCK_OPEN: '', ORBIT_MOCK_OS: '', ...env }, stdio: 'ignore' });
  const url = `http://127.0.0.1:${port}`;
  for (let i = 0; ; i++) {
    try { if ((await fetch(url)).ok) break; } catch { /* not yet */ }
    if (i > 150 || p.exitCode !== null) { p.kill(); throw new Error('vite did not start'); }
    await new Promise((r) => setTimeout(r, 200));
  }
  return { url, stop: () => p.kill() };
}

const browser = await chromium.launch();
let failed = 0, ran = 0;

// check opens the page of one case; errors the page throws fail it too.
async function check(name, env, path, before, body) {
  const srv = await serve(env);
  const ctx = await browser.newContext({ viewport: { width: 1100, height: 900 } });
  const page = await ctx.newPage();
  page.setDefaultTimeout(15000);
  const thrown = [];
  page.on('pageerror', (e) => thrown.push(String(e)));
  try {
    if (before) await before(page);
    await page.goto(srv.url + path);
    await body(page, srv.url);
    assert.deepEqual(thrown, [], 'errors in the page');
    console.log(`ok   ${name}`);
  } catch (e) {
    failed++;
    console.log(`FAIL ${name}\n${e.stack}`);
  } finally {
    ran++;
    await ctx.close();
    srv.stop();
  }
}

const OPEN = { ORBIT_MOCK_OPEN: 'settings:glass' };
const tiles = (page) => page.getByRole('radiogroup', { name: 'Glass shell' }).getByRole('radio');
const tile = (page, i) => tiles(page).nth(i);
const picked = (page) => tiles(page).evaluateAll((l) => l.map((e) => e.getAttribute('aria-checked')));
const only = (i) => IDS.map((_, k) => String(k === i));
const state = (page) => page.evaluate(async () => (await fetch('/api/app/glass')).json());
async function until(what, ok) {
  for (let i = 0; i < 100; i++) { if (await ok()) return; await new Promise((r) => setTimeout(r, 50)); }
  assert.fail(`never: ${what}`);
}

await check('the five styles: Off first and chosen, each click is kept over a reload', OPEN, '/', null, async (page) => {
  const group = page.getByRole('radiogroup', { name: 'Glass shell' });
  await group.waitFor();
  assert.deepEqual(await page.locator('.tile .nm').allInnerTexts().then((l) => l.map((s) => s.trim())), NAMES);
  assert.deepEqual(await picked(page), only(0));
  const first = await state(page);
  assert.deepEqual([first.style, first.hideTaskbar, first.takeKeys], ['off', true, false]);
  for (const i of [1, 2, 3, 4]) {
    await tile(page, i).click();
    await until(`${IDS[i]} is kept`, async () => (await state(page)).style === IDS[i]);
    await until(`${IDS[i]} is marked`, async () => (await picked(page)).join() === only(i).join());
  }
  await page.getByText('In the hub, Alt+Tab switches windows').waitFor();
  await page.reload();
  await group.waitFor();
  assert.deepEqual(await picked(page), only(4));
  await tile(page, 0).click();
  await until('off again', async () => (await state(page)).style === 'off');
});

await check('the preview of B: three tabs flush at the top, a gap between them, two round corners each', OPEN, '/', null, async (page) => {
  const pic = page.locator('.pic.bar');
  await pic.waitFor();
  const at = await pic.evaluate((e) => {
    const box = e.getBoundingClientRect();
    return ['p1', 'p2', 'p3'].map((c) => {
      const k = e.querySelector(`.${c}`), r = k.getBoundingClientRect(), s = getComputedStyle(k);
      return { l: (r.left - box.left) / box.width, r: (r.right - box.left) / box.width, top: r.top - box.top, h: r.height, up: s.borderTopLeftRadius + s.borderTopRightRadius, down: parseFloat(s.borderBottomLeftRadius), bg: s.backgroundColor };
    });
  });
  for (const t of at) {
    assert.ok(Math.abs(t.top) < 0.1 && t.h > 4, `not flush at the top: ${JSON.stringify(t)}`);
    assert.equal(t.up, '0px0px');
    assert.ok(t.down > 0);
  }
  assert.ok(at[0].l > 0 && at[1].l - at[0].r > 0.05 && at[2].l - at[1].r > 0.05 && at[2].r < 1, JSON.stringify(at));
  assert.ok(Math.abs((at[1].l + at[1].r) / 2 - 0.5) < 0.01, 'the island is not in the middle');
  assert.equal(at[1].bg, 'rgb(5, 5, 8)');
  if (process.env.SHOT_TILES) await page.getByRole('radiogroup', { name: 'Glass shell' }).screenshot({ path: process.env.SHOT_TILES });
});

await check('the arrow keys only move, Enter picks', OPEN, '/', null, async (page) => {
  await tile(page, 0).focus();
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  assert.equal(await page.evaluate(() => document.activeElement.innerText.trim().split('\n')[0]), 'B Bar and island');
  assert.equal((await state(page)).style, 'off', 'moving alone changed the shell');
  await page.keyboard.press('Enter');
  await until('bar', async () => (await state(page)).style === 'bar');
});

await check('what it shows while nobody uses it: five choices, the recommended one first, each saved and kept over a reload', OPEN, '/', null, async (page) => {
  const rests = page.getByRole('radiogroup', { name: 'When you are not using it' }).getByRole('radio');
  await rests.first().waitFor();
  assert.deepEqual(await rests.locator('.rn').allInnerTexts().then((l) => l.map((s) => s.trim())), ['When there is room', 'A notch', 'Small', 'Always shown', 'Nothing']);
  const marked = () => rests.evaluateAll((l) => l.findIndex((e) => e.getAttribute('aria-checked') === 'true'));
  const described = (i) => rests.nth(i).evaluate((e) => e.getAttribute('aria-describedby').split(' ').map((id) => document.getElementById(id).textContent).join(' '));
  assert.equal(await marked(), 0);
  assert.equal(await described(0), 'Recommended All of it while no window is there, else a small handle.');
  assert.equal(await rests.nth(0).getByText('Recommended', { exact: true }).isVisible(), true);
  for (const i of [1, 2, 3, 4]) assert.doesNotMatch(await described(i), /Recommended/);
  const line = page.locator('#s-glass-rest > .grow small');
  const puts = [];
  page.on('request', (r) => { if (r.method() === 'PUT' && r.url().endsWith('/api/app/glass')) puts.push(r.postDataJSON()); });
  for (const [i, id] of [[1, 'notch'], [2, 'small'], [3, 'always'], [4, 'none'], [0, 'clear'], [2, 'small']]) {
    await rests.nth(i).click();
    await until(`${id} is sent`, () => puts.length > 0);
    assert.deepEqual(puts.splice(0), [{ rest: id }]);
    await until(`${id} is kept`, async () => (await state(page)).rest === id && (await marked()) === i);
    assert.deepEqual(await rests.evaluateAll((l) => l.map((e) => e.getAttribute('aria-checked'))), [0, 1, 2, 3, 4].map((k) => String(k === i)));
    assert.equal(/also on an empty desktop/.test(await line.innerText()), id === 'notch');
    await until('free', () => rests.nth(i).isEnabled());
  }
  assert.equal((await state(page)).style, 'off', 'it turned the shell on');
  if (process.env.SHOT) await page.screenshot({ path: process.env.SHOT });
  await page.reload();
  await rests.first().waitFor();
  assert.equal(await marked(), 2);
});

for (const width of [1100, 420]) await check(`the settings at ${width} px: nothing scrolls sideways, no choice is cut`, OPEN, '/', async (page) => { await page.setViewportSize({ width, height: 900 }); }, async (page) => {
  const rests = page.getByRole('radiogroup', { name: 'When you are not using it' });
  await rests.waitFor();
  const wide = await page.evaluate(() => [document.scrollingElement, ...document.querySelectorAll('body *')]
    .filter((e) => e.clientWidth && e.scrollWidth > e.clientWidth + 1 && (e === document.scrollingElement || e.querySelector('.rests') || e.closest('.rests, .tiles')))
    .map((e) => `${e.tagName}.${e.className}: ${e.scrollWidth} in ${e.clientWidth}`));
  assert.deepEqual(wide, []);
  for (const b of await rests.getByRole('radio').all()) {
    const r = await b.boundingBox();
    assert.ok(r.x >= 0 && r.x + r.width <= width, JSON.stringify(r));
  }
  await rests.getByRole('radio').nth(1).click();
  await until('notch', async () => (await state(page)).rest === 'notch');
  if (process.env.SHOT_RESTS) { await rests.scrollIntoViewIfNeeded(); await page.screenshot({ path: `${process.env.SHOT_RESTS}-${width}.png` }); }
});

await check('the two switches', OPEN, '/', null, async (page) => {
  const bar = page.getByRole('switch', { name: 'Hide the Windows taskbar' }), keys = page.getByRole('switch', { name: 'Use the Win key and Alt+Tab' });
  await bar.waitFor();
  assert.equal(await bar.getAttribute('aria-checked'), 'true');
  assert.equal(await keys.getAttribute('aria-checked'), 'false', 'the key takeover is on by default');
  await page.getByText('Orbithread reads your key presses').waitFor();
  await page.getByText('Every other Win shortcut stays Windows’.').waitFor();
  const row = await page.locator('#s-glass-keys').innerText();
  for (const k of ['Win alone', 'Win+A', 'Win+N', 'Win+Tab', 'Win+1 to 0', 'Alt+Tab']) assert.ok(row.includes(k), `the row doesn't name ${k}`);
  await keys.click();
  await until('the keys', async () => (await state(page)).takeKeys === true);
  await until('its switch is free', () => bar.isEnabled());
  await bar.click();
  await until('the taskbar', async () => (await state(page)).hideTaskbar === false);
  assert.equal(await bar.getAttribute('aria-checked'), 'false');
  assert.equal((await state(page)).style, 'off', 'a switch turned the shell on');
});

await check('lighter glass is kept, and the line says which glass is in use', OPEN, '/', null, async (page) => {
  const light = page.getByRole('switch', { name: 'Lighter glass' });
  await light.waitFor();
  assert.equal(await light.getAttribute('aria-checked'), 'false');
  assert.equal(await page.locator('#glass-speed').count(), 0, 'a speed while it is off');
  await tile(page, 1).click();
  await page.getByText('Opens in about 262 ms on this PC').waitFor();
  await page.getByText('Blurred glass.').waitFor();
  await until('free', () => light.isEnabled());
  await light.click();
  await until('kept', async () => (await state(page)).light === true);
  await page.getByText('Tinted glass without blur: chosen in the settings.').waitFor();
  if (process.env.SHOT_SPEED) await page.locator('#glass-speed').screenshot({ path: process.env.SHOT_SPEED });
});

await check('slow: the line warns with the cause, Copy details copies the record as text', { ...OPEN, ORBIT_MOCK_GLASS: 'slow' }, '/', null, async (page) => {
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await tile(page, 1).click();
  const line = page.locator('#glass-speed .warn');
  await line.waitFor();
  assert.match(await line.innerText(), /^Slow on this PC: about 640 ms, 38 % of the frames missing\. The graphics card is too slow for the blur\./);
  assert.notEqual(await line.evaluate((e) => getComputedStyle(e).color), await page.locator('p.hint.lead').first().evaluate((e) => getComputedStyle(e).color), 'no warning colour');
  if (process.env.SHOT_SLOW) await page.screenshot({ path: process.env.SHOT_SLOW });
  await page.getByRole('button', { name: 'Copy details' }).click();
  await page.getByText('Copied. Paste it').waitFor();
  const text = await page.evaluate(() => navigator.clipboard.readText());
  for (const x of ['SLOW: 640 ms', 'Example processor, 8 threads', 'open launcher | 12']) assert.ok(text.includes(x), x);
});

await check('a refused style changes nothing and says why', OPEN, '/', null, async (page) => {
  await tile(page, 1).click();
  await until('float', async () => (await state(page)).style === 'float');
  await page.route('**/api/app/glass', (r) => (r.request().method() === 'PUT' ? r.continue({ postData: '{"style":"neon"}' }) : r.continue()));
  const answer = page.waitForResponse((r) => r.url().endsWith('/api/app/glass') && r.request().method() === 'PUT');
  await until('free', () => tile(page, 3).isEnabled());
  await tile(page, 3).click();
  assert.equal((await answer).status(), 400);
  await page.getByText('style must be one of').first().waitFor();
  await until('back to float', async () => (await picked(page)).join() === only(1).join());
  assert.equal((await state(page)).style, 'float');
});

await check('no notification access: it says so, and Allow asks', { ...OPEN, ORBIT_MOCK_GLASS: 'denied' }, '/', null, async (page) => {
  await page.getByText('Windows doesn’t let Orbithread show them').waitFor();
  assert.equal(await tile(page, 1).isEnabled(), true, 'the shell can still be turned on');
  await page.getByRole('button', { name: 'Allow in Windows' }).click();
  await page.getByText('Shown in the shell.').waitFor();
  assert.equal(await page.getByRole('button', { name: 'Allow in Windows' }).count(), 0);
});

await check('the hotkey is another app’s: it says so, the rest works', { ...OPEN, ORBIT_MOCK_GLASS: 'taken' }, '/', null, async (page) => {
  await page.getByRole('alert').filter({ hasText: 'Ctrl+Alt+Shift+H belongs to another app' }).waitFor();
  await tile(page, 1).click();
  await until('float', async () => (await state(page)).running === true);
});

await check('an old Windows: the reason, and nothing to press', { ...OPEN, ORBIT_MOCK_GLASS: 'old' }, '/', null, async (page) => {
  await page.getByText('Not on this PC: the glass shell needs Windows 10 version 1903 or later').waitFor();
  assert.equal(await page.getByRole('radio').count(), 10);
  assert.equal(await page.locator('[role=radio]:not([disabled])').count(), 0);
});

await check('not on a Mac', { ...OPEN, ORBIT_MOCK_OS: 'darwin' }, '/', null, async (page) => {
  await page.getByText('Pause Orbithread').waitFor();
  assert.equal(await page.getByRole('radiogroup', { name: 'Glass shell' }).count(), 0);
  assert.equal(await page.getByText('Glass shell', { exact: true }).count(), 0);
});

// A cold opening from the glass shell's "Ask an agent": the agent refuses the report (401) before there is a session, and
// gives the typed text to one report only.
await check('the launcher’s first report waits for the session', {}, '/#launcher=1', async (page) => {
  let session = false, given = false;
  page.reports = [];
  await page.route('**/api/status', async (r) => { await new Promise((ok) => setTimeout(ok, 1200)); await r.continue(); session = true; });
  await page.route('**/api/voice/key/now', async (r) => {
    const { op } = r.request().postDataJSON() ?? {};
    if (op !== 'shown') return r.fulfill({ json: { can: true, state: 'idle' } });
    page.reports.push(session);
    if (!session) return r.fulfill({ status: 401, json: { error: 'signed out' } });
    const query = given ? undefined : 'deploy notes';
    given = true;
    return r.fulfill({ json: { can: true, state: 'idle', query } });
  });
}, async (page) => {
  const box = page.locator('input').first();
  await until('the typed text arrives', async () => (await box.count()) && (await box.inputValue()) === 'deploy notes');
  assert.ok(page.reports.length >= 1 && page.reports.every(Boolean), `reported before the session: ${page.reports}`);
});

await browser.close();
console.log(`${ran - failed} of ${ran} passed`);
process.exit(failed || ran !== 15 ? 1 : 0);
