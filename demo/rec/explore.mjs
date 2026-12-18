import { chromium } from 'playwright';
const url = process.argv[2];
const b = await chromium.launch();
const p = await b.newPage({ viewport: { width: 420, height: 720 }, deviceScaleFactor: 2, colorScheme: 'dark' });
await p.goto(url); await p.waitForTimeout(1500);
await p.screenshot({ path: '/tmp/orbit-demo/x-home.png', fullPage: true });
const t = await p.evaluate(() => [...document.querySelectorAll('button,[role=button],h2,h3,.card,[data-act]')].filter(e=>e.offsetParent).map(e => `${e.tagName}#${e.id}.${e.className} [${(e.getAttribute('aria-label')||e.textContent).trim().slice(0,40)}]`).join('\n'));
console.log(t);
await b.close();
