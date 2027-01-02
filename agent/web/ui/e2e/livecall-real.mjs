// SPDX-License-Identifier: GPL-3.0-or-later
// The live call in the real program's own dashboard: the built Orbithread, `orbit mcp` and `orbit hook` as the agent,
// a paired phone over the home network's TLS and a real browser. Started by livecall-real.sh only, which gives it a
// network of its own; ORBIT_E2E_BIN is the binary, ORBIT_E2E_DIR a folder to throw away.
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { createHash, randomBytes, X509Certificate } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { request } from 'node:https';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { chromium } from 'playwright';

const bin = process.env.ORBIT_E2E_BIN, dir = process.env.ORBIT_E2E_DIR;
assert.ok(bin && dir, 'run e2e/livecall-real.sh');
const port = 27800, lan = 27801, ip = '192.168.77.1';
const sub = (p) => { const d = join(dir, p); mkdirSync(d, { recursive: true, mode: 0o700 }); return d; };
const proj = sub('home/site'), shim = sub('shim'), opened = join(dir, 'opened-url');
// the "browser" Orbithread opens its window in: it only notes the address
writeFileSync(join(shim, 'chromium'), `#!/bin/sh\necho "$1" > ${opened}\n`);
chmodSync(join(shim, 'chromium'), 0o755);
const env = { PATH: `${shim}:/usr/bin:/bin`, HOME: sub('home'), TMPDIR: sub('tmp'), XDG_DATA_HOME: sub('data'), XDG_CONFIG_HOME: sub('cfg'), XDG_RUNTIME_DIR: sub('run') };

const hash = (t) => createHash('sha256').update(t).digest('hex');
const phoneToken = randomBytes(24).toString('hex'), agentToken = 'orbx_' + randomBytes(32).toString('hex').slice(0, 43);
const perms = Object.fromEntries(['notify'].map((p) => [p, 'allow']));
const cfgFile = join(sub('data/orbit'), 'config.json');
writeFileSync(cfgFile, JSON.stringify({ id: 'e2e', name: 'Desk', kind: 'desktop', port,
  devices: [{ id: 'pixel', name: 'Pixel', kind: 'phone', nodeId: 'lan:pixel', tokenHash: hash(phoneToken), perms, pairedAt: new Date().toISOString() }],
  lan: { enabled: true, anyNetwork: true, port: lan },
  agentLink: { token: hash(agentToken), addedAt: new Date().toISOString() }, agentCalls: { pace: 'often' } }), { mode: 0o600 });
writeFileSync(join(sub('cfg/orbit'), 'mcp.json'), JSON.stringify({ token: agentToken }), { mode: 0o600 });

const children = [];
let log = '', browser, code = 1, passed = 0;
const ok = (what) => { passed++; console.log(`ok   ${what}`); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function until(what, fn) {
  for (let i = 0; i < 200; i++) { const v = await fn(); if (v) return v; await sleep(100); }
  throw new Error(`${what} didn't come`);
}

// ---- the phone ------------------------------------------------------------------------------------------------------
// It trusts this PC's own certificate and no other, as the app does after pairing. The certificate names no address.
const crt = join(cfgFile, '..', 'tls.crt');
const phone = (method, path, body, token = phoneToken) => new Promise((done) => {
  if (!existsSync(crt)) { done({ status: 0, body: 'no certificate yet' }); return; }
  const ca = readFileSync(crt);
  const pinned = (_host, cert) => (cert.raw.equals(new X509Certificate(ca).raw) ? undefined : new Error('not the certificate of this PC'));
  const r = request({ host: ip, port: lan, method, path, ca, checkServerIdentity: pinned, headers: token ? { Authorization: `Bearer ${token}` } : {} }, (res) => {
    let b = ''; res.on('data', (d) => { b += d; });
    res.on('end', () => { let json; try { json = JSON.parse(b); } catch { /* text */ } done({ status: res.statusCode, json, body: b }); });
  });
  r.on('error', (e) => done({ status: 0, body: String(e) }));
  r.end(body ? JSON.stringify(body) : undefined);
});

// ---- the agents -----------------------------------------------------------------------------------------------------
// An agent is a process with `orbit mcp` as its child. own: this one; else a shell of its own, so it has its own pid.
function agent(name, own) {
  const p = own ? spawn(bin, ['mcp'], { env, cwd: proj, stdio: ['pipe', 'pipe', 'inherit'] })
    : spawn('/bin/sh', ['-c', `"${bin}" mcp; true`], { env, cwd: proj, stdio: ['pipe', 'pipe', 'inherit'], detached: true });
  children.push(p);
  const waiting = new Map();
  createInterface({ input: p.stdout }).on('line', (l) => { const m = JSON.parse(l); waiting.get(m.id)?.(m); waiting.delete(m.id); });
  let id = 0;
  const rpc = (method, params) => new Promise((done) => { const n = id++; waiting.set(n, done); p.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: n, method, params }) + '\n'); });
  const ready = rpc('initialize', { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name, version: '1.0.0' } });
  return { p, tool: async (tool, args) => {
    await ready;
    const m = await rpc('tools/call', { name: tool, arguments: args });
    return { text: (m.result?.content ?? []).map((c) => c.text).join('\n') || JSON.stringify(m.error), error: !!m.result?.isError || !!m.error };
  } };
}
const hook = (event) => {
  const r = spawnSync(bin, ['hook'], { env, cwd: proj, input: JSON.stringify({ session_id: 's1', cwd: proj, ...event }), encoding: 'utf8', timeout: 30000 });
  assert.equal(r.status, 0, `hook: ${r.stderr}`);
  return r.stdout;
};

try {
  const orbit = spawn(bin, ['--dry-run', '--config', cfgFile], { env: { ...env, DISPLAY: ':99' }, cwd: dir, stdio: ['ignore', 'pipe', 'pipe'] });
  children.push(orbit);
  orbit.stdout.on('data', (d) => { log += d; });
  orbit.stderr.on('data', (d) => { log += d; });
  await until('Orbithread', async () => (await phone('POST', '/api/report', { id: 'pixel', name: 'Pixel', kind: 'phone', liveCalls: true })).status === 200);

  // a second start of a running Orbithread shows its window, as a click on its icon does
  await sleep(500);
  if (!existsSync(opened)) spawnSync(bin, ['--dry-run', '--config', cfgFile], { env: { ...env, DISPLAY: ':99' }, cwd: dir, timeout: 20000 });
  const url = await until('the dashboard window', () => existsSync(opened) && readFileSync(opened, 'utf8').trim().replace(/^--app=/, ''));
  assert.match(url, /^http:\/\/(127\.0\.0\.1|localhost):\d+\/.*#launch=/);

  browser = await chromium.launch();
  const page = await (await browser.newContext({ viewport: { width: 1100, height: 900 } })).newPage();
  page.setDefaultTimeout(15000);
  const thrown = [];
  page.on('pageerror', (e) => thrown.push(String(e)));
  await page.goto(url);
  await page.locator('.board').waitFor();
  const card = page.locator('.board').getByRole('region', { name: /^Live call with / });
  const field = card.getByRole('textbox', { name: /^Say something to / });

  const claude = agent('claude-code', true);
  hook({ hook_event_name: 'UserPromptSubmit', prompt: 'fix the login page' });
  const opened1 = claude.tool('live_call', { topic: 'Login page', opening: 'I start on the login page. Google or email first?', reason: 'Two choices', options: ['Google', 'Email'] });
  await card.getByText('Ringing your phone').waitFor();
  await card.getByText('Google or email first?').waitFor();
  // a call that comes in while the window is open may take the screen too: back to the board
  const dialog = page.locator('.ap');
  if (await dialog.waitFor({ timeout: 2000 }).then(() => true, () => false)) {
    await page.keyboard.press('Escape');
    await dialog.waitFor({ state: 'detached' });
  }
  ok('the real dashboard shows a ringing call');

  // anybody without a token, or with a wrong one, gets nothing (few tries: ten lock the address out)
  const first = await phone('GET', '/api/agent/live');
  assert.equal(first.status, 200);
  const cid = first.json.call.id;
  for (const [m, p, b] of [['GET', '/api/agent/live'], ['GET', `/api/agent/live/${cid}`], ['POST', `/api/agent/live/${cid}/join`, { mode: 'voice' }],
    ['POST', `/api/agent/live/${cid}/lines`, { cid: 'x', text: 'intruder' }], ['POST', `/api/agent/live/${cid}/end`, {}]]) {
    assert.equal((await phone(m, p, b, 'wrong')).status, 401, `${m} ${p}`);
  }
  assert.equal((await phone('GET', '/api/agent/live', undefined, '')).status, 401);
  ok('no live route answers without a pairing');

  await card.getByRole('button', { name: 'Google', exact: true }).click();
  const a = await opened1;
  assert.ok(!a.error && a.text.includes('text chat') && a.text.includes('Google'), a.text);
  await card.getByText('Text chat').waitFor();
  ok('a button on the real dashboard joins and reaches the agent');

  const second = agent('codex', false);
  const refused = await second.tool('live_call', { topic: 'Other', opening: 'Me too?', reason: 'x' });
  assert.match(refused.text, /one at a time/i);
  ok('a second agent is refused');

  // what the agent does now, from its own hooks; a typed line reaches it in the middle of work
  hook({ hook_event_name: 'PreToolUse', tool_name: 'Bash', tool_input: { command: 'npm run build' } });
  hook({ hook_event_name: 'PostToolUse', tool_name: 'Bash', tool_input: { command: 'npm run build' }, tool_response: { stdout: 'ok' } });
  await card.locator('.doing').getByText(/Working · Bash/).waitFor();
  ok('the card says what the agent does');
  await field.fill('Make the button blue please');
  await field.press('Enter');
  await card.locator('.line.user').getByText('Make the button blue please').waitFor();
  const context = hook({ hook_event_name: 'PostToolUse', tool_name: 'Bash', tool_input: { command: 'ls' }, tool_response: { stdout: 'a' } });
  assert.ok(context.includes('additionalContext') && context.includes('Make the button blue please'), context);
  const again = await claude.tool('call_listen', { call_id: cid, wait: 1 });
  assert.ok(!again.text.includes('button blue'), again.text);
  ok('typed during work: once, as context');

  const said = await claude.tool('call_say', { call_id: cid, text: 'Blue it is. Anything else?' });
  assert.ok(!said.error, said.text);
  await card.getByText('Blue it is. Anything else?').waitFor();
  const view = await phone('GET', `/api/agent/live/${cid}`);
  assert.equal(view.status, 200, view.body);
  const seen = view.json.lines.map((l) => [l.seq, l.from, l.text]);
  const shown = await card.locator('.line').evaluateAll((l) => l.map((e) => Number(e.dataset.seq)));
  assert.deepEqual(shown, seen.map((l) => l[0]), 'the dashboard and the phone see different lines');
  assert.deepEqual(seen.map((l) => l[1]), ['agent', 'user', 'user', 'agent']);
  ok('phone and dashboard see the same lines in order');

  // the phone takes the voice, then goes on Do Not Disturb in the middle of the call
  assert.equal((await phone('POST', `/api/agent/live/${cid}/join`, { mode: 'voice' })).json.state, 'live');
  await card.getByText('Talking on Pixel').waitFor();
  assert.equal((await phone('POST', `/api/agent/live/${cid}/mode`, { mode: 'text', why: 'dnd' })).json.state, 'text');
  await card.getByText('Text chat').waitFor();
  const told = await claude.tool('call_say', { call_id: cid, text: 'I will write from here.' });
  assert.match(told.text, /text chat.*Do Not Disturb/s);
  ok('Do Not Disturb during the call is text at once, and the agent is told');

  const long = await claude.tool('call_say', { call_id: cid, text: 'x'.repeat(1001) });
  assert.match(long.text, /short|1000|long/i);
  const huge = await phone('POST', `/api/agent/live/${cid}/lines`, { cid: 'huge', text: 'y'.repeat(4001) });
  assert.equal(huge.status, 400, huge.body);
  assert.equal((await phone('GET', `/api/agent/live/${cid}`)).json.lines.length, 5);
  ok('too long a line is refused with a reason');

  await card.getByRole('button', { name: 'End', exact: true }).click();
  await card.getByText('Ended: you hung up').waitFor();
  const late = await phone('POST', `/api/agent/live/${cid}/lines`, { cid: 'late', text: 'too late' });
  assert.equal(late.status, 409, late.body);
  const after = await claude.tool('call_say', { call_id: cid, text: 'Hello?' });
  assert.match(after.text, /Not said.*ended/s);
  ok('End ends it, later lines are refused');

  // an agent that dies ends its call
  await card.getByRole('button', { name: 'Close' }).click();
  const doomed = second.tool('live_call', { topic: 'Doomed', opening: 'Still there?', reason: 'x' });
  // a call that comes in while the window is open takes the screen, over the card on the board
  const full = page.locator('.ap').getByRole('region', { name: /^Live call with / });
  await full.getByText('Ringing your phone').waitFor();
  await full.getByRole('textbox').fill('yes');
  await full.getByRole('textbox').press('Enter');
  await full.getByText('Text chat').waitFor();
  await doomed;
  process.kill(-second.p.pid, 'SIGKILL');
  await full.getByText(/Ended: .*isn’t running anymore/).waitFor({ timeout: 20000 });
  ok('a dead agent ends its call and the dashboard says so');

  // calls switched off on this PC: the opening is an ordinary question, nothing rings as a live call
  await page.goto(url.replace(/#.*/, '') );
  const off = await page.evaluate(async () => (await fetch('/api/agent/settings', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ live: false }) })).status);
  assert.equal(off, 200);
  const no = await claude.tool('live_call', { topic: 'Off', opening: 'Can you hear me?', reason: 'x' });
  assert.match(no.text, /switched off live calls/);
  assert.equal((await phone('GET', '/api/agent/live')).json.call?.state === 'ringing', false);
  ok('the Live calls setting refuses on the real program');

  assert.deepEqual(thrown, [], 'errors in the page');
  for (const f of readdirSync(dir, { recursive: true, withFileTypes: true }).filter((f) => f.isFile())) {
    const text = readFileSync(join(f.parentPath, f.name), 'utf8');
    for (const s of ['Make the button blue please', 'Blue it is. Anything else?']) assert.ok(!text.includes(s), `${f.name} keeps "${s}"`);
  }
  assert.ok(!log.includes('button blue') && !log.includes('Blue it is'), 'the log has words of the call');
  ok('no words on disk or in the log');
  console.log(`${passed} passed`);
  code = 0;
} catch (e) {
  console.log(`FAIL ${e.stack}\n--- Orbithread's log\n${log.slice(-4000)}`);
  const page = browser?.contexts().at(-1)?.pages()[0];
  if (page) console.log((await page.locator('body').innerText().catch(() => '')).slice(0, 2000));
} finally {
  await browser?.close();
  for (const c of children) c.kill('SIGKILL');
}
process.exit(code);
