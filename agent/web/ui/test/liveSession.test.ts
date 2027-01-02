// SPDX-License-Identifier: GPL-3.0-or-later
import { expect, it, vi } from 'vitest';
import { session } from '../src/lib/session.svelte';
import { startLive, stopLive, conn } from '../src/lib/store.svelte';
import { agents } from '../src/lib/agentmsg.svelte';
import { loadPrivacy, priv } from '../src/lib/privacy.svelte';
import * as api from '../src/lib/api';

it('refreshes on unlock, show, reconnect and polling without duplicating listeners', async () => {
  vi.useFakeTimers();
  const doc = new EventTarget() as EventTarget & {visibilityState:string};
  doc.visibilityState='visible';
  const listener=vi.spyOn(doc,'addEventListener');
  const opened:Stream[]=[];
  class Stream extends EventTarget {
    closed=false;
    onerror?:()=>void;
    constructor(){super();opened.push(this);}
    hello(){this.dispatchEvent(new MessageEvent('hello',{data:JSON.stringify({devices:[]})}));}
    close(){this.closed=true;}
  }
  vi.stubGlobal('window',globalThis);
  vi.stubGlobal('document',doc);
  vi.stubGlobal('EventSource',Stream);
  let on = false;
  let state='open';
  const calls:string[]=[];
  const read=async(path:string)=>{
    calls.push(path);
    if(path==='/api/privacy') return {on,paused:on};
    if(path==='/api/agent/messages') return {messages:[{id:'draft',kind:'question',state}]};
    return {devices:[],items:[],calls:[]};
  };
  vi.spyOn(api,'api').mockImplementation(read as typeof api.api);
  const old=session.view;
  try {
    session.view='app';
    startLive();
    opened[0].hello();
    await loadPrivacy();
    expect(priv.v?.on).toBe(false);
    expect(conn.mode).toBe('stream');
    expect(agents.list[0]?.state).toBe('open');
    const known=priv.v;
    opened[0].hello();
    expect(priv.v).toBe(known); // no transient concealment while typing
    await loadPrivacy();
    doc.visibilityState='hidden';
    doc.dispatchEvent(new Event('visibilitychange'));
    on=true;
    doc.visibilityState='visible';
    doc.dispatchEvent(new Event('visibilitychange'));
    expect(priv.v).toBeNull();
    await loadPrivacy();
    expect(priv.v?.on).toBe(true);
    on=false;
    state='answered';
    opened[1].hello();
    expect(priv.v?.on).toBe(true);
    expect(priv.v?.paused).toBe(true);
    await loadPrivacy();
    expect(agents.list[0]?.state).toBe('answered');
    expect(priv.v?.on).toBe(false);
    session.view='lock';
    stopLive();
    expect(conn.mode).not.toBe('stream');
    expect(priv.v).toBeNull();
    calls.length=0;
    session.view='app';
    startLive();
    startLive();
    await vi.advanceTimersByTimeAsync(0);
    expect(opened.filter(s=>!s.closed)).toHaveLength(1);
    expect(listener).toHaveBeenCalledTimes(1);
    expect(calls).toEqual(expect.arrayContaining(['/api/devices','/api/notifications','/api/calls','/api/privacy']));
    opened[2].hello();
    await loadPrivacy();
    opened[2].onerror!();
    await vi.advanceTimersByTimeAsync(0);
    on=true;
    await vi.advanceTimersByTimeAsync(10000);
    expect(priv.v?.on).toBe(true);
    expect(conn.mode).toBe('poll');
    opened.at(-1)!.hello();
    await loadPrivacy();
    expect(conn.mode).toBe('stream');
  } finally {
    stopLive();
    session.view=old;
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    vi.useRealTimers();
  }
});
