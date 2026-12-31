// SPDX-License-Identifier: GPL-3.0-or-later
// How this computer looks on other devices (PROTOCOL 69, PcLook.svelte).

// The forms a computer can be drawn as, by Look.form.
export const FORMS: Record<string, string> = {
  laptop: 'Laptop', gamingLaptop: 'Gaming laptop', tower: 'Computer and screen', allInOne: 'All-in-one', mini: 'Mini PC and screen', server: 'Server',
};

// pictureError says why a chosen file can't be the picture ('' = it can): what the agent refuses, before the upload.
export function pictureError(f: { type: string; size: number }): string {
  if (f.type !== 'image/png' && f.type !== 'image/jpeg') return 'Choose a PNG or JPEG picture';
  return f.size > 12 << 20 ? 'Choose a picture of at most 12 MB' : '';
}
