export default async (p, shot) => {
  for (let i=0;i<3;i++) await p.locator('#sheet button.primary:visible').click();
  await p.waitForTimeout(400);
  const lap = p.locator('.card', { hasText: 'Laptop' }).first();
  await lap.locator('button.btn:has-text("Shut down")').click(); await shot('toast');
  await p.click('#toast-undo'); await shot('undone');
  await lap.locator('.dots').click(); await shot('dots');
  await p.keyboard.press('Escape');
  await lap.locator('.ib.more').click(); await shot('more');
  await p.locator('.qb', { hasText: 'Goodnight' }).click({ button: 'right' }); await shot('qb-right');
  await p.keyboard.press('Escape');
  await p.click('#btn-settings'); await shot('settings');
  await p.evaluate(() => document.querySelector('#sheet-body').scrollBy(0, 700)); await shot('settings2');
  await p.evaluate(() => document.querySelector('#sheet-body').scrollBy(0, 700)); await shot('settings3');
  await p.evaluate(() => document.querySelector('#sheet-body').scrollBy(0, 700)); await shot('settings4');
};
