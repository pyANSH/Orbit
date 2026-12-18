export default async (p, shot) => {
  for (let i=0;i<3;i++) await p.locator('#sheet button.primary:visible').click();
  await p.waitForTimeout(300);
  await p.locator('button.btn.xs:has-text("Pair")').click(); await shot('pair');
  await p.evaluate(() => document.querySelector('#sheet .sheet-scroll')?.scrollBy(0, 600)); await shot('pair2');
  await p.click('#sheet-back');
  await p.locator('button.btn.xs:has-text("Edit")').click(); await shot('quickedit');
  await p.click('#sheet-back');
  await p.keyboard.type('goodnight', {delay:40}); await shot('pal-gn');
  await p.keyboard.press('Escape');
  await p.keyboard.type('lock lap', {delay:40}); await shot('pal-lock');
  await p.keyboard.press('Escape');
  await p.keyboard.type('caffeine', {delay:40}); await shot('pal-caff');
  await p.keyboard.press('Escape');
  await p.locator('.qb', { hasText: 'Goodnight' }).click(); await p.waitForTimeout(200); await shot('gn-click');
  await p.waitForTimeout(1500); await shot('gn-after');
};
