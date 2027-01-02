// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it, vi } from 'vitest';
import { widget, widgets, widgetState, masked, defaultOption, upcoming } from '../src/lib/widgets';
import { visibleMedia } from '../src/lib/privacy';
import { setupExpanded } from '../src/lib/setupbar';
import { answers, clearAnswer, Drafts, forms } from '../src/lib/drafts';
import { keepParent, replacesViewer } from '../src/lib/shell';
import { needsRunConfirmation, runGone } from '../src/lib/commands';
import { ClaudeAsk } from '../src/lib/claudeask.svelte';
import * as chat from '../src/lib/claudechat';

describe('the board while another surface is showing', () => {
  it('declares privacy for every widget and conceals personal content even before the initial read', () => {
    const hidden = new Set(['clips','photos','note','list','pinned','claude']);
    const mixed = new Set(['device','devices','glance','now','ask','player','view','notif','mixer','camera',
      'acc','where','calls','meeting','calendar','agents','commands','hogs']);
    for (const w of widgets) {
      expect(w.privacy,w.id).toBe(hidden.has(w.id)?'hide':mixed.has(w.id)?'mask':'public');
      for (const privacy of [true,undefined]) {
        expect(widgetState(w,privacy,false),w.id).toBe(hidden.has(w.id)?'private':'ready');
        expect(masked(w,privacy),w.id).toBe(mixed.has(w.id));
      }
      expect(masked(w,false)).toBe(false);
      expect(widgetState(w,false,false)).toBe('ready');
    }
    expect(widgetState(widget('clips'),true,true)).toBe('private');
  });
  it('keeps media controls without leaking metadata or artwork', () => {
    const media = {state:'playing' as const,canNext:true,positionMs:100,artist:'artist',title:'song',album:'album',app:'app',art:'url'};
    expect(visibleMedia(media,true)).toEqual({state:'playing',canNext:true,positionMs:100,title:'Now playing'});
    expect(visibleMedia(media,false)).toBe(media);
  });
  it('keeps time and event data current in power saver while suspending expensive reads', () => {
    for (const id of ['clock','calendar','meeting','ask','routines','now','modes','calls','lights','light','smart','scenes','commands','pinned','list'])
      expect(widgetState(widget(id),false,true),id).toBe('ready');
    for (const id of ['clips','photos','apps']) expect(widgetState(widget(id),false,true),id).toBe('paused');
  });
  it('retains drafts by editor and clears only what was successfully submitted', () => {
    const drafts = new Drafts();
    drafts.write('a','one');
    drafts.write('b','two');
    drafts.write('a','edited');
    drafts.sent('a','one');
    expect(drafts.read('a')).toBe('edited');
    drafts.sent('a','edited');
    expect(drafts.read('a')).toBe('');
    expect(drafts.read('b')).toBe('two');
  });
  it('shares the answer by question and clears only the submitted question and form', () => {
    answers.write('one','one answer');
    answers.write('two','second answer');
    forms.set('two',{picked:['A'],typed:['']});
    clearAnswer('two');
    expect(answers.read('two')).toBe('');
    expect(forms.has('two')).toBe(false);
    expect(answers.read('one')).toBe('one answer');
    clearAnswer('one');
  });
  it('preserves a device behind a viewer even without focus in the page', () => {
    for (const viewer of ['camera','mirror','screen','appwin','phoneapps'] as const) {
      expect(keepParent('',viewer,'peer',false)).toBe(true);
      expect(keepParent('',viewer,'',false)).toBe(false);
    }
    expect(keepParent('phoneapps','mirror','',false)).toBe(true);
    expect(replacesViewer('appwin','mirror')).toBe(true);
    expect(replacesViewer('camera','screen')).toBe(true);
    expect(replacesViewer('mirror','settings')).toBe(false);
    expect(replacesViewer('onboarding','mirror')).toBe(false);
    expect(keepParent('screen','onboarding','',true)).toBe(false);
    expect(keepParent('settings','inbox','',false)).toBe(false);
  });
  it('resumes reading the requested turn without stopping or resubmitting it', async () => {
    vi.useFakeTimers();
    vi.stubGlobal('window',{setTimeout});
    try {
      const turn:chat.ChatTurn = {id:4,q:'Hello',a:'',state:'asking',at:0,error:'',status:'',voice:false};
      const send=vi.spyOn(chat,'askChat').mockResolvedValue({ok:true,turn:4});
      const read=vi.spyOn(chat,'getChat').mockResolvedValueOnce(chat.parseChat({turns:[turn]}))
        .mockResolvedValue(chat.parseChat({turns:[{...turn,state:'done',a:'Answer'},{...turn,id:5}]}));
      const stop=vi.spyOn(chat,'stopChat');
      const ask=new ClaudeAsk();
      await ask.ask('Hello');
      await vi.advanceTimersByTimeAsync(1);
      ask.observe(false);
      await vi.advanceTimersByTimeAsync(4000);
      expect(read).toHaveBeenCalledTimes(1);
      ask.observe(true);
      await vi.advanceTimersByTimeAsync(1);
      expect(ask.turn?.a).toBe('Answer');
      expect(ask.busy).toBe(false);
      expect(send).toHaveBeenCalledTimes(1);
      expect(stop).not.toHaveBeenCalled();
      ask.close();
    } finally { vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers(); }
  });
  it('drops finished events as the clock advances without changing the source', () => {
    const at=(n:number)=>new Date(n).toISOString();
    const events=[{start:at(10),end:at(20)},{start:at(1),end:at(8)}];
    expect(upcoming(events,6)).toEqual([events[1],events[0]]);
    expect(upcoming(events,8)).toEqual([events[0]]);
    expect(upcoming(events,20)).toEqual([]);
  });
  it('opens setup until the first choice or an explicit collapse', () => {
    expect(setupExpanded([])).toBe(true);
    expect(setupExpanded([],false)).toBe(false);
    expect(setupExpanded(['calls'])).toBe(false);
    expect(setupExpanded(['calls'],true)).toBe(true);
  });
  it('ends tracking a missing run while retrying temporary failures', () => {
    expect(runGone({status:404})).toBe(true);
    expect(runGone({status:503})).toBe(false);
    expect(runGone(new Error('offline'))).toBe(false);
  });
  it('confirms unless the command explicitly permits one tap', () => {
    expect([{}, {oneTap:false}, {oneTap:true}].map(needsRunConfirmation)).toEqual([true,true,false]);
  });
  it('uses the intended target instead of the first device', () => {
    expect(['view','apps','power','volume','drop','photos'].map(defaultOption))
      .toEqual(['@computer','@phone','@self','@self','@phone','@phone']);
  });
});
