// SPDX-License-Identifier: GPL-3.0-or-later
import { untrack } from 'svelte';
import { sameSource, type Result, type Source } from './widgetSource';

export function dataFor<T>(get: () => Source<T> | false | undefined) {
  let state = $state.raw<Result<T>>({});
  let prior: Source<T> | undefined;
  $effect(() => {
    const data = get();
    if (!data) return;
    // A keyed subscription may have released its last reader while hidden.
    if (!sameSource(prior,data)) state = {};
    prior = data;
    return untrack(() => data.subscribe(next => {
      if (next.error && next.value === undefined) state = {...next,value:state.value};
      else if (next.value !== undefined) state = next;
    }));
  });
  return {get stale(){return !!state.error && state.value !== undefined;}, get value(){return state.value;}, get error(){return state.error;}};
}
