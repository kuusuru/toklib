const { chromium } = require('/usr/local/lib/hermes-agent/.build/webapp-workspace/node_modules/playwright-core');
(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: '/var/lib/openbot/.cache/ms-playwright/chromium_headless_shell-1255/chrome-headless-shell-linux-arm64/chrome-headless-shell', args: ['--no-sandbox'] });
  const ctx = await browser.newContext({ viewport: { width: 412, height: 915 }, isMobile: true, hasTouch: true, userAgent: 'Mozilla/5.0 (Linux; Android 13; NEN-L22) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36' });
  const page = await ctx.newPage();
  const errs = [];
  page.on('pageerror', (e) => errs.push('pageerror: ' + String(e).slice(0, 150)));
  page.on('console', (m) => { if (m.type() === 'error') errs.push('console: ' + m.text().slice(0, 150)); });
  const t0 = Date.now();
  await page.goto('http://127.0.0.1:8791/', { waitUntil: 'domcontentloaded', timeout: 90000 });
  await page.waitForFunction(() => document.querySelectorAll('.slide').length >= 5, null, { timeout: 60000 });
  const first = await page.evaluate(() => ({ slides: document.querySelectorAll('.slide').length, more: document.querySelector('#feed').dataset.more, caption: (document.querySelector('.caption') || {}).textContent }));
  await page.locator('.slide').first().click({ position: { x: 200, y: 400 } });
  await page.waitForTimeout(1200);
  const afterTap = await page.evaluate(() => ({ playing: document.querySelectorAll('.slide.playing').length, videos: document.querySelectorAll('video').length, title: document.title }));
  // Jump near the end to trigger infinite scroll prefetch
  await page.evaluate(() => { const ss = document.querySelectorAll('.slide'); ss[Math.max(0, ss.length - 2)].scrollIntoView({ behavior: 'instant' }); });
  await page.waitForTimeout(2500);
  const mid = await page.evaluate(() => ({ slides: document.querySelectorAll('.slide').length, moreNote: (document.querySelector('#feedMore') || {}).textContent || '', moreHidden: (document.querySelector('#feedMore') || {}).hidden }));
  let finalCount = mid.slides;
  const deadline = Date.now() + 50000;
  while (Date.now() < deadline) {
    finalCount = await page.evaluate(() => document.querySelectorAll('.slide').length);
    if (finalCount > first.slides) break;
    await page.waitForTimeout(1500);
  }
  const last = await page.evaluate(() => ({ slides: document.querySelectorAll('.slide').length, idsUnique: new Set(Array.from(document.querySelectorAll('.slide')).map((s) => s.dataset.id)).size, hasCreatorBtn: !!document.querySelector('.slide .ctl[data-act="creator"]'), moreHidden: (document.querySelector('#feedMore') || {}).hidden }));
  console.log(JSON.stringify({ msToFirst: Date.now() - t0, first, afterTap, mid, finalCount, last, errs: errs.slice(0, 6) }, null, 1));
  await browser.close();
})().catch((e) => { console.error('FATAL', String(e).slice(0, 300)); process.exit(1); });
