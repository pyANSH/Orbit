// SPDX-License-Identifier: GPL-3.0-or-later
// Mock of what the Voice, Keyboard shortcuts and AI agents pages and Quick search read besides /api/voice (`npm run
// dev`): microphones, speech models' downloads, dictation, the shell's shortcuts, Claude's chat (an answer written
// word by word), the agents' limits (GET /api/deck). ORBIT_MOCK_NO_DECK=1: an older Orbit, without it. Never built.
import type { ServerResponse } from 'node:http';

const KEYS = [['ctrl+win', 'Ctrl+Win'], ['ctrl+space', 'Ctrl+Space'], ['ctrl+shift+win', 'Ctrl+Shift+Win'], ['alt+space', 'Alt+Space'], ['win+ctrl+shift+q', 'Win+Ctrl+Shift+Q'],
  ['win+ctrl+shift+r', 'Win+Ctrl+Shift+R'], ['win+ctrl+shift+m', 'Win+Ctrl+Shift+M'], ['ctrl+shift+k', 'Ctrl+Shift+K']].map(([id, name]) => ({ id, name }));
const nameOf = (id: string) => KEYS.find((k) => k.id === id)?.name || '';
const key = (id = '') => ({ supported: true, key: id, name: nameOf(id), error: '', keys: KEYS });

const ANSWER = 'A **heat pump** moves heat instead of making it, so one unit of electricity gives about three of warmth.\n\n- It works below freezing, with less output.\n- It suits low-temperature radiators or floor heating.\n\n```\nCOP = heat out / electricity in\n```\n\nFor a flat, look at an air-to-air unit first.';

export function voiceUi(voice: Record<string, any>) {
  voice.languages ||= ['en', 'hi'];
  voice.languageChoices ||= [['en', 'English'], ['hi', 'Hindi'], ['de', 'German'], ['fr', 'French'], ['es', 'Spanish'], ['ja', 'Japanese']].map(([id, name]) => ({ id, name }));
  if ((voice.models?.length ?? 0) < 2) voice.models = [['light', 'Light', 'Fast, for commands.', 42, 300, true], ['heavy', 'Heavy (Parakeet 0.6B)', 'Reads long speech well.', 640, 900, true], ['whisper-turbo', 'Whisper large-v3-turbo', 'Reads Hindi and other languages.', 550, 1100, false]]
    .map(([id, name, line, dl, mem, installed]) => ({ id, name, line, kind: '', licence: 'MIT', chosen: id === 'light', loaded: id === 'light', downloadBytes: Number(dl) << 20, memoryBytes: Number(mem) << 20, installed, installing: false }));
  voice.hindi ||= { models: ['whisper-turbo'], voice: '' };
  const words = [['ignite', 'Ignyte', 'fix', 4], ['', 'Tailscale', 'hand', 11], ['swelt', 'Svelte', 'spoken', 1]].map(([heard, meant, how, uses], i) => ({ id: `w${i}`, heard, meant, how, uses, at: '', used: '' }));
  const saver = { on: false, autoBelow: 20, hasBattery: true, waiting: [], scans: [] };
  const dict: Record<string, any> = { supported: true, on: true, hold: 'ctrl+win', toggle: '', keys: KEYS.slice(0, 4), suggest: { hold: 'ctrl+win', toggle: 'ctrl+space' }, mic: true, installed: true,
    installing: false, downloadBytes: 0, clean: true, cleanModel: 'haiku', fastModel: 'haiku', found: true, copy: true, pointer: true, pointerSupported: true, speech: '', commandsSpeech: 'light',
    speechModels: [{ id: 'light', name: 'Light', memoryBytes: 300 << 20 }], words: ['Orbithread', 'Tailscale', 'Svelte'] };
  const shell: Record<string, any> = { supported: true, hotkey: 'Ctrl+Alt+O', hotkeyOn: true, hotkeyError: '', launcher: { supported: true, on: true, key: 'alt+space', name: 'Alt+Space', error: '', keys: KEYS },
    meeting: key('win+ctrl+shift+m'), record: key('win+ctrl+shift+r'), claude: { claude: key(), claudeChat: key('win+ctrl+shift+q'), claudeNew: key(), claudeTerminal: key(), claudeLang: key() } };
  const vkey: Record<string, any> = { supported: true, launcher: 'search', key: 'Alt+Space', claudeSupported: true, found: true, fallback: true, fallbackModel: '', meetModel: '', meetSpeech: '', fastModel: 'haiku', mic: true, installed: true, installing: false };
  const offer = (ms: number, cpu: number, free: number, battery?: object) => ({ v: 1, allowed: true, models: [{ id: 'heavy', name: 'Heavy (Parakeet 0.6B)', ms }], cores: 16, cpu, memFree: free * 2 ** 30, memAll: 32 * 2 ** 30, battery, jobs: 0, claude: true });
  const work: Record<string, any> = { name: 'Laptop', auto: true, kinds: [{ id: 'dictation', where: 'auto', last: { device: 'desk-pc', name: 'Studio PC', at: '', ms: 640 } }, { id: 'meetings', where: 'desk-pc', last: { device: 'desk-pc', name: 'Studio PC', at: '', ms: 910 } }, { id: 'prompts', where: '' }], noClaude: false, here: offer(2600, 0.2, 5),
    devices: [{ id: 'desk-pc', name: 'Studio PC', kind: 'pc', os: 'windows', known: true, can: ['dictation', 'meetings', 'prompts'], via: 'lan', rtt: 3, offer: offer(610, 0.08, 21) },
      { id: 'attic', name: 'Attic server', kind: 'pc', os: 'linux', known: true, can: [], why: 'Do heavy work for this device is denied on Attic server' }] };
  const turns: any[] = [];
  let seq = 0;
  const now = Math.floor(Date.now() / 1000);
  const json = (res: ServerResponse, code: number, o: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(o)); return true; };
  return (p: string, m: string | undefined, b: any, url: URL, res: ServerResponse): boolean => {
    if (p === '/api/audio') return json(res, 200, { groups: [{ name: 'Sound', devices: [{ id: 'mic0', name: 'Laptop microphone', flow: 'capture', default: true }, { id: 'mic1', name: 'Headset microphone', flow: 'capture' }] }] });
    if (p === '/api/voice/dictation') { if (m === 'PUT') Object.assign(dict, b); return json(res, 200, dict); }
    if (p === '/api/voice/words') return json(res, 200, { words, max: 500 });
    if (p === '/api/work/local') {
      if (m === 'PUT') { for (const k of work.kinds) if (b.where && k.id in b.where) k.where = b.where[k.id]; for (const d of work.devices) if (b.out) d.out = b.out.includes(d.id); if (b.order) work.devices.sort((x: any, y: any) => b.order.indexOf(x.id) - b.order.indexOf(y.id)); if ('noClaude' in b) work.noClaude = b.noClaude; }
      return json(res, 200, work);
    }
    if (p === '/api/saver') { if (m === 'PUT') Object.assign(saver, b); return json(res, 200, saver); }
    if (p === '/api/voice/key') { if (m === 'PUT') Object.assign(vkey, b); return json(res, 200, vkey); }
    if (p === '/api/app/shell' && m === 'GET') return json(res, 200, shell);
    if (p === '/api/setup/agents' && m === 'GET') return json(res, 200, { agents: [{ id: 'claude', name: 'Claude Code', found: true, hooks: true, mcp: true, connected: true }, { id: 'codex', name: 'Codex', found: true }] });
    if (p === '/api/deck') return process.env.ORBIT_MOCK_NO_DECK === '1' ? json(res, 404, { error: 'not found' }) : json(res, 200, { working: 1, bands: false, limits: [
      { agent: 'claude', name: 'Claude Code', at: now - 120, windows: [{ id: '5h', label: '5 hours', used: 62, resetsAt: now + 7900 }, { id: 'week', label: 'Week', used: 84, resetsAt: now + 260000 }] }] });
    if (p === '/api/intent' && m === 'GET') return json(res, 200, { q: url.searchParams.get('q'), intent: null, claude: true, meeting: false });
    if (p === '/api/voice/claude/chat' && m === 'POST') { turns.push({ id: ++seq, q: String(b.q), at: Date.now(), t0: Date.now() }); return json(res, 200, { ok: true, turn: seq }); }
    if (p === '/api/voice/claude/chat/stop') { const t = turns.at(-1); if (t) t.stop = Date.now(); return json(res, 200, { ok: true }); }
    if (p === '/api/voice/claude/chat') {
      const view = turns.map((t) => {
        const n = Math.max(0, Math.floor(((t.stop || Date.now()) - t.t0 - 600) / 6)), done = n >= ANSWER.length;
        return { id: t.id, q: t.q, a: ANSWER.slice(0, n), state: done ? 'done' : t.stop ? 'stopped' : 'asking', status: n ? '' : 'Thinking…', error: '', at: t.at, voice: false };
      });
      const id = '5f0c2d1e-8a44-4b1b-9c55-0d8f6a1b2c3d';
      return json(res, 200, { on: true, busy: view.some((t) => t.state === 'asking'), meeting: false, session: id, where: 'pc', dir: 'C:\\Users\\you', web: true, resume: turns.length ? `cd "C:\\Users\\you"; claude --resume ${id}` : '', turns: view, past: [], mcp: [] });
    }
    return false;
  };
}
