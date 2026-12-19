// Hub browser proof: signed-out visitors get no Continue Watching row or saved history
// (P2.9), the New dramas section is newest first with a first-seen date, and the Century
// Club holds only 100+ episode dramas, biggest first, with their EP count shown. A genre
// rail links to its browse page, which lists the same real dramas with no creator handle.
// Usage: node hub_browser_test.js <url>   (or reads /tmp/opencode/hub-url)
const fs = require('fs');
const { chromium } = require('/usr/local/lib/hermes-agent/.build/webapp-workspace/node_modules/playwright-core');

const url = process.argv[2] || fs.readFileSync('/tmp/opencode/hub-url', 'utf8').trim();
const viewports = [
  { name: 'desktop', width: 1280, height: 800 },
  { name: 'phone', width: 390, height: 844 },
];

(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: '/var/lib/openbot/.cache/ms-playwright/chromium_headless_shell-1255/chrome-headless-shell-linux-arm64/chrome-headless-shell', args: ['--no-sandbox'] });
  const results = [];
  let failed = false;
  for (const vp of viewports) {
    const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height } });
    const page = await ctx.newPage();
    const errs = [];
    page.on('pageerror', (e) => errs.push(String(e).slice(0, 120)));
    await page.goto(url + '/', { waitUntil: 'domcontentloaded', timeout: 60000 });
    await page.waitForFunction(() => /new dramas/i.test(document.body.innerText), null, { timeout: 30000 });
    await page.waitForFunction(() => /century club/i.test(document.body.innerText), null, { timeout: 30000 });
    const data = await page.evaluate(() => {
      const section = (label) => Array.from(document.querySelectorAll('section')).find((s) => new RegExp(label, 'i').test(s.innerText));
      const cards = (label) => {
        const sec = section(label);
        return sec ? Array.from(sec.querySelectorAll('a[data-drama-id]')).map((a) => a.innerText.replace(/\s+/g, ' ').trim()) : [];
      };
      const cont = section('continue watching');
      const contCards = cont ? Array.from(cont.querySelectorAll('a[href*="/watch/"]')).map((a) => a.innerText.replace(/\s+/g, ' ').trim()) : [];
      const hot = section("what's hot");
      const hotCards = hot ? Array.from(hot.querySelectorAll('a[data-drama-id]')).map((a) => a.innerText.replace(/\s+/g, ' ').trim()) : [];
      const hotRanks = hot ? Array.from(hot.querySelectorAll('[aria-label^="Rank "]')).map((el) => el.getAttribute('aria-label')) : [];
      const twinSec = section('twin flame saga');
      const genreLinks = twinSec ? Array.from(twinSec.querySelectorAll('a[href^="/genre/"]')).map((a) => a.getAttribute('href')) : [];
      return { contCards, newCards: cards('new dramas'), centuryCards: cards('century club'), hotCards, hotRanks, themeCards: cards('twin flame saga'), genreLinks };
    });
    const c = data.contCards[0] || '';
    const centuryEps = data.centuryCards.map((card) => {
      const m = card.match(/(\d+) EP/);
      return m ? Number(m[1]) : 0;
    });
    const checks = {
      // P2.9: signed-out visitors get no Continue watching row and no saved history.
      continueHiddenSignedOut: data.contCards.length === 0,
      newIsNewestFirst: (data.newCards[0] || '').includes('Newer Drama'),
      newHasRelease: (data.newCards[0] || '').includes('Released'),
      newHasFirstSeenFallback: data.newCards.some((c) => c.includes('First seen')),
      newHasHQBadge: (data.newCards[0] || '').includes('HQ'),
      centuryFirstIsBiggest: (data.centuryCards[0] || '').includes('Saga Master'),
      centuryShowsEpCount: (data.centuryCards[0] || '').includes('250 EP'),
      centuryOrderDesc: centuryEps.length > 1 && centuryEps.every((n, i) => i === 0 || centuryEps[i - 1] >= n),
      centuryExcludesUnder100: !data.centuryCards.some((card) => card.includes('Almost Century')),
      centuryHasHQBadge: (data.centuryCards[0] || '').includes('HQ'),
      hotTwinOnce: data.hotCards.filter((card) => /twin flame/i.test(card)).length === 1,
      hotRanksClosed: JSON.stringify(data.hotRanks) === JSON.stringify(['Rank 1', 'Rank 2']),
      centuryTwinOnce: data.centuryCards.filter((card) => /twin flame/i.test(card)).length === 1,
      themeTwinOnce: data.themeCards.length === 1 && /twin flame/i.test(data.themeCards[0]),
      genreRailLinks: data.genreLinks.includes('/genre/twin-flame-saga'),
    };
    // High quality filter hides the non-HQ card.
    await page.getByRole('button', { name: 'High quality' }).click();
    await page.waitForTimeout(300);
    const filtered = await page.evaluate(() => {
      const nw = Array.from(document.querySelectorAll('section')).find((x) => /new dramas/i.test(x.innerText));
      return nw ? Array.from(nw.querySelectorAll('a[data-drama-id]')).map((a) => a.innerText.replace(/\s+/g, ' ').trim()) : [];
    });
    const filteredCentury = await page.evaluate(() => {
      const sec = Array.from(document.querySelectorAll('section')).find((x) => /century club/i.test(x.innerText));
      return sec ? Array.from(sec.querySelectorAll('a[data-drama-id]')).map((a) => a.innerText.replace(/\s+/g, ' ').trim()) : [];
    });
    checks.highFilterKeepsOnlyHQ = filtered.length > 0 && filtered.every((c) => c.includes('HQ'));
    checks.highFilterHidesOthers = !filtered.some((c) => c.includes('Older Drama'));
    checks.highFilterCenturyKeepsHQ = filteredCentury.length === 1 && filteredCentury[0].includes('Saga Master');
    // The genre rail's Show all link opens the browse page, which lists the same real dramas
    // and no creator handle.
    if (data.genreLinks.length) {
      await page.goto(url + data.genreLinks[0], { waitUntil: 'domcontentloaded', timeout: 60000 });
      const genre = await page.evaluate(() => ({
        text: document.body.innerText,
        cards: Array.from(document.querySelectorAll('a.dramacard')).map((a) => a.getAttribute('href')),
      }));
      checks.genrePageListsDramas = genre.cards.length >= 2 && /twin flame/i.test(genre.text);
      checks.genrePageNoHandle = !/@/.test(genre.text);
    } else {
      checks.genrePageListsDramas = false;
    }
    const ok = Object.values(checks).every(Boolean) && errs.length === 0;
    failed = failed || !ok;
    results.push({ viewport: vp.name, ok, checks, firstContinueCard: c, firstNewCard: data.newCards[0] || '', centuryCards: data.centuryCards, hotCards: data.hotCards, hotRanks: data.hotRanks, themeCards: data.themeCards, filteredNew: filtered, filteredCentury, errs });
    await ctx.close();
  }
  await browser.close();
  console.log(JSON.stringify(results, null, 1));
  process.exit(failed ? 1 : 0);
})().catch((e) => { console.error('FATAL', String(e).slice(0, 300)); process.exit(1); });
