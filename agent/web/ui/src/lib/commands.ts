// SPDX-License-Identifier: GPL-3.0-or-later
// Commands (feature "commands", PROTOCOL 57): commands saved on this computer that an allowed phone starts by id.
// This file is the page's logic (components/CommandsSettings.svelte only draws): the calls to this computer's own
// routes, the shell guessed from a pasted text, the name suggested from it, the same checks the agent makes
// (config/runcommands.go SavedCommand.Valid), and how a run's result reads. Pure, so tests can run it.
import { api } from './api';

export type Shell = 'cmd' | 'powershell' | 'pwsh' | 'wsl' | 'sh';
export type RunState = 'running' | 'done' | 'failed' | 'timeout' | 'stopped';

export interface Run { id: string; command: string; name: string; state: RunState; exit: number; startedAt: string; ms: number; by: string; output: string; cut?: boolean; error?: string }
export interface SavedCommand {
  id: string; name: string; icon?: string; text: string; shell: Shell; distro?: string; dir?: string; timeoutSec: number;
  phones?: boolean; oneTap?: boolean; several?: boolean; agents?: boolean; pull?: boolean; running?: boolean; last?: Run;
}
export interface CommandList {
  on: boolean; warned: boolean; commands: SavedCommand[]; shells: Shell[]; os: string;
  maxText: number; maxName: number; maxCount: number; maxTimeout: number; allowed: string[]; asking: string[]; allowedPCs?: string[]; askingPCs?: string[];
}
export interface Distro { name: string; default: boolean }
// What the editor holds for one command (a new one has no id yet).
export interface Draft { id?: string; name: string; icon: string; text: string; shell: Shell; distro: string; dir: string; timeoutSec: number; phones: boolean; oneTap: boolean; several: boolean; agents: boolean; pull: boolean }

export const LIMITS = { maxText: 8000, maxName: 40, maxCount: 40, maxTimeout: 3600, maxDir: 1024, defaultTimeout: 60 };

export const SHELL_NAME: Record<Shell, string> = { cmd: 'Command Prompt', powershell: 'PowerShell', pwsh: 'PowerShell 7', wsl: 'WSL', sh: 'Terminal' };
// One line under the picker: what the choice means for the text.
export const SHELL_LINE: Record<Shell, string> = {
  cmd: 'One line, as you would type it in Command Prompt.',
  powershell: 'Windows PowerShell, without your profile.',
  pwsh: 'PowerShell 7, without your profile.',
  wsl: 'Linux on this PC: bash, as a login shell.',
  sh: 'The system shell (sh), from your home folder.',
};

// The icons a command can have (lib/icons.ts names; the phone has the same set).
export const ICONS = ['terminal', 'play', 'refresh', 'power', 'download', 'upload', 'folder', 'database', 'globe', 'server', 'package', 'sparkles', 'moon', 'coffee', 'music', 'lock'];

// Time limits offered; another saved value shows as its own option.
export const TIMEOUTS = [10, 30, 60, 300, 900, 1800, 3600];
export function timeoutText(sec: number): string {
  if (sec < 60) return `${sec} seconds`;
  if (sec % 3600 === 0) return sec === 3600 ? '1 hour' : `${sec / 3600} hours`;
  if (sec % 60 === 0) return sec === 60 ? '1 minute' : `${sec / 60} minutes`;
  return `${Math.floor(sec / 60)} min ${sec % 60} s`;
}

// ---- this computer's routes (the dashboard only; no device reaches them) ----
const BASE = '/api/savedcommands';
const body = (d: Draft, at?: number) => ({ id: d.id, name: d.name.trim(), icon: d.icon, text: d.text, shell: d.shell, distro: d.shell === 'wsl' ? d.distro : '',
  dir: d.dir.trim(), timeoutSec: d.timeoutSec, phones: d.phones, oneTap: d.oneTap, several: d.several, agents: d.agents, pull: d.pull, ...(at === undefined ? {} : { at }) });
export const getCommands = () => api<CommandList>(BASE);
export const getShells = () => api<{ shells: Shell[]; distros: Distro[] }>(`${BASE}/shells`, { timeout: 35000 }); // a stopped WSL starts first
export const setCommandsOn = (on: boolean, understood = false) => api<CommandList>(`${BASE}/on`, { method: 'PUT', body: { on, understood } });
export const createCommand = (d: Draft, at?: number) => api<CommandList>(BASE, { method: 'POST', body: body(d, at) });
export const updateCommand = (d: Draft) => api<CommandList>(`${BASE}/${d.id}`, { method: 'PUT', body: body(d) });
export const deleteCommand = (id: string) => api<CommandList>(`${BASE}/${id}`, { method: 'DELETE' });
export const orderCommands = (ids: string[]) => api<CommandList>(`${BASE}/order`, { method: 'PUT', body: { ids } });
// A completed run may already have been evicted by the time its widget is shown again.
export const runGone = (e: unknown) => (e as {status?:number})?.status === 404;
export const needsRunConfirmation = (command: Pick<SavedCommand,'oneTap'>) => command.oneTap !== true;
export const testCommand = (id: string) => api<Run>(`${BASE}/${id}/run`, { method: 'POST' });
export const getRun = (id: string) => api<Run>(`${BASE}/runs/${id}`);
export const stopRun = (id: string) => api(`${BASE}/runs/${id}/stop`, { method: 'POST' });

// ---- the shell a pasted text is for ----
const lines = (text: string) => text.replace(/\r\n?/g, '\n').split('\n');
const firstLine = (text: string) => lines(text).map((l) => l.trim()).find((l) => l) || '';

const POWERSHELL = /(^|[\s;|(])(Get|Set|New|Remove|Start|Stop|Restart|Invoke|Write|Test|Out|Import|Export|Select|Where|ForEach|Add|Clear|Copy|Move|Rename|Enable|Disable|Wait|Read|Convert|ConvertTo|ConvertFrom|Measure|Sort|Format)-[A-Z][A-Za-z]+|\$env:|\$PS[A-Z]|\$_\b|\[System\.|-ErrorAction\b|^\s*param\s*\(/m;
const CMD = /%[A-Za-z_][A-Za-z0-9_()]*%|^\s*@?echo (off|on)\b|^\s*(rem|::)\s|^\s*(dir|copy|xcopy|robocopy|del|move|ren|md|rd|cls|type|start|tasklist|taskkill|ipconfig|shutdown|schtasks|net|sc|reg|setx?)\b(?! *=)|^\s*cd\s+\/d\b|\.(bat|cmd)\b|^\s*[A-Za-z]:\\/im;
const BASH = /^\s*(sudo|apt|apt-get|dnf|pacman|brew|systemctl|journalctl|chmod|chown|export|source|grep|sed|awk|cat|ls|tail|head|rsync|ssh|scp|make|docker|kubectl|tmux|crontab|ln|mkdir -p|rm -rf?)\b|\$\(|\$\{|(^|\s)~\/|(^|\s)\.\/|\/(home|mnt|usr|etc|var|opt|tmp)\/|^\s*(if \[|fi|done|esac)\b|2>&1|\|\s*(grep|awk|sed|xargs|tee|wc)\b/m;

export interface Guess { shell: Shell; why: string }

// guessShell: where a pasted text most likely runs, among the shells this computer has. why is one short sentence the
// editor shows next to the choice, so the person sees it was a guess.
export function guessShell(text: string, shells: Shell[]): Guess {
  const has = (s: Shell) => shells.includes(s);
  const pick = (want: Shell[], why: string): Guess => ({ shell: want.find(has) || shells[0] || 'sh', why });
  if (!has('cmd') && !has('powershell') && !has('wsl')) return { shell: has('sh') ? 'sh' : shells[0] || 'sh', why: '' }; // Linux and macOS: one shell
  const t = text.trim(), first = firstLine(t), many = lines(t).filter((l) => l.trim()).length > 1;
  if (!t) return pick(['powershell', 'cmd'], '');
  if (/^#!.*\b(bash|sh|zsh|dash|env)\b/.test(first)) return pick(['wsl', 'powershell'], 'It starts with a Linux script line, so it runs in WSL.');
  if (/^#!.*\b(pwsh|powershell)\b/i.test(first)) return pick(['pwsh', 'powershell'], 'It starts with a PowerShell script line.');
  if (/^(wsl|wsl\.exe|bash\.exe)(\s|$)/i.test(first)) return pick(many ? ['powershell', 'cmd'] : ['cmd', 'powershell'], 'It starts WSL itself, so it runs from Windows.');
  if (/^(powershell|pwsh)(\.exe)?\s/i.test(first)) return pick(many ? ['powershell'] : ['cmd', 'powershell'], 'It starts PowerShell itself, so it runs from Windows.');
  if (POWERSHELL.test(t)) return pick(['powershell', 'pwsh'], 'It looks like PowerShell.');
  if (CMD.test(t) && !many) return pick(['cmd', 'powershell'], 'It looks like a Command Prompt line.');
  if (BASH.test(t)) return pick(['wsl', 'powershell'], has('wsl') ? 'It looks like a Linux command, so it runs in WSL.' : '');
  if (CMD.test(t)) return pick(['powershell', 'cmd'], 'Command Prompt takes one line, so several lines run in PowerShell.');
  if (!many && /&&|\|\|/.test(t)) return pick(['cmd', 'powershell'], 'Windows PowerShell doesn’t know && and ||, Command Prompt does.');
  return pick(['powershell', 'cmd'], '');
}

// ---- the name a pasted text suggests ----
const cap = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s);
const cut = (s: string, max: number) => (s.length <= max ? s : s.slice(0, max - 1).trimEnd() + '…');
const SCRIPT_EXT = /\.(sh|bash|zsh|bat|cmd|ps1|exe|py|js|ts|rb|pl)$/i;

// suggestName: a comment on the first line names the command ("# Deploy the site"); otherwise the program and what
// follows it up to the first option or operator ("git pull && npm run build" → "Git pull", "C:\tools\backup.bat" →
// "Backup"). '' when the text has nothing to go by.
export function suggestName(text: string, max = LIMITS.maxName): string {
  const ls = lines(text).map((l) => l.trim()).filter((l) => l && !l.startsWith('#!'));
  if (!ls.length) return '';
  const note = /^(#+|\/\/|::|rem\s|<#)\s*(.*?)\s*(#>)?$/i.exec(ls[0]);
  if (note && note[2].replace(/[^\p{L}\p{N}]/gu, '').length >= 2) return cut(cap(note[2].replace(/\s+/g, ' ')), max);
  const line = ls.find((l) => !/^(#|\/\/|::|rem\s|@?echo off|set -[a-z]+$|setlocal|\$ErrorActionPreference)/i.test(l)) || ls[0];
  const words: string[] = [];
  for (let w of line.match(/"[^"]*"|'[^']*'|\S+/g) || []) { // a quoted path with spaces is one word
    if (/^(&&|\|\||[|;&<>]|[0-9]?>>?.*)$/.test(w)) break;
    if (!words.length && /^(sudo|call|start|exec|time|nohup|&|\.)$/i.test(w)) continue;
    if (!words.length && /^[A-Za-z_][A-Za-z0-9_]*=/.test(w)) continue; // VAR=value before the program
    if (/^(-|\/[A-Za-z?]$)/.test(w)) { if (words.length) break; continue; }
    w = w.replace(/^["']|["']$/g, '');
    if (!words.length) w = (w.split(/[\\/]/).filter(Boolean).pop() || w).replace(SCRIPT_EXT, '');
    w = w.replace(/[;&|]+$/, '');
    if (!w || /["'`$(){}%]/.test(w)) break;
    words.push(w);
    if (words.length === 3) break;
  }
  return cut(cap(words.join(' ').replace(/[_]+/g, ' ')), max);
}

// ---- the same checks the agent makes: '' when the draft can be saved ----
export function draftProblem(d: Draft, lim: Pick<CommandList, 'maxText' | 'maxName' | 'maxTimeout'> = LIMITS): string {
  const name = d.name.trim(), bytes = new TextEncoder().encode(d.text).length;
  if (!d.text.trim()) return 'Paste or type the command first.';
  if (bytes > lim.maxText) return `A command can be ${lim.maxText} characters at most. Save a longer one as a script file and run that.`;
  if (d.text.includes('\0')) return 'The command has characters Orbithread can’t pass on.';
  if (!name) return 'Give the command a name.';
  if ([...name].length > lim.maxName || /[\u0000-\u001f\u007f]/.test(name)) return `A name can be ${lim.maxName} characters at most.`;
  if (d.shell === 'cmd' && /[\r\n]/.test(d.text.trim())) return 'Command Prompt runs one line. Join the lines with && or choose PowerShell.';
  if (d.shell === 'wsl' && d.distro && !/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(d.distro)) return 'That isn’t a WSL distribution’s name.';
  const dir = d.dir.trim();
  if (new TextEncoder().encode(dir).length > LIMITS.maxDir || /[\u0000-\u001f\u007f]/.test(dir)) return 'That folder isn’t a path Orbithread can use.';
  if (d.shell === 'wsl' && dir && !dir.startsWith('/') && dir !== '~') return 'In WSL the folder is a Linux path, such as /home/you/project.';
  if ((d.agents || d.pull) && (!dir || dir === '~')) return d.agents ? 'Choose the project’s folder first: agents only run commands in a folder you chose.' : 'Choose the project’s folder first: the newest code goes there.';
  if (!Number.isInteger(d.timeoutSec) || d.timeoutSec < 1 || d.timeoutSec > lim.maxTimeout) return `The time limit is between 1 second and ${lim.maxTimeout / 60} minutes.`;
  return '';
}

export const emptyDraft = (shell: Shell): Draft => ({ name: '', icon: 'terminal', text: '', shell, distro: '', dir: '', timeoutSec: LIMITS.defaultTimeout, phones: false, oneTap: false, several: false, agents: false, pull: false });
export const draftOf = (c: SavedCommand): Draft => ({ id: c.id, name: c.name, icon: c.icon || 'terminal', text: c.text, shell: c.shell, distro: c.distro || '', dir: c.dir || '',
  timeoutSec: c.timeoutSec || LIMITS.defaultTimeout, phones: !!c.phones, oneTap: !!c.oneTap, several: !!c.several, agents: !!c.agents, pull: !!c.pull });
export const sameDraft = (a: Draft, b: Draft) => JSON.stringify({ ...a, name: a.name.trim(), dir: a.dir.trim() }) === JSON.stringify({ ...b, name: b.name.trim(), dir: b.dir.trim() });

// copyName: "Backup" → "Backup copy" → "Backup copy 2", never one the list has, never past the limit.
export function copyName(name: string, taken: string[], max = LIMITS.maxName): string {
  const base = name.replace(/ copy( \d+)?$/, '');
  for (let n = 1; n < 100; n++) {
    const tail = n === 1 ? ' copy' : ` copy ${n}`, s = cut(base, max - tail.length).replace(/…$/, '') + tail;
    if (!taken.includes(s)) return s;
  }
  return cut(name, max);
}

// ---- how a run reads ----
export function tookText(ms: number): string {
  if (ms < 950) return `${Math.max(0.1, Math.round(ms / 100) / 10)} s`;
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} s`;
  const two = (a: number, au: string, b: number, bu: string) => (b ? `${a} ${au} ${b} ${bu}` : `${a} ${au}`);
  if (s < 3600) return two(Math.floor(s / 60), 'min', s % 60, 's');
  return two(Math.floor(s / 3600), 'h', Math.floor((s % 3600) / 60), 'min');
}
export function agoText(at: string, now: number): string {
  const s = Math.max(0, Math.round((now - Date.parse(at)) / 1000));
  if (!Number.isFinite(s)) return '';
  if (s < 45) return 'just now';
  if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min ago`;
  if (s < 86400) return `${Math.round(s / 3600)} h ago`;
  return `${Math.round(s / 86400)} d ago`;
}
export type Tone = 'live' | 'ok' | 'bad' | 'warn' | 'none';
export const runTone = (r?: Run | null): Tone => (!r ? 'none' : r.state === 'running' ? 'live' : r.state === 'done' ? 'ok' : r.state === 'failed' ? 'bad' : 'warn');
// runWord: the state in a word or two ("Worked", "Failed, exit 3").
export function runWord(r: Run): string {
  switch (r.state) {
    case 'running': return 'Running';
    case 'done': return 'Worked';
    case 'failed': return r.error ? 'Couldn’t start' : r.exit >= 0 ? `Failed, exit ${r.exit}` : 'Failed';
    case 'timeout': return 'Ran out of time';
    case 'stopped': return 'Stopped';
  }
  return r.state;
}
// runLine: a command's last result in one line ("Worked in 2 s · 3 min ago · from Pixel").
export function runLine(r: Run | undefined | null, now: number, here = ''): string {
  if (!r) return 'Not run yet';
  if (r.state === 'running') return `Running for ${tookText(Math.max(r.ms, now - Date.parse(r.startedAt) || 0))}${r.by && r.by !== here ? ` · from ${r.by}` : ''}`;
  const head = r.error ? `Couldn’t start: ${r.error}` : r.state === 'timeout' ? `Ran out of time after ${tookText(r.ms)}` : r.state === 'stopped' ? `Stopped after ${tookText(r.ms)}` : `${runWord(r)} in ${tookText(r.ms)}`;
  return [head, agoText(r.startedAt, now), r.by && r.by !== here ? `from ${r.by}` : ''].filter(Boolean).join(' · ');
}
// whereText: where a command runs, for its row ("WSL · Ubuntu · ~/app").
export const whereText = (c: Pick<SavedCommand, 'shell' | 'distro' | 'dir'>) => [SHELL_NAME[c.shell] || c.shell, c.shell === 'wsl' ? c.distro : '', c.dir].filter(Boolean).join(' · ');
// textPreview: the command on one line for its row.
export const textPreview = (text: string) => lines(text).map((l) => l.trim()).filter((l) => l && !l.startsWith('#!')).join(' ⏎ ');
// phonesLine: who can start commands, for the page's last group. pcsLine: whose agents can start the marked ones.
const names = (a: string[]) => (a.length <= 2 ? a.join(' and ') : `${a.slice(0, -1).join(', ')} and ${a[a.length - 1]}`);
export function phonesLine(allowed: string[], asking: string[]): string {
  if (!allowed.length && !asking.length) return 'No phone is allowed to run commands yet.';
  return [allowed.length ? `${names(allowed)} can run them.` : '', asking.length ? `${names(asking)} can ask: Orbithread asks here first, each time.` : ''].filter(Boolean).join(' ');
}
export function pcsLine(allowed: string[] = [], asking: string[] = []): string {
  if (!allowed.length && !asking.length) return 'No other computer’s agents are allowed to run commands yet.';
  return [allowed.length ? `Agents on ${names(allowed)} can run the marked ones.` : '', asking.length ? `Agents on ${names(asking)} can ask: Orbithread asks here first, each time.` : ''].filter(Boolean).join(' ');
}
