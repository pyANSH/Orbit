// SPDX-License-Identifier: GPL-3.0-or-later
// Dev-only mock agent for `npm run dev`: serves the demo data of the Go agent's --demo mode (registry/demo.go,
// server/demo.go) and a live /api/events stream, so the UI can be designed without Orbit.exe. Never built.
// ?ring=1 on the page URL rings Pixel 8 after 3 s (GET /api/demo/ring does the same).
import { crc32, deflateSync } from 'node:zlib';
import type { Plugin } from 'vite';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { voiceUi } from './voiceui.ts';
import { vaultMock } from './vault.ts'; // docs/NOTES.md 3
import { agentMock } from './agentmsg.ts'; // docs/NOTES.md 6
import { liveCallMock } from './livecall.ts'; // ORBIT_MOCK_LIVE=ring, quiet or voice starts with a live call
import { meetingsMock } from './meetings.ts'; // the Meetings page (PROTOCOL 49.9)
import { shareMock } from './sharemouse.ts'; // Shared mouse and keyboard (SHARE-CONTRACT 2)
import { phoneControlMock } from './phonecontrol.ts'; // how this PC controls each phone (CTRL-CONTRACT 3)
import { codingMock } from './coding.ts'; // Coding mode (PROTOCOL 53)
import { commandsMock } from './commands.ts'; // Commands (PROTOCOL 57)
import { homeMock } from './home.ts'; // Home: smart devices and cameras (PROTOCOL 54)
import { homePageMock } from './homepage.ts'; // the window's first page: routines, device scenes for screenshots
import { lookMock } from './look.ts'; // how this PC looks (PROTOCOL 69)
import { MOCK_QR, connections, demo, scene, setupMock, type Dev } from './demo.ts';
import { islandExtensionsMock } from './islandExtensions.ts';
import { settingsFileMock } from './settingsfile.ts';
import { readFileSync } from 'node:fs';
const featuresData = JSON.parse(readFileSync(new URL('../src/lib/shared/features.json', import.meta.url), 'utf8')); // Settings → Features


export function orbitMock(): Plugin {
  const st = demo();
  if (process.env.ORBIT_MOCK_QUIET) st.notifs = [];
  // ORBIT_MOCK_PHONE_OFF=1: the second phone turned Orbit off (PROTOCOL 11.1): offline, Off, nothing to ring
  // The board's "Set up Orbit" bar (docs/ONBOARDING.md 5): ORBIT_MOCK_BAR=new (setup done, the bar from the start), half
  // (five features decided), later (put away: the count chip), done (finished). Unset: first-run setup, then the bar.
  const mb = process.env.ORBIT_MOCK_BAR || '';
  if (mb) Object.assign(st.config as Record<string, unknown>, { onboarded: true, ...(mb === 'new' ? {} : { setupBar: mb === 'done' ? { done: true } : mb === 'later' ? { later: true, seen: ['find', 'clipboard'] } : { seen: ['find', 'clipboard', 'files', 'notifications', 'calls'] } }) });
  if (process.env.ORBIT_MOCK_PHONE_OFF === '1') for (const d of st.devices as any[]) if (d.id === 'android-9b1c4e7f20a35d68') Object.assign(d, { online: false, off: true, battery: undefined, actions: [] });
  const glass = { style: 'off', rest: 'clear', hideTaskbar: true, light: false, takeKeys: false, notices: process.env.ORBIT_MOCK_GLASS === 'denied' ? 'denied' : process.env.ORBIT_MOCK_GLASS === 'store' ? 'unavailable' : 'allowed' }; // Settings → Glass shell
  const subs = new Set<ServerResponse>();
  const send = (res: ServerResponse, type: string, data: unknown) => res.write(`event: ${type}\ndata: ${JSON.stringify(data)}\n\n`);
  const publish = (type: string, data: unknown) => { for (const r of subs) send(r, type, data); };
  // Coding mode (PROTOCOL 53) on the mock's own PC while its feature is on: its status and its two actions
  const withCoding = (d: Dev): Dev => {
    const c = d.id === st.selfId ? coding.device(!featOff.has('coding')) : null;
    const e = d.id === st.selfId ? { ...d, ...page.self() } : d; // the routine coming up here (PROTOCOL 26.6)
    return c ? { ...e, codingMode: c.codingMode, actions: [...(e.actions || []), ...c.extra] } : e;
  };
  const devices = () => ({ self: st.selfId, devices: st.devices.filter((d) => !d.hidden).map(withCoding), time: new Date().toISOString() });
  const pubDevices = () => publish('devices', devices());
  const looks = lookMock((l) => { (st.devices.find((d) => d.id === st.selfId) as any).look = l; }, (id) => find(id) as any); // mock/look.ts
  const page = homePageMock(st, () => pubDevices()); // mock/homepage.ts
  const vm = vaultMock(publish); // Orbit Notes (docs/NOTES.md 3)
  const am = agentMock(publish); // agent messages (docs/NOTES.md 6)
  const lcm = liveCallMock(publish, am.box); // a live call with an agent
  const meetm = meetingsMock(vm.store, vm.changed); // the Meetings page (PROTOCOL 49.9): made-up meetings in the mock vault
  const setup = setupMock(st, () => pubDevices());
  const find = (id: string) => st.devices.find((d) => d.id === id);
  // camera viewers (PROTOCOL 29.3) per phone; camRec = one 20.6 record ("OV" · type · flags · u32 length · payload)
  const camSubs = new Map<string, Set<ServerResponse>>();
  const camRec = (type: number, payload: Buffer) => { const h = Buffer.from([79, 86, type, 0, 0, 0, 0, 0]); h.writeUInt32BE(payload.length, 4); return Buffer.concat([h, payload]); };

  // a little life: battery drifts, media position resamples
  setInterval(() => {
    const lap = find('5e6f7a8b9c0d1e2f');
    if (lap?.battery) lap.battery.level = Math.min(100, lap.battery.level + 1);
    pubDevices();
  }, 15000).unref();

  function act(d: Dev, a: string, body: any) {
    const id = body.actionId || Math.random().toString(16).slice(2);
    publish('action', { actionId: id, device: d.id, action: a, state: 'pending' });
    let msg = `${d.name} · ${a}`, undoUntil: string | undefined;
    setTimeout(() => {
      if (a === 'wake') { setTimeout(() => { d.online = true; d.lastSeen = undefined; pubDevices(); }, 1600); msg = 'Wake signal sent'; }
      if (a === 'keep_awake_on' || a === 'keep_awake_off') d.keepAwake = a === 'keep_awake_on';
      if (a === 'gaming_on' || a === 'gaming_off') { d.gaming = a === 'gaming_on'; d.gamingUntil = d.gaming ? new Date(Date.now() + 3 * 3600e3).toISOString() : undefined; } // PROTOCOL 18.1
      if (a === 'volume_set') d.volume = { level: Number(body.value) || 0, muted: false };
      if (a === 'coding_on' || a === 'coding_off') { coding.action(a, body); msg = a === 'coding_on' ? 'Coding mode on' : 'Coding mode off'; } // PROTOCOL 53
      if (a === 'mute_on' || a === 'mute_off') d.volume = { level: d.volume?.level ?? 0, muted: a === 'mute_on' };
      if (a === 'shutdown' || a === 'restart') {
        const at = Date.now() + (body.delaySec || 10) * 1000;
        undoUntil = new Date(at).toISOString();
        d.pending = { action: a, at: undoUntil };
        st.timers[d.id] = setTimeout(() => { if (a === 'shutdown') { d.online = false; d.lastSeen = new Date().toISOString(); } d.pending = undefined; pubDevices(); }, at - Date.now());
        msg = `${d.name} ${a === 'shutdown' ? 'shuts down' : 'restarts'} in ${body.delaySec || 10} s`;
      }
      if (a === 'cancel') { clearTimeout(st.timers[d.id]); d.pending = undefined; msg = `Cancelled on ${d.name}`; }
      const fail = a === 'screen_off' && d.id !== st.selfId;
      publish('action', fail ? { actionId: id, device: d.id, action: a, state: 'failed', error: `${d.name} didn't answer` }
        : { actionId: id, device: d.id, action: a, state: 'done', message: msg, undoUntil });
      pubDevices();
    }, a === 'wake' ? 900 : 600);
    return { ok: true, action: a, message: msg };
  }

  function ring(name = 'Mom', number = '+91 98450 12345') {
    setTimeout(() => {
      st.call = { phoneId: 'android-3f2a9c71d0e4b5a6', phoneName: 'Pixel 8', callId: 'c1', name, number, incoming: true, state: 'ringing', since: new Date().toISOString() };
      publish('call', st.call);
    }, 3000);
  }

  const sfile = settingsFileMock(() => st.config as Record<string, unknown>);
  const DEFAULT_FOLDER = 'C:\\Users\\sam\\Downloads\\Orbit';
  let saveFolder = '';
  let ciderOn = false;
  const extensions = islandExtensionsMock();

  // Settings → Features and Pause (see the routes)
  const FEATURE_IDS = (featuresData as { features: { id: string }[] }).features.map((f) => f.id);
  const featOff = new Set((process.env.ORBIT_MOCK_OFF || '').split(',').map((x) => x.trim()).filter((x) => FEATURE_IDS.includes(x)));
  const featureList = () => ({ features: FEATURE_IDS.map((id) => ({ id, on: !featOff.has(id) })) });
  const ctrlm = phoneControlMock(publish); // how this PC controls each phone (CTRL-CONTRACT 3)
  const coding = codingMock(() => pubDevices()); // Coding mode (PROTOCOL 53)
  if (process.env.ORBIT_MOCK_COMMANDS === 'new') featOff.add('commands'); // never turned on
  const cmdm = commandsMock(() => !featOff.has('commands'), (on) => { if (on) featOff.delete('commands'); else featOff.add('commands'); publish('config', { offFeatures: [...featOff] }); }); // Commands (PROTOCOL 57)
  const uploads=new Map<string,{name:string;size:number;offset:number}>();
  let uploadSeq=0;
  const queue = new Map<string, { id: string; to: string; toName: string; name: string; count: number; size: number; created: string; sending: boolean }>();
  const mac = process.env.ORBIT_MOCK_OS === 'darwin' || !!process.env.ORBIT_MOCK_MAC;
  const openIPhone = 'Open Orbithread on iPhone and try again.';
  const clips: any[] = ['Pack the spare charger','Meet at the station'].map((text,i)=>({id:'demo-'+i,text,fromName:'Phone',time:new Date().toISOString(),pinned:false}));
  if (process.env.ORBIT_MOCK_DEVICES === 'home') clips.unshift(...[0,1].map(i=>({id:'pic-'+i,kind:'image',text:'',thumb:pictureThumb(i),w:3840,h:2160,self:true,fromName:'MacBook Air',time:new Date(Date.now()-(i*9+2)*60e3).toISOString(),pinned:!i})),
    {id:'link-0',text:'https://www.example.com/guides/keyboard-layouts',self:true,fromName:'MacBook Air',time:new Date(Date.now()-32*60e3).toISOString(),pinned:false});
  const home = homeMock(() => publish('home', { changed: true })); // Home (PROTOCOL 54); ORBIT_MOCK_OFF=home turns it off
  const sharem = shareMock(publish, () => !featOff.has('sharemouse'), ctrlm.phoneShare); // its switch is the feature's (ORBIT_MOCK_OFF=sharemouse: off)
  const voiceMock: Record<string, any> = {
    enabled: true, mic: 'mic1', micName: 'Headset microphone', aliases: [], mid: true, model: 'light', downloadBytes: 0, prompts: [], commands: [],
    models: [{ id: 'light', name: 'Light', kind: 'parakeet', line: 'Quick, for commands.', licence: 'CC-BY-4.0', downloadBytes: 120 << 20, memoryBytes: 300 << 20, installed: true, installing: false, chosen: true, loaded: true }],
    status: { supported: true, installed: true, installing: false, listening: true },
    claude: { enabled: true, found: true, version: '2.1.0', dir: '', home: 'C:\\Users\\you', followUp: true, model: '', speak: true, speakVoice: '', speakRate: 0, voices: [] },
    meeting: { supported: true, auto: true, hotkey: true, hotkeyName: 'Alt+Space', on: false, sound: true, lines: 0, dropped: 0, record: true, ask: true, consent: '', consentDefault: 'I’m recording this meeting for my notes. Is that OK?', keepDays: 30, instructions: '', folder: 'C:\\Users\\you\\Orbit Notes\\Meetings' },
  };
  const vui = voiceUi(voiceMock);
  const devflowMock = { watchDownloads: true };
  const priv = { on: false, auto: true, off: process.env.ORBIT_MOCK_ORBIT_OFF === '1', until: null as string | null };
  const privView = () => {
    const paused = priv.off || (!!priv.until && Date.parse(priv.until) > Date.now());
    return { on: priv.on, manual: priv.on, auto: priv.auto, sharing: false, paused, off: priv.off, ...(paused && !priv.off ? { pausedUntil: priv.until } : {}) };
  };
  const privOut = (res: ServerResponse) => { const v = privView(); publish('privacy', v); return json(res, 200, v); };

  function json(res: ServerResponse, code: number, v: unknown) {
    res.statusCode = code;
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify(v));
  }
  // GET /api/usage?days=N&by=total (PROTOCOL 49.21): Claude's part of the report, more the longer the range;
  // ORBIT_MOCK_USAGE=none answers nothing counted (the empty state)
  const usageReport = (days: number) => {
    const none = process.env.ORBIT_MOCK_USAGE === 'none';
    const f = none ? 0 : days === 1 ? 1 : days <= 7 ? 6.2 : 23.5;
    const to = new Date().toISOString().slice(0, 10), from = new Date(Date.now() - (days - 1) * 86400000).toISOString().slice(0, 10);
    return { from, to, by: 'total', note: 'Counted by Orbithread on this PC, numbers only.', periods: [], derived: { meetingHours: 0, recordedHours: 0, speech: {}, dictation: { count: 0, spokenSec: 0, chars: 0 },
      claude: { calls: Math.round(14 * f), waitHours: 0, avgWaitSec: none ? 0 : 6.8 + f / 10, cancelled: 0, failures: {}, reported: Math.round(13 * f),
        tokensIn: Math.round(18_400 * f), tokensOut: Math.round(9_650 * f), cacheReadTokens: Math.round(410_000 * f), cacheWriteTokens: Math.round(52_000 * f),
        costUSD: Math.round(0.4721 * f * 10000) / 10000, byUse: {}, byModel: {} } } };
  };
  const body = (req: IncomingMessage) => new Promise<any>((ok) => { let s = ''; req.on('data', (c) => (s += c)); req.on('end', () => { try { ok(JSON.parse(s || '{}')); } catch { ok({}); } }); });

  return {
    name: 'orbit-mock',
    apply: 'serve',
    transformIndexHtml(html) {
      // ORBIT_MOCK_OS words the page for that host (darwin, linux); setup done is the PC's, like the agent's boot JSON
      const boot = Buffer.from(JSON.stringify({ id: st.selfId, port: 17800, version: '3.0.0-dev', os: process.env.ORBIT_MOCK_OS || (mac ? 'darwin' : undefined),
        onboarded: st.config.onboarded === true || undefined, setupBar: (st.config as Record<string, unknown>).setupBar })).toString('base64');
      // the dev server injects <style> tags: drop the CSP meta here only (the build keeps it)
      return html.replace('__ORBIT_BOOT__', boot).replace(/<meta http-equiv="Content-Security-Policy"[^>]*>/, '');
    },
    configureServer(server) {
      server.middlewares.use(async (req, res, next) => {
        const url = new URL(req.url || '/', 'http://x'), p = url.pathname, m = req.method || 'GET';
        if (!p.startsWith('/api/')) return next();
        if (p === '/api/events') {
          res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' });
          send(res, 'hello', { agentLink: am.link(), devices: devices().devices, self: st.selfId, calls: st.call ? [st.call] : [], config: { labs: st.config.labs, modules: st.config.modules, offFeatures: [...featOff], ...(st.config.lanPrompt ? { lanPrompt: true } : {}) }, now: new Date().toISOString() });
          subs.add(res);
          const ka = setInterval(() => res.write(': keep-alive\n\n'), 20000);
          req.on('close', () => { subs.delete(res); clearInterval(ka); });
          return;
        }
        if (p === '/api/vault/upload' || p === '/api/vault/import') { await vm(p, m, url, {}, req, res); return; } // raw bytes, not JSON
        if (p.startsWith('/api/uploads/') && m==='PUT') {
          const item=uploads.get(p.split('/')[3]);
          if (!item) return json(res,404,{error:'Unknown upload'});
          for await (const chunk of req) item.offset+=chunk.length;
          return json(res,200,{offset:item.offset});
        }
        if (p === '/api/transfers' && m === 'GET') return json(res, 200, { incoming: [], queue: [...queue.values()], outgoing: [] });
        if (p.startsWith('/api/transfers/') && m === 'DELETE') {
          return queue.delete(decodeURIComponent(p.split('/')[3])) ? json(res, 200, { ok: true }) : json(res, 404, { error: 'no such transfer' });
        }
        if (p === '/api/calendar') return json(res,200,{events:[{id:'call',title:'Design review',start:new Date(Date.now()+3600000),end:new Date(Date.now()+5400000)}]});
        if (p.endsWith('/mirror/icon')) {
          const camera=url.searchParams.get('pkg')==='com.android.camera';
          res.setHeader('Content-Type','image/svg+xml');
          res.end(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" rx="11" fill="${camera?'#374151':'#3668a7'}"/><g stroke="white" fill="none" stroke-width="2">${camera?'<rect x="8" y="12" width="24" height="18" rx="4"/><path d="M15 12l2-3h6l2 3"/>':'<circle cx="20" cy="20" r="10" stroke-dasharray="5 3" stroke-width="5"/>'}<circle cx="20" cy="20" r="5"/></g></svg>`);
          return;
        }
        if (p.endsWith('/mirror/apps')) return json(res,200,{apps:[{pkg:'com.android.settings',label:'Settings'},{pkg:'com.android.camera',label:'Camera'}]});
        const b = m === 'GET'  || m === 'DELETE' ? {} : await body(req);
        if (p==='/api/uploads' && m==='POST') {
          const uploadId='upload-'+ ++uploadSeq;
          uploads.set(uploadId,{name:b.name,size:b.size,offset:0});
          return json(res,200,{uploadId,size:b.size,offset:0});
        }
        if (p.startsWith('/api/uploads/')) {
          const id=p.split('/')[3],item=uploads.get(id);
          if (!item) return json(res,404,{error:'Unknown upload'});
          if (m==='DELETE') uploads.delete(id);
          return json(res,200,{...item,fileId:id});
        }
        if (p === '/api/transfers/send') {
          const d = find(b.to);
          if (!d) return json(res, 404, { error: 'unknown device' });
          const perms = st.paired.find(x => x.id === d.id)?.perms;
          if (d.os === 'ios' && perms && 'files' in perms && perms.files === 'deny')
            return json(res, 409, { error: "Allow Files for this iPhone in Orbithread's paired device settings on this PC." });
          const files = (b.files || []).map((f: { fileId: string }) => uploads.get(f.fileId));
          if (!files.length || files.some((f: unknown) => !f)) return json(res, 404, { error: 'an upload is gone; send it again' });
          for (const f of b.files) uploads.delete(f.fileId);
          const online = d.ios ? d.ios.foreground || d.ios.push === 'on' && d.ios.notifications === 'allowed' : d.online;
          if (online) return json(res, 200, { sent: files.length });
          const id = 'queue-' + ++uploadSeq;
          queue.set(id, { id, to: d.id, toName: d.name, name: b.folder || files[0].name, count: files.length,
            size: files.reduce((n: number, f: { size: number }) => n + f.size, 0), created: new Date().toISOString(), sending: false });
          return json(res, 200, { queued: true });
        }
        if (p==='/api/clips') return json(res,200,{on:true,items:clips.filter(c=>c.text.includes(url.searchParams.get('q')||''))});
        if (p.startsWith('/api/clips/')) {
          const clip=clips.find(c=>c.id===p.split('/')[3]);
          if (clip && p.endsWith('/pin')) clip.pinned=b.pinned;
          return json(res,200,{ok:true});
        }
        if (await vm(p, m, url, b, req, res)) return; // Orbit Notes
        if (lcm(p, m, url, b, res)) return; // a live call with an agent
        if (am(p, m, b, res)) return; // agent messages
        if (p.startsWith('/api/voice/meeting') && featOff.has('meetings')) return json(res, 403, { error: 'module off' }); // Settings → Features
        if (meetm(p, m, url, b, res)) return; // the Meetings page (PROTOCOL 49.9)
        if (sharem(p, m, b, res)) return; // Shared mouse and keyboard (SHARE-CONTRACT 2)
        if (p.startsWith('/api/coding') && featOff.has('coding')) return json(res, 403, { error: 'Coding mode is off in Settings → Features' });
        if (coding.handle(p, m, b, res)) return; // Coding mode (PROTOCOL 53)
        if (cmdm(p, m, b, res)) return; // Commands (PROTOCOL 57): this computer's own routes
        if (p.startsWith('/api/home') && featOff.has('home')) return json(res, 403, { error: 'module off' });
        if (await home(p, m, m === 'GET' ? Object.fromEntries(url.searchParams) : b, res)) return; // Home (PROTOCOL 54): GET's query as its body
        if (ctrlm.handle(p, m, b, res)) return; // how this PC controls each phone (CTRL-CONTRACT 3)
        { const r = await setup(p, m, b); if (r) return json(res, r[0], r[1]); } // first-run setup (docs/ONBOARDING.md)
        if (vui(p, m, b, url, res)) return; // microphones, dictation, shortcuts, Claude's chat, limits
        if (p === '/api/usage') return json(res, 200, usageReport(Number(url.searchParams.get('days')) || 30)); // PROTOCOL 49.21
        { const r = page.route(p, m, b); if (r !== undefined) return json(res, 200, r); } // smart triggers, POST /api/mock/devices
        if (p === '/api/status') return json(res, 200, { id: st.selfId, name: 'Desk PC', version: '3.0.0-dev' });
        if (p === '/api/app/session') return json(res, 200, { ok: true, locked: false });
        if (p === '/api/app/intent') return json(res, 200, { open: url.searchParams.get('open') || process.env.ORBIT_MOCK_OPEN || '' });
        if (p === '/api/cider') return json(res, 200, { here: !!process.env.ORBIT_MOCK_MAC, running: true, connected: ciderOn, token: ciderOn, ...(m === 'DELETE' ? { connected: (ciderOn = false), token: false } : {}) });
        if (p === '/api/cider/connect') { ciderOn = true; return json(res, 200, { here: true, running: true, connected: true, token: true }); }
        if (p.startsWith('/api/island/extensions')) return json(res, ...extensions(p, m, b));
        if (p === '/api/island/try') return json(res, 200, { ok: true });
        // the Windows glass shell (docs/SHELL.md): ORBIT_MOCK_GLASS=denied (no notification access), store (the Store version, never any), taken (its shortcut is another app's), old (this Windows can't), slow (it opens slowly here)
        const glassAround = () => ({ glass: glass.light ? 'tint' : 'blur', glassWhy: glass.light ? 'chosen in the settings' : '0 of the last 5 openings stuttered' });
        const slowGlass = process.env.ORBIT_MOCK_GLASS === 'slow' && !glass.light;
        if (p === '/api/app/glass/perf') {
          if (glass.style === 'off') return json(res, 404, { error: 'the glass shell isn\u2019t running' });
          const it = { kind: 'open launcher', count: 12, firstP50Ms: 14, firstP95Ms: slowGlass ? 120 : 21, feltP95Ms: 21, restP50Ms: 262, restP95Ms: slowGlass ? 640 : 268, wholeP95Ms: 268, stallMaxMs: 18, missedPercent: slowGlass ? 38 : 0.4, longestFrameP95Ms: slowGlass ? 33 : 9, unfinished: 0 };
          return json(res, 200, { at: '2026-12-28T12:00:00.000+05:30', since: '2026-12-28T11:00:00.000+05:30', openings: 12, opensInMs: 262, missedPercent: slowGlass ? 38 : 0.4, stuttered: slowGlass ? 7 : 0, slow: slowGlass, ...(slowGlass ? { slowMs: 640, cause: 'the graphics card is too slow for the blur', phase: 'missed' } : {}),
            all: { ...it, kind: '' }, kinds: [it], interactions: [{ at: '2026-12-28T11:59:00.000+05:30', kind: 'open', what: 'launcher', by: 'click', firstMs: 14, restMs: 262, wholeMs: 262, stallMs: 4, phasesMs: { ink: 2, windows: 1.5 }, frames: 60, missed: 0, longestFrameMs: 5 }],
            stallCount: 1, stalls: [{ at: '2026-12-28T11:30:00.000+05:30', turn: 'timer ahead', ms: 18, cpuMs: 17, phase: 'ink', phasesMs: { ink: 15 } }], calls: { state: { count: 90, p50Ms: 0.2, p95Ms: 0.9, worstMs: 3 } }, minutes: [{ at: '12:00', changed: 9, changedNothing: 6, updates: 3, same: 1 }],
            around: { cpu: 'Example processor', cores: 8, graphics: ['Example graphics'], draws: 'Example graphics', screens: 1, screen: '1920x1080', scalePercent: 125, hz: 60, power: 'battery', powerMode: 'balanced', energySaver: false, transparencyEffects: true, animationEffects: true, raster: 'software', style: glass.style, rest: glass.rest, takeKeys: glass.takeKeys, memoryMB: 90, heapMB: 12, ...glassAround() } });
        }
        if (p === '/api/app/glass' || p === '/api/app/glass/notices') {
          const can = !/darwin|linux/.test(process.env.ORBIT_MOCK_OS || '') && process.env.ORBIT_MOCK_GLASS !== 'old';
          if (p.endsWith('/notices')) glass.notices = 'allowed';
          else if (m === 'PUT') {
            if (!can) return json(res, 501, { error: 'the glass shell needs Windows 10 version 1903 or later' });
            if (b.style !== undefined && !['off', 'float', 'bar', 'rail', 'hub'].includes(b.style)) return json(res, 400, { error: 'style must be one of off, float, bar, rail, hub' });
            if (b.rest !== undefined && !['notch', 'small', 'always', 'none', 'clear'].includes(b.rest)) return json(res, 400, { error: 'rest must be one of notch, small, always, none, clear' });
            for (const k of ['style', 'rest', 'hideTaskbar', 'light', 'takeKeys'] as const) if (b[k] !== undefined) (glass as Record<string, unknown>)[k] = b[k];
          }
          return json(res, 200, { supported: can, ...(can ? {} : { reason: 'the glass shell needs Windows 10 version 1903 or later' }), ...glass, running: can && glass.style !== 'off',
            ...(can && glass.style !== 'off' ? { speed: { openings: 12, opensInMs: 262, missedPercent: slowGlass ? 38 : 0.4, stuttered: slowGlass ? 7 : 0, slow: slowGlass, ...(slowGlass ? { slowMs: 640, cause: 'the graphics card is too slow for the blur' } : {}), ...glassAround() } } : {}), hotkey: 'Ctrl+Alt+Shift+H',
            ...(process.env.ORBIT_MOCK_GLASS === 'taken' ? { hotkeyError: 'Ctrl+Alt+Shift+H belongs to another app' } : {}) });
        }
        if (p.startsWith('/api/app/')) return json(res, 200, { ok: true });
        if (p === '/api/devices') return json(res, 200, url.searchParams.get('all') ? { ...devices(), devices: st.devices } : devices());
        // Settings → Features (PROTOCOL 48.5): ORBIT_MOCK_OFF=calls,island starts with those off
        const sf = sfile(p, m || 'GET', b, /[?&]dryRun=1/.test(req.url || '')); // Settings → Settings file
        if (sf) return json(res, ...sf);
        if (p === '/api/files/folder') { // where files are saved
          if (m === 'PUT') saveFolder = String(b.folder || '');
          return json(res, 200, { folder: saveFolder || DEFAULT_FOLDER, defaultFolder: DEFAULT_FOLDER });
        }
        if (p === '/api/features' && m === 'GET') return json(res, 200, featureList());
        if (p === '/api/features' && m === 'PUT') {
          if (!FEATURE_IDS.includes(b.id)) return json(res, 400, { error: 'unknown feature' });
          if (b.on) featOff.delete(b.id); else featOff.add(b.id);
          publish('config', { offFeatures: [...featOff] });
          if (b.id === 'coding') pubDevices();
          return json(res, 200, featureList());
        }
        // Privacy mode and Pause (PROTOCOL 48): ORBIT_MOCK_ORBIT_OFF=1 starts with Orbit off
        if (p === '/api/privacy' && m === 'GET') return json(res, 200, privView());
        if (p === '/api/privacy' && m === 'PUT') { if (typeof b.on === 'boolean') priv.on = b.on; if (typeof b.auto === 'boolean') priv.auto = b.auto; return privOut(res); }
        if (p === '/api/pause' && m === 'PUT') {
          if (b.off) { priv.off = true; priv.until = null; } else { priv.off = false; priv.until = new Date(Date.now() + (Number(b.hours) || 1) * 3600e3).toISOString(); }
          return privOut(res);
        }
        if (p === '/api/pause' && m === 'DELETE') { priv.off = false; priv.until = null; return privOut(res); }
        // Voice, Ask Claude and meetings (PROTOCOL 49), the downloads watcher (28), meeting wake-up (39): just enough
        // for the feature pages to show their rows (lib/voice.ts fills the rest)
        if (p === '/api/voice' && m === 'GET') return json(res, 200, voiceMock);
        if (p === '/api/voice' && m === 'PUT') { Object.assign(voiceMock, b, b.claude ? { claude: { ...voiceMock.claude, ...b.claude } } : {}, b.meeting ? { meeting: { ...voiceMock.meeting, ...b.meeting } } : {}); return json(res, 200, voiceMock); }
        if (p === '/api/devflow' && m === 'GET') return json(res, 200, devflowMock);
        if (p === '/api/devflow' && m === 'PUT') { Object.assign(devflowMock, b); return json(res, 200, devflowMock); }
        if (p === '/api/meeting-wake' && m === 'GET') return json(res, 200, { off: false, nudge: 10, call: 5, last: 1, awayAfter: 5, priority: true, workCall: true, workWords: ['standup', 'review'] });
        if (p === '/api/config' && m === 'GET') return json(res, 200, st.config);
        if (m === 'GET' && looks.image(p)) { res.setHeader('Content-Type', 'image/svg+xml'); return void res.end(looks.image(p)); }
        const lookNow = looks.route(p, m, b);
        if (lookNow) { pubDevices(); return json(res, 200, lookNow); }
        if (p === '/api/config' && m === 'PUT') { looks.config(b, (st.config as any).look); if (b.popups) b.popups = { ...(st.config as any).popups, ...b.popups }; Object.assign(st.config, b); publish('config', { labs: st.config.labs, modules: st.config.modules }); return json(res, 200, st.config); }
        if (p === '/api/scenes' && m === 'GET') return json(res, 200, { scenes: st.scenes });
        if (p === '/api/scenes' && m === 'PUT') { st.scenes = (b.scenes || []).map((s: any, i: number) => ({ ...s, id: s.id || `s:${Date.now().toString(16)}${i}` })); return json(res, 200, { scenes: st.scenes }); }
        if (/^\/api\/scenes\/[^/]+\/run$/.test(p)) return json(res, 200, { ok: true, message: 'Shortcut done', results: [] });
        if (p === '/api/notifications' && m === 'GET') return json(res, 200, { items: st.notifs });
        if (p === '/api/notifications' && m === 'DELETE') { st.notifs = []; return json(res, 200, { ok: true }); }
        if (p.startsWith('/api/notifications/') && m === 'DELETE') { st.notifs = st.notifs.filter((n) => n.id !== decodeURIComponent(p.split('/').pop()!)); return json(res, 200, { ok: true }); }
        if (p.startsWith('/api/notifications')) return json(res, 200, { ok: true });
        if (p.startsWith('/api/sms/')) return json(res, 200, m === 'GET' ? { threads: st.sms, syncedAt: new Date().toISOString() } : { ok: true, message: 'Sending…' });
        if (p.startsWith('/api/contacts/')) {
          const q = (url.searchParams.get('q') || '').toLowerCase();
          return json(res, 200, { contacts: st.contacts.filter((c) => c.name.toLowerCase().includes(q)), recents: [] });
        }
        if (p === '/api/calls') return json(res, 200, { calls: st.call ? [st.call] : [] });
        if (p === '/api/demo/ring') { ring(); return json(res, 200, { ok: true }); }
        const cm = /^\/api\/calls\/([^/]+)\/(\w+)$/.exec(p);
        if (cm) {
          const c = st.call, a = cm[2];
          if (a === 'decline' || a === 'hangup') { if (c) { publish('call', { ...c, state: 'ended' }); st.call = null; } return json(res, 200, { ok: true, message: 'Call ended' }); }
          if (a === 'answer' && c) {
            c.state = 'answering'; publish('call', c);
            setTimeout(() => { if (st.call === c) { Object.assign(c, { state: 'active', since: new Date().toISOString() }); publish('call', c); } }, 700);
            return json(res, 200, { ok: true, message: 'Answering on Pixel 8' });
          }
          if (a === 'dial') { st.call = { phoneId: cm[1], phoneName: 'Pixel 8', callId: 'c2', number: b.number, name: '', incoming: false, state: 'active', since: new Date().toISOString() }; publish('call', st.call); return json(res, 200, { ok: true, message: `Calling ${b.number} on Pixel 8` }); }
          return json(res, 409, { error: 'No call on Pixel 8' });
        }
        // ORBIT_MOCK_FIRST=1: a first run (nothing paired yet, so setup opens; the phone setup pairs shows up)
        if (p === '/api/paired' && m === 'GET') return json(res, 200, { devices: process.env.ORBIT_MOCK_FIRST ? st.paired.filter((x) => x.id === 'android-77a0c4e19b2d3f58') : st.paired, max: 1000, perms: st.permNames });
        const pm = /^\/api\/paired\/([^/]+)$/.exec(p);
        if (pm && m === 'PATCH') { // one permission at a time (Settings → Permissions) keeps the rest
          const x = st.paired.find((q) => q.id === decodeURIComponent(pm[1]));
          if (!x) return json(res, 404, { error: 'unknown device' });
          if (b.name) x.name = b.name;
          if (b.perms) { x.perms = { ...x.perms, ...b.perms }; delete (x as { trust?: string }).trust; }
          return json(res, 200, x);
        }
        // what this PC may do on another Windows PC, and asking it (PROTOCOL 65): the mock's person says "always" after 2 s
        const pp = /^\/api\/devices\/([^/]+)\/perms(\/ask)?$/.exec(p);
        if (pp) {
          const x = st.paired.find((q) => q.id === decodeURIComponent(pp[1]) && q.agent && q.os === 'windows');
          if (!x || process.env.ORBIT_MOCK_MAC) return json(res, 404, { error: 'not found' });
          if (!pp[2]) return json(res, 200, { state: 'ok', name: x.name, perms: { ...st.there } });
          setTimeout(() => { st.there[b.perm] = 'allow'; json(res, 200, { decision: 'allow' }); }, 2000);
          return;
        }
        // this computer's OS privacy permissions (macOS); the mock shows one missing
        if (p === '/api/os/perms') return json(res, 200, { perms: mac ? [
          { id: 'accessibility', label: 'Accessibility', why: 'Lock this Mac and control it from your other devices', granted: !scene.perm },
          { id: 'screen', label: 'Screen & System Audio Recording', why: 'View this Mac’s screen and take screenshots from your other devices', granted: false },
          { id: 'notifications', label: 'Notifications', why: 'Calls, alerts and messages from your devices pop up here', granted: true },
          { id: 'automation', label: 'Automation: System Events', why: 'Shut down, restart or log out this Mac from your other devices', granted: false, unknown: true, optional: true },
          { id: 'bluetooth', label: 'Bluetooth', why: 'Show which of your Bluetooth accessories are connected to this Mac', granted: false, optional: true },
          { id: 'localnet', label: 'Local Network', why: 'Reach your phone over your home Wi-Fi and wake devices there. macOS doesn’t let Orbithread check this one', granted: false, unknown: true, optional: true },
        ] : scene.perm ? [
          { id: 'mic', label: 'Microphone', why: 'Voice commands and calls through this PC', granted: false },
          { id: 'notifications', label: 'Notifications', why: 'Calls, alerts and messages from your devices pop up here', granted: true },
        ] : [] });
        if (/^\/api\/os\/perms\/[^/]+\/open$/.test(p)) return json(res, 200, { ok: true });
        if (pm && m === 'DELETE') { st.paired = st.paired.filter((q) => q.id !== decodeURIComponent(pm[1])); return json(res, 200, { ok: true }); }
        if (p === '/api/pair/code' && m === 'POST') {
          if (!scene.ts && scene.home !== 'yes') return json(res, 503, { error: "Connect this PC to your home Wi-Fi first, and say yes when Orbithread asks if it's your home network. Or use Tailscale to pair from anywhere." });
          return json(res, 200, { code: 'K7Q2M9XD', display: 'K7Q2-M9XD', expiresAt: new Date(Date.now() + 300000).toISOString(), qr: MOCK_QR,
            ...(scene.ts ? { host: '100.64.100.16', dns: 'desk.tail0000aa.ts.net' } : {}), ...(scene.home === 'yes' ? { lanCode: 'K7Q2-M9XD-4HPA-W8RT' } : {}) });
        }
        if (p === '/api/pair/agents') return json(res, 200, { agents: [] });
        if (p === '/api/connections/lan/allow') { st.config.lanPrompt = false; publish('config', { labs: st.config.labs, modules: st.config.modules }); return json(res, 200, { ok: true }); }
        if (p === '/api/connections') return json(res, 200, connections());
        if (p === '/api/mock/scene' && m === 'POST') { // screenshots (demo.ts scene); unpair: the Galaxy S24 can be "scanned" again
          const { unpair, ...rest } = b as Record<string, unknown>;
          if (unpair) { st.paired = st.paired.filter((x) => x.id !== 'android-77a0c4e19b2d3f58'); st.devices = st.devices.filter((x) => x.id !== 'android-77a0c4e19b2d3f58'); pubDevices(); }
          Object.assign(scene, rest);
          return json(res, 200, scene);
        }
        if (p === '/api/update/state') return json(res, 200, { state: 'idle', enabled: true, checkedAt: new Date(Date.now() - 3600e3).toISOString() });
        if (p === '/api/action' || /^\/api\/devices\/[^/]+\/action$/.test(p)) {
          const id = p === '/api/action' ? st.selfId : decodeURIComponent(p.split('/')[3]);
          const d = find(id);
          if (!d) return json(res, 404, { error: 'unknown device' });
          if (mac && scene.perm && id === st.selfId && b.action === 'lock')
            return json(res, 409, { error: 'To lock this Mac, allow Orbithread in System Settings → Privacy & Security → Accessibility' });
          if (d.ios && (b.action === 'ring' || b.action === 'ring_stop')) {
            const stop = b.action === 'ring_stop';
            if (!stop && !d.ios.find) return json(res, 409, { error: 'Turn on Find my devices in Orbithread on iPhone.' });
            if (!d.ios.foreground) {
              if (stop) return json(res, 409, { error: 'Open Orbithread on iPhone to stop the alert.' });
              if (d.ios.push !== 'on') return json(res, 409, { error: openIPhone });
              if (d.ios.notifications !== 'allowed') return json(res, 409, { error: 'Allow notifications for Orbithread on iPhone or open the app.' });
              return json(res, 200, { ok: true, action: b.action, canStop: false, message: 'Requested a ring alert. Open Orbithread on iPhone to stop it.' });
            }
            return json(res, 200, { ok: true, action: b.action, canStop: stop ? undefined : true, message: stop ? 'Asked iPhone to stop ringing.' : 'Asked iPhone to ring.' });
          }
          return json(res, 200, act(d, b.action, b));
        }
        const mm = /^\/api\/(?:devices\/([^/]+)\/)?media$/.exec(p);
        if (mm) {
          const d = find(mm[1] ? decodeURIComponent(mm[1]) : st.selfId);
          if (d?.media) {
            const md = d.media, nowIso = new Date().toISOString(), pos = md.positionMs + (md.state === 'playing' ? Date.now() - Date.parse(md.at) : 0);
            if (b.action === 'play_pause') Object.assign(md, { state: md.state === 'playing' ? 'paused' : 'playing', positionMs: pos, at: nowIso });
            if (b.action === 'seek') Object.assign(md, { positionMs: b.positionMs, at: nowIso });
            if (b.action === 'next' || b.action === 'previous') Object.assign(md, { positionMs: 0, at: nowIso });
            setTimeout(pubDevices, 400);
          }
          return json(res, 200, { ok: true });
        }
        if (/\/audio\/outputs$/.test(p)) return json(res, 200, { outputs: [{ id: 'a', name: 'Speakers (Realtek(R) Audio)', default: true }, { id: 'b', name: 'WH-1000XM5' }] });
        const dm = /^\/api\/devices\/([^/]+)$/.exec(p);
        if (dm && m === 'PATCH') {
          const d = find(decodeURIComponent(dm[1]));
          if (d) { if (b.name) d.name = b.name; if (typeof b.hidden === 'boolean') d.hidden = b.hidden; if ('wake' in b) d.wake = b.wake || undefined; pubDevices(); }
          return json(res, 200, d || {});
        }
        if (p === '/api/clipboard' || p === '/api/msg' || p === '/api/files') return json(res, 200, { ok: true, fileId: 'f1' });
        // this PC's camera as another PC's webcam (PROTOCOL 29.8): that PC "asks" for 2.5 s
        const wc = /^\/api\/devices\/([^/]+)\/webcam$/.exec(p);
        if (wc) {
          const d = find(decodeURIComponent(wc[1]));
          if (!d) return json(res, 404, { error: 'unknown device' });
          const on = st.pcCam.to === d.id;
          if (m === 'GET') return json(res, 200, { on, camera: on ? st.pcCam.camera : '', error: '', supported: true, ...(url.searchParams.get('list') === '1' ? { cameras: st.pcCams } : {}) });
          if (m === 'DELETE') { if (on) st.pcCam = { to: '', camera: '' }; return json(res, 200, { on: false }); }
          const c = b.camera ? st.pcCams.find((x) => x.id === b.camera) : st.pcCams[0];
          if (!c) return json(res, 409, { error: 'That camera isn’t connected' });
          setTimeout(() => {
            if (!d.online) return json(res, 502, { error: `Couldn’t reach ${d.name}` });
            st.pcCam = { to: d.id, camera: c.name };
            json(res, 200, { on: true, camera: c.name });
          }, 2500);
          return;
        }
        // phone ↔ PC media (PROTOCOL 29.3): start → waiting → on after 2.5 s (Q never answers: the ticket runs out)
        const lk = /^\/api\/devices\/([^/]+)\/link(?:\/(\w+))?$/.exec(p);
        if (lk) {
          const d = find(decodeURIComponent(lk[1]));
          if (!d || (d.kind !== 'phone' && d.kind !== 'tablet') || d.source !== 'report') return json(res, 404, { error: 'not a paired phone' });
          const links = (st.links[d.id] ||= {});
          if (m === 'GET') return json(res, 200, { ...st.link, links });
          if (m === 'DELETE' && lk[2]) { links[lk[2]] = { on: false, waiting: false }; camSubs.get(d.id)?.forEach((r) => r.end()); return json(res, 200, { ok: true }); }
          const k = String(b.kind || '');
          if (!['mic', 'listen', 'speakers', 'camera'].includes(k)) return json(res, 400, { error: 'unknown kind' });
          if (b.op === 'start') {
            if (d.os === 'ios') {
              if (k === 'mic') return json(res, 409, { error: "Start the microphone on this PC's page in Orbithread on iPhone." });
              if (k === 'listen') return json(res, 409, { error: "Start listening on this PC's page in Orbithread on iPhone." });
              if (k !== 'camera') return json(res, 409, { error: "Orbithread on iPhone doesn't support this audio link." });
              if (d.off) return json(res, 409, { error: 'Turn on Orbithread on iPhone.' });
              if (d.ios && !d.ios.foreground) return json(res, 409, { error: openIPhone });
              if (d.ios && !d.ios.cameraEnabled) return json(res, 409, { error: 'Turn on Phone microphone and camera in Orbithread on iPhone.' });
              if (d.ios?.camera === 'denied') return json(res, 409, { error: 'Allow camera access for Orbithread in iPhone Settings.' });
            }
            if (k === 'mic' && !st.link.cable) return json(res, 409, { error: 'Install VB-CABLE on Desk PC (free, vb-audio.com/Cable), then pick “CABLE Output” as the microphone in your call app' });
            if (k === 'camera' && b.webcam && !st.link.webcam.ready) return json(res, 409, { error: st.link.webcam.hint });
            links[k] = { on: false, waiting: true, ...(k === 'listen' && b.low ? { low: true } : {}), ...(k === 'camera' && b.webcam ? { webcam: true } : {}) };
            if (d.online) setTimeout(() => { if (links[k]?.waiting) links[k] = { ...links[k], on: true, waiting: false, since: new Date().toISOString() }; }, 2500);
            else setTimeout(() => { if (links[k]?.waiting) links[k] = { on: false, waiting: false }; }, 12000);
            return json(res, 200, { ok: true, waiting: true });
          }
          if (k === 'camera' && b.op === 'webcam') {
            if (b.on && !links.camera?.on) return json(res, 409, { error: 'The camera isn’t on' });
            if (b.on && !st.link.webcam.ready) return json(res, 409, { error: st.link.webcam.hint });
            if (links.camera?.on) links.camera = b.on || camSubs.get(d.id)?.size ? { ...links.camera, webcam: !!b.on } : { on: false, waiting: false };
            return json(res, 200, { ok: true });
          }
          if (k === 'camera' && (b.op === 'switch' || b.op === 'torch')) {
            if (!links.camera?.on) return json(res, 409, { error: 'The camera isn’t on' });
            setTimeout(() => {
              if (b.op === 'switch') Object.assign(st.camera, { facing: b.facing === 'front' ? 'front' : 'back', rotation: b.facing === 'front' ? 270 : 90, torch: false, torchAvailable: b.facing !== 'front' });
              else st.camera.torch = !!b.on;
              camSubs.get(d.id)?.forEach((r) => r.write(camRec(1, Buffer.from(JSON.stringify(st.camera)))));
            }, 500);
            return json(res, 200, { ok: true });
          }
          return json(res, 400, { error: 'unknown op' });
        }
        // a phone's photos (PROTOCOL 45): 230 made-up photos and videos, a coloured SVG each
        const ph = /^\/api\/devices\/([^/]+)\/photos(?:\/(delete|[iv]\d+))?(?:\/(thumb|save))?$/.exec(p);
        if (ph) {
          const d = find(decodeURIComponent(ph[1]));
          if (!d || (d.kind !== 'phone' && d.kind !== 'tablet') || d.source !== 'report') return json(res, 404, { error: 'not a paired phone' });
          if (d.os === 'ios' && ph[2] === 'delete') return json(res, 501, { error: 'Photos on an iPhone can only be deleted on the iPhone' });
          if (d.os === 'ios' && process.env.ORBIT_MOCK_PHOTOS === 'trust') return json(res, 409, {
            error: `To see ${d.name}’s photos, connect it with its cable once, tap Trust on it, then turn on “Show this iPhone when on Wi-Fi” in ${mac ? 'Finder' : 'the Apple Devices app'}.`,
          });
          if (d.os !== 'ios' && !d.online) return setTimeout(() => json(res, 504, { error: `${d.name} didn't answer. Check that it's online and that Orbithread on it is up to date.` }), 1500);
          const all = (st.photos ||= Array.from({ length: 230 }, (_, i) => {
            const video = i % 9 === 4, shot = i % 5 === 2;
            return { id: `${video ? 'v' : 'i'}${1000 - i}`, name: video ? `VID_${1000 - i}.mp4` : shot ? `Screenshot_${1000 - i}.png` : `PXL_${1000 - i}.jpg`,
              mime: video ? 'video/mp4' : shot ? 'image/png' : 'image/jpeg', w: shot ? 1080 : 4032, h: shot ? 2400 : 3024, size: 1_000_000 + i * 37_000,
              taken: new Date(Date.now() - i * 5.3 * 3600_000).toISOString(), video, durMs: video ? 4000 + i * 900 : undefined,
              album: video || !shot ? 'Camera' : 'Screenshots', hasThumb: true };
          }));
          const svg = (id: string, big: boolean) => {
            const n = Number(id.slice(1)), hue = (n * 47) % 360;
            return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${big ? '800 600' : '100 100'}"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="hsl(${hue},70%,62%)"/><stop offset="1" stop-color="hsl(${(hue + 60) % 360},60%,32%)"/></linearGradient></defs><rect width="100%" height="100%" fill="url(#g)"/><text x="50%" y="55%" text-anchor="middle" font-family="sans-serif" font-size="${big ? 64 : 16}" fill="#fff8">${id}</text></svg>`;
          };
          if (ph[2] === 'delete') {
            const ids: string[] = Array.isArray(b.ids) ? b.ids : [];
            return setTimeout(() => { st.photos = all.filter((x: any) => !ids.includes(x.id)); json(res, 200, { deleted: ids }); }, 2500);
          }
          if (ph[2] && ph[3] === 'save') return setTimeout(() => json(res, 200, { ok: true, name: all.find((x: any) => x.id === ph[2])?.name || 'photo.jpg', path: 'C:/Users/me/Downloads/Orbit/x' }), 700);
          if (ph[2]) {
            res.writeHead(200, { 'Content-Type': 'image/svg+xml', 'Cache-Control': 'private, max-age=600' });
            return setTimeout(() => res.end(svg(ph[2], !ph[3])), ph[3] ? 0 : 600);
          }
          const q = new URL(req.url || '', 'http://x').searchParams, f = q.get('filter') || 'all', lim = Number(q.get('limit')) || 60;
          const list = all.filter((x: any) => f === 'all' || (f === 'videos' ? x.video : f === 'screenshots' ? x.album === 'Screenshots' : x.album === 'Camera'));
          const before = q.get('before'), start = before ? list.findIndex((x: any) => x.id === before) + 1 : 0;
          const page = list.slice(start, start + lim).map((item: any) => d.os === 'ios' && item.video ? { ...item, hasThumb: false } : item);
          return setTimeout(() => json(res, 200, { items: page, next: start + lim < list.length ? page[page.length - 1].id : '' }), 500);
        }
        if (p === '/api/photos/show') return json(res, 200, { ok: true });
        const cam = /^\/api\/devices\/([^/]+)\/camera$/.exec(p);
        if (cam) {
          const id = decodeURIComponent(cam[1]);
          if (!st.links[id]?.camera?.on) return json(res, 404, { error: 'no camera stream' });
          res.writeHead(200, { 'Content-Type': 'application/x-orbit-video', 'Cache-Control': 'no-store' });
          res.write(camRec(1, Buffer.from(JSON.stringify(st.camera))));
          const set = camSubs.get(id) || new Set<ServerResponse>();
          camSubs.set(id, set.add(res));
          const ka = setInterval(() => res.write(camRec(0, Buffer.alloc(0))), 2000);
          req.on('close', () => { set.delete(res); clearInterval(ka); });
          return;
        }
        if (p === '/api/phone/screenshots') {
          if (m === 'PUT') {
            for (const k of ['on', 'clipboard', 'save'] as const) if (typeof b[k] === 'boolean') st.shots[k] = b[k];
            if (typeof b.folder === 'string') st.shots.folder = b.folder || st.shots.defaultFolder;
          }
          return json(res, 200, st.shots);
        }
        // PROTOCOL 31: PC screenshots to your devices, the latest received one, another PC's screen saved here
        if (p === '/api/pc/screenshots') {
          const ps = st.pcShots;
          const pick = st.devices.filter((d) => d.id !== st.selfId && ((d.source === 'report' && (d.kind === 'phone' || d.kind === 'tablet')) || (d.agent && d.source === 'agent')));
          if (m === 'PUT') {
            const targets = Array.isArray(b.targets) ? [...new Set(b.targets as unknown[])] : ps.targets;
            if (targets.some((t) => typeof t !== 'string' || !pick.some((d) => d.id === t))) return json(res, 400, { error: 'that device isn’t paired with this PC' });
            if (targets.length > 8) return json(res, 400, { error: 'at most 8 devices' });
            const on = typeof b.on === 'boolean' ? b.on : Array.isArray(b.targets) && !targets.length ? false : ps.on;
            if (on && !targets.length) return json(res, 400, { error: 'pick a device first' });
            Object.assign(ps, { on, targets, status: {}, error: {} });
            if (on) setTimeout(() => {
              if (!ps.on) return;
              for (const t of ps.targets) {
                const d = pick.find((x) => x.id === t);
                // Q is offline and has it off: the status its refusal sets; an offline PC: the send error
                if (t === 'android-9b1c4e7f20a35d68') ps.status[t] = 'Off on Pixel';
                else if (d?.agent && !d.online) ps.error[t] = `Couldn’t reach ${d.name}`;
              }
            }, 1500);
          }
          const devices = pick.map((d) => ({ id: d.id, name: d.name, kind: d.agent ? 'pc' : 'phone', status: ps.status[d.id] || '', error: ps.error[d.id] || '' }));
          return json(res, 200, { on: ps.on, targets: ps.targets, devices, clipboard: ps.clipboard, folders: ps.folders });
        }
        if (p === '/api/phone/screenshots/latest') return json(res, 200, st.latestShot);
        if (p === '/api/phone/screenshots/latest/open') return json(res, 200, { ok: true, name: st.latestShot.name });
        const grab = /^\/api\/devices\/([^/]+)\/screen\/shot$/.exec(p);
        if (grab && m === 'POST') {
          const d = find(decodeURIComponent(grab[1]));
          if (!d || !d.agent) return json(res, 400, { error: 'only PCs share their screen' });
          if (!d.online) return json(res, 502, { error: `Couldn’t reach ${d.name}` });
          const name = `${d.name} ${new Date().toISOString().slice(0, 19).replace('T', ' ').replace(/:/g, '.')}.png`;
          st.latestShot = { name, path: `C:\\Users\\you\\Pictures\\Orbit Screenshots\\${name}`, from: d.name, at: new Date().toISOString() };
          return setTimeout(() => json(res, 200, { ok: true, name, path: st.latestShot.path }), 900);
        }
        if (/\/screen\/info$/.test(p)) return json(res, 200, { enabled: true, monitors: [{ width: 1920, height: 1080, primary: true }] });
        json(res, 404, { error: 'not in the mock' });
      });
      server.httpServer?.once('listening', () => { if (process.env.ORBIT_RING) ring(); });
    },
  };
}

// A small gradient PNG, like the thumbnail the agent makes of a copied picture.
function pictureThumb(n: number): string {
  const w = 64, h = 36, raw = Buffer.alloc((w * 3 + 1) * h);
  for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) raw.set(n ? [40 + x * 2, 90 + y * 2, 120] : [210 - y * 3, 110 + x, 80 + y * 2], y * (w * 3 + 1) + 1 + x * 3);
  const chunk = (t: string, d: Buffer) => { const b = Buffer.concat([Buffer.from(t), d]), len = Buffer.alloc(4), crc = Buffer.alloc(4); len.writeUInt32BE(d.length); crc.writeUInt32BE(crc32(b)); return Buffer.concat([len, b, crc]); };
  const head = Buffer.alloc(13); head.writeUInt32BE(w, 0); head.writeUInt32BE(h, 4); head.set([8, 2, 0, 0, 0], 8);
  return 'data:image/png;base64,' + Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), chunk('IHDR', head), chunk('IDAT', deflateSync(raw)), chunk('IEND', Buffer.alloc(0))]).toString('base64');
}
