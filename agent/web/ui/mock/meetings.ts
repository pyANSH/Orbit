// SPDX-License-Identifier: GPL-3.0-or-later
// Mock of the Meetings page's routes (PROTOCOL 49.9) for `npm run dev`: made-up meetings in the mock vault (their
// notes, transcripts, screenshots and sound), what is happening to them (one being read, one waiting its turn, one
// Read again stopped part way, one without notes) and the meeting on (GET /api/voice's meeting, the island's calls).
// ORBIT_MOCK_MEET=on starts with a recorded Teams meeting on; ORBIT_MOCK_MEET=empty with no meetings at all. Never built.
import type { ServerResponse } from 'node:http';
import { mix, png, wav } from './vault.ts';

type Item = { content?: string; bytes?: Buffer; mtime: number };
type Reading = { again: boolean; done: number; total: number; waiting?: boolean; left?: number; words?: string };
interface Meet {
  id: string; title: string; start: Date; secs: number; call?: string; with?: string[]; summary?: string; recorded: boolean;
  reading?: Reading; kept?: { done: number; total: number }; writing?: boolean; failed?: string;
}

const pad = (n: number) => String(n).padStart(2, '0');
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const at = (days: number, h: number, m = 0) => { const d = new Date(); d.setDate(d.getDate() - days); d.setHours(h, m, 0, 0); return d; };
const SLIDE = png(320, 200, (x, y) => (y < 0.18 ? mix([30, 64, 175], [59, 130, 246], x) : y > 0.3 && y < 0.36 && x > 0.08 && x < 0.7 ? [40, 40, 46] : y > 0.46 && y < 0.86 && x > 0.08 && x < 0.46 ? mix([16, 185, 129], [5, 150, 105], y) : [246, 246, 248]));
const CHART = png(320, 200, (x, y) => (y > 0.85 - Math.floor(x * 6) * 0.11 && y < 0.9 && (x * 6) % 1 < 0.7 ? mix([234, 88, 12], [250, 204, 21], x) : [250, 250, 250]));

export function meetingsMock(store: Map<string, Item>, changed: () => void) {
  const empty = process.env.ORBIT_MOCK_MEET === 'empty';
  const meets: Meet[] = empty ? [] : [
    { id: `${ymd(at(0, 14, 5))} — Pricing review`, title: 'Pricing review', start: at(0, 14, 5), secs: 2465, call: 'Teams', recorded: true, with: ['Sam Lee', 'Priya Nair'],
      summary: 'Prices stay as they are for now. The new plan ships in March, with a yearly option.' },
    { id: `${ymd(at(0, 10))} — Release planning`, title: 'Release planning', start: at(0, 10), secs: 1820, call: 'Teams', recorded: true, with: ['Alex'],
      summary: 'Ship 5.0 on Thursday; notes on the phone first.' },
    { id: `${ymd(at(0, 8, 40))} 08-40 Zoom call`, title: 'Zoom call', start: at(0, 8, 40), secs: 960, call: 'Zoom', recorded: true },
    { id: `${ymd(at(1, 16))} 16-00 Meet call`, title: 'Meet call', start: at(1, 16), secs: 1705, call: 'Meet', recorded: true,
      reading: { again: true, done: 118, total: 341, left: 720 } },
    { id: `${ymd(at(1, 9, 15))} — Hiring loop`, title: 'Hiring loop', start: at(1, 9, 15), secs: 2900, call: 'Teams', recorded: true, with: ['Dana', 'Chris'],
      summary: 'Two strong candidates for the design role; Dana calls both on Friday.', reading: { again: true, done: 0, total: 512, waiting: true } },
    { id: `${ymd(at(3, 11))} — Roadmap`, title: 'Roadmap', start: at(3, 11), secs: 3420, call: 'Teams', recorded: true, with: ['Sam Lee', 'Alex', 'Priya Nair', 'Dana'],
      summary: 'Sync and the phone apps first, then the island on the Mac.', kept: { done: 118, total: 341 } },
    { id: `${ymd(at(6, 9))} — Kick-off with Lee`, title: 'Kick-off with Lee', start: at(6, 9), secs: 0, recorded: false, with: ['Lee'],
      summary: 'Imported: the first call about the new studio.' },
  ];
  const folder = (m: Meet) => `Meetings/${m.id}`;
  const put = (p: string, it: Item) => store.set(p, it);
  const transcript = (m: Meet) => `---\nmeeting: ${ymd(m.start)}T${pad(m.start.getHours())}:${pad(m.start.getMinutes())}\ntags: [meeting]\n---\n\n# Transcript: ${m.call ? `${m.call} call` : 'Meeting'}\n\n` +
    'Written down on this PC by a speech model, so some words may be misheard. Me is the microphone, Them the PC\'s sound.\n\n' +
    [['00:04', 'Me', 'Thanks for making the time. Shall we start with where the numbers are?'], ['00:19', 'Them', 'Sure. The trial converts at about eleven percent, which is better than we planned.'],
      ['01:02', 'Me', 'Then we keep the price and look at the yearly option again in March.'], ['01:40', 'Them', 'Agreed. I’ll send the sheet after this call.'],
      ['02:15', 'Me', 'Great, and the notes go to everyone.']].map(([t, w, s]) => `**[${t}] ${w}:** ${s}\n\n`).join('');
  const notes = (m: Meet, shots: number) => {
    const ml = folder(m).slice('Meetings/'.length).replace(/ /g, '%20') + '/';
    return `---\nmeeting: ${ymd(m.start)}T${pad(m.start.getHours())}:${pad(m.start.getMinutes())}\ntags: [meeting, meeting-notes]\ndate: ${ymd(m.start)}T${pad(m.start.getHours())}:${pad(m.start.getMinutes())}\n` +
      `${m.with ? `with: [${m.with.join(', ')}]\n` : ''}summary: ${m.summary || ''}\n---\n# ${m.title}\n\n${m.summary || ''}\n\n## Decisions\n\n- Keep the price as it is until March.\n- Add a **yearly** option with two months free.\n\n` +
      `## Next steps\n\n- [ ] Sam sends the numbers sheet\n- [ ] Priya drafts the March announcement\n\n${shots ? `![The plan on the shared screen](${ml}shots/0001.jpg)\n\n` : ''}` +
      `## Recording\n\n- [Transcript](${ml}transcript.md)\n- [My microphone](${ml}audio-me.wav)\n- [The PC's sound](${ml}audio-them.wav)\n`;
  };
  for (const m of meets) {
    if (m.title === 'Release planning') continue; // the vault mock has its own
    const t = m.start.getTime(), f = folder(m);
    if (!m.recorded) { put(`${f}.md`, { content: notes(m, 0).replace(/\n## Recording[\s\S]*$/, ''), mtime: t }); continue; }
    put(`${f}/transcript.md`, { content: transcript(m), mtime: t });
    put(`${f}/audio-me.wav`, { bytes: wav(4, 330), mtime: t });
    put(`${f}/audio-them.wav`, { bytes: wav(4, 247), mtime: t });
    const shots = m.title === 'Pricing review' ? 3 : m.title === 'Roadmap' ? 2 : 0;
    for (let i = 1; i <= shots; i++) put(`${f}/shots/${String(i).padStart(4, '0')}.jpg`, { bytes: i % 2 ? SLIDE : CHART, mtime: t + i * 60000 });
    if (m.summary) put(`${f}.md`, { content: notes(m, shots), mtime: t });
  }

  // the meeting on (PROTOCOL 49.8, 49.9, 49.12)
  const on = { on: process.env.ORBIT_MOCK_MEET === 'on', since: new Date(Date.now() - 12 * 60000 - 20000), paused: false, recording: 'on' as string, call: 'Teams' };
  const voice = () => ({
    enabled: true, aliases: [], mid: true, off: [], model: 'light', models: [], custom: [], targets: [], commands: [], prompts: [], downloadBytes: 0,
    status: { supported: true, installed: true, installing: false, listening: true },
    claude: { enabled: true, dir: '', home: '', followUp: true, model: '', found: true, speak: false, speakVoice: '', speakRate: 0, voices: [] },
    meeting: { supported: true, auto: true, autoMode: 'start', hotkey: true, hotkeyName: 'Alt+Space', record: true, ask: true, consent: '', consentDefault: '',
      keepDays: 30, instructions: '', folder: 'C:\\Users\\you\\Documents\\Orbit Vault\\Meetings', sound: true, lines: 42, dropped: 0,
      on: on.on, ...(on.on ? { call: on.call, since: on.since.toISOString(), paused: on.paused, recording: on.recording } : {}) },
  });

  const view = (m: Meet, one: boolean) => {
    const f = folder(m), keys = [...store.keys()];
    const pictures = keys.filter((k) => k.startsWith(`${f}/shots/`)).map((k) => k.slice(f.length + 7)).sort();
    const sound = ['audio-me.wav', 'audio-them.wav'].filter((n) => store.has(`${f}/${n}`));
    const until = new Date(m.start.getTime() + 30 * 86400000);
    const r = m.reading ? { id: m.id, ended: false, words: m.reading.waiting ? `Reading again: waiting for ‘${meets[3].id}’ to be read first` : `Reading again, ${m.reading.done} of ${m.reading.total}`, ...m.reading } : undefined;
    return {
      id: m.id, recorded: m.recorded, note: store.has(`${f}.md`) ? `${f}.md` : '', folder: m.recorded ? f : '', start: m.start.toISOString(), secs: m.secs,
      title: store.has(`${f}.md`) ? m.title : m.call ? `${m.call} call` : m.title, call: m.call, with: m.with, summary: store.has(`${f}.md`) ? m.summary : '',
      notes: store.has(`${f}.md`), transcript: store.has(`${f}/transcript.md`), shots: pictures.length, pictures: one ? pictures : undefined,
      sound, soundUntil: sound.length ? until.toISOString() : undefined, writing: m.writing, failed: m.failed, reading: r, kept: m.kept,
    };
  };
  const json = (res: ServerResponse, code: number, x: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(x)); };
  const find = (id: unknown) => meets.find((m) => m.id === id);
  const drop = (prefix: string) => { for (const k of [...store.keys()]) if (k === prefix || k.startsWith(`${prefix}/`)) store.delete(k); };

  const ctx = { text: '', files: [] as { name: string; size: number; read: boolean }[], folder: 'Meeting context' };
  return function handle(p: string, m: string, url: URL, b: any, res: ServerResponse): boolean {
    if (p === '/api/voice' && m === 'GET' && on.on) return json(res, 200, voice()), true;
    if (!p.startsWith('/api/voice/meeting')) return false;
    if (p === '/api/voice/meeting/list') {
      const id = url.searchParams.get('id');
      if (id) { const x = find(id); return x ? json(res, 200, { meetings: [view(x, true)], total: 1, more: false, model: { id: 'whisper-large', name: 'Whisper large-v3' } }) : json(res, 404, { error: 'That meeting isn\'t there' }), true; }
      return json(res, 200, { meetings: meets.map((x) => view(x, false)), total: meets.length, more: false, model: { id: 'whisper-large', name: 'Whisper large-v3' } }), true;
    }
    if (p === '/api/voice/meeting/toggle' || (p === '/api/voice/meeting' && m === 'POST')) {
      if (p === '/api/voice/meeting' && b.on === on.on) return json(res, 200, voice()), true;
      on.on = p === '/api/voice/meeting' ? b.on === true : !on.on;
      if (on.on) Object.assign(on, { since: new Date(), paused: false, recording: 'on' });
      return json(res, 200, voice()), true;
    }
    if (p === '/api/voice/meeting/pause' || p === '/api/voice/meeting/resume') { on.paused = p.endsWith('pause'); return json(res, 200, voice()), true; }
    if (p === '/api/voice/meeting/record') { on.recording = b.on ? 'on' : 'skipped'; return json(res, 200, voice()), true; }
    if (p.startsWith('/api/voice/meeting/context')) {
      const name = url.searchParams.get('name');
      if (m === 'PUT') ctx.text = b.text;
      if (m === 'DELETE') { ctx.files = name ? ctx.files.filter((f) => f.name !== name) : []; if (!name) ctx.text = ''; }
      if (m === 'POST') ctx.files.push({ name: `Added file ${ctx.files.length + 1}.pdf`, size: 48_213, read: true }); // the mock doesn't see the header
      return json(res, 200, ctx), true;
    }
    const x = find(b.id);
    if (!x) return json(res, 404, { error: 'That meeting isn\'t there' }), true;
    if (p === '/api/voice/meeting/notes' && m === 'POST') {
      x.writing = true;
      setTimeout(() => { x.writing = false; x.summary ||= 'A short call about the week ahead.'; x.title = x.title.replace(/ call$/, ' check-in'); store.set(`${folder(x)}.md`, { content: notes(x, 0), mtime: Date.now() }); changed(); }, 5000);
      return json(res, 202, { ok: true }), true;
    }
    if (p === '/api/voice/meeting/again') { x.kept = undefined; x.reading = { again: true, done: 0, total: 341 }; return json(res, 202, { ok: true }), true; }
    if (p === '/api/voice/meeting/now') { x.reading = undefined; return json(res, 200, { ok: true }), true; }
    if (p === '/api/voice/meeting/sound' && m === 'DELETE') { store.delete(`${folder(x)}/audio-me.wav`); store.delete(`${folder(x)}/audio-them.wav`); x.kept = undefined; changed(); return json(res, 200, { ok: true }), true; }
    if (p === '/api/voice/meeting' && m === 'DELETE') { drop(folder(x)); store.delete(`${folder(x)}.md`); meets.splice(meets.indexOf(x), 1); changed(); return json(res, 200, { ok: true }), true; }
    return json(res, 404, { error: 'not in the mock' }), true;
  };
}
