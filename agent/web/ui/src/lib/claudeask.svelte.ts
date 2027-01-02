// SPDX-License-Identifier: GPL-3.0-or-later
// A question typed in the palette or Quick search, and Claude's answer there (PROTOCOL 49.14: the conversation voice and
// Quick search share; components/ClaudeAnswer.svelte draws it). Asking keeps the search open: the turn is read every
// 400 ms while it's written, then the answer stays with the command that continues the conversation in a terminal.
import type { ApiError } from './api';
import { askBody, askChat, CHAT_MAX, getChat, pollMs, stopChat, type ChatTurn, type ChatView } from './claudechat';

export class ClaudeAsk {
  open = $state(false); // the answer shows in place of the results
  q = $state(''); // the question
  turn = $state.raw<ChatTurn | null>(null);
  view = $state.raw<ChatView | null>(null);
  err = $state(''); // why it couldn't be asked, or read
  private id = 0; // the turn asked for (0: the newest one)
  private timer = 0;
  private hidden = false;
  private reading = false;
  // Pausing observation does not stop the agent or forget the turn we asked for.
  observe(visible: boolean) {
    if (this.hidden === !visible) return;
    this.hidden = !visible;
    clearTimeout(this.timer);
    if (visible && !this.reading && this.busy && this.id) void this.read(this.gen);
  }
  private gen = 0;
  // A widget's conversation outlives the component that first displayed it.
  get busy() { return this.open && !this.err && (!this.turn || this.turn.state === 'asking'); }

  // ask: resolves once Claude has it (or why not is in err).
  async ask(text: string): Promise<void> {
    const b = askBody(text), g = this.start(text.trim());
    if (!b) { this.err = text.trim() ? `That’s too long to ask: ${CHAT_MAX} characters at most.` : 'Type a question first.'; return; }
    try {
      const r = await askChat(b.q);
      if (g !== this.gen) return;
      this.id = r?.turn || 0;
      this.read(g);
    } catch (e) { if (g === this.gen) this.err = (e as Error).message; }
  }
  // last: the conversation's newest answer (the island's Reply, the "last answer" shortcut).
  async last(): Promise<void> { const g = this.start(''); await this.read(g); if (g === this.gen && !this.turn && !this.err) this.err = 'Claude hasn’t answered anything yet. Type a question.'; }
  private start(q: string) {
    this.close();
    this.reading = false;
    this.q = q; this.turn = null; this.view = null; this.err = ''; this.id = 0; this.open = true;
    return this.gen;
  }
  private async read(g: number) {
    clearTimeout(this.timer);
    this.reading = true;
    let soon = true;
    try {
      const v = await getChat();
      if (g !== this.gen) return;
      const t = (this.id && v.turns.find((x) => x.id === this.id)) || (this.q && !this.id ? v.turns.findLast((x) => x.q === this.q) : v.turns.at(-1)) || null;
      this.view = v; this.turn = t; this.err = '';
      if (t) this.q = t.q;
      soon = !!t && t.state === 'asking';
      if (!t && this.q) soon = true; // just sent: not in the list yet
    } catch (e) {
      if (g !== this.gen) return;
      if (!(e as ApiError).network) { this.err = (e as Error).message; return; }
    } finally { if (g === this.gen) this.reading = false; }
    if (soon && !this.hidden) this.timer = window.setTimeout(() => this.read(g), pollMs(true, true));
  }
  stop() { return stopChat().catch(() => {}); }
  close() { clearTimeout(this.timer); this.gen++; this.open = false; }
}
