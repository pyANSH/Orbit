export default async (p, shot) => {
  for (let i=0;i<3 && await p.locator('#sheet.on').count();i++) await p.locator('#sheet button.primary:visible').click();
  await p.waitForTimeout(300);
  const card = n => p.locator('#list .card').filter({ has: p.locator('.row-main', { hasText: n }) }).first();
  await p.click('#btn-bell'); await shot('bell'); await p.click('#sheet-back');
  await card('Pixel 8').locator('button:has-text("Messages")').first().click(); await shot('sms');
  await p.locator('#sheet .sheet-scroll button, #sheet .sheet-scroll [data-x]').filter({hasText:'Mom'}).first().click(); await shot('thread');
  await p.click('#sheet-back'); await p.waitForTimeout(300); if (await p.locator('#sheet.on').count()) await p.click('#sheet-back');
  await p.keyboard.press('c'); await shot('contacts'); await p.click('#sheet-back');
  await p.keyboard.press('s'); await p.waitForTimeout(2500); await shot('screen');
  await p.screenshot({path:'/tmp/orbit-demo/s-99.png'});
};
