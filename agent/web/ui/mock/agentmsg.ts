// SPDX-License-Identifier: GPL-3.0-or-later
// Mock of agent messages (docs/NOTES.md 6) for `npm run dev`: an inbox with a report, an open question, an urgent
// alert and some history, the dashboard's endpoints, and POST /api/dev/agentmsg {kind: question|urgent|alert|report|four|text|call, session?, now?}
// — a new message "from an agent" two seconds later (the palette's "Mock: …" commands). Never built.
import type { ServerResponse } from 'node:http';

export type Msg = {
  session?: string; // the live session it came from
  live?: string; tool?: string; // the live call it opened (mock/livecall.ts); a permission request's tool
  id: string; kind: 'alert' | 'question' | 'report'; agent: string; title: string; body?: string; level?: string; options?: string[]; allowText?: boolean; urgent?: boolean; call?: string; callReason?: string;
  state: string; answer?: string; answeredBy?: string; answeredAt?: string; expires?: string; note?: string; device: string; created: string; read: boolean;
};
const REPORT = `## What changed

- **Bulk import**: folders, files and \`.zip\` exports (Notion, Obsidian) land in the vault with their structure.
- **Databases**: inline editing with instant feedback, colored select chips, date pickers.
- Reading view typography and the editor's save indicator.

## Checks

| Step | Result |
|---|---|
| \`npm run check\` | 0 errors |
| \`npm test\` | 330 passed |
| \`npm run build\` | ok |

> [!warning] One thing to look at
> Dropping a real folder from Explorer wasn't exercised in the preview.

Next: wire the phone's offline copy.`;

export function agentMock(publish: (type: string, data?: unknown) => void) {
  const iso = (agoMs: number) => new Date(Date.now() - agoMs).toISOString();
  let seq = 0;
  const id = () => `m${(++seq).toString(16).padStart(3, '0')}${Math.random().toString(16).slice(2, 8)}`;
  let list: Msg[] = [
    { id: id(), kind: 'question', agent: 'Claude Code', title: 'Deploy the notes branch to staging?', body: 'All checks pass on `notes-vault`. Staging currently runs **3.0.0-rc2**; this would replace it.\n\n- 41 files changed\n- no migrations', options: ['Deploy now', 'Wait for review', 'Cancel'], allowText: true,
      state: 'open', expires: new Date(Date.now() + 8 * 60000).toISOString(), device: 'Desk PC', created: iso(2 * 60000), read: false },
    { id: id(), kind: 'question', agent: 'Claude Code', title: 'The database is filling up — stop the import?', body: 'The import wrote **38 GB** in ten minutes and the disk has 4 GB left.', level: 'error', options: ['Stop it', 'Let it run'], allowText: true, urgent: true, call: 'priority',
      callReason: 'You didn’t answer for 2 minutes and the disk will be full in about 5.', state: 'open', expires: new Date(Date.now() + 6 * 60000).toISOString(), device: 'Desk PC', created: iso(4 * 60000), read: false },
    { id: id(), kind: 'question', agent: 'Codex', title: 'Which branch should I release from?', options: ['main', 'release/3.0'], urgent: false, call: 'call', callReason: 'The release window closes tonight.', state: 'expired', expires: iso(26 * 3600000), device: 'Laptop', created: iso(27 * 3600000), read: true },
    { id: id(), kind: 'alert', agent: 'Codex', title: 'The production build is failing', body: 'The nightly build on `main` has failed **3 times in a row**.\n\n```\nerror TS2345: Argument of type \'string\' is not assignable\n```\n\nI stopped retrying.', level: 'error', urgent: true, state: 'done', device: 'Laptop', created: iso(6 * 60000), read: false },
    { id: id(), kind: 'report', agent: 'Claude Code', title: 'Notes UI polish and bulk import', body: REPORT, level: 'success', state: 'done', note: 'Projects/Reading.md', device: 'Desk PC', created: iso(35 * 60000), read: false },
    { id: id(), kind: 'question', agent: 'Claude Code', title: 'Which database should the importer use?', options: ['Tasks', 'A new one'], state: 'answered', answer: 'Tasks', answeredBy: 'Pixel 8', answeredAt: iso(3 * 3600000), expires: iso(2.9 * 3600000), device: 'Desk PC', created: iso(3.1 * 3600000), read: true },
    { id: id(), kind: 'question', agent: 'Codex', title: 'May I delete the old build cache (4.2 GB)?', options: ['Yes', 'No'], state: 'expired', expires: iso(20 * 3600000), device: 'Laptop', created: iso(21 * 3600000), read: true },
    { id: id(), kind: 'alert', agent: 'Backup agent', title: 'Weekly backup finished', body: '128 GB in 14 min. Nothing to do.', level: 'success', state: 'done', device: 'Desk PC', created: iso(2 * 86400000), read: true },
    { id: id(), kind: 'report', agent: 'Codex', title: 'Dependency audit', body: 'Two packages need a major upgrade:\n\n1. `vite` 7 → 8\n2. `typescript` 5.8 → 5.9\n\nNo known vulnerabilities.', level: 'warn', state: 'done', device: 'Laptop', created: iso(4 * 86400000), read: true },
  ];
  if (process.env.ORBIT_MOCK_QUIET) list = [];
  // box: how the live call's mock (mock/livecall.ts) puts messages in and hears what became of them
  const box = {
    id,
    put(m: Msg) { list = [...list.filter((x) => x.id !== m.id), m]; publish('agentmsg', m); },
    find: (mid: string) => list.find((x) => x.id === mid),
    changed: (_m: Msg, _what: 'answered' | 'dismissed' | 'deleted') => {},
  };
  const sorted = () => [...list].sort((a, b) => Date.parse(b.created) - Date.parse(a.created));
  const expire = () => { for (const m of list) if (m.state === 'open' && m.expires && Date.parse(m.expires) <= Date.now()) m.state = 'expired'; };
  const json = (res: ServerResponse, code: number, x: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(x)); return true; };

  function incoming(kind: string, session = '') {
    const base = { id: id(), device: 'Desk PC', created: new Date().toISOString(), read: false, ...(session ? { session } : {}) };
    if (kind === 'call' || kind === 'priority') { // escalate the newest open question (or a new one) into a call
      let t = sorted().find((x) => x.kind === 'question' && x.state === 'open' && !x.call);
      if (!t || session) { t = { ...base, kind: 'question', agent: 'Claude Code', title: 'Can I restart the server now?', options: ['Restart', 'Wait'], allowText: true, state: 'open', expires: new Date(Date.now() + 10 * 60000).toISOString() }; list.push(t); }
      Object.assign(t, { call: kind, urgent: true, callReason: kind === 'priority' ? 'Production is down and you didn’t answer for 2 minutes.' : 'You didn’t answer for 5 minutes and I can’t go on without this.' });
      publish('agentmsg', t);
      return;
    }
    const m: Msg = kind === 'urgent' ? { ...base, kind: 'question', agent: 'Claude Code', title: 'I need you: the migration is half done', body: 'The schema migration stopped at step **4 of 9** and the app is in maintenance mode.\n\nShould I roll back or keep going?', level: 'error', urgent: true, options: ['Roll back', 'Keep going'], allowText: true, state: 'open', expires: new Date(Date.now() + 10 * 60000).toISOString() }
      : kind === 'alert' ? { ...base, kind: 'alert', agent: 'Codex', title: 'Tests are green again', body: 'All **330** tests pass on `notes-vault`.', level: 'success', state: 'done' }
      : kind === 'report' ? { ...base, kind: 'report', agent: 'Claude Code', title: 'Refactor finished', body: REPORT, level: 'success', state: 'done', note: 'Projects/Reading.md' }
      // four answers, and one that only takes typed text
      : kind === 'four' ? { ...base, kind: 'question', agent: 'Claude Code', title: 'Which release channel should 4.2 go to first?', body: 'The build is signed and every check passed. **Beta** reaches about 40 people; **Stable** everyone.', options: ['Beta', 'Stable', 'Internal only', 'Hold it'], state: 'open', expires: new Date(Date.now() + 9 * 60000).toISOString() }
      : kind === 'text' ? { ...base, kind: 'question', agent: 'Codex', title: 'What should the new settings page be called?', body: 'It holds the island and the hotkeys.', options: [], allowText: true, state: 'open', expires: new Date(Date.now() + 5 * 60000).toISOString() }
      : { ...base, kind: 'question', agent: 'Claude Code', title: 'Should I also update the Android app?', body: 'The vault API gained `/import`. The phone could offer **Import** too — about an hour of work.', options: ['Yes, do it', 'Not now'], allowText: true, state: 'open', expires: new Date(Date.now() + 75000).toISOString() };
    list.push(m);
    publish('agentmsg', m);
  }

  const settings = { calls: true, priority: true, bypass: false, pace: 'normal', live: true, questions: 'auto', quiet: { hours: false, from: '22:00', to: '07:00' } as { hours?: boolean; from?: string; to?: string; until?: string },
    muted: ['Backup agent'] as string[], fullPage: true, finishedOnly: false, readNotifications: false, talk: true, content: true, morning: true };
  let morningClosed = false;
  // settingsOut: what GET answers: the stored members, what is quiet now (the pause; the mock keeps no clock for the hours) and who wrote.
  const settingsOut = () => {
    const paused = !!settings.quiet.until && Date.parse(settings.quiet.until) > Date.now();
    if (!paused) delete settings.quiet.until;
    return { ...settings, quietNow: paused, ...(paused ? { quietUntil: settings.quiet.until } : {}), known: [...new Set(sorted().map((m) => m.agent))].slice(0, 20) };
  };
  // live sessions (PROTOCOL 42), as hooks would report them
  const ago = (s: number) => new Date(Date.now() - s * 1000).toISOString();
  let runs = [
    { id: 'orbit-mcp:s1', agent: 'Claude Code', project: 'orbit', state: 'needs', detail: 'Bash: npm run build', source: 'hook', started: ago(1800), updated: ago(20) },
    { id: 'orbit-mcp:s2', agent: 'Claude Code', project: 'site', state: 'working', detail: '', source: 'hook', started: ago(900), updated: ago(60), steps: [
      { at: ago(880), kind: 'prompt', text: 'The header is blank on mobile, find out why and fix it' },
      { at: ago(860), kind: 'tool', tool: 'Grep', text: 'header-bar' },
      { at: ago(840), kind: 'tool', tool: 'Read', text: 'src/components/Bar.svelte' },
      { at: ago(300), kind: 'tool', tool: 'Edit', text: 'src/styles/layout.css' },
      { at: ago(60), kind: 'tool', tool: 'Bash', text: 'npm run test -- header' },
    ] },
    { id: 'orbit-mcp:g1', agent: 'Gemini CLI', project: 'notes', state: 'needs', detail: 'Run rm -rf dist', source: 'hook', started: ago(600), updated: ago(30), steps: [
      { at: ago(590), kind: 'prompt', text: 'Clean the build and rebuild the docs' },
      { at: ago(500), kind: 'tool', tool: 'run_shell_command', text: 'npm run docs' },
    ] },
    { id: 'orbit-mcp:c1', agent: 'Codex', project: 'api', state: 'done', detail: 'Fixed the flaky login test.', source: 'hook', started: ago(5000), updated: ago(1200) },
  ];
  // one that ended, and what one session's page shows (PROTOCOL 62)
  let ended = [{ id: 'orbit-mcp:e1', agent: 'Claude Code', project: 'docs', state: 'ended', detail: 'The guide is written.', source: 'hook', started: ago(9000), updated: ago(4000), steps: [{ at: ago(8900), kind: 'prompt', text: 'Write the setup guide' }] }];
  const prompts: any[] = [{ id: 'p1', session: 'orbit-mcp:s2', text: 'Check the tablet width too', by: 'Pixel 8', state: 'delivered', how: 'live', created: ago(400), updated: ago(390) }];
  const items = [
    { id: 'i1', at: ago(300), kind: 'diff', tool: 'Edit', title: 'src/styles/layout.css', text: '@@ -12,3 +12,4 @@\n .header-bar {\n-  height: 0;\n+  height: 56px;\n+  min-width: 0;\n }', added: 2, removed: 1 },
    { id: 'i2', at: ago(200), kind: 'diff', tool: 'Write', title: '.env', hidden: 'secret', created: true, added: 3 },
    { id: 'i3', at: ago(60), kind: 'output', tool: 'Bash', title: 'npm run test -- header', text: 'Test Files  1 failed (1)\n     Tests  1 failed | 6 passed (7)', failed: true, cut: 1840 },
    { id: 'i4', at: ago(500), kind: 'reply', text: 'The header has no height below 480 px. I’ll fix the layout and run its tests.' },
  ];
  const talkOf = (r: any) => (r.agent !== 'Claude Code' ? { can: false, code: 'agent', text: `${r.agent} has no way for another program to hand a message to its session, so you can only follow it here.` }
    : !settings.talk ? { can: false, code: 'off', text: 'Writing to sessions is off on Desk PC. Turn it on there in Settings, AI agents.' }
    : r.state === 'ended' ? { can: true, how: 'resume', text: 'This session has ended. Your message continues it in the background on Desk PC. What it wants to run is still asked about, and refused when nobody answers.' }
    : { can: true, how: 'live' });
  // Orbit's MCP server (docs/PROTOCOL.md 40): connected, Revoke drops it
  let link: { connected: boolean; addedAt?: string } = { connected: true, addedAt: new Date(Date.now() - 9 * 86400000).toISOString() };
  // agents on other machines (PROTOCOL 46): one paired, a code once asked for
  let remote: any[] = [{ id: 'ra-0123456789ab', name: 'buildbox', host: '100.71.3.9', ring: false, notes: true, addedAt: new Date(Date.now() - 3 * 86400000).toISOString(), lastUsed: new Date(Date.now() - 600000).toISOString() }];
  let remoteCode: any = null;
  // handle: true when it answered. b = the parsed JSON body.
  const handle = function handle(p: string, method: string, b: any, res: ServerResponse): boolean {
    if (p === '/api/agents/remote') return json(res, 200, { agents: remote, code: remoteCode, host: 'desk.tail1234.ts.net', max: 16 });
    if (p === '/api/agents/remote/code') {
      if (method === 'DELETE') { remoteCode = null; return json(res, 200, { ok: true }); }
      remoteCode = { code: 'K7QW2M9X', display: 'K7QW-2M9X', command: 'orbit agent-pair desk.tail1234.ts.net K7QW-2M9X', expiresAt: new Date(Date.now() + 600000).toISOString(), ring: !!b?.ring, notes: !!b?.notes };
      return json(res, 200, remoteCode);
    }
    if (p.startsWith('/api/agents/remote/')) {
      const id = decodeURIComponent(p.slice('/api/agents/remote/'.length)), a = remote.find((x) => x.id === id);
      if (!a) return json(res, 404, { error: 'no such agent machine' });
      if (method === 'DELETE') { remote = remote.filter((x) => x.id !== id); return json(res, 200, { ok: true }); }
      if (typeof b?.ring === 'boolean') a.ring = b.ring;
      if (typeof b?.notes === 'boolean') a.notes = b.notes;
      return json(res, 200, a);
    }
    if (p === '/api/agentlink') {
      if (method === 'DELETE') { link = { connected: false }; publish('agentlink', link); }
      return json(res, 200, link);
    }
    if (p === '/api/dev/agentmsg' && method === 'POST') { setTimeout(() => incoming(String(b?.kind || 'question'), typeof b?.session === 'string' ? b.session : ''), b?.now ? 0 : 2000); return json(res, 200, { ok: true }); }
    if (p === '/api/agent/settings') {
      if (method === 'PUT') { if (typeof b?.calls === 'boolean') settings.calls = b.calls; if (typeof b?.priority === 'boolean') settings.priority = b.priority; if (typeof b?.bypass === 'boolean') settings.bypass = b.bypass; if (b?.pace === 'rarely' || b?.pace === 'normal' || b?.pace === 'often') settings.pace = b.pace; if (b?.questions === 'auto' || b?.questions === 'orbit') settings.questions = b.questions; if (!settings.calls) settings.priority = false;
        if (b?.quiet && typeof b.quiet === 'object') settings.quiet = { hours: b.quiet.hours === true, from: b.quiet.from || '22:00', to: b.quiet.to || '07:00', ...(b.quiet.until ? { until: b.quiet.until } : {}) };
        if (Array.isArray(b?.muted)) settings.muted = b.muted.filter((n: unknown) => typeof n === 'string'); if (typeof b?.fullPage === 'boolean') settings.fullPage = b.fullPage;
        if (typeof b?.finishedOnly === 'boolean') settings.finishedOnly = b.finishedOnly;
        if (typeof b?.morning === 'boolean') settings.morning = b.morning;
        if (typeof b?.live === 'boolean') settings.live = b.live;
        if (typeof b?.readNotifications === 'boolean') settings.readNotifications = b.readNotifications;
        if (typeof b?.talk === 'boolean') settings.talk = b.talk; if (typeof b?.content === 'boolean') settings.content = b.content; }
      return json(res, 200, settingsOut());
    }
    if (p === '/api/agent/morning/seen') { if (b?.close) morningClosed = true; return json(res, 200, { ok: true }); }
    if (p === '/api/agent/morning') { // PROTOCOL 63: today's Morning card
      if (morningClosed || !settings.morning) return json(res, 200, { lines: [] });
      const line = (kind: string, m: Msg) => ({ kind, id: m.id, agent: m.agent, title: m.title, at: m.created });
      const pick = (kind: Msg['kind'], state: string) => sorted().find((m) => m.kind === kind && m.state === state);
      const lines = [['waiting', pick('question', 'open')], ['failed', pick('alert', 'done')], ['finished', pick('report', 'done')]].flatMap(([k, m]) => (m ? [line(k as string, m as Msg)] : []));
      return json(res, 200, { title: 'Overnight: 1 waits for you, 1 failed, 2 finished', at: iso(0), lines: [...lines, { kind: 'finished', session: 'orbit-mcp:c1', agent: 'Codex', title: 'Fixed the flaky login test.', project: 'api', at: iso(3600000) }] });
    }
    if (p === '/api/agent/prompts' && method === 'POST') { // PROTOCOL 62
      const m = { id: id(), session: b.session, text: String(b.text), by: 'Desk PC', state: 'waiting', how: b.resume ? 'resume' : 'live', created: ago(0), updated: ago(0) };
      prompts.push(m);
      const step = (ms: number, x: object) => setTimeout(() => { if (m.state !== 'cancelled') Object.assign(m, x); publish('agenttalk', { session: m.session }); }, ms);
      step(1500, { state: 'sent' }); step(3000, { state: 'delivered' });
      return json(res, 200, m);
    }
    if (p.startsWith('/api/agent/prompts/') && method === 'DELETE') {
      const m = prompts.find((x) => x.id === decodeURIComponent(p.slice('/api/agent/prompts/'.length)));
      if (!m) return json(res, 404, { error: 'that message isn’t there any more' });
      m.state = 'cancelled';
      return json(res, 200, { ok: true });
    }
    if (p.startsWith('/api/agent/sessions/') && method === 'GET') {
      const sid = decodeURIComponent(p.slice('/api/agent/sessions/'.length)), r = [...runs, ...ended].find((x) => x.id === sid);
      if (!r) return json(res, 404, { error: 'that session isn’t there any more' });
      return json(res, 200, { session: r, ended: r.state === 'ended', content: settings.content, items: settings.content && sid.endsWith('s2') ? items : [], prompts: prompts.filter((x) => x.session === sid), talk: talkOf(r) });
    }
    if (p.startsWith('/api/agent/sessions')) { // PROTOCOL 42: "Running now"
      if (method === 'DELETE') { const id = decodeURIComponent(p.slice('/api/agent/sessions/'.length)); runs = runs.filter((r) => r.id !== id); ended = ended.filter((r) => r.id !== id); publish('agentsessions', runs); return json(res, 200, { ok: true }); }
      return json(res, 200, { sessions: runs, ended });
    }
    if (!p.startsWith('/api/agent/messages')) return false;
    expire();
    const rest = p.slice('/api/agent/messages'.length);
    if (rest === '' && method === 'GET') return json(res, 200, { messages: sorted(), unread: list.filter((m) => !m.read).length });
    if (rest === '' && method === 'DELETE') { list = list.filter((m) => m.kind === 'question' && m.state === 'open'); publish('agentmsg', null); return json(res, 200, { ok: true }); }
    if (rest === '/read' && method === 'POST') { const ids: string[] | undefined = Array.isArray(b?.ids) && b.ids.length ? b.ids : undefined; for (const m of list) if (!ids || ids.includes(m.id)) m.read = true; publish('agentmsg', null); return json(res, 200, { ok: true }); }
    const mm = /^\/([^/]+)(\/answer|\/dismiss)?$/.exec(rest);
    const m = mm && list.find((x) => x.id === decodeURIComponent(mm[1]));
    if (!mm || !m) return json(res, 404, { error: 'no such message' });
    if (!mm[2] && method === 'DELETE') { list = list.filter((x) => x !== m); publish('agentmsg', null); box.changed(m, 'deleted'); return json(res, 200, { ok: true }); }
    if (mm[2] === '/answer' && method === 'POST') {
      const a = String(b?.answer ?? '').trim();
      if (m.kind !== 'question') return json(res, 409, { error: 'only questions take an answer' });
      if (m.state !== 'open') return json(res, 409, { error: `this question is ${m.state}` });
      if (!a || (!m.allowText && !(m.options || []).includes(a))) return json(res, 409, { error: 'choose one of the answers' });
      Object.assign(m, { urgent: !!m.urgent && !m.call, state: 'answered', answer: a, answeredBy: 'Desk PC', answeredAt: new Date().toISOString(), read: true });
      publish('agentmsg', m);
      box.changed(m, 'answered');
      return json(res, 200, m);
    }
    if (mm[2] === '/dismiss' && method === 'POST') {
      if (m.kind === 'question' && m.state === 'open') Object.assign(m, { state: 'dismissed', answeredBy: 'Desk PC', answeredAt: new Date().toISOString() });
      m.read = true;
      publish('agentmsg', m);
      box.changed(m, 'dismissed');
      return json(res, 200, m);
    }
    return json(res, 404, { error: 'not found' });
  };
  return Object.assign(handle, { link: () => link, box });
}
