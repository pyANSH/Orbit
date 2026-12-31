// SPDX-License-Identifier: GPL-3.0-or-later
// Dev mock of Coding mode (PROTOCOL 53): GET/PUT /api/coding, the test, the preview, the log and the power hogs,
// and the coding_on / coding_off actions on the mock's own PC. Just enough to design the settings page, the header
// chip and the hogs list without Orbit.exe. ORBIT_MOCK_CODING_OFF=1 starts with it off; ORBIT_MOCK_OS=darwin shows the
// Mac's "Windows only" rows; ORBIT_MOCK_METER=1 adds watts and today's cost.
import type { ServerResponse } from 'node:http';

const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
export function codingDefaults() {
  return {
    schedule: { mode: 'auto', cheapWindows: [{ name: 'MSEDCL daytime discount', start: '09:00', end: '17:00', days: [...DAYS] }], autoOnWhen: 'outsideCheapWindowsAndIdle', idleMinutes: 10, exitWhenUserActive: true },
    profile: { powerSaver: true, keepAwake: true, screenOff: false, screenOffAfterMinutes: 2, cpuBoost: 'off', cpuMaxPercent: 70,
      efficiencyMode: { enabled: true, apps: ['chrome.exe', 'msedge.exe', 'firefox.exe', 'Teams.exe', 'ms-teams.exe', 'Discord.exe', 'Spotify.exe', 'Slack.exe', 'steam.exe', 'EpicGamesLauncher.exe', 'OneDrive.exe', 'Dropbox.exe'],
        protect: ['Orbit.exe', 'WindowsTerminal.exe', 'pwsh.exe', 'powershell.exe', 'cmd.exe', 'node.exe', 'bun.exe', 'deno.exe', 'python*.exe', 'git.exe', 'claude*', 'codex*', 'Code.exe', 'Cursor.exe', 'docker*', 'com.docker*', 'wsl*', 'vmmem*', 'tailscale*'] } },
    agents: { processNames: ['claude*', 'codex*'], heavyRunPrompt: true },
    watchdog: { enabled: true, cpuPercent: 25, gpuPercent: 25, sustainedMinutes: 10, onlyWhenAway: true, notify: ['island', 'phones'], ignoreList: [] as string[], cpuFullLoadWatts: 65,
      autoKill: { enabled: true, onlyInAutoMode: true, onlyWhenAway: true, throttleFirstMinutes: 5, warningSeconds: 120, graceSeconds: 15, maxKillsPerHour: 3, killOrphansOfProtected: true, neverKill: [] as string[] } },
    nightSleep: { enabled: false, afterIdleMinutes: 30, onlyWhenNoAgentRunning: true },
    meter: { enabled: process.env.ORBIT_MOCK_METER === '1', source: process.env.ORBIT_MOCK_METER === '1' ? 'manual-watts' : 'none', tuya: { deviceId: '', localKey: '', ip: '', version: '3.3' }, manualWatts: 96, baselineWatts: 0, ratePerUnit: 15, cheapRatePerUnit: 14.15, currency: 'INR' },
  };
}

const merge = (a: any, b: any): any => {
  if (!b || typeof b !== 'object' || Array.isArray(b)) return b;
  const out = { ...a };
  for (const [k, v] of Object.entries(b)) out[k] = a && typeof a[k] === 'object' && !Array.isArray(a[k]) ? merge(a[k], v) : v;
  return out;
};

export function codingMock(onChange: () => void) {
  let cfg = codingDefaults();
  const st = { on: process.env.ORBIT_MOCK_CODING_OFF !== '1', source: 'auto', until: '' };
  const log: { time: string; kind: string; text: string }[] = [
    { time: new Date(Date.now() - 40 * 60e3).toISOString(), kind: 'enter', text: 'On: outside cheap hours and idle for 10 min' },
    { time: new Date(Date.now() - 25 * 60e3).toISOString(), kind: 'warn', text: 'node.exe at 52% CPU for 25 min: closing in 2:00' },
    { time: new Date(Date.now() - 23 * 60e3).toISOString(), kind: 'kill', text: 'Closed node.exe (52% CPU for 25 min). Saved about 34 W' },
  ];
  const ends = () => new Date(Date.now() + 95e3).toISOString();
  const hogs: any[] = [
    { pid: 4120, createTime: 1, name: 'node.exe', cpu: 45, gpu: 0, minutesOver: 20, watts: 29, parentPid: 300, parentName: 'WindowsTerminal.exe', orphaned: 'no', protected: true, neverKill: '', hog: true, stage: 'asked' },
    { pid: 5032, createTime: 1, name: 'blender.exe', cpu: 38, gpu: 61, minutesOver: 14, watts: 25, parentPid: 1, parentName: 'explorer.exe', orphaned: 'no', protected: false, hog: true, stage: 'warning', auto: true, ends: ends() },
    { pid: 6100, createTime: 1, name: 'python.exe', cpu: 0, gpu: 0, minutesOver: 0, watts: 0, parentPid: 77, parentName: 'cmd.exe', orphaned: 'yes', protected: true, hog: false, stage: 'killed', result: 'Closed after 25 min at 52% CPU', canRestart: true },
    { pid: 7001, createTime: 1, name: 'chrome.exe', cpu: 6, gpu: 2, minutesOver: 0, watts: 4, parentPid: 1, parentName: 'explorer.exe', orphaned: 'no', protected: false, hog: false, throttled: true },
    { pid: 7002, createTime: 1, name: 'Code.exe', cpu: 3, gpu: 0, minutesOver: 0, watts: 2, parentPid: 1, parentName: 'explorer.exe', orphaned: 'no', protected: true, hog: false },
  ];
  if (process.env.ORBIT_MOCK_DEVICES === 'home') hogs.splice(0, hogs.length, ...([['Spotlight', 9.1, 6], ['Brave Browser Helper (Renderer)', 4.6, 3], ['WindowServer', 2.2, 1], ['Orbithread', 0.9, 0], ['coreaudiod', 0.6, 0], ['Codex', 0.4, 0]] as const)
    .map(([name, cpu, watts], i) => ({ pid: 900 + i, name, cpu, gpu: 0, minutesOver: 0, watts, hard: name === 'WindowServer', orphaned: 'no' })));
  const os = process.env.ORBIT_MOCK_OS || 'windows';
  const status = () => ({ on: st.on, source: st.on ? st.source : '', ...(st.on && st.until ? { until: st.until } : {}), schedule: cfg.schedule.mode,
    ...(cfg.meter.enabled && st.on ? { watts: 96, costToday: 11.2, currency: cfg.meter.currency } : {}) });
  const steps = (status: string) => [
    { id: 'power-saver', name: 'Power saver', detail: 'On', status },
    { id: 'keep-awake', name: 'Keep the PC awake', detail: 'The screen may still turn off', status },
    cfg.profile.screenOff ? { id: 'screen-timeout', name: 'Screen off after', detail: `${cfg.profile.screenOffAfterMinutes} min (was 10 min)`, status }
      : { id: 'screen-timeout', name: 'Screen turns off', detail: 'Left as it is', status: 'skipped' },
    { id: 'cpu-boost', name: 'CPU boost', detail: 'Off (was Aggressive)', status: status === 'ok' ? 'failed' : status, ...(status === 'ok' ? { code: 'needs-admin', message: 'Access denied' } : {}) },
    { id: 'cpu-max', name: 'Highest CPU speed', detail: `${cfg.profile.cpuMaxPercent}% (was 100%)`, status: status === 'ok' ? 'skipped' : status, ...(status === 'ok' ? { code: 'needs-admin' } : {}) },
    { id: 'efficiency', name: 'Efficiency mode', detail: 'chrome.exe, Teams.exe, Spotify.exe', status },
  ];
  const view = (problems?: string[]) => ({ config: cfg, ...(problems?.length ? { problems } : {}), status: status(), reason: st.on ? 'Outside cheap hours and idle for 12 min' : 'Inside cheap hours (09:00–17:00)', steps: steps('ok'), hogs, os, ...(process.env.ORBIT_MOCK_DEVICES === 'home' ? { meter: { watts: 13.1, kwhToday: 0.14, cheapKWhToday: 0, costToday: 2.1, currency: 'INR', hasKey: false, source: 'computer' } } : {}) });
  const json = (res: ServerResponse, code: number, v: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); return true; };
  const note = (kind: string, text: string) => log.unshift({ time: new Date().toISOString(), kind, text });

  return {
    // the self device's fields while the feature is on
    device: (on: boolean) => (on && os !== 'linux' ? { codingMode: status(), extra: ['coding_on', 'coding_off'] } : null),
    // coding_on / coding_off from POST /api/action
    action(a: string, b: any) {
      if (a === 'coding_on') {
        st.on = true; st.source = 'manual';
        st.until = Number(b.value) > 0 ? new Date(Date.now() + Number(b.value) * 60e3).toISOString() : b.until ? (() => { const [h, m] = String(b.until).split(':').map(Number); const t = new Date(); t.setHours(h, m, 0, 0); if (t.getTime() <= Date.now()) t.setDate(t.getDate() + 1); return t.toISOString(); })() : '';
        note('manual', `Turned on by hand${st.until ? ' for a while' : ''}`);
      } else { st.on = false; st.until = ''; note('manual', 'Turned off by hand'); }
      onChange();
    },
    handle(p: string, m: string, b: any, res: ServerResponse): boolean {
      if (!p.startsWith('/api/coding')) return false;
      if (p === '/api/coding' && m === 'GET') return json(res, 200, view());
      if (p === '/api/coding' && m === 'PUT') {
        const problems: string[] = [];
        if (b.reset) { cfg = codingDefaults(); note('settings', 'Settings reset to the defaults'); }
        else {
          cfg = merge(cfg, b);
          if (!(cfg.schedule.idleMinutes >= 1 && cfg.schedule.idleMinutes <= 240)) { problems.push(`schedule.idleMinutes: ${cfg.schedule.idleMinutes} isn't between 1 and 240; using 10`); cfg.schedule.idleMinutes = 10; }
        }
        onChange();
        return json(res, 200, view(problems));
      }
      if (p === '/api/coding/test' && m === 'POST') {
        st.on = true; st.source = 'test'; st.until = new Date(Date.now() + 5 * 60e3).toISOString(); note('test', 'Testing for 5 minutes'); onChange();
        return json(res, 200, { steps: steps('ok'), until: st.until, on: true });
      }
      if (p === '/api/coding/meter/history') return json(res, 200, meterHistoryMock());
      if (p === '/api/coding/dryrun') return json(res, 200, { steps: steps('planned') });
      if (p === '/api/coding/log') return json(res, 200, { entries: log });
      if (p === '/api/coding/hogs' && m === 'GET') { const w = hogs.find((h) => h.stage === 'warning'); if (w && Date.parse(w.ends) < Date.now()) w.ends = ends(); return json(res, 200, { hogs }); }
      const hm = /^\/api\/coding\/hogs\/(\d+)\/([a-z]+)$/.exec(p);
      if (hm && m === 'POST') {
        const h = hogs.find((x) => x.pid === Number(hm[1]));
        if (!h) return json(res, 404, { error: 'no such process' });
        const a = hm[2];
        if ((a === 'kill' || a === 'killtree') && !b.confirm) return json(res, 400, { error: 'a kill needs "confirm":true' });
        if (a === 'throttle') Object.assign(h, { stage: 'throttled', throttled: true });
        else if (a === 'kill' || a === 'killtree' || a === 'killnow') { Object.assign(h, { stage: 'killed', result: `Closed ${h.name}`, canRestart: true, cpu: 0, gpu: 0, watts: 0 }); note('kill', `Closed ${h.name}`); }
        else if (a === 'keep' || a === 'alwayskeep') { h.stage = 'kept'; if (a === 'alwayskeep') cfg.watchdog.autoKill.neverKill.push(h.name); }
        else if (a === 'ignore' || a === 'alwaysignore') { h.stage = 'ignored'; if (a === 'alwaysignore') cfg.watchdog.ignoreList.push(h.name); }
        else if (a === 'restart') { Object.assign(h, { stage: '', result: '', canRestart: false, hog: false }); note('restart', `Started ${h.name} again`); }
        else return json(res, 400, { error: 'unknown action' });
        return json(res, 200, { ok: true, hog: h });
      }
      return json(res, 404, { error: 'not found' });
    },
  };
}

// meterHistoryMock: 30 days and 24 hours of made-up readings for the savings chart (a 150 W idle PC, 85 W in Coding mode).
function meterHistoryMock() {
  const base = 150, on = 85, days: object[] = [], hours: object[] = [];
  let mk = 0, mc = 0, sk = 0, sc = 0, week = 0;
  for (let i = 29; i >= 0; i--) {
    const d = new Date(Date.now() - i * 864e5), onH = i > 20 ? 0 : 9 + (i % 4), kwh = 2.2 + (i % 5) * 0.3, onKWh = onH * on / 1000;
    const savedKWh = onH * (base - on) / 1000, cost = kwh * 14.8, savedCost = savedKWh * 15;
    days.push({ day: d.toISOString().slice(0, 10), kwh, cost, onH, onKWh, savedKWh, savedCost });
    if (d.getMonth() === new Date().getMonth()) { mk += kwh; mc += cost; sk += savedKWh; sc += savedCost; }
    if (i < 7) week += savedCost;
  }
  for (let i = 23; i >= 0; i--) {
    const d = new Date(Date.now() - i * 36e5), hr = d.getHours(), onH = hr >= 17 || hr < 9 ? 1 : 0;
    hours.push({ at: `${d.toISOString().slice(0, 10)}T${String(hr).padStart(2, '0')}`, kwh: onH ? on / 1000 : 0.13 + (hr % 3) * 0.02, onH, savedKWh: onH ? (base - on) / 1000 : 0 });
  }
  return { currency: 'INR', baselineWatts: base, baselineSource: 'measured', idleHours: 42, days, hours, onWatts: on,
    month: { kwh: mk, cost: mc, savedKWh: sk, savedCost: sc }, projectedSavedCost: week / 7 * 31 };
}
