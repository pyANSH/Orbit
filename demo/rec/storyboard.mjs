// Order of the showcase video. type: title | features (a FEATURES.md section) | clip (pc scene or phone/watch file).
import fs from 'fs';
import path from 'path';

const pc = (scene, kicker, title, bullets) => ({ type: 'clip', kind: 'pc', scene, kicker, title, bullets });
const sc = name => JSON.parse(fs.readFileSync(path.resolve(import.meta.dirname, '../clips/pc/scenes.json'), 'utf8')).find(s => s.name === name);
const scene = name => { const s = sc(name); return pc(name, s.kicker, s.title, s.bullets); };
const feat = (section, title) => ({ type: 'features', section, title });

// Phone/watch clips are listed in demo/clips/mobile.json by the recorder: [{file, kind, kicker, title, bullets, after}]
const mobilePath = path.resolve(import.meta.dirname, '../clips/mobile.json');
const mobile = fs.existsSync(mobilePath) ? JSON.parse(fs.readFileSync(mobilePath, 'utf8')) : [];
const mob = group => mobile.filter(m => m.group === group).map(m => ({ type: 'clip', ...m }));

export const storyboard = [
  { type: 'title', kicker: 'Orbithread 2.0', title: 'All your devices.<br>One remote.', seconds: 5,
    sub: 'A tiny KDE-Connect-style app for your own devices over Tailscale: Windows PCs, Android phones, Wear OS watch and Bluetooth earbuds.',
    chips: ['Windows app + tray', 'Android app + widgets', 'Wear OS app + tile', 'Over Tailscale only', '~10 MB'] },
  scene('onboarding'),
  feat('Devices & status'),
  scene('overview'),
  feat('Power & machine control'),
  scene('quick'), scene('undo'), scene('timers'),
  feat('Day-to-day UX'),
  scene('palette'), scene('menus'), scene('scenes'),
  feat('Media, volume & audio'),
  scene('media'),
  feat('Find, ring, location & left-behind'),
  scene('ring'),
  feat('Notification sync'),
  scene('notifications'),
  feat('Clipboard, links & files'),
  feat('SMS & calls (PC dashboard and the phone only)', 'SMS & calls'),
  scene('sms'), scene('calls'),
  feat('Screen view & control'),
  scene('screen'),
  ...mob('phone').length ? [{ type: 'title', kicker: 'Android', title: 'On your phone', seconds: 3, sub: 'The same devices, actions and Quick buttons, plus widgets, tiles and shortcuts.' }] : [],
  ...mob('phone'),
  feat('Android widgets, tiles & shortcuts'),
  ...mob('widgets'),
  feat('Wear OS'),
  ...mob('watch'),
  feat('Windows app'),
  scene('settings'),
  feat('Pairing & security'),
  scene('security'), scene('pair'),
  feat('Footprint'),
  { type: 'title', kicker: 'Orbithread 2.0', title: 'Built. Signed. Ready.', seconds: 6,
    sub: '<code>Orbithread.exe</code> · <code>Orbithread-arm64.exe</code> · <code>Orbithread-phone.apk</code> · <code>Orbithread-watch.apk</code>, in Downloads\\Orbit.',
    chips: ['Full feature list: docs/FEATURES.md'] },
];
