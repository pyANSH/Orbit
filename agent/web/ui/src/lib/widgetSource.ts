// SPDX-License-Identifier: GPL-3.0-or-later
// One request and at most one polling timer, regardless of how many visible tiles show this source.
export interface Result<T> { value?: T; error?: string }
export function source<T>(load: (signal: AbortSignal) => Promise<T>, interval: number | (()=>number) = 0, poll = () => true) {
  const readers = new Set<(data: Result<T>) => void>();
  let snapshot: Result<T> = {}, controller: AbortController | undefined, timer: ReturnType<typeof setTimeout> | undefined;
  let stale = false, revision: number | undefined, failures = 0;
  function schedule() {
    if (!readers.size) return;
    const delay = failures ? Math.min(30000, 1000 * 2 ** (failures-1))
      : typeof interval === 'function' ? interval() : interval;
    if (delay) timer = setTimeout(() => {
      if (failures || poll()) void refresh();
      else schedule();
    }, delay);
  }
  // Readers see the same stream event. Count it once, and let the initial read cover
  // anything that arrived before the source became visible.
  function changed(next: number) {
    if (!readers.size || revision === next) return;
    const initial = revision === undefined;
    revision = next;
    if (!initial) void refresh();
  }
  function publish(data: Result<T>) {
    snapshot = data;
    for (const read of readers) read(snapshot);
  }
  async function refresh() {
    if (!readers.size) return;
    if (controller) { stale = true; return; }
    clearTimeout(timer);
    const current = controller = new AbortController();
    try {
      const value = await load(current.signal);
      if (!current.signal.aborted) { failures = 0; publish({value}); }
    } catch (e) {
      if (!current.signal.aborted) {
        failures++;
        publish({...snapshot,error:(e as Error).message});
      }
    } finally {
      if (controller === current) {
        controller = undefined;
        if (stale) { stale = false; void refresh(); }
        else schedule();
      }
    }
  }
  function subscribe(read: (data: Result<T>) => void) {
    readers.add(read);
    read(snapshot);
    if (readers.size === 1) {
      void refresh();
    }
    return () => {
      readers.delete(read);
      if (!readers.size) {
        clearTimeout(timer);
        failures = 0;
        controller?.abort();
        controller = undefined;
        stale = false;
        snapshot = {};
        revision = undefined;
      }
    };
  }
  return {subscribe,refresh,changed};
}
export type Source<T> = ReturnType<typeof source<T>> & {
  loader?: unknown; key?: string;
};
export function sameSource<T>(a: Source<T> | undefined, b: Source<T>) {
  return a === b || (!!a && !!b.loader && a.loader === b.loader && a.key === b.key);
}

// Keyed loaders are shared while mounted and released with the last reader.
export function keyed<T>(load: (key:string, signal:AbortSignal) => Promise<T>) {
  const map = new Map<string,{data:Source<T>; count:number}>();
  return (id:string): Source<T> => ({
    loader: load, key: id,
    subscribe(read:(data:Result<T>)=>void) {
      const entry = map.get(id) || {data:source(s=>load(id,s)),count:0};
      map.set(id,entry);
      entry.count++;
      const stop=entry.data.subscribe(read);
      return () => { stop(); if (!--entry.count) map.delete(id); };
    },
    changed: (next:number) => map.get(id)?.data.changed(next),
    refresh: async () => { await map.get(id)?.data.refresh(); },
  });
}
