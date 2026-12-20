// SPDX-License-Identifier: GPL-3.0-or-later
// Dev mock of the control screen (PROTOCOL 55) for `npm run dev`, so the screen (#control=1) can be designed without
// Orbit.exe: GET / PUT / POST /api/app/control with a layout kept in memory (checked as the agent checks it), Listen
// switched by {op:"dictate"}, and GET / POST /api/app/control/window (never dark; close does nothing). Dev-only
// helpers for the screen's takeovers and its resting clock:
//   POST /api/mock/notify {app?, title?, text?}  one new phone notification now (a made-up one without a body)
//   POST /api/mock/media {playing: false}         nothing plays anywhere (true: back as it was)
// Calls ring with GET /api/demo/ring (3 s later); agents' messages come with POST /api/dev/agentmsg {kind}. The agents'
// sessions, film mode and the alert levels: mock/controlagents.ts (POST /api/mock/agents, /api/mock/alert); Settings'
// "Try it" is POST /api/app/control {op:"try", level}.
// Never built.
import type { ServerResponse } from 'node:http';
import { checkLayout } from '../src/lib/controllayout.ts';
import { controlAgentsMock } from './controlagents.ts';

type Notif = { id: string; from: string; fromName: string; time: string; pkg?: string; app: string; title: string; text: string };
type Media = { devices: () => { media?: unknown; [k: string]: unknown }[]; changed: () => void };

const SAMPLES: Omit<Notif, 'id' | 'time' | 'from' | 'fromName'>[] = [
  { pkg: 'com.whatsapp', app: 'WhatsApp', title: 'Mom', text: 'Are you coming home for dinner? Making your favourite paneer tonight.' },
  { pkg: 'com.google.android.calendar', app: 'Calendar', title: 'Design review in 10 minutes', text: '16:30 – 17:00 · Google Meet · Priya, Rahul and 3 others' },
  { pkg: 'in.swiggy.android', app: 'Swiggy', title: 'Your order has been picked up', text: 'Ravi is 6 minutes away with your order from Meghana Foods.' },
  { pkg: 'com.google.android.gm', app: 'Gmail', title: 'Priya Sharma', text: 'Q4 roadmap: attached the final deck, can you look before tomorrow’s standup?' },
  { pkg: 'com.google.android.apps.messaging', app: 'Messages', title: 'Rahul', text: 'Football at 9 tonight? Booking the turf now' },
];

export function controlMock(publish: (type: string, data?: unknown) => void, addNotif: (n: Notif) => void, media: Media, agentMsg: (b: object) => void) {
  const mon = controlAgentsMock();
  let tried = { level: '', n: 0 };
  const view = {
    supported: true, open: true, enabled: true, onTop: true, monitor: '\\\\.\\DISPLAY2', label: '1024 × 600', present: true, dictating: false,
    displays: [
      { id: '\\\\.\\DISPLAY1', x: 0, y: 0, w: 2560, h: 1440, primary: true },
      { id: '\\\\.\\DISPLAY2', x: 2560, y: 0, w: 1024, h: 600, primary: false },
    ],
    layout: null as object | null, // null: the default one (an agent that never saved one sends none)
  };
  let seq = 0;
  const saved = new Map<unknown, unknown>(); // a device → its media while POST /api/mock/media took it away
  const json = (res: ServerResponse, code: number, v: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); return true; };
  const out = () => { const { layout, ...rest } = view; return { ...rest, ...mon.view(), ...(tried.n ? { try: tried } : {}), ...(layout ? { layout } : {}) }; };

  // handle: true when it answered. b = the parsed JSON body.
  return function handle(p: string, m: string, b: any, res: ServerResponse): boolean {
    if (p === '/api/app/control') {
      if (m === 'GET') return json(res, 200, out());
      if (m === 'PUT') {
        for (const k of ['enabled', 'onTop'] as const) if (typeof b?.[k] === 'boolean') view[k] = b[k];
        for (const k of ['monitor', 'label'] as const) if (typeof b?.[k] === 'string') view[k] = b[k];
        if (b && 'layout' in b) {
          if (b.layout === null) view.layout = null;
          else {
            const r = checkLayout(b.layout);
            if (!r.layout) return json(res, 400, { error: r.error });
            view.layout = r.layout;
          }
        }
        return json(res, 200, out());
      }
      if (m === 'POST') {
        if (b?.op === 'dictate') { view.dictating = !view.dictating; return json(res, 200, { ok: true, dictating: view.dictating }); }
        if (b?.op === 'open') { view.open = true; return json(res, 200, { ok: true }); }
        if (b?.op === 'shortcut') return json(res, 200, { ok: true, message: 'Shortcut done' });
        if (b?.op === 'try') {
          if (!['done', 'turn', 'caution', 'urgent'].includes(b.level)) return json(res, 400, { error: 'level must be "done", "turn", "caution" or "urgent"' });
          tried = { level: b.level, n: tried.n + 1 };
          return json(res, 200, { ok: true });
        }
        return json(res, 400, { error: 'unknown op' });
      }
    }
    if (p === '/api/mock/alert' && m === 'POST' && b?.level === 'urgent') { // an agent calls you, on its card
      agentMsg({ kind: 'call', session: mon.first()?.id || '', now: true });
      return json(res, 200, { ok: true });
    }
    const r = mon.handle(p, m, b);
    if (r !== undefined) return json(res, 200, r);
    if (p === '/api/calendar' && m === 'GET') { // the desk clock's next event: one 25 minutes from now
      const start = new Date(Date.now() + 25 * 60000), end = new Date(start.getTime() + 30 * 60000);
      const next = { id: 'mock-cal', title: 'Design review', start: start.toISOString(), end: end.toISOString(), url: 'https://meet.google.com/abc-defg-hij', busy: true };
      return json(res, 200, { events: [next], next });
    }
    if (p === '/api/app/control/window') return json(res, 200, m === 'GET' ? { off: false } : { ok: true });
    if (p === '/api/mock/notify' && m === 'POST') {
      const s = SAMPLES[seq % SAMPLES.length];
      const n: Notif = { ...s, id: `mock-n${++seq}-${Date.now().toString(36)}`, from: 'android-3f2a9c71d0e4b5a6', fromName: 'Pixel 8', time: new Date().toISOString(),
        ...(typeof b?.app === 'string' ? { app: b.app } : {}), ...(typeof b?.title === 'string' ? { title: b.title } : {}), ...(typeof b?.text === 'string' ? { text: b.text } : {}) };
      addNotif(n);
      publish('notify', n);
      return json(res, 200, n);
    }
    if (p === '/api/mock/media' && m === 'POST') {
      for (const d of media.devices()) {
        if (b?.playing === false && d.media) { saved.set(d, d.media); delete d.media; }
        else if (b?.playing !== false && saved.has(d)) { d.media = saved.get(d); saved.delete(d); }
      }
      media.changed();
      return json(res, 200, { ok: true });
    }
    return false;
  };
}
