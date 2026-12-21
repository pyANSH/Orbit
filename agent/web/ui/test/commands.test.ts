// SPDX-License-Identifier: GPL-3.0-or-later
// Commands (lib/commands.ts, CommandsSettings.svelte, PROTOCOL 57): the shell guessed from a pasted text, the name
// suggested from it, the checks that mirror the agent's, how a run reads, and the page: on the Commands feature's
// page, every row it indexes drawn, found by the words people use, off until turned on.
import { describe, expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  ICONS, LIMITS, SHELL_NAME, TIMEOUTS, agoText, copyName, draftOf, draftProblem, emptyDraft, guessShell, phonesLine, runLine, runTone, runWord, sameDraft,
  pcsLine, suggestName, textPreview, timeoutText, tookText, whereText, type Draft, type Run, type Shell,
} from '../src/lib/commands';
import { FEATURES, FEATURE_ICON, FEATURE_UI } from '../src/lib/features';
import { shownOf } from '../src/lib/featuregroups';
import { PARTS, featurePage, hereOf, pageParts, placeOf, searchPages, settingsItems, type SettingsHost } from '../src/lib/settings';
import { I as ALL_ICONS } from '../src/lib/icons';

const WINDOWS: Shell[] = ['cmd', 'powershell', 'pwsh', 'wsl'];
const NO_WSL: Shell[] = ['cmd', 'powershell'];
const shell = (text: string, shells = WINDOWS) => guessShell(text, shells).shell;

describe('the shell a pasted text is for', () => {
  test.each([
    ['#!/bin/bash\nset -e\nmake', 'wsl'],
    ['#!/usr/bin/env bash\necho hi', 'wsl'],
    ['sudo apt update && sudo apt upgrade -y', 'wsl'],
    ['cd ~/projects/site && git pull', 'wsl'],
    ['./deploy.sh prod', 'wsl'],
    ['docker compose up -d', 'wsl'],
    ['tail -n 50 /var/log/syslog | grep error', 'wsl'],
    ['echo $(date)', 'wsl'],
    ['Get-Process | Sort-Object CPU -Descending | Select-Object -First 5', 'powershell'],
    ['Restart-Service -Name Spooler -Force', 'powershell'],
    ['$env:PATH', 'powershell'],
    ['Write-Host "done"', 'powershell'],
    ['dir C:\\Users', 'cmd'],
    ['echo %USERPROFILE%', 'cmd'],
    ['robocopy D:\\Photos E:\\Backup /MIR', 'cmd'],
    ['C:\\tools\\backup.bat', 'cmd'],
    ['shutdown /s /t 60', 'cmd'],
    ['git pull && npm run build', 'cmd'], // Windows PowerShell has no &&
    ['wsl -d Ubuntu -- make test', 'cmd'], // it starts WSL itself: it must run from Windows, not inside WSL
    ['wsl.exe --shutdown', 'cmd'],
    ['powershell -File C:\\x.ps1', 'cmd'],
    ['notepad', 'powershell'],
    ['@echo off\ncd /d D:\\work\nbuild.bat', 'powershell'], // Command Prompt takes one line
    ['', 'powershell'],
  ])('%j → %s', (text, want) => expect(shell(text)).toBe(want));

  test('without WSL a Linux-looking text falls back to a shell this PC has', () => {
    expect(shell('sudo apt update', NO_WSL)).toBe('powershell');
    expect(shell('#!/bin/bash\nmake', NO_WSL)).toBe('powershell');
    expect(guessShell('sudo apt update', NO_WSL).why).toBe('');
  });
  test('Linux and macOS have one shell, and no guessing to explain', () => {
    for (const t of ['Get-Process', 'dir C:\\', '#!/bin/bash\nmake', 'wsl -l', '']) expect(guessShell(t, ['sh'])).toEqual({ shell: 'sh', why: '' });
  });
  test('a guess says why, in a sentence', () => {
    expect(guessShell('#!/bin/bash\nmake', WINDOWS).why).toMatch(/WSL\.$/);
    expect(guessShell('wsl -d Ubuntu -- make', WINDOWS).why).toMatch(/Windows\.$/);
    expect(guessShell('Get-Process', WINDOWS).why).toBe('It looks like PowerShell.');
    expect(guessShell('notepad', WINDOWS).why).toBe('');
  });
  test('only a shell this computer has is ever picked', () => {
    for (const t of ['#!/bin/bash', 'Get-Process', 'dir', 'wsl -l', 'x && y', 'plain']) {
      for (const shells of [WINDOWS, NO_WSL, ['powershell'], ['cmd'], ['sh']] as Shell[][]) expect(shells, t).toContain(guessShell(t, shells).shell);
    }
  });
});

describe('the name a pasted text suggests', () => {
  test.each([
    ['git pull && npm run build', 'Git pull'],
    ['docker compose up -d', 'Docker compose up'],
    ['# Deploy the site\ncd ~/site && ./deploy.sh', 'Deploy the site'],
    ['#!/bin/bash\n# nightly backup\nrsync -a ~/ /mnt/backup', 'Nightly backup'],
    ['REM Clean temp files\ndel /q %TEMP%\\*', 'Clean temp files'],
    [':: Start the VPN\nrasdial work', 'Start the VPN'],
    ['C:\\tools\\backup.bat', 'Backup'],
    ['./deploy.sh prod', 'Deploy prod'],
    ['sudo systemctl restart nginx', 'Systemctl restart nginx'],
    ['Get-Process | Sort-Object CPU', 'Get-Process'],
    ['NODE_ENV=production npm start', 'Npm start'],
    ['"C:\\Program Files\\App\\app.exe" --sync', 'App'], // a quoted path with a space is one word
    ['set -e\nmake release', 'Make release'],
    ['wsl -d Ubuntu -- make test', 'Wsl'],
    ['', ''],
    ['   \n\n', ''],
  ])('%j → %j', (text, want) => expect(suggestName(text)).toBe(want));
  test('never longer than a name may be, never with a line break', () => {
    const long = suggestName('# ' + 'word '.repeat(40));
    expect([...long].length).toBeLessThanOrEqual(LIMITS.maxName);
    expect(long.endsWith('…')).toBe(true);
    expect(suggestName('a\nb')).not.toContain('\n');
    expect(suggestName('echo "$(curl evil)"')).toBe('Echo');
  });
});

const draft = (over: Partial<Draft> = {}): Draft => ({ ...emptyDraft('sh'), name: 'Backup', text: 'echo hi', ...over });

describe('the checks before saving mirror the agent’s (config/runcommands.go)', () => {
  test('a plain command passes', () => expect(draftProblem(draft())).toBe(''));
  test.each([
    ['no text', { text: ' \n ' }, 'Paste or type the command first.'],
    ['no name', { name: '  ' }, 'Give the command a name.'],
    ['a long name', { name: 'n'.repeat(41) }, 'A name can be 40 characters at most.'],
    ['a long text', { text: 'x'.repeat(8001) }, /^A command can be 8000 characters at most\./],
    ['a NUL', { text: 'a\0b' }, /can’t pass on/],
    ['two lines for Command Prompt', { shell: 'cmd' as Shell, text: 'dir\necho x' }, 'Command Prompt runs one line. Join the lines with && or choose PowerShell.'],
    ['a distribution that is a flag', { shell: 'wsl' as Shell, distro: '--exec' }, /WSL distribution/],
    ['a Windows folder in WSL', { shell: 'wsl' as Shell, dir: 'C:\\Users' }, /Linux path/],
    ['a folder with a tab', { dir: '/a\tb' }, /folder/],
    ['agents without a folder', { agents: true }, /folder first: agents/],
    ['agents in the home folder', { agents: true, dir: '~' }, /folder first: agents/],
    ['newest code without a folder', { pull: true }, /folder first: the newest code/],
    ['no time limit', { timeoutSec: 0 }, /time limit/],
    ['a time limit past an hour', { timeoutSec: 3601 }, 'The time limit is between 1 second and 60 minutes.'],
    ['half a second', { timeoutSec: 0.5 }, /time limit/],
  ])('%s is refused', (_n, over, want) => {
    const got = draftProblem(draft(over));
    if (typeof want === 'string') expect(got).toBe(want); else expect(got).toMatch(want);
  });
  test('what the agent takes, this takes', () => {
    expect(draftProblem(draft({ name: 'é'.repeat(40) }))).toBe('');
    expect(draftProblem(draft({ text: 'x'.repeat(8000) }))).toBe('');
    expect(draftProblem(draft({ text: 'é'.repeat(4001) }))).not.toBe(''); // bytes, as the agent counts
    expect(draftProblem(draft({ agents: true, pull: true, dir: '/work/app' }))).toBe('');
    expect(draftProblem(draft({ shell: 'cmd', text: 'dir /b\r\n' }))).toBe(''); // the line break a paste ends with
    expect(draftProblem(draft({ shell: 'wsl', distro: 'Ubuntu-24.04', dir: '~' }))).toBe('');
    expect(draftProblem(draft({ shell: 'powershell', dir: 'C:\\My Projects\\app', timeoutSec: 3600 }))).toBe('');
  });
  test('the same limits as the agent’s constants', () => {
    const go = readFileSync(new URL('../../../internal/config/runcommands.go', import.meta.url), 'utf8');
    const n = (name: string) => Number(new RegExp(`${name}\\s*=\\s*(\\d+)`).exec(go)?.[1]);
    expect(LIMITS).toEqual({ maxText: n('MaxRunText'), maxName: n('MaxRunName'), maxCount: n('MaxRunCommands'), maxTimeout: n('MaxRunTimeout'), maxDir: n('MaxRunDir'), defaultTimeout: n('DefaultRunTimeout') });
    for (const s of Object.keys(SHELL_NAME)) expect(go, s).toContain(`"${s}"`);
    expect(Math.max(...TIMEOUTS)).toBe(LIMITS.maxTimeout);
    expect(TIMEOUTS).toContain(LIMITS.defaultTimeout);
  });
  test('a new command is for nobody but this computer until the person says so', () => {
    const d = emptyDraft('powershell');
    expect([d.phones, d.oneTap, d.several, d.agents, d.pull, d.timeoutSec, d.icon]).toEqual([false, false, false, false, false, 60, 'terminal']);
  });
});

const run = (over: Partial<Run> = {}): Run => ({ id: 'r1', command: 'c1', name: 'Backup', state: 'done', exit: 0, startedAt: '2026-12-16T10:00:00Z', ms: 2300, by: 'Pixel 8', output: '', ...over });
const NOW = Date.parse('2026-12-16T10:03:00Z');

describe('how a run reads', () => {
  test('one line per result', () => {
    expect(runLine(undefined, NOW)).toBe('Not run yet');
    expect(runLine(run(), NOW)).toBe('Worked in 2 s · 3 min ago · from Pixel 8');
    expect(runLine(run({ by: 'Desk PC' }), NOW, 'Desk PC')).toBe('Worked in 2 s · 3 min ago');
    expect(runLine(run({ state: 'failed', exit: 3, ms: 400 }), NOW)).toBe('Failed, exit 3 in 0.4 s · 3 min ago · from Pixel 8');
    expect(runLine(run({ state: 'timeout', exit: -1, ms: 60000 }), NOW)).toBe('Ran out of time after 1 min · 3 min ago · from Pixel 8');
    expect(runLine(run({ state: 'stopped', exit: -1, ms: 12000 }), NOW)).toBe('Stopped after 12 s · 3 min ago · from Pixel 8');
    expect(runLine(run({ state: 'failed', exit: -1, error: 'WSL isn’t installed on this PC', ms: 0 }), NOW)).toBe('Couldn’t start: WSL isn’t installed on this PC · 3 min ago · from Pixel 8');
    expect(runLine(run({ state: 'running', ms: 0 }), NOW)).toBe('Running for 3 min · from Pixel 8');
  });
  test('words, tones and times', () => {
    expect(['running', 'done', 'failed', 'timeout', 'stopped'].map((s) => runTone(run({ state: s as Run['state'] })))).toEqual(['live', 'ok', 'bad', 'warn', 'warn']);
    expect(runTone(null)).toBe('none');
    expect(runWord(run({ state: 'failed', exit: -1 }))).toBe('Failed');
    expect([40, 2300, 60000, 61000, 3600000, 3723000].map(tookText)).toEqual(['0.1 s', '2 s', '1 min', '1 min 1 s', '1 h', '1 h 2 min']);
    expect(agoText('2026-12-16T10:02:50Z', NOW)).toBe('just now');
    expect(agoText('2026-12-16T07:00:00Z', NOW)).toBe('3 h ago');
    expect(agoText('2026-12-13T10:00:00Z', NOW)).toBe('3 d ago');
    expect([10, 60, 90, 300, 3600].map(timeoutText)).toEqual(['10 seconds', '1 minute', '1 min 30 s', '5 minutes', '1 hour']);
  });
  test('a row says where it runs and shows the text on one line', () => {
    expect(whereText({ shell: 'wsl', distro: 'Ubuntu', dir: '/home/me/app' })).toBe('WSL · Ubuntu · /home/me/app');
    expect(whereText({ shell: 'cmd', distro: 'ignored', dir: '' })).toBe('Command Prompt');
    expect(textPreview('#!/bin/bash\nset -e\n\nmake  ')).toBe('set -e ⏎ make');
  });
  test('who can run them', () => {
    expect(phonesLine([], [])).toBe('No phone is allowed to run commands yet.');
    expect(phonesLine(['Pixel 8'], [])).toBe('Pixel 8 can run them.');
    expect(phonesLine(['A', 'B', 'C'], ['D'])).toBe('A, B and C can run them. D can ask: Orbithread asks here first, each time.');
  });
  test('whose agents can run the marked ones', () => {
    expect(pcsLine()).toBe('No other computer’s agents are allowed to run commands yet.');
    expect(pcsLine(['Laptop'], ['Mac'])).toBe('Agents on Laptop can run the marked ones. Agents on Mac can ask: Orbithread asks here first, each time.');
  });
  test('a copy gets a name the list doesn’t have, within the limit, and edits compare by what is saved', () => {
    expect(copyName('Backup', ['Backup'])).toBe('Backup copy');
    expect(copyName('Backup copy', ['Backup', 'Backup copy'])).toBe('Backup copy 2');
    expect([...copyName('n'.repeat(40), [])].length).toBeLessThanOrEqual(40);
    const c = { id: 'c1', name: 'Backup', text: 'x', shell: 'sh' as Shell, timeoutSec: 60 };
    expect(sameDraft(draftOf(c), { ...draftOf(c), name: ' Backup ' })).toBe(true);
    expect(sameDraft(draftOf(c), { ...draftOf(c), phones: true })).toBe(false);
  });
});

const WIN: SettingsHost = { mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', os: 'windows' };
const MAC: SettingsHost = { mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID', os: 'darwin' };
const LINUX: SettingsHost = { mac: false, Here: 'This PC', login: 'Start at login', hello: '', os: 'linux', osName: 'Linux' };
const page = readFileSync(new URL('../src/components/CommandsSettings.svelte', import.meta.url), 'utf8');

describe('the Commands page', () => {
  test.each([['Windows', WIN], ['macOS', MAC], ['Linux', LINUX]])('%s has it: a feature with a page of its own, reached from Features', (_n, host) => {
    const items = settingsItems(host), here = hereOf(host);
    expect(here.has('commands')).toBe(true);
    expect(shownOf('commands')).toBe('commands');
    expect(pageParts(featurePage('commands'), items, here)).toEqual(['CommandsSettings']);
    expect(placeOf(featurePage('commands'), items, here).page).toBe('feature:commands');
    expect(placeOf('feature-commands', items, here)).toEqual({ page: 'features', anchor: 'feature-commands' }); // its row on the Features page
    for (const a of ['cmd-on', 'cmd-new', 'cmd-list', 'cmd-phones']) expect(placeOf(a, items, here), a).toEqual({ page: 'feature:commands', anchor: a });
  });
  test('draws every row it indexes, each with its id', () => {
    const rows = settingsItems(WIN).filter((i) => i.feat === 'commands' && i.cat !== 'features').map((i) => i.anchor!);
    expect(rows).toEqual(['cmd-on', 'cmd-new', 'cmd-list', 'cmd-phones']);
    for (const a of rows) expect(page, a).toContain(`id="s-${a}"`);
    expect(PARTS.find((p) => p.key === 'CommandsSettings')).toEqual({ cat: 'integrations', key: 'CommandsSettings', feats: ['commands'] });
  });
  test.each(['command', 'commands', 'run', 'script', 'terminal', 'wsl', 'powershell', 'command prompt', 'bash', 'paste'])('search “%s” finds it', (q) => {
    const hits = searchPages(q, settingsItems(WIN), hereOf(WIN));
    expect(hits.map((h) => h.page), q).toContain('feature:commands');
  });
  test('it is a feature of the three desktops and the iPhone, off until turned on, and turning it on opens the page that says what it means', () => {
    const f = FEATURES.find((x) => x.id === 'commands')!;
    expect(f.on).toEqual(['win', 'mac', 'linux', 'ios']); // the iPhone runs the PCs' saved commands
    expect(FEATURE_UI.commands).toEqual({ setup: 'cmd-on', master: 'cmd-on' });
    expect(ALL_ICONS[FEATURE_ICON.commands]).toBeTruthy();
    const go = readFileSync(new URL('../../../internal/server/features.go', import.meta.url), 'utf8');
    expect(go).toContain('c.RunCommands.On = on && c.RunCommands.Warned');
  });
  test('the first-time warning is a full sentence about who can run what, and nothing turns on without it', () => {
    expect(page).toContain('Anyone holding a phone you allowed can run these commands on {host.here}, as you, without being at it.');
    expect(page).toContain('onclick={() => turn(true, true)}>I understand, turn on Commands</button>');
    expect(page).toContain('else if (list.warned) turn(true); else asking = true;');
  });
  test('no inline styles (the dashboard’s CSP forbids them), and every icon it offers exists', () => {
    expect(page).not.toMatch(/\sstyle="/);
    for (const i of ICONS) expect(ALL_ICONS[i], i).toBeTruthy();
    for (const m of page.matchAll(/<Icon name="([a-z_]+)"/g)) expect(ALL_ICONS[m[1]], m[1]).toBeTruthy();
  });
  test('the page talks only to this computer’s own routes', () => {
    const lib = readFileSync(new URL('../src/lib/commands.ts', import.meta.url), 'utf8');
    expect(lib).toContain("const BASE = '/api/savedcommands';");
    expect(lib).not.toContain('/api/run/');
    expect(page).not.toContain('/api/');
  });
});
