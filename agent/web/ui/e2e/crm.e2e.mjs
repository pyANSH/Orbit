// SPDX-License-Identifier: GPL-3.0-or-later
// End to end: the CRM in Notes (docs/NOTES.md 11) with the real agent binary on the made-up vault of demo/crm-vault,
// in a real browser. What the screen says is compared with what this script works out from the files, and every change
// with the file on disk. Everything lies in a temp folder: another vault is never read.
// Run after `npm run build`: node e2e/crm.e2e.mjs (ORBIT_BIN = a built agent, else GO/go builds one).
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { basename, join } from 'node:path';
import { chromium } from 'playwright';

const agent = new URL('../../..', import.meta.url).pathname;
const dir = realpathSync(mkdtempSync(join(tmpdir(), 'orbit-e2e-')));
const vault = join(dir, 'vault'), second = join(dir, 'second');

// ---- the files, read without the dashboard's code ------------------------------------------------------------------
const read = (p, root = vault) => readFileSync(join(root, p), 'utf8');
function props(text) {
  const out = {}, m = /^---\n([\s\S]*?)\n---\n/.exec(text);
  for (const l of m ? m[1].split('\n') : []) { const kv = /^([\w-]+): (.*)$/.exec(l); if (kv) out[kv[1]] = kv[2].replace(/^"(.*)"$/, '$1'); }
  return out;
}
const records = () => readdirSync(vault, { recursive: true }).filter((p) => p.endsWith('.md') && !p.startsWith('.'))
  .map((path) => ({ path, title: basename(path, '.md'), ...props(read(path)) })).filter((r) => r.type);
const dayOf = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
const day = (n) => { const d = new Date(); d.setHours(12); d.setDate(d.getDate() + n); return dayOf(d); };
const today = day(0);
function groups() {
  const g = { Overdue: [], Today: [], 'Next 7 days': [], Later: [], 'No date': [] };
  for (const r of records()) if (r.type === 'follow-up' && r.status !== 'done') {
    const d = (r.due || '').slice(0, 10);
    g[!d ? 'No date' : d < today ? 'Overdue' : d === today ? 'Today' : d <= day(7) ? 'Next 7 days' : 'Later'].push(r.path);
  }
  return Object.fromEntries(Object.entries(g).filter(([, l]) => l.length).map(([k, l]) => [k, l.sort()]));
}
const fmt = (n) => n.toLocaleString('en-US', { maximumFractionDigits: 2 });
const STAGES = ['lead', 'talking', 'proposal', 'won', 'lost'];
function board() {
  const deals = records().filter((r) => r.type === 'deal');
  const sum = (l) => ({ value: l.reduce((n, r) => n + Number(r.value || 0), 0), none: l.filter((r) => !r.value).length });
  const open = deals.filter((r) => !['won', 'lost'].includes(r.stage)), s = sum(open);
  return {
    open: `Open: ${open.length} deals, ${fmt(s.value)}${s.none ? ` · ${s.none} without a value` : ''}`,
    columns: STAGES.map((st) => { const l = deals.filter((r) => r.stage === st), t = sum(l); return { stage: st, count: String(l.length), total: `${fmt(t.value)}${t.none ? ` · ${t.none} without` : ''}`, cards: l.map((r) => r.path).sort() }; }),
  };
}

// until: waits for a condition, never for a time. same: until what fn gives is what's wanted.
async function until(what, fn) {
  for (const end = Date.now() + 15_000; ;) {
    if (await fn()) return;
    if (Date.now() > end) throw new Error(`waited too long: ${what}`);
    await new Promise((ok) => setTimeout(ok, 40));
  }
}
async function same(what, got, want) {
  let a, b;
  const eq = () => { try { assert.deepEqual(a, b); return true; } catch { return false; } };
  await until(what, async () => { a = await got(); b = want(); return eq(); }).catch(() => assert.deepEqual(a, b, what));
}

execFileSync(process.execPath, [join(agent, '../demo/crm-vault.mjs'), vault], { stdio: 'inherit' });
let bin = process.env.ORBIT_BIN; // a built agent; else it's built here
if (!bin) execFileSync(process.env.GO || 'go', ['build', '-o', (bin = join(dir, 'orbit')), './cmd/orbit'], { cwd: agent, stdio: 'inherit' });
const port = await new Promise((ok) => { const s = createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); }); });
const server = spawn(bin, ['--demo', '--headless', '--dry-run', '--port', String(port)],
  { env: { ...process.env, HOME: dir, XDG_DATA_HOME: join(dir, 'data'), XDG_CONFIG_HOME: join(dir, 'config'), XDG_CACHE_HOME: join(dir, 'cache'), XDG_STATE_HOME: join(dir, 'state'), XDG_DOCUMENTS_DIR: join(dir, 'Documents'), XDG_RUNTIME_DIR: dir }, stdio: ['ignore', 'ignore', 'pipe'] });
let browser;
const stop = async () => {
  await browser?.close();
  if (server.exitCode === null) await new Promise((ok) => { server.once('exit', ok); server.kill(); });
  rmSync(dir, { recursive: true, force: true });
};
const limit = setTimeout(async () => { console.error('timed out'); await stop(); process.exit(1); }, 240_000);

try {
  const url = await new Promise((ok, no) => {
    let out = '';
    server.stderr.on('data', (d) => { out += d; const m = out.match(/demo dashboard: (\S+)/); if (m) ok(m[1]); });
    server.on('exit', (c) => no(new Error(`agent left with ${c}: ${out}`)));
  });
  browser = await chromium.launch();
  const errors = [];
  const page = await (await browser.newContext({ viewport: { width: 1500, height: 900 }, locale: 'en-US', reducedMotion: 'reduce' })).newPage();
  page.setDefaultTimeout(15_000);
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto(url);
  const call = (method, path, body) => page.evaluate(async ([method, path, body]) => {
    const r = await fetch(path, { method, headers: body ? { 'Content-Type': 'application/json' } : {}, body: body ? JSON.stringify(body) : undefined });
    return { status: r.status, json: await r.json().catch(() => null) };
  }, [method, path, body]);
  // useVault: before Notes is opened. Anything but the temp folder ends the run at once.
  async function useVault(to) {
    const put = await call('PUT', '/api/vault/settings', { dir: to });
    assert.equal(put.status, 200, JSON.stringify(put.json));
    const got = (await call('GET', '/api/vault/settings')).json;
    assert.equal(got.dir, to, 'the agent uses the temp vault');
    assert.ok(got.dir.startsWith(dir + '/'));
  }
  const button = (name, at = page) => at.getByRole('button', { name, exact: true });
  const nav = page.getByRole('navigation', { name: 'Notes' });
  const tab = async (name) => { await page.getByRole('tab', { name, exact: true }).click(); };
  const toast = (text) => page.locator('.wrap[role=status]').getByText(text).waitFor();
  const openCrm = async () => { await nav.getByRole('button', { name: 'CRM', exact: true }).first().click(); };
  const record = async (tabName, name) => { await openCrm(); await tab(tabName); await button(name, page.getByRole('tabpanel')).first().click(); await page.getByRole('heading', { level: 1, name, exact: true }).waitFor(); };

  await useVault(vault);
  await button('Notes').first().click();
  await openCrm();

  // --- Today: the groups are those of the files, in order of the day
  const shownGroups = () => page.getByRole('region', { name: 'Follow-ups' }).evaluate((s) => Object.fromEntries([...s.querySelectorAll('h2')].map((h) => {
    const rows = [...(h.closest('details') ?? h.nextElementSibling).querySelectorAll('[data-fu]')].map((x) => x.dataset.fu), m = /^(.*\S)\s+(\d+)$/.exec(h.textContent.trim());
    if (Number(m[2]) !== rows.length) throw new Error(`${h.textContent}: ${rows.length} rows`);
    return [m[1], rows.sort()];
  })));
  await same('the follow-up groups', shownGroups, groups);
  assert.deepEqual(Object.keys(groups()), ['Overdue', 'Today', 'Next 7 days', 'Later', 'No date'], 'the demo vault has every group');
  assert.equal(await button('Set up the CRM').count(), 0, 'this vault is set up');
  const stale = records().filter((r) => r.type === 'person' && (!r.last_contact || r.last_contact < day(-30))).map((r) => r.path).sort();
  await same('who was not contacted lately', () => page.locator('[data-log]').evaluateAll((l) => l.map((x) => x.dataset.log).sort()), () => stale);

  // --- finish a follow-up; Undo; finish again
  const ada = 'CRM/Follow-ups/Call Ada about the menu.md', adaBefore = read(ada);
  await button('Finish Call Ada about the menu').click();
  await until('done on disk', () => props(read(ada)).status === 'done');
  assert.equal(read(ada), adaBefore.replace('status: open', 'status: done'), 'only the status changed');
  await same('the groups after Finish', shownGroups, groups);
  await button('Undo').click();
  await until('open again on disk', () => read(ada) === adaBefore);
  await same('the groups after Undo', shownGroups, groups);

  // --- move a follow-up: the time of day stays
  const poster = 'CRM/Follow-ups/Send the poster sizes.md', time = props(read(poster)).due.slice(10);
  assert.match(time, /^T\d\d:\d\d$/);
  const posterBefore = read(poster), posterDue = props(posterBefore).due;
  await button('Move Send the poster sizes').click();
  await page.getByRole('menuitem', { name: 'Tomorrow' }).click();
  await until('moved on disk', () => props(read(poster)).due === day(1) + time);
  assert.equal(read(poster), posterBefore.replace(`due: ${posterDue}`, `due: ${day(1) + time}`), 'only the day changed');
  await same('the groups after Move', shownGroups, groups);
  await button('Move Send Hugo the invoice').click();
  await page.getByRole('menuitem', { name: 'Pick a date…' }).click();
  await page.getByLabel('New day for Send Hugo the invoice').fill(day(40));
  await page.locator('[data-fu="CRM/Follow-ups/Send Hugo the invoice.md"]').getByRole('button', { name: 'Move', exact: true }).click();
  await until('the picked day on disk', () => props(read('CRM/Follow-ups/Send Hugo the invoice.md')).due === day(40));
  await same('the groups after picking a day', shownGroups, groups);

  // --- a change that meets one made elsewhere: nothing is overwritten, and the page says so
  const chloe = 'CRM/Follow-ups/Ask Chloe about the booking page.md';
  let elsewhere = '';
  await page.route(/\/api\/vault\/props\?/, async (route) => { elsewhere = read(chloe).replace('status: open', 'status: open\nplace: the fair'); writeFileSync(join(vault, chloe), elsewhere); await route.continue(); }, { times: 1 });
  await button('Finish Ask Chloe about the booking page').click();
  await toast(/changed somewhere else/);
  assert.ok(elsewhere && read(chloe) === elsewhere, 'the other change is kept');
  await same('the groups after a refused change', shownGroups, groups);

  // --- Deals: columns and totals; drag; Move to
  await tab('Deals');
  const shownBoard = (name = 'Board by Stage') => page.getByRole('list', { name }).evaluate((b) => [...b.querySelectorAll('section')].map((c) => ({
    stage: c.querySelector('h3 .nchip')?.textContent, count: c.querySelector('h3 small').textContent, total: c.querySelector('h3 .tot')?.textContent, cards: [...c.querySelectorAll('[data-card]')].map((x) => x.dataset.card).sort() })));
  const sum = () => page.locator('.sum').innerText();
  await same('the pipeline', shownBoard, () => board().columns);
  await same('the open deals', sum, () => board().open);
  const card = (t) => page.locator('.card', { has: button(t) });
  const column = (s) => page.locator('section.col', { has: page.locator('h3 .nchip', { hasText: s }) });
  const loyalty = 'CRM/Deals/Harbour loyalty cards.md', loyaltyBefore = read(loyalty);
  await card('Harbour loyalty cards').dragTo(column('proposal'));
  await until('dragged on disk', () => props(read(loyalty)).stage === 'proposal');
  assert.equal(read(loyalty), loyaltyBefore.replace('stage: lead', 'stage: proposal'), 'only the stage changed');
  await same('the pipeline after the drag', shownBoard, () => board().columns);
  await same('the open deals after the drag', sum, () => board().open);
  const coverBefore = read('CRM/Deals/Cover poster.md'), coverStage = props(coverBefore).stage;
  await card('Cover poster').hover();
  await button('Move Cover poster to…').click();
  await page.getByRole('menuitemcheckbox', { name: 'won' }).click();
  await until('moved on disk', () => props(read('CRM/Deals/Cover poster.md')).stage === 'won');
  await same('the pipeline after Move to', shownBoard, () => board().columns);
  await same('the open deals after Move to', sum, () => board().open);
  assert.equal(read('CRM/Deals/Cover poster.md'), coverBefore.replace(`stage: ${coverStage}`, 'stage: won'), 'only the stage changed by Move to');

  // --- a drag of a deal that changed elsewhere: 409, a message, and the newer text stays
  let newer = '';
  await page.route(/\/api\/vault\/props\?/, async (route) => { newer = read(loyalty).replace('stage: proposal', 'stage: proposal\nsource: fair'); writeFileSync(join(vault, loyalty), newer); await route.continue(); }, { times: 1 });
  const refused = page.waitForResponse((r) => r.url().includes('/api/vault/props?'));
  // the far column is scrolled into view first: scrolling during the drag would pick up another card
  await column('won').scrollIntoViewIfNeeded();
  await card('Harbour loyalty cards').dragTo(column('won'));
  assert.equal((await refused).status(), 409);
  await toast(/changed somewhere else/);
  assert.ok(newer && read(loyalty) === newer, 'the newer deal text is kept');
  await same('the pipeline after a refused drag', shownBoard, () => board().columns);

  // --- a new person with a company that isn't there yet
  await button('New').first().click();
  await page.getByRole('menuitem', { name: 'Person' }).click();
  const form = page.getByRole('dialog', { name: 'New person' });
  await form.getByLabel('Name').fill('Nora Quill');
  await form.getByLabel('Company').fill('Quill and Co');
  await form.getByText('New company: it is added too.').waitFor();
  await form.getByLabel('Phone').fill('+1 555 0199');
  await button('Add', form).click();
  await page.getByRole('heading', { level: 1, name: 'Nora Quill' }).waitFor();
  const nora = props(read('CRM/People/Nora Quill.md'));
  assert.deepEqual([nora.type, nora.company, nora.phone], ['person', '[[Quill and Co]]', '+1 555 0199']);
  assert.match(read('CRM/People/Nora Quill.md'), /^company: "\[\[Quill and Co\]\]"$/m, 'links are quoted');
  assert.equal(props(read('CRM/Companies/Quill and Co.md')).type, 'company');

  // --- log a contact: one change elsewhere in between, and both are kept
  await button('Log a contact').click();
  const noraPath = 'CRM/People/Nora Quill.md', NOTE = /\/api\/vault\/note\?/;
  let met = false;
  await page.route(NOTE, async (route) => {
    if (route.request().method() === 'PUT' && !met) { met = true; assert.equal((await call('PUT', `/api/vault/note?path=${encodeURIComponent(noraPath)}`, { content: read(noraPath) + '\nWritten on the phone.\n' })).status, 200); }
    await route.continue();
  });
  await page.getByRole('textbox', { name: 'What was it about?' }).fill('Met at the fair');
  await button('Log').click();
  await page.getByRole('region', { name: 'Contact log' }).getByText('Met at the fair').waitFor();
  await page.unroute(NOTE);
  const logged = read(noraPath);
  assert.ok(met && logged.includes('\nWritten on the phone.\n'), 'the other change is kept');
  assert.ok(logged.includes(`## Contact log\n\n- ${today} Met at the fair\n`), logged);
  assert.equal(props(logged).last_contact, today);
  assert.equal(logged.match(/Met at the fair/g).length, 1);

  // --- edit a record; a follow-up about it
  await button('Edit').click();
  await page.getByLabel('Role').fill('Bookseller');
  await button('Save').click();
  await until('the role on disk', () => props(read('CRM/People/Nora Quill.md')).role === 'Bookseller');
  await button('Add a follow-up').click();
  const fu = page.getByRole('dialog', { name: 'New follow-up' });
  assert.equal(await fu.getByLabel('About').inputValue(), 'Nora Quill');
  await fu.getByLabel('What to do').fill('Send Nora the list');
  await button('Add', fu).click();
  await button('Finish Send Nora the list').waitFor();
  const made = props(read('CRM/Follow-ups/Send Nora the list.md'));
  assert.deepEqual([made.type, made.about, made.due, made.status], ['follow-up', '[[Nora Quill]]', today, 'open']);

  // --- add existing notes: one gets a type and nothing else, one with another type is left alone
  await openCrm();
  const ideas = 'Notes/Ideas for spring.md', meeting = 'Meetings/Harbour menu review.md', ideasBefore = read(ideas), meetingBefore = read(meeting);
  await button('New').first().click();
  await page.getByRole('menuitem', { name: 'Add existing notes…' }).click();
  const add = page.getByRole('dialog', { name: 'Add existing notes' });
  await add.getByLabel('Add as').selectOption('project');
  for (const t of ['Ideas for spring', 'Harbour menu review']) {
    await add.getByRole('searchbox').fill(t);
    await add.getByRole('checkbox', { name: new RegExp(`^${t}`) }).check();
  }
  await button('Add 2', add).click();
  await add.getByText('1 added as project. 1 left alone: it has another type.').waitFor();
  await button('Done', add).click();
  assert.equal(read(ideas), `---\ntype: project\n---\n${ideasBefore}`.replace('---\n\n#', '---\n#'), 'only a type was added');
  assert.equal(read(meeting), meetingBefore, 'a note with another type is left alone');
  await tab('Projects');
  await button('Ideas for spring', page.getByRole('tabpanel')).waitFor();

  // --- "Add to CRM" in a note's menu: the note only gets a type; one with another type is not changed
  await record('People', 'Ada Brook');
  await page.getByRole('region', { name: 'Notes', exact: true }).getByRole('button', { name: /^Harbour menu review/ }).click();
  await button('More', page.getByRole('main')).click();
  await page.getByRole('menuitem', { name: /^Add to CRM/ }).click();
  await page.getByText('This note already has the type “meeting”.').first().waitFor();
  assert.equal(read(meeting), meetingBefore, 'the meeting is unchanged');

  // a plain note from its menu: it stays where it is and only gets a type
  const plain = 'Notes/Plain thought.md', plainBefore = '# Plain thought\n\nKept as it is.\n';
  assert.equal((await call('PUT', `/api/vault/note?path=${encodeURIComponent(plain)}`, { content: plainBefore })).status, 200);
  await page.getByPlaceholder('Search notes and files').fill('Plain thought');
  await page.getByRole('button', { name: /^Plain thought/ }).or(page.getByRole('option', { name: /^Plain thought/ })).first().click();
  await page.getByText('Kept as it is.').waitFor();
  await page.getByPlaceholder('Search notes and files').fill('');
  await button('More', page.getByRole('main')).click();
  await page.getByRole('menuitem', { name: /^Add to CRM/ }).click();
  await page.getByRole('menuitem', { name: 'Company' }).or(page.getByRole('button', { name: 'Company', exact: true })).or(page.getByRole('radio', { name: 'Company' })).first().click();
  await until('typed on disk', () => props(read(plain)).type === 'company');
  assert.equal(read(plain), `---\ntype: company\n---\n${plainBefore}`, 'only a type was added');

  // --- the record page: call and mail links from its fields
  await record('People', 'Ada Brook');
  const adaProps = props(read('CRM/People/Ada Brook.md'));
  assert.equal(await page.locator('main a[href^="tel:"]').first().getAttribute('href'), `tel:${adaProps.phone.replace(/ /g, '')}`);
  assert.equal(await page.locator('main a[href^="mailto:"]').first().getAttribute('href'), `mailto:${adaProps.email}`);

  // --- a record's other notes, and back from a note to the record
  await record('People', 'Ada Brook');
  await page.getByRole('region', { name: 'Notes', exact: true }).getByRole('button', { name: /^Harbour menu review/ }).click();
  await page.getByText('The menu gets its own page.').waitFor();

  // --- rename a company from its note: the people's property on disk follows, and the page shows it
  await record('Companies', 'Harbour Coffee');
  await button('Open note').click();
  await button('Open in CRM').waitFor();
  await button('More', page.getByRole('main')).click();
  await page.getByRole('menuitem', { name: 'Rename or move…' }).click();
  const rename = page.getByRole('dialog', { name: 'Rename note' });
  assert.equal(await rename.getByRole('textbox').inputValue(), 'CRM/Companies/Harbour Coffee.md');
  await rename.getByRole('textbox').fill('CRM/Companies/Harbour Roasters.md');
  await button('Rename', rename).click();
  await until('the links on disk', () => props(read('CRM/People/Ada Brook.md')).company === '[[Harbour Roasters]]' && props(read(loyalty)).company === '[[Harbour Roasters]]');
  assert.equal(existsSync(join(vault, 'CRM/Companies/Harbour Coffee.md')), false);
  await record('People', 'Ada Brook');
  await button('Harbour Roasters', page.getByRole('region', { name: 'Fields' })).click();
  await page.getByRole('heading', { level: 1, name: 'Harbour Roasters' }).waitFor();
  await page.getByRole('region', { name: 'People', exact: true }).getByRole('button', { name: /^Ada Brook/ }).waitFor();

  // --- the same deals as a base: Obsidian's kanban is a board here, and the file stays as it is
  const base = 'CRM/Deals/Deals.base', baseBefore = read(base);
  assert.match(baseBefore, /type: kanban/);
  await nav.locator(`button[title="${base}"]`).click();
  await page.getByRole('tab', { name: 'Pipeline' }).click();
  const baseBoard = async () => (await shownBoard(/^Board by/)).filter((c) => c.stage).map(({ stage, count, cards }) => ({ stage, count, cards }));
  await same('the base’s board', baseBoard, () => board().columns.map(({ stage, count, cards }) => ({ stage, count, cards })));
  await card('Studio portfolio').hover();
  await button('Move Studio portfolio to…').click();
  await page.getByRole('menuitemcheckbox', { name: 'talking' }).click();
  await until('moved in the base', () => props(read('CRM/Deals/Studio portfolio.md')).stage === 'talking');
  await same('the base’s board after Move to', baseBoard, () => board().columns.map(({ stage, count, cards }) => ({ stage, count, cards })));
  assert.equal(read(base), baseBefore, 'the base file is as it was');

  // --- editing a database keeps the defaults of its fields
  const schema = 'CRM/Deals/_database.json', defaults = (p, root) => Object.fromEntries(JSON.parse(read(p, root)).fields.filter((f) => f.default).map((f) => [f.name, f.default]));
  await nav.getByRole('button', { name: /^Deals \d+$/ }).first().click();
  await button('Edit name and fields').click();
  const edit = page.getByRole('dialog', { name: 'Edit database' });
  await button('Field', edit).click();
  await edit.getByLabel('Field name').last().fill('source');
  await button('Save', edit).click();
  await until('the new field on disk', () => JSON.parse(read(schema)).fields.some((f) => f.name === 'source'));
  assert.deepEqual(defaults(schema), { type: 'deal', stage: 'lead' });

  // --- a narrow window: nothing runs out of the page, and the whole row of a follow-up is there
  await page.setViewportSize({ width: 390, height: 800 });
  await button('Notes list').click();
  await openCrm();
  for (const t of ['Today', 'Deals', 'People', 'Companies', 'Projects']) {
    await tab(t);
    await page.locator('#crm-panel').waitFor();
    assert.ok(await page.locator('main.main').evaluate((m) => m.scrollWidth <= m.clientWidth), `${t} fits a narrow window`);
  }
  await tab('Today');
  const [done, move] = await Promise.all([button('Finish Send Nora the list').boundingBox(), button('Move Send Nora the list').boundingBox()]);
  assert.equal(done.y, move.y, 'Finish and Move are side by side');
  assert.ok(move.x + move.width <= 390);
  await page.setViewportSize({ width: 1500, height: 900 });

  // --- phones and a tablet, by touch: targets a finger can hit, fields that iOS doesn't zoom, nothing beside the page
  const state = await page.context().storageState(), SHOTS = process.env.CRM_SHOTS;
  for (const [width, height] of [[360, 640], [430, 932], [820, 1180]]) {
    const ctx = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: 2, hasTouch: true, isMobile: true, locale: 'en-US', reducedMotion: 'reduce', storageState: state });
    const ph = await ctx.newPage(), at = `${width}px`;
    ph.setDefaultTimeout(15_000);
    ph.on('pageerror', (e) => errors.push(`${at}: ${e.message}`));
    const fits = async (what) => {
      if (SHOTS) await ph.screenshot({ path: join(SHOTS, `${width}-${what.replace(/\W+/g, '-')}.png`) });
      assert.deepEqual(await ph.evaluate(() => {
        const bad = [], main = document.querySelector('main.main'), root = document.scrollingElement;
        if (main.scrollWidth > main.clientWidth) bad.push(`main is ${main.scrollWidth} wide of ${main.clientWidth}`);
        if (root.scrollWidth > root.clientWidth) bad.push(`the page is ${root.scrollWidth} wide of ${root.clientWidth}`);
        for (const x of document.querySelectorAll('.touch :is(button, a, input, select, textarea, summary), [role=menu] [role^=menuitem]')) {
          const b = (x.type === 'checkbox' ? x.closest('label') : x).getBoundingClientRect(), name = x.getAttribute('aria-label') || x.textContent.trim() || x.placeholder || x.type;
          if (!b.width || !x.checkVisibility()) continue;
          // a card's title has the whole line beside its 44px Move button; a link inside a line is a second way to a page
          const least = x.matches('.nl') ? 32 : x.matches('.ct') ? 34 : 44;
          if (b.height < least - .5) bad.push(`${name}: ${b.height} high`);
          if (x.matches('input:not([type=checkbox]), select, textarea') && parseFloat(getComputedStyle(x).fontSize) < 16) bad.push(`${name}: text under 16px`);
          if (!x.closest('.board, .tabs') && (b.left < -1 || b.right > innerWidth + 1)) bad.push(`${name}: outside the page`);
        }
        return bad;
      }), [], `${what} at ${at}`);
    };
    const whole = async (l, what) => { const b = await l.boundingBox(); assert.ok(b.x >= 0 && b.y >= 0 && b.x + b.width <= width && b.y + b.height <= height, `${what} is on the screen at ${at}: ${JSON.stringify(b)}`); };
    await ph.goto(new URL(url).origin);
    await button('Notes', ph).first().tap();
    const toCrm = ph.getByRole('navigation', { name: 'Notes' }).getByRole('button', { name: 'CRM', exact: true }).first();
    if (!(await ph.getByRole('tablist', { name: 'CRM' }).count())) { if (!(await toCrm.isVisible())) await button('Notes list', ph).tap(); await toCrm.tap(); }
    const pane = ph.getByRole('tabpanel'), to = async (name) => { await ph.getByRole('tab', { name, exact: true }).tap(); await pane.waitFor(); };
    for (const name of ['Today', 'Deals', 'People', 'Companies', 'Projects']) { await to(name); await fits(name); }

    await to('Today');
    await button('Move Send Nora the list', ph).tap();
    await fits('Move a follow-up');
    await ph.getByRole('menuitem', { name: 'Pick a date…' }).tap();
    await fits('Pick a date');
    await button('Cancel', pane).tap();

    // a deal goes to another stage without dragging, and back
    await to('Deals');
    const deal = records().find((r) => r.type === 'deal' && !['won', 'lost'].includes(r.stage)), from = deal.stage, other = from === 'proposal' ? 'lead' : 'proposal';
    for (const [stage, was] of [[other, from], [from, other]]) {
      await button(`Move ${deal.title} to…`, ph).tap();
      assert.equal(props(read(deal.path)).stage, was);
      const menu = ph.getByRole('menu', { name: `Move ${deal.title} to` });
      await menu.waitFor();
      await whole(menu, 'the stage menu');
      await fits('Move a deal');
      await menu.getByRole('menuitemcheckbox', { name: stage, exact: true }).tap();
      await until(`${deal.title} is ${stage} on disk, ${at}`, () => props(read(deal.path)).stage === stage);
    }

    await to('People');
    await button('Ada Brook', pane).first().tap();
    await ph.getByRole('heading', { level: 1, name: 'Ada Brook' }).waitFor();
    await fits('A person');
    await button('Log a contact', ph).tap();
    await fits('Log a contact');
    await button('Cancel', ph).tap();
    await ph.locator('#crm-edit').tap();
    await fits('Edit');
    await button('Cancel', ph).tap();
    await button('CRM', ph.getByRole('article')).tap();

    for (const name of ['Deal', 'Add existing notes…']) {
      await button('New', ph).first().tap();
      await ph.getByRole('menuitem', { name, exact: true }).tap();
      const box = ph.getByRole('dialog', { name: name === 'Deal' ? 'New deal' : 'Add existing notes' });
      await box.waitFor();
      if (name !== 'Deal') { await box.getByRole('searchbox').fill('Harbour menu review'); await box.getByRole('checkbox').first().waitFor(); }
      await whole(box, name);
      await whole(box.locator('button[type=submit]'), `the button of ${name}`);
      await fits(name);
      await button('Cancel', box).tap();
      await box.waitFor({ state: 'detached' });
    }
    await ctx.close();
  }

  // --- the button for the page before, and the CRM from the command palette
  await record('People', 'Ada Brook');
  await button('Open note').click();
  await button('Open in CRM').waitFor();
  await button('Previous page').click();
  await page.getByRole('heading', { level: 1, name: 'Ada Brook' }).waitFor();
  await nav.getByRole('button', { name: 'Home', exact: true }).click();
  await button('Search and run').click();
  await page.getByRole('combobox', { name: 'Search or run anything' }).fill('crm');
  await page.getByRole('option', { name: /^CRM/ }).first().click();
  await page.getByRole('tablist', { name: 'CRM' }).waitFor();

  // --- an empty second vault with its own People database: Set up adds the rest and leaves that file alone
  mkdirSync(join(second, 'CRM/People'), { recursive: true });
  const own = '{"name":"My people","fields":[{"name":"type","type":"select","options":["person"],"default":"person"},{"name":"birthday","type":"date"}]}\n';
  writeFileSync(join(second, 'CRM/People/_database.json'), own);
  await useVault(second);
  await page.reload();
  await button('Notes').first().click();
  await openCrm();
  await button('Set up the CRM').click();
  await page.getByRole('tab', { name: 'Today' }).waitFor();
  await until('the setup card is gone', async () => !(await button('Set up the CRM').count()));
  for (const k of ['Companies', 'Deals', 'Projects', 'Follow-ups']) assert.ok(existsSync(join(second, `CRM/${k}/_database.json`)) && existsSync(join(second, `CRM/${k}/${k}.base`)), k);
  assert.equal(read('CRM/People/_database.json', second), own, 'an own database is left alone');
  assert.deepEqual(defaults('CRM/Deals/_database.json', second), { type: 'deal', stage: 'lead' });

  assert.deepEqual(errors, []);
  console.log('crm e2e: all assertions passed');
} finally {
  clearTimeout(limit);
  await stop();
}
