export default async (p, shot) => {
  await shot('onb1');
  await p.locator('#sheet button.primary:visible').click(); await shot('onb2');
  await p.locator('#sheet button.primary:visible').click(); await shot('onb3');
  await p.click('#sheet button.primary'); await shot('home');
  await p.keyboard.press('Control+k'); await p.keyboard.type('shut', {delay:80}); await shot('pal');
  await p.keyboard.press('Escape');
  await p.click('#btn-bell'); await shot('bell');
  await p.click('#sheet-back');
  await p.click('#btn-audio'); await shot('audio');
  await p.click('#sheet-back');
  await p.click('#btn-settings'); await shot('settings');
};
