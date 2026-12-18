export default async (p, shot) => {
  for (let i=0;i<3 && await p.locator('#sheet.on').count();i++) await p.locator('#sheet button.primary:visible').click();
  const card = n => p.locator('#list .card').filter({ has: p.locator('.row-main', { hasText: n }) }).first();
  await card('Pixel 8').locator('button:has-text("Messages")').first().click(); await p.waitForTimeout(1500); await shot('sms');
  console.log(await p.evaluate(() => [...document.querySelectorAll('[data-x="sms-thread"]')].map(e => e.closest('section,div[id]')?.id + ' ' + (e.offsetParent ? 'vis' : 'hid') + ' ' + e.textContent.slice(0, 30)).join('\n')));
};
