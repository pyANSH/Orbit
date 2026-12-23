// SPDX-License-Identifier: GPL-3.0-or-later
// Dev mock of Commands (PROTOCOL 57): GET /api/savedcommands and the routes that save, order, delete and test-run a
// command, with pretend runs whose output comes line by line. Just enough to design the page without Orbit.exe.
// ORBIT_MOCK_OFF=commands starts with the feature off; ORBIT_MOCK_COMMANDS=new also as never turned on (the page
// then shows what turning it on means); ORBIT_MOCK_COMMANDS=empty starts with no commands. ORBIT_MOCK_OS=linux gives
// the one shell Linux has.
import type { ServerResponse } from 'node:http';

type Run = { id: string; command: string; name: string; state: string; exit: number; startedAt: string; ms: number; by: string; output: string; cut?: boolean; error?: string };
type Cmd = { id: string; name: string; icon?: string; text: string; shell: string; distro?: string; dir?: string; timeoutSec: number; phones?: boolean; oneTap?: boolean; several?: boolean; agents?: boolean; pull?: boolean };

const ago = (min: number) => new Date(Date.now() - min * 60e3).toISOString();

export function commandsMock(isOn: () => boolean, setOn: (on: boolean) => void) {
  const os = process.env.ORBIT_MOCK_OS || 'windows', mode = process.env.ORBIT_MOCK_COMMANDS || '';
  const win = os === 'windows';
  let warned = mode !== 'new';
  let list: Cmd[] = mode === 'empty' || mode === 'new' ? [] : win ? [
    { id: 'c1a2b3c4d', name: 'Deploy the site', icon: 'globe', text: '#!/bin/bash\nset -e\ncd ~/projects/site\ngit pull --ff-only\nnpm ci && npm run build\nrsync -a dist/ web:/var/www/site/', shell: 'wsl', distro: 'Ubuntu-24.04', dir: '/home/ansh/projects/site', timeoutSec: 900, phones: true },
    { id: 'c2b3c4d5e', name: 'Restart the media server', icon: 'refresh', text: 'Restart-Service -Name "Jellyfin" -Force; Get-Service Jellyfin | Select-Object Status', shell: 'powershell', timeoutSec: 60, phones: true, oneTap: true },
    { id: 'c3c4d5e6f', name: 'Back up photos', icon: 'database', text: 'robocopy D:\\Photos \\\\nas\\backup\\Photos /MIR /R:1 /W:1 /NP', shell: 'cmd', dir: 'D:\\Photos', timeoutSec: 3600, phones: true },
    { id: 'c4d5e6f7a', name: 'Free disk space', icon: 'terminal', text: 'df -h / /mnt/c | tail -n +2', shell: 'wsl', timeoutSec: 30 },
  ] : [
    { id: 'c1a2b3c4d', name: 'Deploy the site', icon: 'globe', text: 'set -e\ncd ~/projects/site\ngit pull --ff-only\nnpm ci && npm run build', shell: 'sh', dir: '/home/ansh/projects/site', timeoutSec: 900, phones: true },
    { id: 'c4d5e6f7a', name: 'Free disk space', icon: 'terminal', text: 'df -h / | tail -n +2', shell: 'sh', timeoutSec: 30 },
  ];
  const runs = new Map<string, Run>(), last = new Map<string, Run>();
  if (list.length) {
    last.set('c1a2b3c4d', { id: 'r0000001', command: 'c1a2b3c4d', name: 'Deploy the site', state: 'done', exit: 0, startedAt: ago(42), ms: 48200, by: 'Pixel 8', output: '' });
    if (win) last.set('c2b3c4d5e', { id: 'r0000002', command: 'c2b3c4d5e', name: 'Restart the media server', state: 'failed', exit: 1, startedAt: ago(190), ms: 2300, by: 'Pixel 8', output: '' });
    if (win) last.set('c3c4d5e6f', { id: 'r0000003', command: 'c3c4d5e6f', name: 'Back up photos', state: 'timeout', exit: -1, startedAt: ago(60 * 26), ms: 3600e3, by: 'Desk PC', output: '' });
  }
  const json = (res: ServerResponse, code: number, v: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); return true; };
  const view = () => ({
    on: isOn(), warned, os, shells: win ? ['cmd', 'powershell', 'pwsh', 'wsl'] : ['sh'], maxText: 8000, maxName: 40, maxCount: 40, maxTimeout: 3600,
    allowed: ['Pixel 8'], asking: ['Galaxy Tab'], allowedPCs: ['Laptop'], askingPCs: [],
    commands: list.map((c) => { const l = last.get(c.id); return { ...c, running: l?.state === 'running', ...(l ? { last: { ...l, output: '' } } : {}) }; }),
  });
  const clean = (b: any, id: string): Cmd | string => {
    const name = String(b.name || '').trim(), text = String(b.text || '');
    if (!text.trim()) return 'Paste or type the command first.';
    if (!name) return 'Give the command a name.';
    if (b.shell === 'cmd' && /[\r\n]/.test(text.trim())) return 'Command Prompt runs one line. Join the lines with && or choose PowerShell.';
    return { id, name, icon: b.icon || '', text, shell: b.shell, distro: b.shell === 'wsl' ? b.distro || '' : '', dir: String(b.dir || '').trim(), timeoutSec: Number(b.timeoutSec) || 60, phones: !!b.phones, oneTap: !!b.oneTap, several: !!b.several, agents: !!b.agents, pull: !!b.pull };
  };
  // a pretend run: a few lines a second, then an exit code (a text with "fail" in it fails, one with "sleep" keeps going)
  function start(c: Cmd): Run {
    const r: Run = { id: 'r' + Math.random().toString(16).slice(2, 10), command: c.id, name: c.name, state: 'running', exit: 0, startedAt: new Date().toISOString(), ms: 0, by: 'Desk PC', output: '' };
    runs.set(r.id, r); last.set(c.id, r);
    const script = c.text.split('\n').filter((l) => l.trim() && !l.startsWith('#'));
    const linesOut = [...script.flatMap((l, i) => [`+ ${l.trim()}`, i % 2 ? 'ok' : `step ${i + 1} of ${script.length} done`]), /disk|df /.test(c.text) ? '/dev/sdc  1007G  412G  545G  44% /' : 'Finished without errors.'];
    const long = /sleep|robocopy|rsync/.test(c.text);
    let i = 0;
    const t = setInterval(() => {
      if (r.state !== 'running') { clearInterval(t); return; }
      r.ms = Date.now() - Date.parse(r.startedAt);
      if (i < linesOut.length) { r.output += linesOut[i++] + '\n'; return; }
      if (long && r.ms < 20000) { r.output += `copied ${Math.round(r.ms / 100)} files…\n`; return; }
      r.state = /fail|Jellyfin/.test(c.text) ? 'failed' : 'done'; r.exit = r.state === 'failed' ? 1 : 0;
      if (r.state === 'failed') r.output += 'Restart-Service : Cannot open Jellyfin service on computer \'.\'.\n';
      clearInterval(t);
    }, 450);
    return r;
  }
  return (p: string, m: string, b: any, res: ServerResponse): boolean => {
    const base = '/api/savedcommands';
    if (!p.startsWith(base)) return false;
    const rest = p.slice(base.length).split('/').filter(Boolean);
    if (!rest.length && m === 'GET') return json(res, 200, view());
    if (rest[0] === 'shells') return json(res, 200, { shells: view().shells, distros: win ? [{ name: 'Ubuntu-24.04', default: true }, { name: 'Debian', default: false }] : [] });
    if (rest[0] === 'on' && m === 'PUT') {
      if (b.on && !warned && !b.understood) return json(res, 409, { error: 'Read what turning this on means first.' });
      if (b.on) warned = true;
      setOn(!!b.on);
      return json(res, 200, view());
    }
    if (rest[0] === 'order' && m === 'PUT') {
      const ids: string[] = b.ids || [];
      list = [...list].sort((x, y) => (ids.indexOf(x.id) + 1 || 999) - (ids.indexOf(y.id) + 1 || 999));
      return json(res, 200, view());
    }
    if (rest[0] === 'runs') {
      const r = runs.get(rest[1]);
      if (!r) return json(res, 404, { error: 'that run isn’t kept any more' });
      if (rest[2] === 'stop') { if (r.state !== 'running') return json(res, 404, { error: 'that command isn’t running' }); r.state = 'stopped'; r.exit = -1; r.ms = Date.now() - Date.parse(r.startedAt); return json(res, 200, { ok: true }); }
      if (r.state === 'running') r.ms = Date.now() - Date.parse(r.startedAt);
      return json(res, 200, r);
    }
    if (!rest.length && m === 'POST') {
      if (list.length >= 40) return json(res, 400, { error: 'Orbithread keeps 40 commands at most. Delete one first.' });
      const c = clean(b, b.id || 'c' + Math.random().toString(16).slice(2, 10));
      if (typeof c === 'string') return json(res, 400, { error: c });
      list.splice(typeof b.at === 'number' && b.at >= 0 && b.at < list.length ? b.at : list.length, 0, c);
      return json(res, 200, view());
    }
    const i = list.findIndex((c) => c.id === rest[0]);
    if (i < 0) return json(res, 404, { error: 'that command isn’t saved here any more' });
    if (rest[1] === 'run' && m === 'POST') {
      if (last.get(list[i].id)?.state === 'running' && !list[i].several) return json(res, 409, { error: `“${list[i].name}” is still running.` });
      return json(res, 200, start(list[i]));
    }
    if (m === 'PUT') {
      const c = clean(b, list[i].id);
      if (typeof c === 'string') return json(res, 400, { error: c });
      list[i] = c;
      return json(res, 200, view());
    }
    if (m === 'DELETE') { last.delete(list[i].id); list.splice(i, 1); return json(res, 200, view()); }
    return false;
  };
}
