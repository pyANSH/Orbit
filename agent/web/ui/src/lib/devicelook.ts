// SPDX-License-Identifier: GPL-3.0-or-later
// How a device that isn't a computer looks (PROTOCOL 69.1): the picture someone chose for it, else, for an accessory,
// one of Orbithread's own drawings (src/assets/accessories). Shown in its ring (OrbitRing.svelte), chosen in DeviceLook.svelte.
import { own } from './core';
import { isAcc, nameOf, unpaired } from './devices';
import type { Device } from './types';

// The drawings by Look.form, as the iPhone app names them (ios/Orbit/Core/AccessoryForm.swift).
export const ACC_FORMS = {
  airPods: 'AirPods', airPodsPro: 'AirPods Pro', earbuds: 'Earbuds', airPodsMax: 'AirPods Max', headphones: 'Headphones',
  mouse: 'Mouse', ergonomicMouse: 'Mouse with thumb rest', flatMouse: 'Flat mouse', trackpad: 'Trackpad', keyboard: 'Keyboard',
  controller: 'Controller', speaker: 'Speaker', watch: 'Watch', phone: 'Phone', tag: 'Tag',
} as const;
export type AccForm = keyof typeof ACC_FORMS;
const isForm = (f: string | undefined): f is AccForm => !!f && Object.hasOwn(ACC_FORMS, f);

const files = import.meta.glob<string>('../assets/accessories/*.webp', { eager: true, query: '?url', import: 'default' });
export const drawing = (f: AccForm) => own(files, `../assets/accessories/${f}.webp`) || '';

const KIND_FORM: Record<string, AccForm> = {
  earbuds: 'earbuds', headphones: 'headphones', mouse: 'mouse', keyboard: 'keyboard', controller: 'controller', speaker: 'speaker',
  watch: 'watch', phone: 'phone', tag: 'tag',
};

// formOf is what an accessory looks like by itself: the PC tells its kind, the name often tells which one it is. '' =
// nothing says. The same rules as AccessoryForm.of in the iPhone app.
export function formOf(kind: string | undefined, name: string): AccForm | '' {
  const n = name.toLowerCase(), has = (...words: string[]) => words.some((w) => n.includes(w));
  if (has('airpods max')) return 'airPodsMax';
  if (has('airpods pro')) return 'airPodsPro';
  if (has('airpods')) return 'airPods';
  if (has('trackpad', 'touchpad')) return 'trackpad';
  if (has('magic mouse')) return 'flatMouse';
  if (has('mx master', 'mx ergo', 'mx vertical')) return 'ergonomicMouse';
  // keyboards for several computers name themselves after the slot in use ("Play 75 BT1"), which no other accessory does
  return own(KIND_FORM, kind) || (/\bbt[ -]?[1-5]$/.test(n) ? 'keyboard' : '');
}

// looksChosen: devices whose look the PCs keep; a computer says itself how it looks (PcLook.svelte).
export const looksChosen = (d: Device) => isAcc(d) || (!d.agent && d.source !== 'self' && !['pc', 'laptop', 'server'].includes(d.kind || ''));

export const lookPath = (d: Device) => `/api/look/device/${encodeURIComponent(d.id)}`;

// shownForm is the drawing an accessory gets while it has no picture ('' = none, its icon stays).
export const shownForm = (d: Device): AccForm | '' => (!isAcc(d) ? '' : isForm(d.look?.form) ? d.look.form : formOf(d.kind, nameOf(d)));

export const mobileLook = (d: Device) => looksChosen(d) && !isAcc(d) && (d.kind === 'phone' || d.kind === 'tablet');

export function lookImage(d: Device, image: 'picture' | 'wallpaper'): string {
  const id = d.look?.[image];
  if (!id || unpaired(d)) return '';
  const path = d.source === 'self' ? '/api/look'
    : looksChosen(d) ? lookPath(d)
    : d.agent ? '/api/look/pc/' + encodeURIComponent(d.id) : '';
  return path && path + '/' + image + '?v=' + encodeURIComponent(id);
}

export function picOf(d: Device): string {
  const f = shownForm(d);
  return lookImage(d,'picture') || (f && drawing(f));
}
