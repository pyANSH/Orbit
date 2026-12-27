// SPDX-License-Identifier: GPL-3.0-or-later
// How this PC looks (PROTOCOL 69), for `npm run dev`: made-up hills as the wallpaper, a plain laptop as the picture.

export interface MockLook { form?: string; finish?: string; model?: string; maker?: string; wallpaper?: string; picture?: string }

const hills = '<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900"><rect width="1600" height="900" fill="#f2b880"/><circle cx="1150" cy="300" r="110" fill="#fbe3b5"/><path d="M0 560 Q400 330 800 560 T1600 500 V900 H0Z" fill="#a65f5b"/><path d="M0 700 Q500 500 1000 700 T1600 660 V900 H0Z" fill="#4c3a4f"/></svg>';
const picture = '<svg xmlns="http://www.w3.org/2000/svg" width="600" height="400"><rect x="100" y="60" width="400" height="250" rx="14" fill="#33363d"/><rect x="112" y="72" width="376" height="226" rx="6" fill="#4f7cac"/><rect x="50" y="312" width="500" height="22" rx="11" fill="#8d929b"/></svg>';

// lookMock answers the look's routes and "look" in PUT /api/config; undefined = not one of them.
export function lookMock(set: (l: MockLook) => void) {
  const l: MockLook = { form: 'tower', finish: 'graphite', wallpaper: 'w1' };
  set(l);
  return {
    config(b: Record<string, any>, old: Record<string, any> = {}) {
      if (typeof b.look?.wallpaper !== 'boolean') return;
      b.look = { ...old, noWallpaper: !b.look.wallpaper };
      l.wallpaper = b.look.noWallpaper ? undefined : 'w1';
      set({ ...l });
    },
    image: (p: string) => (p === '/api/look/wallpaper' && l.wallpaper ? hills : p === '/api/look/picture' && l.picture ? picture : undefined),
    route(p: string, m: string, b: Record<string, any>): MockLook | undefined {
      if (p === '/api/look' && m === 'PUT') l.form = b.form || 'tower';
      else if (p === '/api/look/picture') l.picture = m === 'PUT' ? `p${Date.now()}` : undefined;
      else if (p !== '/api/look') return undefined;
      set({ ...l });
      return { ...l };
    },
  };
}
