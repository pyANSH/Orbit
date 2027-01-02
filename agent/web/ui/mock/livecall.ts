// SPDX-License-Identifier: GPL-3.0-or-later
// Mock of live calls for `npm run dev`: one scripted call between an agent and the user. ORBIT_MOCK_LIVE=ring starts
// with a ringing call, =quiet with one that came without ringing, =voice with one a phone already talks on. The agent
// answers every line, offers answers, and after the second line asks for a permission that only its own page answers.
// POST /api/dev/livecall {do: start|quiet|voice|say|flood|phone, text?, options?} drives it by hand. Never built.
import type { ServerResponse } from 'node:http';
import type { agentMock, Msg } from './agentmsg.ts';

type Line = { seq: number; from: 'agent' | 'user'; text: string; options?: string[]; by?: string; spoken?: boolean; heard?: boolean; at: string };
type Call = {
  id: string; agent: string; topic: string; reason: string; device: string; project: string; state: 'ringing' | 'live' | 'text' | 'ended'; endReason?: string; quiet: boolean;
  voiceBy?: string; voiceName?: string; started: string; joined?: string; ended?: string; rev: number; lines: Line[]; doing?: { state: string; tool?: string; text?: string }; pending?: { id: string; title: string }; speech: boolean; msg: string;
};
const PC = 'Desk PC', PHONE = { voiceBy: 'android-77a0', voiceName: 'Pixel 8' };
const SCRIPT: { text: string; options?: string[] }[] = [
  { text: 'Good. I’ll keep the old layout for phones and change the tablet one first. Should I run the browser tests after that?', options: ['Run them', 'Skip them'] },
  { text: 'I’m on it. I need your permission for one command, please look at it.' },
];

export function liveCallMock(publish: (type: string, data?: unknown) => void, box: ReturnType<typeof agentMock>['box']) {
  const iso = () => new Date().toISOString();
  const json = (res: ServerResponse, code: number, x: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(x)); return true; };
  let call: Call | null = null, n = 0, said = 0;
  let cids = new Map<string, number>();
  const waits = new Set<() => void>();

  const view = (c: Call, newest = 0) => {
    const lines = newest ? c.lines.slice(-newest) : c.lines;
    return { ...c, lines, first: lines[0]?.seq || 0, last: c.lines.at(-1)?.seq || 0 };
  };
  const news = () => {
    if (!call) return;
    call.rev++;
    publish('livecall', view(call, 30));
    for (const w of [...waits]) w();
  };
  const add = (l: Omit<Line, 'seq' | 'at'>) => { const seq = (call!.lines.at(-1)?.seq || 0) + 1; call!.lines.push({ seq, at: iso(), ...l }); return seq; };
  const opening = () => call && box.find(call.msg);

  function start(how: string) {
    const quiet = how === 'quiet', id = `live${++n}`, text = 'I found why the header is blank on tablets. May I change the layout file?', options = ['Yes, go on', 'Explain first'];
    const m: Msg = { id: box.id(), kind: 'question', agent: 'Claude Code', title: text, options, allowText: true, urgent: !quiet, call: quiet ? '' : 'call', state: 'open', live: id, device: PC, created: iso(), read: false };
    call = { id, agent: 'Claude Code', topic: 'The blank header on tablets', reason: 'I want to settle the layout with you while I fix it.', device: PC, project: 'site', state: 'ringing', quiet, started: iso(), rev: 0, lines: [],
      doing: { state: 'working', tool: 'Read', text: 'src/styles/layout.css' }, speech: false, msg: m.id };
    cids = new Map(); said = 0;
    add({ from: 'agent', text, options });
    box.put(m);
    if (how === 'voice') join(PHONE);
    else news();
  }
  // answered: the first join, here or on a phone: nothing rings any more
  function join(voice?: typeof PHONE) {
    if (!call) return;
    if (voice) Object.assign(call, voice, { state: 'live' });
    else if (call.state === 'ringing') call.state = 'text';
    call.joined ??= iso();
    const m = opening();
    if (m?.state === 'open') box.put({ ...m, state: 'answered', urgent: false, answeredBy: voice ? voice.voiceName : PC, answeredAt: iso(), read: true });
    news();
  }
  function end(why: string) {
    if (!call || call.state === 'ended') return;
    const rang = call.state === 'ringing';
    Object.assign(call, { state: 'ended', endReason: why, ended: iso(), doing: undefined, pending: undefined });
    const m = opening();
    if (rang && m?.state === 'open') box.put({ ...m, state: 'dismissed', urgent: false, answeredBy: PC, answeredAt: iso(), read: true });
    news();
  }
  // userLine: the agent reads it a moment later, and answers from the script
  function userLine(text: string, o: { by?: string; spoken?: boolean } = {}) {
    if (call!.state === 'ringing') join();
    const seq = add({ from: 'user', text, by: o.by || PC, spoken: o.spoken, heard: false }), c = call!, turn = said++;
    news();
    setTimeout(() => {
      if (call !== c || c.state === 'ended') return;
      for (const l of c.lines) if (l.from === 'user') l.heard = true;
      c.doing = { state: 'working', tool: 'Edit', text: 'src/styles/layout.css' };
      news();
    }, 500);
    setTimeout(() => {
      if (call !== c || c.state === 'ended') return;
      if (turn === 1) {
        const p: Msg = { id: box.id(), kind: 'question', agent: c.agent, title: 'Run npm run e2e?', body: '```\nnpm run e2e -- header\n```', tool: 'Bash', options: ['Allow', 'Deny'], allowText: false, state: 'open', expires: new Date(Date.now() + 10 * 60000).toISOString(), device: PC, created: iso(), read: true };
        box.put(p);
        c.pending = { id: p.id, title: p.title };
        c.doing = { state: 'needs' };
      }
      const s = SCRIPT[turn] || { text: c.pending ? 'I heard you, but that command still needs your tap.' : `Understood: “${text.slice(0, 200)}”. I’ll take that into account.` };
      add({ from: 'agent', ...s });
      news();
    }, 1200);
    return seq;
  }
  box.changed = (m, what) => {
    if (!call || call.state === 'ended') return;
    if (m.id === call.pending?.id) { call.pending = undefined; call.doing = { state: 'working', tool: 'Bash', text: 'npm run e2e -- header' }; news(); }
    else if (m.id === call.msg && call.state === 'ringing') { if (what === 'answered') userLine(m.answer || ''); else end('user'); }
  };
  const first = process.env.ORBIT_MOCK_LIVE;
  if (first) start(first);

  return function handle(p: string, method: string, url: URL, b: any, res: ServerResponse): boolean {
    if (p === '/api/dev/livecall' && method === 'POST') {
      if (['start', 'quiet', 'voice'].includes(b?.do)) { setTimeout(() => start(b.do), b.now ? 0 : 2000); return json(res, 200, { ok: true }); }
      if (!call || call.state === 'ended') return json(res, 409, { error: 'no call is open' });
      if (b?.do === 'phone') join(PHONE);
      else if (b?.do === 'flood') { for (let i = 1; i <= 60; i++) add({ from: 'agent', text: `Line ${i} of many` }); news(); }
      else { add({ from: 'agent', text: String(b?.text || 'Still working on it.'), ...(Array.isArray(b?.options) ? { options: b.options } : {}) }); news(); }
      return json(res, 200, { ok: true });
    }
    if (p !== '/api/agent/live' && !p.startsWith('/api/agent/live/')) return false;
    if (p === '/api/agent/live') return json(res, 200, { call: call && (!call.ended || Date.now() - Date.parse(call.ended) < 600000) ? view(call) : null });
    const [id, what = ''] = p.slice('/api/agent/live/'.length).split('/').map(decodeURIComponent);
    if (!call || call.id !== id) return json(res, 404, { error: 'no such call' });
    const c = call;
    if (!what && method === 'GET') {
      const rev = Number(url.searchParams.get('rev')) || 0, wait = Math.min(25, Number(url.searchParams.get('wait')) || 0);
      if (!wait || c.rev > rev) return json(res, 200, view(c));
      const done = () => { clearTimeout(t); waits.delete(done); json(res, 200, view(c)); };
      const t = setTimeout(done, wait * 1000);
      waits.add(done);
      return true;
    }
    if (method !== 'POST') return json(res, 405, { error: 'method not allowed' });
    if (what === 'end') { end('user'); return json(res, 200, view(c)); }
    if (c.state === 'ended') return json(res, 409, { error: 'this call has ended' });
    if (what === 'join') { join(b?.mode === 'voice' ? PHONE : undefined); return json(res, 200, view(c)); }
    if (what === 'lines') {
      const text = String(b?.text ?? '').trim(), cid = String(b?.cid ?? '');
      if (!cid || cid.length > 64) return json(res, 400, { error: 'cid is missing' });
      if (!text || text.length > 4000) return json(res, 400, { error: text ? 'at most 4000 characters' : 'say something' });
      if (!cids.has(cid)) cids.set(cid, userLine(text));
      return json(res, 200, { ok: true, seq: cids.get(cid) });
    }
    return json(res, 404, { error: 'not found' });
  };
}
