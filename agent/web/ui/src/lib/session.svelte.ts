// SPDX-License-Identifier: GPL-3.0-or-later
// Session and app lock (PROTOCOL 19.4) — the same flow as Orbit 2:
//   launch token in the fragment → POST /api/app/session (cookie) → app, or the lock screen when locked;
//   no token (reload) → GET /api/status decides (200 app, 423 lock, else "reopen from the tray / menu bar");
//   no boot JSON (page not served by the agent to this computer) → "reopen from the tray / menu bar".
// `host` (host.ts) words the page for Windows or macOS: the boot JSON's os, else a user-agent guess.
// With the app lock on, 5 min idle or hidden locks again (POST /api/app/relock, every window): input in another
// Orbit window (a pop-out) counts too. The quick launcher window (#launcher=1) keeps that fragment, so a reload knows
// what it is; it doesn't watch idle (its own input says nothing about the Orbit window's, App.svelte).
import { api, hooks, post, type ApiError } from './api';
import { CONTROL_HASH, LAST_INPUT, LAUNCHER_HASH, controlOf, deskHash, deskOf, lastInput, launcherOf, lockModeOf, launchToken, popoutOf, readBoot, type Boot, type Popout } from './boot';
import { hostOS, hostWords } from './host';

export type View = 'boot' | 'dead' | 'lock' | 'app';

const RELOCK_MS = 5 * 60000;

export const host = $state(hostWords(hostOS('', globalThis.navigator?.userAgent)));
const deadText = () => `This window isn’t signed in any more. Click ${host.trayIcon} (or start Orbithread again) to open a fresh window.`;

export const session = $state({
  view: 'boot' as View,
  deadMsg: deadText(),
  boot: null as Boot | null,
  selfId: '',
  lockMode: '' as '' | 'pin' | 'hello',
  mustChangePin: false,
  lockView: 'unlock' as 'unlock' | 'change',
  lockMsg: '',
  popout: null as Popout | null, // a pop-out window: only this viewer (boot.ts popoutOf)
  launcher: launcherOf(globalThis.location?.hash ?? ''), // the quick launcher window (the global hotkey): only the search box (boot.ts launcherOf); set again at boot
  control: controlOf(globalThis.location?.hash ?? ''), // the control screen window (PROTOCOL 55): only the control page (boot.ts controlOf); set again at boot
  desk: controlOf(globalThis.location?.hash ?? '') ? deskOf(globalThis.location?.hash ?? '') : '', // the desktop clock's window on this display (PROTOCOL 58.6): the control page on the desktop; set again at boot
  deskHere: false, // the control page shown in this dashboard window itself (the desk clock on a Mac or Linux PC, PROTOCOL 55.5): closing it comes back here
});

let lastAct = Date.now(), hiddenAt = 0;

export function dead(msg = '') {
  session.deadMsg = msg || deadText();
  session.view = 'dead';
}

export function showLock(msg = '') {
  session.lockView = 'unlock';
  session.lockMsg = msg;
  session.view = 'lock';
}

export function start() {
  if (session.mustChangePin && session.lockMode) {
    session.lockView = 'change';
    session.view = 'lock';
    return;
  }
  lastAct = Date.now();
  session.view = 'app';
}

// resume: a reload (the fragment is gone) or a used launch token: the cookie may still be good.
export async function resume(): Promise<boolean> {
  try {
    await api('/api/status', { raw: true });
    start();
    return true;
  } catch (e) {
    if ((e as ApiError).status === 423) { showLock(); return true; }
    return false;
  }
}

export async function relock() {
  if (session.view !== 'app') return;
  session.view = 'lock';
  try { await post('/api/app/relock', {}, { raw: true }); } catch { /* the agent relocks on its own after 5 min */ }
  showLock();
}

export async function bootSession(doc: Document = document, loc: Location = location) {
  hooks.lost = (msg?: string) => { if (session.view !== 'dead') dead(msg); };
  hooks.locked = () => { if (!session.lockMode) session.lockMode = 'pin'; if (session.view === 'app') showLock(); };
  // The launch token lives in the fragment only until we read it.
  const launch = launchToken(loc.hash);
  session.popout = popoutOf(loc.hash);
  session.launcher = !session.popout && launcherOf(loc.hash);
  session.control = !session.popout && !session.launcher && controlOf(loc.hash);
  session.desk = session.control ? deskOf(loc.hash) : '';
  if (loc.hash) history.replaceState(null, '', loc.pathname + loc.search + (session.launcher ? LAUNCHER_HASH : session.desk ? deskHash(session.desk) : session.control ? CONTROL_HASH : ''));
  const b = readBoot(doc.querySelector('meta[name="orbit-boot"]')?.getAttribute('content'));
  Object.assign(host, hostWords(hostOS(b?.os, globalThis.navigator?.userAgent)));
  if (!b) return dead(`Orbithread only opens in its own window on ${host.here}. Click ${host.trayIcon} to open it.`);
  session.boot = b;
  session.selfId = b.id;
  session.lockMode = lockModeOf(b.lock);
  session.mustChangePin = !!b.mustChangePin;
  if (!launch) { if (!(await resume())) dead(); return; }
  try {
    const r = await post<{ locked?: boolean; lock?: string }>('/api/app/session', { launch }, { raw: true });
    if (lockModeOf(r.lock)) session.lockMode = lockModeOf(r.lock);
    if (r.locked) showLock(); else start();
  } catch (e) {
    const err = e as ApiError;
    if (!(await resume())) dead(err.status === 401 ? `This window has expired. Open Orbithread again from the ${host.tray}.` : err.status === 403 ? `${err.message}.` : '');
  }
}

// Idle relock: no input for 5 min (in any Orbit window), or hidden that long without input elsewhere, with the app
// lock on.
export function watchIdle() {
  let shared = 0;
  const mark = () => {
    lastAct = Date.now();
    if (lastAct - shared < 1000) return; // tell the other windows, at most once a second
    shared = lastAct;
    try { localStorage.setItem(LAST_INPUT, String(lastAct)); } catch { /* storage off: this window only */ }
  };
  const idle = () => {
    let s: string | null = null;
    try { s = localStorage.getItem(LAST_INPUT); } catch { /* storage off */ }
    return Date.now() - lastInput(lastAct, s, Date.now());
  };
  for (const t of ['pointerdown', 'keydown', 'wheel']) addEventListener(t, mark, { passive: true, capture: true });
  addEventListener('pointermove', () => { if (Date.now() - lastAct > 5000) mark(); }, { passive: true });
  setInterval(() => { if (session.view === 'app' && session.lockMode && idle() >= RELOCK_MS) relock(); }, 15000);
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') {
      if (session.lockMode && session.view === 'app' && hiddenAt && Date.now() - hiddenAt >= RELOCK_MS && idle() >= RELOCK_MS) relock();
      hiddenAt = 0;
    } else hiddenAt = Date.now();
  });
}
