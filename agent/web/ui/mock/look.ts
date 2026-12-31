// SPDX-License-Identifier: GPL-3.0-or-later
// How this PC (PROTOCOL 69) and the other devices (69.1) look, for `npm run dev`: made-up hills as the wallpaper, a plain laptop
// as the PC's picture, a red cube as a device's.

export interface MockLook { form?: string; finish?: string; model?: string; maker?: string; wallpaper?: string; picture?: string; at?: string }

const hills = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1600 900" width="1600" height="900" preserveAspectRatio="xMidYMid slice"><rect viewBox="0 0 1600 900" width="1600" height="900" preserveAspectRatio="xMidYMid slice" fill="#f2b880"/><circle cx="1150" cy="300" r="110" fill="#fbe3b5"/><path d="M0 560 Q400 330 800 560 T1600 500 V900 H0Z" fill="#a65f5b"/><path d="M0 700 Q500 500 1000 700 T1600 660 V900 H0Z" fill="#4c3a4f"/></svg>';
const picture = '<svg xmlns="http://www.w3.org/2000/svg" width="600" height="400"><rect x="100" y="60" width="400" height="250" rx="14" fill="#33363d"/><rect x="112" y="72" width="376" height="226" rx="6" fill="#4f7cac"/><rect x="50" y="312" width="500" height="22" rx="11" fill="#8d929b"/></svg>';

const cube = '<svg xmlns="http://www.w3.org/2000/svg" width="400" height="400"><path d="M200 40 350 120 200 200 50 120Z" fill="#f0675c"/><path d="M50 120 200 200V370L50 290Z" fill="#c8443c"/><path d="M350 120 200 200V370L350 290Z" fill="#a5302b"/></svg>';
const devicePath = /^\/api\/look\/device\/([^/]+)(\/(?:picture|wallpaper))?$/;

// lookMock answers the look's routes and "look" in PUT /api/config; undefined = not one of them.
export function lookMock(set: (l: MockLook) => void, find: (id: string) => { look?: MockLook } | undefined) {
  const l: MockLook = { form: process.env.ORBIT_MOCK_DEVICES === 'home' ? 'laptop' : 'tower', finish: 'graphite', wallpaper: 'w1' };
  set(l);
  return {
    config(b: Record<string, any>, old: Record<string, any> = {}) {
      if (typeof b.look?.covers === 'boolean') b.look = { ...old, covers: b.look.covers };
      if (typeof b.look?.wallpaper !== 'boolean') return;
      b.look = { ...old, noWallpaper: !b.look.wallpaper };
      l.wallpaper = b.look.noWallpaper ? undefined : 'w1';
      set({ ...l });
    },
    image: (p: string) => (p === '/api/look/wallpaper' && l.wallpaper ? hills : p === '/api/look/picture' && l.picture ? picture : p.startsWith('/api/look/pc/') ? (p.endsWith('/wallpaper') ? hills : picture) :
      devicePath.test(p) ? (p.endsWith('/wallpaper') ? hills : cube) : undefined),
    route(p: string, m: string, b: Record<string, any>): MockLook | undefined {
      const [, id, pic] = devicePath.exec(p) || [], dev = id && find(decodeURIComponent(id));
      if (dev) {
        const at = new Date().toISOString();
        return (dev.look = { ...dev.look, ...(pic ? { [pic.slice(1)]: m === 'PUT' ? `p${Date.now()}` : undefined } : { form: b.form || undefined }), at });
      }
      if (p === '/api/look' && m === 'PUT') l.form = b.form || 'tower';
      else if (p === '/api/look/picture') l.picture = m === 'PUT' ? `p${Date.now()}` : undefined;
      else if (p !== '/api/look') return undefined;
      set({ ...l });
      return { ...l };
    },
  };
}
