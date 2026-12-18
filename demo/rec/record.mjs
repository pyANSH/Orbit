// Records the dashboard scenes against a running `orbit --headless --demo --dry-run --port 17899`.
// Usage: node record.mjs [sceneName ...]   (default: all, in order)
import fs from 'fs';
import path from 'path';
import { open } from './lib.mjs';

const ROOT = path.resolve(import.meta.dirname, '../..');
const url = fs.readFileSync('/tmp/orbit-demo/log.txt', 'utf8').match(/http\S+/)[0];
const out = path.join(ROOT, 'demo/clips/pc');
const want = process.argv.slice(2);
const r = await open({ url, out });
const { page: p } = r;
await p.goto(url);
await p.waitForTimeout(1500);

const card = name => p.locator('#list .card').filter({ has: p.locator('.row-main', { hasText: name }) }).first();
const inCard = (name, label) => card(name).locator(`button:has-text("${label}")`).filter({ visible: true }).first();
const sheetBtn = label => p.locator(`#sheet button:has-text("${label}")`).filter({ visible: true }).first();
const closeSheet = async () => { if (await p.locator('#sheet.on').count()) { await r.click('#sheet-back', 500); } };
const top = () => p.evaluate(() => document.scrollingElement.scrollTo({ top: 0 }));
const expand = async name => {
  const more = card(name).locator('.ib.more');
  if ((await more.getAttribute('aria-expanded')) !== 'true') await r.click(more, 500);
};

const scenes = [
  ['onboarding', { kicker: 'First run', title: 'Set up in under a minute',
    bullets: ['Step 1: scan a QR code to pair your phone', 'Step 2: pair your other PCs with a one-time code', 'Step 3: pick your Quick buttons'] },
  async () => {
    await r.wait(1800);
    await r.move(210, 330); await r.wait(800);
    await r.click(sheetBtn('Next'), 1600);
    await r.click(sheetBtn('Next'), 1000);
    await r.scroll(300, 25, '#sheet .sheet-scroll'); await r.wait(500);
    await r.click(sheetBtn('Done'), 1200);
  }],
  ['overview', { kicker: 'Dashboard', title: 'Every device at a glance',
    bullets: ['PCs, laptop, phones, watch and earbuds', 'Battery, charging, network and ping', 'Accessories shown under their phone or PC', '“4 of 6 online” in the header'] },
  async () => {
    await top(); await r.wait(600);
    await r.to(card('Desk PC').locator('.row-main')); await r.wait(700);
    await r.to(card('Laptop').locator('.row-main')); await r.wait(700);
    await r.scroll(520, 45); await r.wait(600);
    await r.to(card('Pixel 8').locator('.row-main')); await r.wait(900);
    await r.scroll(700, 45); await r.wait(500);
    const other = p.locator('.group-toggle');
    if (await other.count()) { await r.click(other, 900); await r.scroll(300, 25); await r.wait(900); await r.click(other, 400); }
    await top(); await r.wait(700);
  }],
  ['quick', { kicker: 'Quick row', title: 'Your top actions, one tap away',
    bullets: ['Up to 9 pinned buttons (keys 1–9)', 'Lock all PCs, Find my phone, scenes, Power saver…', 'Feedback appears on the button itself'] },
  async () => {
    await top(); await r.wait(400);
    await r.click(p.locator('.qb', { hasText: 'Lock all PCs' }), 1600);
    await r.click(p.locator('.qb', { hasText: 'Power saver' }), 1600);
    await r.move(330, 140); await r.wait(300);
    await r.key('1', 1800);
  }],
  ['undo', { kicker: 'No “Are you sure?”', title: 'Shut down, with Undo',
    bullets: ['Shut down and Restart wait 10 seconds', 'Undo button (or Ctrl+Z) for 5 seconds', 'Sign out and Hibernate use press-and-hold'] },
  async () => {
    await top();
    await r.click(inCard('Laptop', 'Shut down'), 1700);
    await r.click('#toast-undo', 1800);
    await expand('Laptop');
    await r.hold(inCard('Laptop', 'Sign out'), 300, 600);  // too short: nothing happens
    await r.hold(inCard('Laptop', 'Sign out'), 900, 1600); // held long enough: runs
  }],
  ['timers', { kicker: 'Timers', title: 'Sleep timers and Keep awake',
    bullets: ['Sleep in 15 / 30 / 45 min or 1 h', 'Pending timers show on the card, with Cancel', 'Keep awake and Power saver toggles'] },
  async () => {
    await top();
    await expand('Desk PC');
    await r.click(card('Desk PC').locator('.chip:has-text("30 min")'), 1800);
    const cancel = card('Desk PC').locator('button:has-text("Cancel")').filter({ visible: true }).first();
    if (await cancel.count()) await r.click(cancel, 1200);
    await r.click(inCard('Desk PC', 'Keep awake'), 1400);
    await r.click(inCard('Desk PC', 'Keep awake'), 900);
  }],
  ['palette', { kicker: 'Search & run', title: 'Just start typing',
    bullets: ['Ctrl+K, or type anywhere on the dashboard', '“shutd laptop in 30”: typos and delays understood', '“reboot lap” finds Restart Laptop; “goodnight” runs a scene', 'Covers devices, actions, contacts and settings'] },
  async () => {
    await top(); await r.move(300, 400); await r.wait(500);
    await r.key('Control+k', 600);
    await r.type('shutd laptop in 30', 110); await r.wait(1400);
    await r.key('Escape', 500);
    await r.key('Control+k', 600);
    await r.type('reboot lap', 110); await r.wait(1300);
    await r.key('Escape', 400);
    await r.type('goodnight', 110); await r.wait(1300);
    await r.key('Escape', 400);
    await r.type('lock', 110); await r.wait(900);
    await r.key('ArrowDown', 500); await r.key('Enter', 1700);
  }],
  ['media', { kicker: 'Media & audio', title: 'Remote control for any PC',
    bullets: ['Play/Pause, Next, Previous, Volume, Mute', 'Pick speakers and mics, grouped by device', 'Pause media on every PC when a call comes in'] },
  async () => {
    await top();
    await expand('Laptop');
    for (const l of ['Play/Pause', 'Vol +', 'Vol +', 'Next', 'Mute']) await r.click(inCard('Laptop', l), 650);
    await r.wait(800);
  }],
  ['ring', { kicker: 'Find', title: 'Ring anything you’ve lost',
    bullets: ['Ring phones, PCs, the watch and earbuds', 'Last-seen location on a map', 'Alerts if you leave your earbuds or watch behind'] },
  async () => {
    await top(); await r.scroll(560, 30); await r.wait(400);
    await r.click(inCard('Pixel 8', 'Ring'), 1500);
    const buds = p.locator('button[aria-label="Ring Galaxy Buds2 Pro"]');
    if (await buds.count()) await r.click(buds, 1400);
    await top(); await r.wait(300);
    await r.click(p.locator('.qb').first(), 1700);
    for (let i = 0; i < 3; i++) {
      const stop = p.locator('button:has-text("Stop ringing")').filter({ visible: true }).first();
      if (!(await stop.count())) break;
      await r.click(stop, 900);
    }
  }],
  ['menus', { kicker: 'Make it yours', title: 'Pin actions where you want them',
    bullets: ['Right-click an action: Pin to card or Add to Quick', 'Each card learns your 3 most-used actions', '⋯ menu: Rename, Hide, Set wake MAC'] },
  async () => {
    await top();
    await expand('Laptop');
    await r.to(inCard('Laptop', 'Screen off')); await r.wait(300);
    await p.mouse.down({ button: 'right' }); await p.mouse.up({ button: 'right' }); await r.wait(1600);
    await r.key('Escape', 400);
    await r.click(card('Laptop').locator('.dots'), 1600);
    await r.key('Escape', 400);
    await r.click(p.locator('section[aria-labelledby="quick-h"] button:has-text("Edit"), #quick-h ~ button').first(), 1800);
    await r.scroll(400, 30, '#sheet .sheet-scroll'); await r.wait(900);
    await closeSheet();
  }],
  ['notifications', { kicker: 'Notifications', title: 'Your phone’s notifications on the PC',
    bullets: ['Shown as Windows toasts and in a feed', 'Dismiss on the PC and it’s dismissed on the phone', 'One-time codes hidden unless you allow them'] },
  async () => {
    await r.click('#btn-bell', 1800);
    await r.to(p.locator('#sheet .ni, #sheet [data-x]').filter({ hasText: 'HDFC' }).first()); await r.wait(1400);
    const x = p.locator('#sheet button[aria-label^="Dismiss"], #sheet button[data-x="notif-del"]').filter({ visible: true }).nth(2);
    if (await x.count()) await r.click(x, 1200);
    await closeSheet();
  }],
  ['sms', { kicker: 'SMS (PC + phone only)', title: 'Read and reply to texts from the PC',
    bullets: ['All threads from your phone, synced', 'Reply or start a new message', 'Message toasts with one-click reply'] },
  async () => {
    await top();
    await r.scroll(420, 25); await r.wait(300);
    await r.click(inCard('Pixel 8', 'Messages'), 1500);
    await r.click(p.locator('#sms-list [data-x="sms-thread"]').first(), 1300);
    await r.click(p.locator('#sheet-body textarea'), 300);
    await r.type('Yes! See you at 8', 75); await r.wait(500);
    await r.key('Enter', 1800);
    await closeSheet();
  }],
  ['calls', { kicker: 'Calls (PC + phone only)', title: 'See and handle calls on your PC',
    bullets: ['Incoming call: Answer on phone, Decline', 'Hang up or dial from the PC; the call stays on the phone', 'Contacts, favourites and recents; dial from search'] },
  async () => {
    await top();
    await r.key('c', 1600);
    await r.click(p.locator('#sheet-body input').first(), 200);
    await r.type('ra', 140); await r.wait(1300);
    await closeSheet();
    fetch('http://127.0.0.1:17899/api/demo/ring?in=1&name=Mom').catch(() => {});
    await p.locator('button:has-text("Answer on phone")').filter({ visible: true }).first().waitFor({ timeout: 9000 });
    await r.wait(1600);
    await r.click(p.locator('button:has-text("Answer on phone")').filter({ visible: true }).first(), 2800);
    const hang = p.locator('button:has-text("Hang up")').filter({ visible: true }).first();
    if (await hang.count()) await r.click(hang, 1200);
  }],
  ['screen', { kicker: 'Screen', title: 'See and control another PC',
    bullets: ['Live view of any paired PC, from phone or PC', 'Mouse, keyboard, special keys and text', 'The other PC asks Allow/Deny and shows a banner'] },
  async () => {
    await top(); await r.move(300, 300);
    await r.key('s', 3500);
    await r.move(150, 260); await r.wait(600); await r.move(260, 330); await r.wait(900);
    await closeSheet();
  }],
  ['scenes', { kicker: 'Scenes', title: 'One tap for a whole routine',
    bullets: ['“Goodnight”: lock the laptop, then shut down the PC', 'Steps with delays, synced across your PCs', 'Run from the dashboard, phone, widget, watch or tray'] },
  async () => {
    await r.click('#btn-settings', 900);
    await r.click(sheetBtn('Scenes'), 1500);
    const gn = p.locator('#sheet-body button, #sheet-body [data-x]').filter({ hasText: 'Goodnight' }).filter({ visible: true }).first();
    if (await gn.count()) await r.click(gn, 2000);
    await r.scroll(300, 25, '#sheet .sheet-scroll'); await r.wait(1200);
  }],
  ['settings', { kicker: 'Windows app', title: 'Lives in your tray, starts with Windows',
    bullets: ['~10 MB, ~20 MB RAM, installs without admin rights', 'App lock: PIN or Windows Hello', 'Walk-away lock, charge limit, clipboard sync'] },
  async () => {
    await r.click('#btn-settings', 1300);
    for (let i = 0; i < 5; i++) { await r.scroll(520, 40, '#sheet .sheet-scroll'); await r.wait(900); }
  }],
  ['security', { kicker: 'Security', title: 'Only your devices, only what you allow',
    bullets: ['Only devices on your own Tailscale account', 'Each device pairs with its own key; revoke any one', 'Allow / Ask / Deny per device and feature'] },
  async () => {
    await r.click('#btn-settings', 900);
    await r.click(sheetBtn('Pair & permissions'), 1500);
    await r.click(p.locator('button[aria-label="Permissions for Q"]'), 1500);
    await r.scroll(380, 35, '#sheet .sheet-scroll'); await r.wait(1200);
    const ask = p.locator('#sheet-body button:has-text("Ask")').filter({ visible: true }).nth(1);
    if (await ask.count()) await r.click(ask, 1500);
    await r.scroll(300, 30, '#sheet .sheet-scroll'); await r.wait(1500);
  }],
  ['pair', { kicker: 'Pairing', title: 'Pair with a QR code',
    bullets: ['One-time 8-character code, valid for 5 minutes', 'Phone scans the QR; another PC types the code', 'One pairing works both ways between PCs'] },
  async () => {
    await r.click(p.locator('[data-x="pairing"], [data-x="pair-phone"]').filter({ visible: true }).first(), 1500);
    const code = sheetBtn('code');
    if (await code.count()) await r.click(code, 2500);
    await r.scroll(300, 25, '#sheet .sheet-scroll'); await r.wait(1500);
  }],
];

for (const [name, cap, fn] of scenes) {
  if (want.length && !want.includes(name)) continue;
  await p.evaluate(() => localStorage.clear()).catch(() => {});
  await p.goto(url); await p.waitForTimeout(1300);
  if (name !== 'onboarding') {
    for (let i = 0; i < 3 && await p.locator('#sheet.on').count(); i++) await p.locator('#sheet button.primary').filter({ visible: true }).first().click();
    await p.waitForTimeout(500);
  }
  await r.scene(name, cap, fn);
}
await r.browser.close();
