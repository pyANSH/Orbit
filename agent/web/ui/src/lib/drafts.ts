// SPDX-License-Identifier: GPL-3.0-or-later
import { SvelteMap } from 'svelte/reactivity';

// A locked window unmounts every editor. Drafts live only for the lifetime of this window.
export class Drafts {
  private readonly values = new SvelteMap<string, string>();
  read(id: string) { return this.values.get(id) || ''; }
  write(id: string, value: string) {
    if (value) this.values.set(id, value);
    else this.values.delete(id);
  }
  sent(id: string, submitted: string) {
    if (this.read(id) === submitted) this.values.delete(id);
  }
}
export const widgetDrafts = new Drafts();
export const answers = new Drafts();
export const forms = new SvelteMap<string,{picked:string[];typed:string[]}>();
export function clearAnswer(id:string) {
  answers.write(id,'');
  forms.delete(id);
}
