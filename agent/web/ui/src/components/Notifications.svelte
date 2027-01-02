<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Notifications module: the Inbox shows your phones' notifications by day and app. A one-time
  // code gets a Copy button; an SMS notification expands into its thread with an inline reply (/api/sms). The
  // phone's own buttons show too, and a reply button opens an inline reply box (PROTOCOL 47). In
  // "In Orbit only" (PROTOCOL 33) an app's group offers "Allow pop-ups", which adds it to popups.apps.
  import { flip } from 'svelte/animate';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { api, enc, post } from '../lib/api';
  import { groupNotifs, hueOf, initialOf, notifButtons, notifRow, otpCode } from '../lib/core';
  import { ago, clock, nameOf, telephony } from '../lib/devices';
  import { applyConfig, byId, dismiss, live, loadNotifs, markSeen, notifsError, now } from '../lib/store.svelte';
  import { MAX_POPUP_APPS, SMS_APPS, canAllowPopups, popupsOf, withPopupApp } from '../lib/popups';
  import { reduced, toast } from '../lib/ui.svelte';
  import type { FeedItem, NotifAction, SmsThread } from '../lib/types';

  const sections = $derived(groupNotifs(live.notifs || [], now()));
  const ms = (n: number) => (reduced() ? 0 : n);
  let { visible }: { visible: boolean } = $props();

  const isSms = (i: FeedItem) => (SMS_APPS.test(i.pkg || '') || i.category === 'msg' && /messag/i.test(i.app || '')) && telephony(byId(i.from || ''));

  // ---- SMS thread (expanded) ----
  let open = $state(''), thread = $state<SmsThread | null>(null), loading = $state(false), reply = $state(''), sending = $state(false);
  const norm = (s: string) => String(s || '').replace(/[\s\-().]/g, '').toLowerCase();
  async function expand(i: FeedItem) {
    if (open === i.id) { open = ''; return; }
    open = i.id;
    thread = null;
    reply = '';
    loading = true;
    try {
      const r = await api(`/api/sms/${enc(i.from || '')}`, { timeout: 8000 });
      const ts: SmsThread[] = (Array.isArray(r.threads) ? r.threads : []).filter((t: SmsThread) => t && typeof t.address === 'string');
      const who = norm(i.title || '');
      thread = ts.find((t) => norm(t.name || '') === who || norm(t.address) === who) || ts.find((t) => (t.messages || []).some((m) => m.inbound && m.body === i.text)) || null;
    } catch (e) { toast((e as Error).message, { error: true }); }
    loading = false;
  }
  async function send(e: SubmitEvent, i: FeedItem) {
    e.preventDefault();
    const body = reply.trim();
    if (!body || !thread || sending) return;
    sending = true;
    try {
      const r = await post(`/api/sms/${enc(i.from || '')}`, { address: thread.address, body });
      thread.messages = [{ body, time: new Date(now()).toISOString(), inbound: false }, ...(thread.messages || [])];
      reply = '';
      toast(r.message || 'Sending…');
    } catch (err) { toast((err as Error).message, { error: true }); }
    sending = false;
  }
  // copy: through the agent (a private clip, kept out of history and sync, cleared after 60 s); a plain copy only
  // when the agent is older than that route.
  async function copy(id: string, code: string) {
    try {
      await post(`/api/notifications/${enc(id)}/copy-code`, {});
      toast(`Copied ${code}`);
    } catch {
      navigator.clipboard.writeText(code).then(() => toast(`Copied ${code}`), () => toast('Couldn’t copy', { error: true }));
    }
  }


  // ---- the phone's buttons and replies (PROTOCOL 47): the phone answers within ~15 s, or the agent says it's pending ----
  // Keyed by notifRow (phone + key), not the feed id, which changes when the notification is updated.
  const PENDING_MS = 120000; // what the agent keeps the request for; it refuses the same one meanwhile
  let replyTo = $state(''), replyText = $state(''), pressing = $state(''), note = $state<{ row: string; ok: boolean; text: string } | null>(null);
  let waiting = $state<Record<string, true>>({}); // rows whose reply went out unanswered: the box stays locked
  function openReply(i: FeedItem) {
    const row = notifRow(i);
    if (note?.row === row && note.ok) note = null;
    if (replyTo === row) { replyTo = ''; return; }
    if (replyTo !== row && !waiting[row]) replyText = '';
    replyTo = row;
  }
  async function press(i: FeedItem, a: NotifAction, text?: string) {
    const row = notifRow(i);
    if (pressing || (text !== undefined && waiting[row])) return;
    pressing = `${row}:${a.index}`;
    note = null;
    try {
      const r = await post(`/api/notifications/${enc(i.id)}/action`, text === undefined ? { index: a.index } : { index: a.index, text }, { timeout: 25000 });
      note = { row, ok: true, text: r.pending ? 'Sent to the phone, no answer yet' : text === undefined ? `${a.title}: done` : 'Reply sent' };
      if (r.pending && text !== undefined) {
        waiting[row] = true; // no second copy: locked until the phone had its chance
        setTimeout(() => { delete waiting[row]; }, PENDING_MS);
      } else if (text !== undefined) { replyTo = ''; replyText = ''; }
    } catch (e) { note = { row, ok: false, text: (e as Error).message }; }
    pressing = '';
  }
  function sendReply(e: SubmitEvent, i: FeedItem, a: NotifAction) {
    e.preventDefault();
    if (replyText.trim()) press(i, a, replyText.trim());
  }
  // Esc closes the reply box, not the drawer; the box takes the focus when it opens
  function replyKey(e: KeyboardEvent) { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); replyTo = ''; } }
  const focusIn = (el: HTMLElement) => { el.focus(); };

  // ---- Allow pop-ups (In Orbit only) ----
  const pops = $derived(popupsOf(live.config?.popups));
  async function allowPopups(pkg: string, app: string) {
    const apps = withPopupApp(pops, pkg);
    if (!apps) { toast(`Up to ${MAX_POPUP_APPS} apps`, { error: true }); return; }
    try {
      const c = await api('/api/config', { method: 'PUT', body: { popups: { apps } } }); // absent members stay
      applyConfig({ popups: c?.popups ?? { ...pops, apps } });
      toast(`${app} can pop up`);
    } catch (e) { toast((e as Error).message, { error: true }); }
  }

  // Switching tabs keeps drafts and pending replies, but only marks visible notifications seen.
  $effect(() => {
    if (!visible) return;
    const t = setTimeout(markSeen, 1500);
    return () => { clearTimeout(t); markSeen(); };
  });
</script>

    <header>
      <h2 id="nc-h">Notifications</h2>
      {#if live.notifs?.length}<button type="button" class="btn sm ghost press" onclick={() => dismiss('all')}><Icon name="trash" size={14} />Clear all</button>{/if}
    </header>
    <div class="body">
      {#if notifsError()}
        <p class="hint pad" role="alert">Couldn’t refresh notifications. {notifsError()} <button type="button" class="btn sm press" onclick={loadNotifs}>Try again</button></p>
      {:else if !live.notifs}
        <p class="hint pad">Loading…</p>
      {:else if !sections.length}
        <div class="empty"><Icon name="bell" size={22} /><p>You’re all caught up.</p><small>Notifications from your phones show up here.</small></div>
      {/if}
      {#each sections as s (s.day)}
        <h3 class="label">{s.day}</h3>
        {#each s.groups as g (g.k)}
          <div class="grp" animate:flip={{ duration: ms(260) }}>
            {#if g.from.startsWith('x:')}<!-- from an AI agent through Orbit's MCP server (docs/PROTOCOL.md 40) -->
              <div class="gh"><Icon name="sparkles" size={20} /><b>{g.fromName || g.app}</b><small>· AI agent</small></div>
            {:else}
              {@const pkg = g.items[0]?.pkg || ''}
              <div class="gh"><span class="av h{hueOf(g.app)}">{initialOf(g.app)}</span><b>{g.app}</b><small>· {nameOf(byId(g.from)) || g.fromName || 'Phone'}</small>
                {#if canAllowPopups(pops, pkg)}<button type="button" class="btn sm ghost press allow" onclick={() => allowPopups(pkg, g.app)} aria-label={`Allow pop-ups from ${g.app}`} title={`Allow pop-ups from ${g.app}`}><Icon name="bell" size={14} />Allow pop-ups</button>{/if}
              </div>
            {/if}
            {#each g.items as i (i.id)}
              {@const code = otpCode(`${i.title || ''} ${i.text || ''}`)}
              {@const nb = notifButtons(i, isSms(i))}
              <article class="it" class:sms={isSms(i)} out:slide={{ duration: ms(200) }} animate:flip={{ duration: ms(240) }}>
                <div class="row1">
                  <b>{i.title || i.app}</b><time datetime={i.time}>{ago(i.time, now())}</time>
                  <button type="button" class="ib sm press x" onclick={() => dismiss([i.id])} aria-label="Dismiss (on the phone too)" title="Dismiss"><Icon name="close" size={14} /></button>
                </div>
                {#if i.text}<p>{i.text}</p>{/if}
                {#if code || isSms(i) || nb.reply || nb.buttons.length}
                  <div class="acts">
                    {#if code}<button type="button" class="btn sm press" onclick={() => copy(i.id, code)}><Icon name="copy" size={14} />Copy {code}</button>{/if}
                    {#if isSms(i)}<button type="button" class="btn sm press" aria-expanded={open === i.id} onclick={() => expand(i)}><Icon name="message" size={14} />{open === i.id ? 'Hide' : 'Reply'}</button>{/if}
                    {#if nb.reply}<button type="button" class="btn sm press" aria-expanded={replyTo === notifRow(i)} onclick={() => openReply(i)}><Icon name="message" size={14} />{nb.reply.title}</button>{/if}
                    {#each nb.buttons as a (a.index)}
                      {@const busy = pressing === `${notifRow(i)}:${a.index}`}
                      <button type="button" class="btn sm ghost press" disabled={!!pressing} aria-busy={busy} onclick={() => press(i, a)} title={`${a.title} on the phone`}>{busy ? '…' : a.title}</button>
                    {/each}
                  </div>
                {/if}
                {#if replyTo === notifRow(i) && nb.reply}
                  {@const ra = nb.reply}
                  {@const locked = !!waiting[notifRow(i)]}
                  <form class="rbox" onsubmit={(e) => sendReply(e, i, ra)} transition:slide={{ duration: ms(180) }}>
                    <input class="input" bind:value={replyText} placeholder={`Reply to ${i.title || i.app || 'this'}`} aria-label={`Reply to ${i.title || i.app || 'this notification'}`}
                      maxlength="4000" autocomplete="off" readonly={locked} onkeydown={replyKey} {@attach focusIn} />
                    <button class="ib press" disabled={!replyText.trim() || !!pressing || locked} aria-label="Send" title={locked ? 'Waiting for the phone' : 'Send · Enter'}><Icon name="send" size={16} /></button>
                  </form>
                {/if}
                {#if note && note.row === notifRow(i)}<p class="anote" class:err={!note.ok} role="status">{note.text}</p>{/if}
                {#if open === i.id}
                  <div class="thread" transition:slide={{ duration: ms(220) }}>
                    {#if loading}<p class="hint">Loading the conversation…</p>
                    {:else if thread}
                      <div class="msgs">
                        {#each [...(thread.messages || [])].slice(0, 6).reverse() as m, k (k)}
                          <p class="msg" class:out={!m.inbound}>{m.body}<time>{clock(m.time, now())}</time></p>
                        {/each}
                      </div>
                      <form onsubmit={(e) => send(e, i)}>
                        <input class="input" bind:value={reply} placeholder={`Reply to ${thread.name || thread.address}`} aria-label="Reply" autocomplete="off" />
                        <button class="ib press" disabled={!reply.trim() || sending} aria-label="Send"><Icon name="send" size={16} /></button>
                      </form>
                    {:else}<p class="hint">Couldn’t find this conversation on the phone yet — try again in a moment.</p>{/if}
                  </div>
                {/if}
              </article>
            {/each}
          </div>
        {/each}
      {/each}
    </div>

<style>
  header { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; }
  h2 { flex: 1; font-size: 14px; font-weight: 600; }
  .body { display: grid; gap: 8px; align-content: start; }
  .label { padding: 10px 4px 0; }
  .grp { display: grid; gap: 4px; }
  .gh { display: flex; align-items: center; gap: 8px; padding: 4px; font-size: 12px; }
  .gh small { color: var(--muted); }
  .gh .allow { margin-left: auto; }
  .av { display: grid; place-items: center; width: 20px; height: 20px; border-radius: 6px; font-size: 11px; font-weight: 600; color: #fff; }
  .h0 { background: #2563eb; } .h1 { background: #16a34a; } .h2 { background: #db2777; } .h3 { background: #ea580c; }
  .h4 { background: #7c3aed; } .h5 { background: #0891b2; } .h6 { background: #ca8a04; } .h7 { background: #dc2626; }
  .it { padding: 10px 10px 10px 12px; border-radius: 14px; background: var(--raised); display: grid; gap: 4px; }
  .row1 { display: flex; align-items: center; gap: 8px; }
  .row1 b { flex: 1; font-weight: 600; font-size: 13px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  time { color: var(--faint); font-size: 11px; flex: none; }
  .x { opacity: 0; margin: -4px -4px -4px 0; }
  .it:hover .x, .x:focus-visible { opacity: 1; }
  .it p { font-size: 13px; color: var(--muted); overflow-wrap: anywhere; }
  .acts { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 4px; }
  .rbox { display: flex; gap: 6px; margin-top: 4px; }
  .rbox .input { flex: 1; min-width: 0; }
  .it p.anote { font-size: 12px; color: var(--ok); }
  .it p.anote.err { color: var(--bad); }
  .thread { display: grid; gap: 8px; margin-top: 6px; padding-top: 8px; border-top: 1px solid var(--line); }
  .msgs { display: grid; gap: 4px; }
  .msg { max-width: 85%; padding: 6px 10px; border-radius: 14px 14px 14px 4px; background: var(--surface); color: var(--text) !important; display: grid; }
  .msg.out { justify-self: end; border-radius: 14px 14px 4px 14px; background: color-mix(in srgb, var(--live) 20%, var(--surface)); }
  .msg time { font-size: 10px; }
  .thread form { display: flex; gap: 6px; }
  .empty { display: grid; justify-items: center; gap: 6px; padding: 48px 12px; color: var(--muted); text-align: center; }
  .empty p { color: var(--text); font-weight: 500; }
  .pad { padding: 12px; }
</style>
