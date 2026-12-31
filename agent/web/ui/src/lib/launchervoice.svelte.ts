// SPDX-License-Identifier: GPL-3.0-or-later
// The launcher page's side of voice (PROTOCOL 49.20, lib/voicekey.ts): whether listening can start here (the
// microphone button), and while it listens the words so far (polled). The page tells the agent when it shows and hides
// (a press of the shortcut while it shows just closes it), when typing turns listening into the search box, and when
// it closes while listening (Esc, a click elsewhere): nothing is left listening.
import { getKeyNow, keyOp, type KeyNow } from './voicekey';

const POLL_MS = 120;

export class LauncherVoice {
  can = $state(false);
  listening = $state(false);
  text = $state('');
  run = 0;
  private timer = 0;
  private seq = 0;

  private set(n: KeyNow) {
    this.can = n.can;
    this.listening = n.listening;
    this.text = n.listening ? n.text : '';
    this.run = n.run;
    clearTimeout(this.timer);
    if (n.listening) this.timer = window.setTimeout(() => this.poll(), POLL_MS);
  }
  private quiet() { clearTimeout(this.timer); this.listening = false; this.text = ''; }

  private async poll() {
    const s = ++this.seq;
    try { const n = await getKeyNow(); if (s === this.seq) this.set(n); } catch { if (s === this.seq) this.quiet(); }
  }

  // shown: the launcher is up (listening may have started with the press that opened it). Resolves to what its search
  // box starts with: the agent gives that to one call only, so a newer one doesn't make it void.
  async shown(): Promise<string> {
    const s = ++this.seq;
    try { const n = await keyOp('shown'); if (s === this.seq) this.set(n); return n.query ?? ''; }
    catch { if (s === this.seq) { this.can = false; this.quiet(); } return ''; }
  }
  // hidden: the launcher is gone; listening that still goes on ends
  hidden() {
    const run = this.listening ? this.run : 0;
    this.seq++;
    this.quiet();
    if (run) keyOp('cancel', run).catch(() => {});
    keyOp('hidden').catch(() => {});
  }
  // listen: the microphone button. Resolves to why it couldn't ('' when it listens).
  async listen(): Promise<string> {
    const s = ++this.seq;
    try { const n = await keyOp('listen'); if (s === this.seq) this.set(n); return ''; }
    catch (e) { return (e as Error).message || 'Can’t listen now'; }
  }
  // typed: typing turned listening into the search box
  typed() {
    if (!this.listening) return;
    const run = this.run;
    this.seq++;
    this.quiet();
    keyOp('typed', run).catch(() => {});
  }
  // cancel: the microphone button again, or Esc while listening
  cancel() {
    if (!this.listening) return;
    const run = this.run;
    this.seq++;
    this.quiet();
    keyOp('cancel', run).catch(() => {});
  }
}
