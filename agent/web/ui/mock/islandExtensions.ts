// SPDX-License-Identifier: GPL-3.0-or-later
import type { IslandExtension } from '../src/lib/islandExtensions';

// The mock never opens the website.
export function islandExtensionsMock() {
  const extensions = new Map<string, IslandExtension>();
  let generation = 0;
  const base = '/api/island/extensions';
  const list = (): [number, unknown] => [200, { extensions: [...extensions.values()] }];
  return (p: string, m: string, b: any): [number, unknown] => {
    if (p === base && m === 'GET') return list();
    if (p === base && m === 'POST') {
      if (extensions.has(b.id)) return [409, { error: 'That extension is already installed.' }];
      extensions.set(b.id, {
        ...b, instance: String(++generation), installed: true, enabled: true,
        schedule: { enabled: false, start: '09:00', end: '18:00', gapMinutes: 90, limit: 3 },
      });
      return list();
    }
    const route = /^\/api\/island\/extensions\/([^/]+)(\/open)?$/.exec(p);
    if (!route) return [404, { error: 'Unknown extension' }];
    const [, instance, action] = route;
    const ext = [...extensions.values()].find(item => item.instance === instance);
    if (!ext) return m === 'DELETE' && !action ? list() : [404, { error: 'Unknown extension' }];
    if (action && m === 'POST') return ext.enabled ? [200, { ok: true }] : [403, { error: 'Turn on the extension first.' }];
    if (!action && m === 'PUT') extensions.set(ext.id, { ...ext, enabled: b.enabled, schedule: b.schedule });
    else if (!action && m === 'DELETE') extensions.delete(ext.id);
    else return [404, { error: 'Unknown extension' }];
    return list();
  };
}
