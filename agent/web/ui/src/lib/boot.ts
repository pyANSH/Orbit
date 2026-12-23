// SPDX-License-Identifier: GPL-3.0-or-later
// Window bootstrap (PROTOCOL 19.4): the agent opens the window at /#launch=<one-time token>; the page trades it
// for an HttpOnly session cookie. index.html carries a boot JSON (id, port, version, os, lock mode, never a secret),
// only when served to the dashboard on this PC. Pure parsing here; the flow is in session.svelte.ts.
import { safeDecode } from './core';
import { appWinRef } from '../screen/appwin';

export interface Boot { id: string; port?: number; version?: string; os?: string; lock?: string; mustChangePin?: boolean; onboarded?: boolean; setupBar?: unknown }

// readBoot: the base64 JSON in <meta name="orbit-boot">; null when missing ("__ORBIT_BOOT__" not replaced, i.e. not
// served by the agent to this PC) or malformed.
export function readBoot(content: string | null | undefined): Boot | null {
  if (!content || content.startsWith('__')) return null;
  try {
    const bin = atob(content.trim());
    const j = JSON.parse(new TextDecoder().decode(Uint8Array.from(bin, (c) => c.charCodeAt(0))));
    return j && typeof j === 'object' && typeof j.id === 'string' && j.id ? j : null;
  } catch {
    return null;
  }
}

// launchToken: the one-time token from the URL fragment ('' when absent or malformed).
export function launchToken(hash: string): string {
  const m = /(?:^#|&)launch=([^&]+)/.exec(hash || '');
  return m ? safeDecode(m[1]) : '';
}

// A pop-out window (POST /api/app/popout, Windows): the agent opens it at /#launch=<token>&pop=<kind>&dev=<device id>
// [&ses=<screen session>] and the page shows only that viewer; closing it closes the window. ses: the session the
// Orbit window let go of, streamed on again (no new approval there). popoutOf reads that (null in the Orbit window).
// A phone app window (kind app, many at once) adds &pkg=<package>&win=<window id> (screen/appwin.ts).
export type PopKind = 'screen' | 'mirror' | 'app';
export interface Popout { kind: PopKind; device: string; session?: string; pkg?: string; win?: string }
export function popoutOf(hash: string): Popout | null {
  const q = new URLSearchParams((hash || '').replace(/^#/, ''));
  const kind = q.get('pop'), device = q.get('dev') || '', ses = q.get('ses') || '';
  if (kind === 'app') { const r = appWinRef(q); return r ? { kind, device: r.device, pkg: r.pkg, win: r.win } : null; }
  if (!((kind === 'screen' || kind === 'mirror') && device && device.length <= 128)) return null;
  return /^[\w-]{1,128}$/.test(ses) ? { kind, device, session: ses } : { kind, device };
}

// The quick launcher (PROTOCOL 23.4, Server.LauncherURL): the agent opens its window at /#launch=<token>&launcher=1
// and the page shows only the search box (components/Launcher.svelte). After the boot the fragment keeps
// LAUNCHER_HASH, so a reload of that window (no launch token: the cookie resumes) still knows what it is.
export const LAUNCHER_HASH = '#launcher=1';
export const launcherOf = (hash: string) => new URLSearchParams((hash || '').replace(/^#/, '')).get('launcher') === '1';

// Idle relock across windows: the Orbit window and a pop-out share the profile (localStorage), and /api/app/relock
// locks every session, so each window counts input in the other too. LAST_INPUT holds the latest input time (ms);
// lastInput is the later of this window's and that one (a time ahead of now is ignored).
export const LAST_INPUT = 'orbit.lastInput';
export function lastInput(own: number, shared: string | null | undefined, now: number): number {
  const t = Number(shared);
  return Number.isFinite(t) && t > own && t <= now ? t : own;
}

export const lockModeOf = (v: unknown) => (v === 'pin' || v === 'hello' ? v : '');
