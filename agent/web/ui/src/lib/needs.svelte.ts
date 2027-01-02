// SPDX-License-Identifier: GPL-3.0-or-later
// What the glance (lib/glance.ts) reads, gathered from the live state once: the board's Right now, At a glance and
// Needs you widgets, and whether Hub has a Needs you card at all.
import { agents, waiting } from './agentmsg.svelte';
import { featureOn } from './features.svelte';
import { glance, type GlanceInput } from './glance';
import { deviceGroups } from './homedevices';
import { visibleMedia } from './privacy';
import { routineLog } from './routinelog.svelte';
import { recentRuns } from './routines';
import { conn, devices, extra, live, now, selfId } from './store.svelte';

// A live call is no question to answer here: it has a card of its own (components/LiveCall.svelte).
export const waitingQuestions = (t: number) => featureOn('agents') ? agents.list.filter(m => !m.live && waiting(m,t)) : [];
export function glanceInput(t: number, mask: boolean): GlanceInput {
  const auto = featureOn('automation'), list = devices(), self = selfId();
  return {
    now: t, loaded: conn.loaded, selfId: self, calls: [],
    devices: mask ? list.map(d => ({
      ...d, media: d.media && visibleMedia(d.media,true),
      location: d.location && {...d.location,time:undefined}, lastConnected: undefined,
    })) : list,
    questions: waitingQuestions(t).map(m => ({ id: m.id, agent: m.agent, title: mask ? '' : m.title, expires: m.expires })),
    runs: auto ? recentRuns(routineLog.runs, routineLog.rules, t).map(r => ({ name: r.name, what: r.what, time: r.key.split('|')[0], failed: r.failed, rule: r.rule })) : [],
    upcoming: auto ? deviceGroups(list,self).self?.d.upcoming : undefined,
  };
}
export const clockNow = (active: boolean) => active ? extra.tick - live.skew : now();
export const needsYou = () => glance(glanceInput(clockNow(true),false)).count > 0;
