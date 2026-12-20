#!/usr/bin/env node
'use strict';

// TokLib headless collector.
//   node collect.js serve                         warm JSON-line worker (one Chromium, fresh context per batch,
//                                                 optional persistent login context for QR sign-in)
//   node collect.js feed|profile <handle>|url <u>  one-shot CLI (tests/harness)
//   drama episodes use the signed-in worker request {"mode":"episodes","arg":"<dramaID>","useSession":true}
// Env: TOKLIB_PROXY, TOKLIB_CHROME, TOKLIB_PLAYWRIGHT, TOKLIB_UA, TOKLIB_MAX_ITEMS, TOKLIB_PROFILE_PAGES,
//      TOKLIB_PROFILE_DIR, TOKLIB_HEADLESS, TOKLIB_NO_SANDBOX.

const fs = require('fs');
const readline = require('readline');

const UA_DEFAULT = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36';
const ALLOWED_HOSTS = ['tiktok.com', 'tiktokv.com', 'byteoversea.com', 'byteimg.com', 'ttwstatic.com', 'tiktokcdn.com', 'tiktokcdn-us.com', 'ibytedtos.com', 'bytegle.com', 'musical.ly'];
const BLOCK_TYPES = new Set(['image', 'media', 'font', 'beacon', 'csp_report', 'object']);
const SESSION_DIR = process.env.TOKLIB_PROFILE_DIR || '';
const AUTH_COOKIES = new Set(['sessionid', 'sessionid_ss', 'sid_tt', 'uid_tt', 'uid_tt_ss', 'tt_webid', 'tt_webid_v2', 'odin_tt', 'passport_csrf_token', 'passport_csrf_token_default']);

let chromium = null;
let sessionCtx = null;
let loginPage = null;
let loginPageAt = 0;
let loginPageKind = '';
let lastQrPng = '';
let lastScannedAt = 0;
// If TikTok's app has scanned a QR but never delivers approval cookies, let the page go stale
// after this window so a fresh QR can be requested instead of showing the scanned state forever.
const QR_SCANNED_MAX_MS = 90000;

function loadPlaywright() {
  const cands = [];
  if (process.env.TOKLIB_PLAYWRIGHT) cands.push(process.env.TOKLIB_PLAYWRIGHT);
  cands.push('playwright-core', 'playwright');
  for (const c of cands) {
    try { return require(c); } catch (e) { /* try next */ }
  }
  throw new Error('playwright-core is not installed (run npm install in collector/)');
}

function proxyOptions(raw) {
  if (!raw) return undefined;
  const u = new URL(raw);
  let server = u.protocol + '//' + u.host;
  if (server.startsWith('socks5h://')) server = 'socks5://' + server.slice('socks5h://'.length);
  const p = { server };
  if (u.username) p.username = decodeURIComponent(u.username);
  if (u.password) p.password = decodeURIComponent(u.password);
  return p;
}

function sleep(ms) { return new Promise((r) => setTimeout(r, ms)); }
function hostAllowed(host) {
  host = (host || '').toLowerCase();
  return ALLOWED_HOSTS.some((h) => host === h || host.endsWith('.' + h));
}
function isItem(x) { return !!(x && typeof x === 'object' && x.id && x.video && x.author && (x.desc !== undefined || x.stats !== undefined)); }
function dedupe(list) {
  const seen = new Set(), out = [];
  for (const it of list) {
    const id = String(it.id);
    if (!/^[0-9]{5,25}$/.test(id) || seen.has(id)) continue;
    seen.add(id);
    out.push(it);
  }
  return out;
}
function findCreator(obj) {
  let found = null;
  const walk = (v, d) => {
    if (found || d > 12 || v === null || typeof v !== 'object') return;
    if (Array.isArray(v)) { for (const c of v) walk(c, d + 1); return; }
    if (typeof v.uniqueId === 'string' && typeof v.id === 'string' && v.nickname !== undefined && v.uniqueId &&
        (v.avatarLarger || v.avatarMedium || v.avatarThumb || v.followerCount !== undefined)) { found = v; return; }
    for (const k of Object.keys(v)) walk(v[k], d + 1);
  };
  walk(obj, 0);
  return found;
}
function minimalCreator(c) {
  if (!c) return null;
  return { id: String(c.id || ''), uniqueId: String(c.uniqueId || ''), nickname: String(c.nickname || ''), avatarLarger: c.avatarLarger || c.avatarMedium || c.avatarThumb || '', verified: !!c.verified, followerCount: Number(c.followerCount || 0) };
}
async function readSSRCreator(page) {
  try {
    const raw = await page.evaluate(() => { const s = document.getElementById('__UNIVERSAL_DATA_FOR_REHYDRATION__'); return s ? s.textContent : ''; });
    return raw ? findCreator(JSON.parse(raw)) : null;
  } catch (e) { return null; }
}
function findSSRVideoItem(doc, id) {
  const scope = doc && ((doc.default && doc.default.__DEFAULT_SCOPE__) || doc.__DEFAULT_SCOPE__);
  const vd = scope && scope['webapp.video-detail'];
  const direct = vd && vd.itemInfo && vd.itemInfo.itemStruct;
  if (direct && String(direct.id) === id && direct.video && direct.author) return direct;
  let found = null;
  const walk = (v, d) => {
    if (found || d > 16 || v === null || typeof v !== 'object') return;
    if (Array.isArray(v)) { for (const c of v) walk(c, d + 1); return; }
    if (String(v.id) === id && v.video && v.author) { found = v; return; }
    for (const k of Object.keys(v)) walk(v[k], d + 1);
  };
  walk(doc, 0);
  return found;
}
async function readSSRVideo(page, id) {
  try {
    const raw = await page.evaluate(() => { const s = document.getElementById('__UNIVERSAL_DATA_FOR_REHYDRATION__'); return s ? s.textContent : ''; });
    return raw ? findSSRVideoItem(JSON.parse(raw), id) : null;
  } catch (e) { return null; }
}

// TOKLIB_GPU_OFF: unset or 'anon' = software-GL off for the anonymous browser only (canary-proven:
// an idle TikTok page burns ~2.8 cores in the SwiftShader GPU process without it, ~0.15 with it, same
// feed items); 'all' = also the signed-in session browser (opt-in, episodes not canary-tested);
// '0' = never. --disable-gpu alone does not help: the GPU process falls back to SwiftShader.
function gpuOff(session) {
  const v = process.env.TOKLIB_GPU_OFF || 'anon';
  if (v === '0') return false;
  return session ? v === 'all' : true;
}
function launchOptions(session) {
  const opts = {
    headless: process.env.TOKLIB_HEADLESS !== '0',
    proxy: proxyOptions(process.env.TOKLIB_PROXY),
    args: ['--disable-blink-features=AutomationControlled', '--disable-dev-shm-usage'],
  };
  if (gpuOff(!!session)) opts.args.push('--disable-gpu', '--disable-software-rasterizer');
  if (process.env.TOKLIB_CHROME) opts.executablePath = process.env.TOKLIB_CHROME;
  if (process.env.TOKLIB_NO_SANDBOX === '1') opts.args.push('--no-sandbox');
  return opts;
}
function contextOptions(UA) {
  return { userAgent: UA, viewport: { width: 1280, height: 900 }, locale: 'en-US' };
}
async function installRoutes(target) {
  await target.route('**/*', (route) => {
    const req = route.request();
    let host = '';
    try { host = new URL(req.url()).hostname; } catch (e) { return route.abort(); }
    if (req.url().startsWith('data:') || req.url().startsWith('blob:')) return route.continue();
    if (BLOCK_TYPES.has(req.resourceType()) || !hostAllowed(host)) return route.abort();
    return route.continue();
  });
}

function sessionLoggedIn(cookies) {
  return cookies.some((c) => (c.name === 'sessionid' || c.name === 'sessionid_ss' || c.name === 'sid_tt') && String(c.value || '').length > 10);
}

async function ensureSessionCtx() {
  if (!SESSION_DIR) throw new Error('login is not enabled (TOKLIB_PROFILE_DIR is empty)');
  fs.mkdirSync(SESSION_DIR, { recursive: true, mode: 0o700 });
  try { fs.chmodSync(SESSION_DIR, 0o700); } catch (e) { /* best effort */ }
  if (sessionCtx) return sessionCtx;
  sessionCtx = await chromium.launchPersistentContext(SESSION_DIR, Object.assign(launchOptions(true), contextOptions(process.env.TOKLIB_UA || UA_DEFAULT)));
  return sessionCtx;
}

async function screenshotQR(page, timeout) {
  const canvas = page.locator('canvas').first();
  await canvas.waitFor({ state: 'visible', timeout: timeout || 8000 });
  await page.waitForTimeout(400);
  const png = await canvas.screenshot({ type: 'png' });
  if (!png || png.length < 500) throw new Error('blank QR canvas');
  return png;
}

function loginPageScanned(info) {
  const text = String((info && info.text) || '');
  return /QR code scanned|QR code has been scanned|scan successful/i.test(text);
}

async function loginPageInfo(page, timeout) {
  try {
    return await Promise.race([
      page.evaluate(() => ({
        title: document.title,
        text: (document.body.innerText || '').slice(0, 400).replace(/\s+/g, ' '),
        hasQr: !!document.querySelector('canvas'),
      })),
      new Promise((r) => setTimeout(() => r(null), timeout || 2000)),
    ]);
  } catch (e) { return null; }
}

async function openLoginPage() {
  const ctx = await ensureSessionCtx();
  const page = await ctx.newPage();
  await installRoutes(page);
  await page.goto('https://www.tiktok.com/login?lang=en', { waitUntil: 'domcontentloaded', timeout: 45000 });
  await page.waitForTimeout(2000);
  const useQr = page.locator('text="Use QR code"').first();
  await useQr.click({ timeout: 5000 }).catch(() => {});
  return page;
}

async function closeLoginPage() {
  if (loginPage && !loginPage.isClosed()) await loginPage.close().catch(() => {});
  loginPage = null;
  loginPageKind = '';
  loginPageAt = 0;
  lastScannedAt = 0;
}

// Scanned QR pages are kept alive while fresh; after the window without cookies they are stale.
function scannedQrFresh(info) {
  if (!loginPageScanned(info) || !lastQrPng) return false;
  if (!lastScannedAt) lastScannedAt = Date.now();
  return Date.now() - lastScannedAt < QR_SCANNED_MAX_MS;
}

function loginPageReplyFields(info) {
  const text = String((info && info.text) || '');
  const low = text.toLowerCase();
  return {
    page_title: (info && info.title) || '',
    page_text: text.slice(0, 180),
    page_has_qr: !!(info && info.hasQr),
    scanned: loginPageScanned(info),
    password_form: /password/i.test(low) && /email or username|log in/i.test(low),
  };
}

async function passwordLogin(req) {
  // Credentials come from the server environment (root-only service env), or from the login form
  // posted over HTTPS behind Access. They are never echoed, logged or persisted by the worker.
  const envUser = process.env.TOKLIB_TIKTOK_USER || '';
  const envPass = process.env.TOKLIB_TIKTOK_PASS || '';
  const user = envUser || String(req.username || '').trim().slice(0, 120);
  const pass = envPass || String(req.password || '').slice(0, 200);
  const code = String(req.code || '').replace(/[^0-9A-Za-z]/g, '').slice(0, 12);
  {
    const ctx = await ensureSessionCtx();
    if (sessionLoggedIn(await ctx.cookies())) {
      await closeLoginPage();
      return { ok: true, logged_in: true };
    }
    let page = loginPage && !loginPage.isClosed() && loginPageKind === 'password' ? loginPage : null;
    if (page && !code) {
      const prev = await loginPageInfo(page, 1500);
      const prevLow = String((prev && prev.text) || '').toLowerCase();
      let codeVis = false;
      try { codeVis = await page.locator('input[name="code"], input[inputmode="numeric"], input[placeholder*="code" i]').first().isVisible({ timeout: 300 }); } catch (e) { /* not a code page */ }
      if (codeVis || /verification code|enter the code|we sent a code|verify your email|confirm your email|one-time code|security code|check your email|sent a code/.test(prevLow)) {
        return { ok: false, logged_in: false, step: 'code', message: 'TikTok sent a verification code. Enter it below to finish signing in.' };
      }
      // Previous attempt errored; start from a clean form on retry.
      await closeLoginPage();
      page = null;
    }
    try {
      if (!page) {
        if (!user || !pass) return { ok: true, logged_in: false, step: 'unconfigured', message: 'Password sign-in is not set up on this server.' };
        await closeLoginPage();
        page = await ctx.newPage();
        await installRoutes(page);
        await page.goto('https://www.tiktok.com/login/phone-or-email/email?lang=en', { waitUntil: 'domcontentloaded', timeout: 45000 });
        await page.waitForTimeout(1200);
        const userInput = page.locator('input[name="username"]').first();
        await userInput.waitFor({ state: 'visible', timeout: 12000 });
        await userInput.click({ timeout: 5000 }).catch(() => {});
        await userInput.fill(user);
        const passInput = page.locator('input[type="password"]').first();
        await passInput.waitFor({ state: 'visible', timeout: 8000 });
        await passInput.click({ timeout: 5000 }).catch(() => {});
        await passInput.fill(pass);
        loginPage = page;
        loginPageKind = 'password';
        loginPageAt = Date.now();
        const btn = page.locator('button[data-e2e="login-button"], button[type="submit"]').first();
        await btn.click({ timeout: 8000 });
      } else if (code) {
        const codeInput = page.locator('input[name="code"], input[inputmode="numeric"], input[placeholder*="code" i], input[type="text"], input[type="tel"]').first();
        await codeInput.waitFor({ state: 'visible', timeout: 10000 });
        await codeInput.fill(code);
        const submit = page.locator('button[type="submit"], button:has-text("Verify"), button:has-text("Continue"), button:has-text("Next"), button:has-text("Log in")').first();
        await submit.click({ timeout: 8000 });
      } else {
        return { ok: false, logged_in: false, step: 'error', message: 'The pending sign-in expired. Try again.' };
      }
    } catch (e) {
      await closeLoginPage();
      return { ok: false, logged_in: false, step: 'error', message: 'TikTok did not show the password sign-in form. Try again or use the QR code.' };
    }
    for (let i = 0; i < 24; i++) {
      await sleep(500);
      if (sessionLoggedIn(await ctx.cookies())) {
        await closeLoginPage();
        return { ok: true, logged_in: true };
      }
    }
    const info = await loginPageInfo(page, 2000);
    const text = String((info && info.text) || '');
    const low = text.toLowerCase();
    let step = 'error';
    let message = 'TikTok did not complete the sign-in. Try again or use the QR code.';
    let codeVisible = false;
    try { codeVisible = await page.locator('input[name="code"], input[inputmode="numeric"]').first().isVisible({ timeout: 500 }); } catch (e) { /* not visible */ }
    if (codeVisible || /verification code|enter the code|we sent a code|verify your email|confirm your email|one-time code|security code|check your email|sent a code|verify to continue/.test(low)) {
      step = 'code';
      message = 'TikTok sent a verification code. Enter it below to finish signing in.';
    } else if (/captcha|security check|slide to|puzzle|rotate the image|press and hold/.test(low)) {
      step = 'captcha';
      message = 'TikTok asked for a security check. Try again or use the QR code.';
    } else if (/incorrect password|wrong password|password is incorrect|too many|maximum number/.test(low)) {
      message = 'TikTok rejected the saved password or is temporarily limiting attempts. Check the saved login or try again later.';
    } else if (/couldn't find your account|account doesn't exist|incorrect username|couldn't find this account/.test(low)) {
      message = 'TikTok could not match the saved username. Check the saved login.';
    }
    return { ok: false, logged_in: false, step, message };
  }
}

// resetLogin runs TikTok's forgot-password email-code flow inside the persistent profile:
// first call requests the code by email, second call with the code sets a new password and
// lands the session. The new password is derived from the saved env password (old + Q7) so the
// server keeps a matching credential without storing a second secret; it is never echoed.
async function resetLogin(req) {
  // TikTok's reset is one page: /login/email/forget-password with email, "Send code",
  // "Enter 6-digit code" and a password field. The new password is derived worker-side
  // from the saved env password (old + Q7) so no second secret is stored or echoed.
  const envUser = process.env.TOKLIB_TIKTOK_USER || '';
  const envPass = process.env.TOKLIB_TIKTOK_PASS || '';
  const user = envUser || String(req.username || '').trim().slice(0, 120);
  const code = String(req.code || '').replace(/[^0-9A-Za-z]/g, '').slice(0, 12);
  let newpass = String(req.newpass || '').slice(0, 200);
  if (!newpass && envPass) newpass = envPass + 'Q7';
  const ctx = await ensureSessionCtx();
  if (sessionLoggedIn(await ctx.cookies())) {
    await closeLoginPage();
    return { ok: true, logged_in: true };
  }
  let page = loginPage && !loginPage.isClosed() && loginPageKind === 'reset' ? loginPage : null;
  try {
    if (!page) {
      if (!user) return { ok: true, logged_in: false, step: 'unconfigured', message: 'No saved email for the reset.' };
      await closeLoginPage();
      page = await ctx.newPage();
      await installRoutes(page);
      await page.goto('https://www.tiktok.com/login/email/forget-password?lang=en', { waitUntil: 'domcontentloaded', timeout: 45000 });
      await page.waitForTimeout(1500);
      let emailInput = page.locator('input[placeholder*="email" i], input[name="email"]').first();
      if (!(await emailInput.isVisible({ timeout: 6000 }).catch(() => false))) {
        await page.goto('https://www.tiktok.com/login/phone-or-email/email?lang=en', { waitUntil: 'domcontentloaded', timeout: 45000 });
        await page.waitForTimeout(1000);
        await page.locator('a:has-text("Forgot"), a:has-text("Trouble")').first().click({ timeout: 6000 });
        await page.waitForTimeout(1500);
        emailInput = page.locator('input[placeholder*="email" i], input[name="email"]').first();
      }
      for (const sel of ['button:has-text("Accept all")', 'button:has-text("Accept")', 'button:has-text("Decline")', 'button:has-text("Reject")', '[data-e2e="cookie-banner"] button']) {
        const b = page.locator(sel).first();
        if (await b.isVisible({ timeout: 400 }).catch(() => false)) await b.click({ timeout: 1500 }).catch(() => {});
      }
      await emailInput.waitFor({ state: 'visible', timeout: 12000 });
      await emailInput.fill(user);
      await emailInput.evaluate((el) => { el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); }).catch(() => {});
      // The autocomplete dropdown that opens under the email field covers the Send code
      // button and intercepts clicks, so close it before clicking.
      await page.keyboard.press('Escape').catch(() => {});
      await page.waitForTimeout(600);
      const sendBtn = page.locator('button:has-text("Send code")').first();
      await sendBtn.waitFor({ state: 'visible', timeout: 10000 });
      let enabled = await sendBtn.isEnabled().catch(() => false);
      if (!enabled) {
        await emailInput.fill(user);
        await emailInput.evaluate((el) => { el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); }).catch(() => {});
        await page.keyboard.press('Escape').catch(() => {});
        await page.waitForTimeout(1200);
        enabled = await sendBtn.isEnabled().catch(() => false);
      }
      try {
        await sendBtn.click({ timeout: 6000 });
      } catch {
        await sendBtn.evaluate((el) => el.click()).catch(() => {});
      }
      loginPage = page;
      loginPageKind = 'reset';
      loginPageAt = Date.now();
      await page.waitForTimeout(3000);
      const info = await loginPageInfo(page, 1500);
      const low = String((info && info.text) || '').toLowerCase();
      if (/maximum number|too many/.test(low)) {
        return { ok: false, logged_in: false, step: 'error', message: 'TikTok is limiting reset attempts too. Try again later.' };
      }
      return { ok: true, logged_in: false, step: 'code_sent', message: 'TikTok sent a reset code to the saved email. Enter it below.' };
    }
    if (!code) return { ok: false, logged_in: false, step: 'code', message: 'Enter the code TikTok sent to the saved email.' };
    const codeInput = page.locator('input[placeholder*="code" i], input[name="code"], input[inputmode="numeric"]').first();
    await codeInput.waitFor({ state: 'visible', timeout: 10000 });
    await codeInput.fill(code);
    // TikTok's code field is a doubly-wrapped controlled input whose React state lags
    // one character behind the DOM, so the submit stays disabled. Call the outer
    // onChange directly with the full value to sync the state.
    await codeInput.evaluate((el, val) => {
      const k = Object.keys(el).find((k) => k.startsWith('__reactFiber'));
      let f = k && el[k];
      for (let i = 0; i < 8 && f; i++) {
        const p = f.memoizedProps;
        if (p && typeof p.onChange === 'function' && /replace|slice/.test(String(p.onChange))) {
          p.onChange({ target: { value: val }, currentTarget: { value: val }, preventDefault() {}, stopPropagation() {} });
          return true;
        }
        f = f.return;
      }
      return false;
    }, code).catch(() => {});
    await codeInput.evaluate((el) => { el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); }).catch(() => {});
    await codeInput.press('Enter').catch(() => {});
    if (!newpass) return { ok: false, logged_in: false, step: 'newpass', message: 'Code accepted; set a new password to finish.' };
    // The submit stays disabled until BOTH the code is verified and the password is
    // filled, so fill the password fields before polling the button.
    const p1 = page.locator('input[type="password"]').first();
    await p1.waitFor({ state: 'visible', timeout: 8000 });
    await p1.fill(newpass);
    await p1.evaluate((el) => { el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); }).catch(() => {});
    const p2 = page.locator('input[type="password"]').nth(1);
    if (await p2.isVisible({ timeout: 1500 }).catch(() => false)) await p2.fill(newpass);
    const submitBtn = page.locator('button[type="submit"]').first();
    await submitBtn.waitFor({ state: 'visible', timeout: 8000 });
    let enabled = false;
    for (let i = 0; i < 30; i++) {
      enabled = await submitBtn.isEnabled().catch(() => false);
      if (enabled) break;
      await page.waitForTimeout(500);
    }
    if (!enabled) {
      // Last resort: submit the form directly; a disabled button does not block
      // form.requestSubmit().
      await submitBtn.evaluate((el) => {
        if (el.form && el.form.requestSubmit) el.form.requestSubmit();
        else el.click();
      }).catch(() => {});
      await page.waitForTimeout(4000);
      for (let i = 0; i < 20; i++) {
        if (sessionLoggedIn(await ctx.cookies())) {
          await closeLoginPage();
          return { ok: true, logged_in: true };
        }
        await page.waitForTimeout(500);
      }
    }
    const info2 = await loginPageInfo(page, 1500);
    const low2 = String((info2 && info2.text) || '').toLowerCase();
    if (/invalid code|expired|incorrect code|code is incorrect/.test(low2)) {
      return { ok: false, logged_in: false, step: 'code', message: 'TikTok rejected that code. Request a fresh one.' };
    }
    if (!enabled) {
      return { ok: false, logged_in: false, step: 'code', message: 'TikTok did not enable the reset button. ' + String((info2 && info2.page_text) || '').slice(0, 140) };
    }
    try {
      await submitBtn.click({ timeout: 6000 });
    } catch {
      await submitBtn.evaluate((el) => el.click()).catch(() => {});
    }
    for (let i = 0; i < 24; i++) {
      await sleep(500);
      if (sessionLoggedIn(await ctx.cookies())) {
        await closeLoginPage();
        return { ok: true, logged_in: true };
      }
    }
    const info = await loginPageInfo(page, 2000);
    const low = String((info && info.text) || '').toLowerCase();
    if (/invalid code|expired|incorrect code|code is incorrect/.test(low)) {
      return { ok: false, logged_in: false, step: 'code', message: 'TikTok rejected that code. Request a fresh one.' };
    }
    if (/maximum number|too many/.test(low)) {
      return { ok: false, logged_in: false, step: 'error', message: 'TikTok is limiting attempts. Try again later.' };
    }
    return { ok: false, logged_in: false, step: 'error', message: 'Reset did not complete. ' + String((info && info.page_text) || '').slice(0, 140) };
  } catch (e) {
    let extra = '';
    try {
      if (page && !page.isClosed()) {
        const i = await loginPageInfo(page, 1500);
        extra = ' page=' + String((i && i.page_text) || '').slice(0, 140);
        try {
          fs.writeFileSync('/tmp/toklib-reset-fail.html', await page.content());
          await page.screenshot({ path: '/tmp/toklib-reset-fail.png' });
          extra += ' artifacts=/tmp/toklib-reset-fail.html,/tmp/toklib-reset-fail.png';
        } catch {}
      }
    } catch {}
    await closeLoginPage();
    return { ok: false, logged_in: false, step: 'error', message: 'Reset flow failed: ' + String((e && e.message) || e).slice(0, 120) + extra };
  }
}

async function sessionCommand(req) {
  const cmd = req.cmd;
  if (cmd === 'session_import') {
    // Import cookies copied from a browser that is already signed in (never values in logs/replies).
    const list = Array.isArray(req.cookies) ? req.cookies : [];
    const clean = [];
    for (const c of list.slice(0, 200)) {
      if (!c || typeof c !== 'object') continue;
      const name = String(c.name || '').slice(0, 128);
      const value = String(c.value || '').slice(0, 4096);
      const domain = String(c.domain || '').toLowerCase().slice(0, 128);
      const path = String(c.path || '/').slice(0, 128) || '/';
      const bare = domain.replace(/^\./, '');
      if (!name || !value || !(bare === 'tiktok.com' || bare.endsWith('.tiktok.com'))) continue;
      const exp = Number(c.expires);
      const expires = Number.isFinite(exp) ? exp : -1;
      const sameSite = ['Strict', 'Lax', 'None'].includes(c.sameSite) ? c.sameSite : 'Lax';
      clean.push({ name, value, domain, path, expires, httpOnly: !!c.httpOnly, secure: c.secure !== false, sameSite });
    }
    if (!clean.length) return { ok: false, logged_in: false, step: 'error', message: 'No TikTok session cookies to import.' };
    const ctx = await ensureSessionCtx();
    try { await ctx.addCookies(clean); } catch (e) { return { ok: false, logged_in: false, step: 'error', message: 'The browser rejected the session cookies.' }; }
    await closeLoginPage();
    const live = sessionLoggedIn(await ctx.cookies());
    return { ok: true, logged_in: live, imported: clean.length };
  }
  if (cmd === 'login_reset') {
    return resetLogin(req);
  }
  if (cmd === 'login_qr') {
    const ctx = await ensureSessionCtx();
    if (sessionLoggedIn(await ctx.cookies())) {
      await closeLoginPage();
      return { ok: true, logged_in: true };
    }
    const scannedReply = () => ({ ok: true, logged_in: false, scanned: true, stale: false, qr_png: lastQrPng });
    // A password sign-in page is not a QR page; never screenshot it as a QR code.
    if (loginPage && !loginPage.isClosed() && loginPageKind !== 'qr') await closeLoginPage();
    if (loginPage && !loginPage.isClosed()) {
      const info = await loginPageInfo(loginPage, 2500);
      // A scanned QR is waiting for confirmation in the TikTok app. Keep that page alive at all costs.
      if (scannedQrFresh(info)) return scannedReply();
      if (loginPageScanned(info)) {
        // Scanned too long ago without auth cookies arriving: TikTok never delivered approval.
        await closeLoginPage();
      } else if (Date.now() - loginPageAt < 40000) {
        // Reuse the open login page: repeats then cost one canvas screenshot, not a fresh navigation.
        try {
          const png = await screenshotQR(loginPage, 6000);
          lastQrPng = png.toString('base64');
          return { ok: true, logged_in: false, qr_png: lastQrPng };
        } catch (e) {
          // Re-check before closing: the scan can land while we are taking the screenshot.
          const again = await loginPageInfo(loginPage, 2500);
          if (scannedQrFresh(again)) return scannedReply();
          await closeLoginPage();
        }
      } else {
        // QR codes expire; reopen for a freshly rendered code, but never replace a fresh scanned page.
        await closeLoginPage();
      }
    }
    let lastErr = null;
    for (let attempt = 0; attempt < 2; attempt++) {
      const page = await openLoginPage();
      try {
        const png = await screenshotQR(page, attempt === 0 ? 20000 : 30000);
        loginPage = page;
        loginPageKind = 'qr';
        loginPageAt = Date.now();
        lastScannedAt = 0;
        lastQrPng = png.toString('base64');
        return { ok: true, logged_in: false, qr_png: lastQrPng };
      } catch (e) {
        const info = await loginPageInfo(page, 1500);
        if (loginPageScanned(info) && lastQrPng) {
          loginPage = page;
          loginPageKind = 'qr';
          loginPageAt = Date.now();
          lastScannedAt = Date.now();
          return scannedReply();
        }
        lastErr = e;
        await page.close().catch(() => {});
      }
    }
    throw new Error('TikTok login QR did not render (' + String((lastErr && lastErr.message) || lastErr).slice(0, 120) + '); try again');
  }
  if (cmd === 'login_password') {
    return await passwordLogin(req);
  }
  if (cmd === 'login_status') {
    if (!SESSION_DIR) return { ok: true, logged_in: false };
    // Reopen the persisted profile context if the worker restarted: auth cookies live on disk.
    let ctx = sessionCtx;
    if (!ctx) { try { ctx = await ensureSessionCtx(); } catch (e) { return { ok: true, logged_in: false, worker_error: String(e.message || e).slice(0, 120) }; } }
    const cookies = await ctx.cookies().catch(() => []);
    const live = sessionLoggedIn(cookies);
    let info = { ok: true, logged_in: live, cookie_names: cookies.map((c) => c.name).slice(0, 30) };
    if (loginPage && !loginPage.isClosed()) {
      info.page_open = true;
      info.page_kind = loginPageKind;
      info.page_url = String(loginPage.url() || '').slice(0, 120);
      info.page_error = '';
      const infoPg = await loginPageInfo(loginPage, 1500);
      if (infoPg) Object.assign(info, loginPageReplyFields(infoPg));
      // A scanned QR that went stale without cookies is reported so the PWA can ask for a fresh code.
      if (loginPageKind === 'qr' && info.scanned) {
        if (!lastScannedAt) lastScannedAt = Date.now();
        info.stale = Date.now() - lastScannedAt >= QR_SCANNED_MAX_MS;
      }
    } else {
      info.page_open = false;
    }
    if (live) await closeLoginPage();
    return info;
  }
  if (cmd === 'session_reset') {
    const ctx = await ensureSessionCtx();
    const keep = (await ctx.cookies()).filter((c) => AUTH_COOKIES.has(c.name));
    for (const pg of ctx.pages()) {
      try {
        const cdp = await ctx.newCDPSession(pg);
        await cdp.send('Storage.clearDataForOrigin', { origin: 'https://www.tiktok.com', storageTypes: 'all' });
        await cdp.detach().catch(() => {});
      } catch (e) { /* best effort */ }
    }
    await ctx.clearCookies();
    if (keep.length) {
      await ctx.addCookies(keep.map((c) => ({ name: c.name, value: c.value, domain: c.domain, path: c.path, expires: c.expires, httpOnly: c.httpOnly, secure: c.secure, sameSite: c.sameSite })));
    }
    await closeLoginPage();
    return { ok: true, logged_in: keep.some((c) => c.name === 'sessionid' || c.name === 'sessionid_ss' || c.name === 'sid_tt') };
  }
  throw new Error('unknown session command');
}

// One anonymous For You batch. Waits for the first signed recommend response, then scrolls for
// the next response(s) and folds in preload items too; stops early once enough items arrive instead
// of burning the full old 18 s wait + fixed scroll loop on every batch.
async function captureFeed(browser, req) {
  const UA = process.env.TOKLIB_UA || UA_DEFAULT;
  const maxItems = Math.min(Math.max(parseInt(req.maxItems || process.env.TOKLIB_MAX_ITEMS || '30', 10) || 30, 4), 60);
  const ctx = await browser.newContext(contextOptions(UA));
  await installRoutes(ctx);
  const page = await ctx.newPage();
  const captured = [];
  const pending = [];
  let recResponses = 0;
  page.on('response', (res) => {
    const u = res.url();
    const kind = u.includes('/api/recommend/') ? 'recommend' : u.includes('/api/preload/') ? 'preload' : '';
    if (!kind) return;
    if (kind === 'recommend') recResponses++;
    const p = res.json().then((j) => {
      const list = Array.isArray(j && j.itemList) ? j.itemList.filter(isItem) : [];
      if (list.length) captured.push({ kind, items: list, hasMore: j.hasMore !== false });
    }).catch(() => {});
    pending.push(p);
  });
  const collected = () => {
    const rec = [], pre = [];
    for (const c of captured) (c.kind === 'recommend' ? rec : pre).push(...c.items);
    return dedupe(rec.concat(pre));
  };
  try {
    const resp = await page.goto('https://www.tiktok.com/foryou', { waitUntil: 'domcontentloaded', timeout: 45000 });
    const st = resp ? resp.status() : 0;
    if (st === 429 || st >= 500) throw new Error('TikTok returned HTTP ' + st + ' (rate limited or unavailable); try again shortly');
    const waitFor = async (fn, ms) => { const end = Date.now() + ms; while (Date.now() < end) { if (fn()) return true; await sleep(150); } return fn(); };
    const hasRecommend = () => captured.some((c) => c.kind === 'recommend');
    await waitFor(() => collected().length >= 1 && hasRecommend(), 10000);
    if (collected().length === 0) {
      await page.reload({ waitUntil: 'domcontentloaded', timeout: 30000 }).catch(() => {});
      await waitFor(() => collected().length >= 1 && hasRecommend(), 9000);
    }
    if (collected().length === 0) throw new Error('no items returned (TikTok feed page loaded without video data; often a temporary rate limit, try again shortly)');
    await page.mouse.move(640, 450).catch(() => {});
    const target = Math.min(maxItems, 14), deadline = Date.now() + 22000;
    let lastCount = collected().length, lastGrowth = Date.now();
    while (Date.now() < deadline) {
      const items = collected();
      if (items.length >= target) break;
      if (items.length > lastCount) { lastCount = items.length; lastGrowth = Date.now(); }
      const quiet = recResponses >= 2 ? 2000 : 4000;
      if (items.length >= 8 && Date.now() - lastGrowth > quiet) break;
      if (recResponses >= 2 && items.length < 8 && Date.now() - lastGrowth > 5000) break;
      await page.keyboard.press('ArrowDown').catch(() => {});
      await page.mouse.wheel(0, 900).catch(() => {});
      await sleep(600);
    }
    await sleep(350);
    await Promise.race([Promise.allSettled(pending), sleep(500)]);
    let items = collected();
    if (items.length > maxItems) items = items.slice(0, maxItems);
    const cookies = (await ctx.cookies()).map((c) => ({ name: c.name, value: c.value, domain: c.domain, path: c.path, expires: c.expires }));
    const hasMore = captured.filter((c) => c.kind === 'recommend').every((c) => c.hasMore !== false);
    return { ok: true, kind: 'feed', items, creator: null, playlist: '', cookies, user_agent: UA, has_more: hasMore };
  } finally {
    await ctx.close().catch(() => {});
  }
}

// captureVideo loads one TikTok video page and reads its itemStruct from the server-rendered
// payload. In the persistent signed-in context TikTok exposes playable media for login-gated
// drama episodes that the signed-out page hides.
async function captureVideo(ctx, page, id, UA, usedSession) {
  const resp = await page.goto('https://www.tiktok.com/@tiktok/video/' + id, { waitUntil: 'domcontentloaded', timeout: 45000 });
  const st = resp ? resp.status() : 0;
  if (st === 429 || st >= 500) throw new Error('TikTok returned HTTP ' + st + ' (rate limited or unavailable); try again shortly');
  let item = null;
  const end = Date.now() + 12000;
  while (Date.now() < end) {
    item = await readSSRVideo(page, id);
    if (item) break;
    await sleep(400);
  }
  if (!item) throw new Error('no playable video returned for that link (TikTok may need a login, or the video is private, removed or region-limited)');
  const cookies = (await ctx.cookies()).map((c) => ({ name: c.name, value: c.value, domain: c.domain, path: c.path, expires: c.expires }));
  if (usedSession && !sessionLoggedIn(cookies)) return { ok: false, code: 'session_expired', error: 'login session expired' };
  return { ok: true, kind: 'video', items: [item], creator: minimalCreator(item.author), playlist: '', cookies, user_agent: UA, has_more: false };
}

// captureEpisodes loads a drama's complete episode list in the signed-in page context. The
// page's own fetch carries TikTok's cookies/signing; the list is paginated in pages of 29 until
// hasMore is false, with partial results returned alongside a retry note if a later page fails.
async function captureEpisodes(ctx, page, dramaID, UA) {
  const resp = await page.goto('https://www.tiktok.com/', { waitUntil: 'load', timeout: 45000 });
  const st = resp ? resp.status() : 0;
  if (st === 429 || st >= 500) throw new Error('TikTok returned HTTP ' + st + ' (rate limited or unavailable); try again shortly');
  await sleep(200);
  const isContextRace = (e) => /execution context was destroyed|cannot find context|most likely because of a navigation|frame was detached|execution context is not available/i.test(String((e && e.message) || e || ''));
  let out;
  for (let attempt = 0; ; attempt++) {
    try {
      out = await page.evaluate(async (dramaID) => {
    const adKeys = ['isAd', 'isSponsored', 'sponsored', 'isCommerceAd', 'isLive', 'isLiveRoom', 'isAdItem', 'adInfo', 'adsInfo', 'sponsorInfo', 'liveRoom', 'cellRoom', 'itemType', 'awemeType'];
    const paidKeys = ['isPaidContent', 'isPaid', 'paidContent', 'isSeriesPaid', 'seriesPaid', 'paywall', 'isPaywall', 'isLocked', 'isLockedContent', 'lockedContent', 'requiresPurchase', 'needsPurchase', 'isPurchaseRequired', 'hasPaywall', 'unplayable'];
    const compact = (it) => {
      const v = it.video || {};
      const a = it.author || {};
      const st = it.stats || {};
      const di = it.dramaInfo || {};
      const vd = di.DramaVideoData || {};
      const o = {
        id: String(it.id || ''),
        desc: typeof it.desc === 'string' ? it.desc.slice(0, 1200) : '',
        createTime: it.createTime,
        author: { id: a.id, uniqueId: a.uniqueId, nickname: a.nickname, avatarLarger: a.avatarLarger, avatarMedium: a.avatarMedium },
        authorStats: it.authorStats ? { followerCount: it.authorStats.followerCount } : null,
        stats: { diggCount: st.diggCount, commentCount: st.commentCount, shareCount: st.shareCount, playCount: st.playCount },
        video: {
          duration: v.duration, width: v.width, height: v.height, cover: v.cover, originCover: v.originCover,
          playAddr: typeof v.playAddr === 'string' ? v.playAddr : '', downloadAddr: typeof v.downloadAddr === 'string' ? v.downloadAddr : '',
          playable: v.playable, bitrateInfo: Array.isArray(v.bitrateInfo) ? v.bitrateInfo.slice(0, 1) : [],
        },
        dramaInfo: {
          dramaID: String(di.dramaID || ''), dramaName: typeof di.dramaName === 'string' ? di.dramaName.slice(0, 160) : '',
          numVideos: di.numVideos, isLimitedFree: !!di.isLimitedFree,
          DramaVideoData: { EpisodeNumber: vd.EpisodeNumber, TranslatedDescription: typeof vd.TranslatedDescription === 'string' ? vd.TranslatedDescription.slice(0, 300) : '' },
        },
      };
      for (const k of adKeys) if (it[k] !== undefined) o[k] = it[k];
      for (const k of paidKeys) if (it[k] !== undefined) o[k] = it[k];
      for (const k of ['paidInfo', 'paywallInfo', 'seriesInfo', 'purchaseInfo']) {
        const src = it[k];
        if (src && typeof src === 'object') {
          const dst = {};
          for (const sk of ['isPaid', 'isPaidContent', 'isLocked', 'paywall', 'locked', 'requiresPurchase']) if (src[sk] !== undefined) dst[sk] = src[sk];
          if (Object.keys(dst).length) o[k] = dst;
        }
      }
      return o;
    };
    const items = [], pages = [];
    const seen = new Set();
    let cursor = '0', total = 0, incomplete = false, warning = '', hasMore = false;
    const maxPages = 20, pageSize = 29;
    for (let pageNo = 0; pageNo < maxPages; pageNo++) {
      const q = new URLSearchParams({
        dramaID, cursor, count: String(pageSize), aid: '1988', app_language: 'en', app_name: 'tiktok_web',
        device_platform: 'web_pc', language: 'en', from_page: 'video',
      });
      let j;
      try {
        const r = await fetch('/api/drama/episode/item_list/?' + q.toString(), { credentials: 'include', headers: { accept: 'application/json, text/plain, */*' } });
        if (!r.ok) throw new Error('HTTP ' + r.status);
        j = await r.json();
      } catch (e) {
        if (items.length === 0) throw new Error('TikTok drama episode list request failed (' + String((e && e.message) || e).slice(0, 100) + ')');
        incomplete = true;
        warning = 'TikTok stopped returning episodes after ' + items.length + (total ? ' of ' + total : '') + '. Retry to load the rest.';
        break;
      }
      const code = Number((j && (j.statusCode || j.status_code)) || 0);
      if (code !== 0) {
        const msg = String((j && (j.statusMsg || j.status_msg)) || ('status ' + code)).slice(0, 120);
        if (items.length === 0) throw new Error('TikTok drama episode list returned an error: ' + msg);
        incomplete = true;
        warning = 'TikTok stopped returning episodes after ' + items.length + (total ? ' of ' + total : '') + ': ' + msg + '. Retry to load the rest.';
        break;
      }
      if (Number(j.totalEpisodeCount) > 0) total = Number(j.totalEpisodeCount);
      const list = Array.isArray(j.itemList) ? j.itemList : [];
      for (const it of list) {
        if (!it || typeof it !== 'object' || !it.id || !it.video || !it.author) continue;
        const key = String(it.id);
        if (seen.has(key)) continue;
        seen.add(key);
        items.push(compact(it));
      }
      hasMore = j.hasMore === true;
      const next = j.cursor == null ? '' : String(j.cursor);
      pages.push({ count: list.length, cursor: next, hasMore, total });
      if (!hasMore || !list.length || !next || next === cursor) break;
      cursor = next;
      if (items.length >= 600) {
        if (hasMore) { incomplete = true; warning = 'TikTok returned 600 episodes; retry to load the rest.'; }
        break;
      }
    }
    if (items.length === 0) throw new Error('TikTok returned no episodes for that drama');
    return { ok: true, kind: 'episodes', items, drama_id: dramaID, total, pages: pages.length, incomplete, warning };
  }, dramaID);
      break;
    } catch (e) {
      if (page.isClosed() || attempt >= 1 || !isContextRace(e)) throw e;
      // TikTok's home page can replace its document just after load; wait for the new document
      // and retry the same fetch once. Nothing from the failed evaluate was returned, so no
      // partial list is merged twice.
      await page.waitForLoadState('domcontentloaded', { timeout: 3000 }).catch(() => {});
      await sleep(350);
    }
  }
  const cookies = (await ctx.cookies()).map((c) => ({ name: c.name, value: c.value, domain: c.domain, path: c.path, expires: c.expires }));
  if (!sessionLoggedIn(cookies)) return { ok: false, code: 'session_expired', error: 'login session expired' };
  return { ...out, cookies, user_agent: UA };
}

// captureDramas runs read-only signed-in TikTok drama discovery, search, detail and recommendation
// requests in the persistent browser context's page origin. Only compact allowlisted fields are
// returned, together with the session cookies used to fetch covers through the local media proxy.
async function captureDramas(ctx, page, req, UA) {
  const op = String(req.op || '');
  if (!['theme', 'themes', 'categories', 'detail', 'recommend', 'search'].includes(op)) throw new Error('bad drama op');
  const lang = String(req.language || 'en').slice(0, 8);
  const region = String(req.region || 'ZA').slice(0, 8);
  const storeRegion = String(req.storeRegion || region).slice(0, 8);
  const arg = String(req.arg || '');
  if ((op === 'detail' || op === 'recommend') && !/^[0-9]{5,25}$/.test(arg)) throw new Error('invalid drama id');
  const resp = await page.goto('https://www.tiktok.com/', { waitUntil: 'load', timeout: 45000 });
  const st = resp ? resp.status() : 0;
  if (st === 429 || st >= 500) throw new Error('TikTok returned HTTP ' + st + ' (rate limited or unavailable); try again shortly');
  await sleep(200);
  const isContextRace = (e) => /execution context was destroyed|cannot find context|most likely because of a navigation|frame was detached|execution context is not available/i.test(String((e && e.message) || e || ''));
  let out;
  for (let attempt = 0; ; attempt++) {
    try {
      out = await page.evaluate(async (payload) => {
        const op = payload.op, dramaID = payload.arg, authorUID = payload.authorUID || '';
        const lang = payload.language, region = payload.region, storeRegion = payload.storeRegion;
        const base = { aid: '1988', language: lang, region, storeRegion };
        const clean = (v, max) => String(v == null ? '' : v).replace(/\s+/g, ' ').trim().slice(0, max);
        const firstURL = (v) => {
          if (!v) return '';
          if (typeof v === 'string') return v.trim();
          if (Array.isArray(v)) { for (const x of v) { const u = firstURL(x); if (u) return u; } return ''; }
          if (typeof v === 'object') {
            const direct = v.urlList || v.url_list || v.url || v.cover;
            if (direct) return firstURL(direct);
            for (const k of Object.keys(v)) { const u = firstURL(v[k]); if (u) return u; }
          }
          return '';
        };
        const urlOf = (u) => /^https?:\/\//i.test(String(u || '')) ? String(u) : '';
        const tagsOf = (x) => (Array.isArray(x && x.themes) ? x.themes : []).slice(0, 6).map((t) => ({ id: clean(t && t.tagID, 32), key: clean(t && t.tagKey, 80), name: clean(t && t.tagVal, 60) })).filter((t) => t.name);
        const authorOf = (x) => {
          const a = x && x.author;
          const u = (a && a.user) || a || {};
          return {
            uid: clean((x && x.authorUID) || u.uid || u.id || (a && a.uid) || (a && a.id), 40),
            handle: clean(u.uniqueId || u.unique_id || '', 64),
            nickname: clean(u.nickname || '', 80),
            avatar: urlOf(firstURL(u.avatarLarger || u.avatarMedium || u.avatarThumb || u.avatar_larger || u.avatar_medium || u.avatar_thumb)),
          };
        };
        const compact = (x) => {
          x = x || {};
          const a = authorOf(x);
          const cover = urlOf(firstURL(x.cover || x.zoomCover || x.originCover || (x.video && x.video.cover)));
          // Explicit paid/locked drama flags: preserve only real fields TikTok returns. isLimitedFree
          // is a real TikTok badge, not a paywall flag (free dramas can carry it too).
          const flagOn = (v) => v === true || v === 1 || (typeof v === 'string' && /^(true|1|paid|locked)$/i.test(v.trim()));
          const paidFlags = [];
          for (const k of ['isPaid','isPaidContent','paidContent','isSeriesPaid','seriesPaid','paywall','isPaywall','isLocked','isLockedContent','lockedContent','requiresPurchase','needsPurchase','isPurchaseRequired','hasPaywall','vipOnly','isVipOnly']) {
            if (flagOn(x[k])) paidFlags.push(k);
          }
          for (const pk of ['paidInfo','paywallInfo']) {
            const pi = x[pk];
            if (pi && typeof pi === 'object') {
              for (const sk of ['isPaid','isPaidContent','isLocked','paywall','locked','requiresPurchase']) {
                if (flagOn(pi[sk])) paidFlags.push(pk + '.' + sk);
              }
            }
          }
          return {
            id: clean(x.dramaID || x.id, 25),
            name: clean(x.dramaName || x.name || x.title, 120),
            desc: clean(x.description || x.desc, 2000),
            cover,
            authorUID: a.uid, authorHandle: a.handle, authorNickname: a.nickname, authorAvatar: a.avatar,
            numVideos: Number(x.numVideos) || 0,
            numWatched: clean(x.numWatched, 20),
            totalDuration: clean(x.totalDuration, 20),
            isLimitedFree: !!x.isLimitedFree,
            labelHot: !!x.labelHot, labelNew: !!x.labelNew,
            paid: paidFlags.length > 0, paidFlags,
            firstEpisodeID: clean(x.firstEpisodeItemID || '', 25),
            themes: tagsOf(x),
          };
        };
        async function getJSON(path) {
          const r = await fetch(path, { credentials: 'include', headers: { accept: 'application/json, text/plain, */*' } });
          if (!r.ok) throw new Error('HTTP ' + r.status);
          const j = await r.json();
          const code = Number((j && (j.statusCode || j.status_code)) || 0);
          if (code !== 0) throw new Error(String((j && (j.statusMsg || j.status_msg)) || ('status ' + code)).slice(0, 140));
          return j;
        }
        const qs = (extra) => '?' + new URLSearchParams(Object.assign({}, base, extra)).toString();
        if (op === 'themes') {
          const j = await getJSON('/api/drama/theme_list/' + qs({}));
          const list = Array.isArray(j.dramaThemeList) ? j.dramaThemeList : [];
          return { ok: true, kind: 'themes', themes: list.map((t) => ({ id: clean(t.tagID, 32), key: clean(t.tagKey, 80), name: clean(t.tagVal, 60), type: Number(t.themeType || t.type) || 0 })).filter((t) => t.id && t.name).slice(0, 40) };
        }
        if (op === 'categories') {
          const j = await getJSON('/api/drama/filter/category_list/' + qs({}));
          const lists = Array.isArray(j.dramaCategoryLists) ? j.dramaCategoryLists : [];
          const seen = new Set(), items = [];
          for (const l of lists) {
            const cats = Array.isArray(l && l.dramaCategories) ? l.dramaCategories : [];
            for (const c of cats) {
              const id = clean(c && c.categoryID, 32), name = clean(c && c.name, 60), typ = Number(c && c.categoryFilterType) || 0;
              if (!id || id === '0' || !name || typ === 3 || seen.has(id)) continue;
              seen.add(id);
              items.push({ id, name, type: typ });
            }
          }
          return { ok: true, kind: 'categories', categories: items.slice(0, 60) };
        }
        if (op === 'theme') {
          const extra = { themeType: String(Number(payload.themeType) || 10), count: String(Math.min(Math.max(Number(payload.count) || 20, 1), 30)), cursor: clean(payload.cursor, 40) || '0', oneColumnMode: 'true', coverFormat: '2' };
          if (payload.tagID) extra.tagIDList = clean(payload.tagID, 32);
          const j = await getJSON('/api/drama/theme/drama_list/' + qs(extra));
          const raw = Array.isArray(j.dramaList) ? j.dramaList : [];
          return { ok: true, kind: 'dramas', items: raw.map(compact).filter((d) => /^[0-9]{5,25}$/.test(d.id)), cursor: clean(j.cursor, 60), hasMore: j.hasMore === true, updatedAt: Number(j.rankingUpdateTsp) || 0 };
        }
        if (op === 'detail') {
          const j = await getJSON('/api/drama/detail/' + qs({ dramaID }));
          if (!j.dramaInfo) throw new Error('TikTok returned no drama detail');
          return { ok: true, kind: 'drama_detail', drama: compact(j.dramaInfo) };
        }
        if (op === 'recommend') {
          if (!authorUID) throw new Error('authorUID missing for recommendations');
          const j = await getJSON('/api/drama/recommend/drama_list/' + qs({ dramaID, authorUID, cursor: '0', count: '20' }));
          const raw = Array.isArray(j.dramaList) ? j.dramaList : [];
          return { ok: true, kind: 'dramas', items: raw.map(compact).filter((d) => /^[0-9]{5,25}$/.test(d.id)), hasMore: false, source: 'recommend' };
        }
        if (op === 'search') {
          const kw = clean(payload.keyword, 80);
          if (!kw) return { ok: true, kind: 'dramas', items: [], hasMore: false, source: 'search' };
          const j = await getJSON('/api/search/general/full/' + qs({ keyword: kw, count: '12', offset: clean(payload.offset, 12) || '0' }));
          const data = Array.isArray(j.data) ? j.data : [];
          const seen = new Set(), items = [];
          for (const entry of data) {
            const it = entry && entry.item;
            const di = it && it.dramaInfo;
            if (!di || !di.dramaID || seen.has(String(di.dramaID))) continue;
            const d = compact(di);
            if (!/^[0-9]{5,25}$/.test(d.id)) continue;
            if (!d.authorHandle && it.author) { d.authorHandle = clean(it.author.uniqueId, 64); d.authorNickname = clean(it.author.nickname, 80); }
            if (!d.authorUID) { const a = authorOf(it); d.authorUID = a.uid; }
            if (!d.authorAvatar && it.author) d.authorAvatar = urlOf(firstURL(it.author.avatarLarger || it.author.avatarMedium || it.author.avatarThumb));
            if (!d.firstEpisodeID) d.firstEpisodeID = clean(it.id, 25);
            seen.add(d.id); items.push(d);
          }
          return { ok: true, kind: 'dramas', items, hasMore: j.has_more === 1 || j.has_more === true, source: 'search' };
        }
        throw new Error('bad drama op');
      }, { op, arg, authorUID: String(req.authorUID || ''), keyword: String(req.keyword || ''), offset: String(req.offset || ''), themeType: req.themeType, cursor: req.cursor, tagID: req.tagID, language: lang, region, storeRegion });
      break;
    } catch (e) {
      if (page.isClosed() || attempt >= 1 || !isContextRace(e)) throw e;
      await page.waitForLoadState('domcontentloaded', { timeout: 3000 }).catch(() => {});
      await sleep(350);
    }
  }
  const cookies = (await ctx.cookies()).map((c) => ({ name: c.name, value: c.value, domain: c.domain, path: c.path, expires: c.expires }));
  if (!sessionLoggedIn(cookies)) return { ok: false, code: 'session_expired', error: 'login session expired' };
  return { ...out, cookies, user_agent: UA };
}

async function capture(browser, req) {
  const mode = req.mode || '';
  const arg = req.arg || '';
  if (!['feed', 'profile', 'url', 'video', 'episodes', 'dramas'].includes(mode)) throw new Error('bad mode');
  if (mode === 'profile' && !/^[A-Za-z0-9_.]{1,64}$/.test(arg)) throw new Error('invalid handle');
  if (mode === 'video' && !/^[0-9]{5,25}$/.test(arg)) throw new Error('invalid video id');
  if (mode === 'episodes' && !/^[0-9]{5,25}$/.test(arg)) throw new Error('invalid drama id');
  if (mode === 'url' && !/^https:\/\/([a-z0-9-]+\.)?tiktok\.com\//i.test(arg)) throw new Error('only https tiktok.com urls are accepted');
  const UA = process.env.TOKLIB_UA || UA_DEFAULT;
  const maxItems = Math.min(Math.max(parseInt(req.maxItems || process.env.TOKLIB_MAX_ITEMS || '30', 10) || 30, 4), 60);
  const maxPages = Math.min(Math.max(parseInt(req.maxPages || process.env.TOKLIB_PROFILE_PAGES || '3', 10) || 3, 1), 4);
  if (req.useSession) {
    const ctx = await ensureSessionCtx();
    if (!sessionLoggedIn(await ctx.cookies())) return { ok: false, code: 'session_expired', error: 'login session expired' };
    const page = await ctx.newPage();
    await installRoutes(page);
    try {
      if (mode === 'video') return await captureVideo(ctx, page, arg, UA, true);
      if (mode === 'episodes') return await captureEpisodes(ctx, page, arg, UA);
      if (mode === 'dramas') return await captureDramas(ctx, page, req, UA);
      return await captureInPage(ctx, page, mode, arg, UA, maxItems, maxPages, true);
    } finally {
      await page.close().catch(() => {});
    }
  }
  if (mode === 'episodes' || mode === 'dramas') throw new Error('drama requests require the signed-in session');
  if (mode === 'feed') return captureFeed(browser, req);
  const ctx = await browser.newContext(contextOptions(UA));
  await installRoutes(ctx);
  try {
    const page = await ctx.newPage();
    if (mode === 'video') return await captureVideo(ctx, page, arg, UA, false);
    return await captureInPage(ctx, page, mode, arg, UA, maxItems, maxPages, false);
  } finally {
    await ctx.close().catch(() => {});
  }
}

async function captureInPage(ctx, page, mode, arg, UA, maxItems, maxPages, usedSession) {
  const captured = [];
  const pending = [];
  const playlists = [];
  let postResponses = 0;
  page.on('response', (res) => {
    const u = res.url();
    const kind = u.includes('/api/recommend/') ? 'recommend' : u.includes('/api/post/') ? 'post' : u.includes('/api/preload/') ? 'preload' : (/\/api\/[^?]*(playlist|collection|mix)\b/.test(u) ? 'playlist' : '');
    if (!kind) return;
    const p = res.json().then((j) => {
      const list = Array.isArray(j && j.itemList) ? j.itemList.filter(isItem) : [];
      if (kind === 'post') postResponses++;
      if (kind === 'playlist') {
        const title = String((j && (j.title || j.name || j.playlistName || j.mixName || j.collectionName)) || '');
        if (list.length) playlists.push({ title, items: list });
        return;
      }
      if (list.length) captured.push({ kind, items: list, hasMore: j.hasMore !== false });
    }).catch(() => {});
    pending.push(p);
  });

  const countKind = (kind) => captured.filter((c) => c.kind === kind).reduce((n, c) => n + c.items.length, 0);
  const countCalls = (kind) => captured.filter((c) => c.kind === kind).length;
  const hasMoreOf = (kind) => captured.filter((c) => c.kind === kind).every((c) => c.hasMore !== false);
  const waitFor = async (fn, ms) => {
    const end = Date.now() + ms;
    while (Date.now() < end) { if (fn()) return true; await sleep(250); }
    return fn();
  };

  let playlist = '', navStatus = 0;
  const go = async (url) => {
    const r = await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 45000 });
    navStatus = r ? r.status() : 0;
    if (navStatus === 429 || navStatus >= 500) throw new Error('TikTok returned HTTP ' + navStatus + ' (rate limited or unavailable); try again shortly');
  };
  if (mode === 'feed') {
    await go('https://www.tiktok.com/foryou');
    await waitFor(() => countKind('recommend') >= 2, 18000);
    if (countKind('recommend') === 0) {
      await page.reload({ waitUntil: 'domcontentloaded', timeout: 30000 }).catch(() => {});
      await waitFor(() => countKind('recommend') >= 2, 12000);
    }
    let last = countKind('recommend'), flat = 0;
    for (let i = 0; i < 14 && countKind('recommend') < maxItems; i++) {
      await page.mouse.wheel(0, 900).catch(() => {});
      await page.keyboard.press('ArrowDown').catch(() => {});
      await sleep(1200);
      const now = countKind('recommend');
      if (now > last) { last = now; flat = 0; }
      else if (++flat >= 3 && now >= 6) break;
      else if (flat >= 10) break;
    }
  } else if (mode === 'profile') {
    await go('https://www.tiktok.com/@' + arg);
    if (navStatus === 403) throw new Error('TikTok returned HTTP 403 for this profile (temporary rate limit); try again shortly');
    await waitFor(() => countKind('post') >= 1 || postResponses >= 1, 15000);
    if (postResponses === 0 && countKind('post') === 0) {
      await page.reload({ waitUntil: 'domcontentloaded', timeout: 30000 }).catch(() => {});
      await waitFor(() => countKind('post') >= 1 || postResponses >= 1, 10000);
    }
    let flat = 0, lastCalls = countCalls('post'), lastItems = countKind('post');
    for (let i = 0; i < maxPages * 4 && countKind('post') > 0 && countCalls('post') < maxPages && hasMoreOf('post'); i++) {
      await page.mouse.wheel(0, 2400).catch(() => {});
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight)).catch(() => {});
      await sleep(1400);
      const calls = countCalls('post'), items = countKind('post');
      if (calls > lastCalls || items > lastItems) { lastCalls = Math.max(lastCalls, calls); lastItems = Math.max(lastItems, items); flat = 0; }
      else if (++flat >= 6) break;
    }
  } else {
    await go(arg);
    await waitFor(() => captured.reduce((n, c) => n + c.items.length, 0) >= 4, 12000);
    await sleep(600);
    playlist = (await page.title().catch(() => '')) || '';
  }
  await sleep(350);
  await Promise.allSettled(pending);
  await sleep(150);

  let pool;
  if (mode === 'feed') {
    pool = captured.filter((c) => c.kind === 'recommend').flatMap((c) => c.items);
    if (pool.length < 6) pool = pool.concat(captured.filter((c) => c.kind === 'preload').flatMap((c) => c.items));
  } else if (mode === 'profile') {
    pool = captured.filter((c) => c.kind === 'post').flatMap((c) => c.items);
  } else {
    pool = captured.flatMap((c) => c.items);
  }
  let items = dedupe(pool);
  if (mode === 'feed' && items.length > maxItems) items = items.slice(0, maxItems);
  if (mode === 'profile') items = items.slice(0, maxPages * 30);

  let creator = null;
  if (mode === 'profile' || mode === 'url') {
    creator = minimalCreator(await readSSRCreator(page));
    if (!creator && items[0] && items[0].author) {
      creator = minimalCreator(items[0].author);
      if (!creator.followerCount && items[0].authorStats) creator.followerCount = Number(items[0].authorStats.followerCount || 0);
    }
  }
  const cookies = (await ctx.cookies()).map((c) => ({ name: c.name, value: c.value, domain: c.domain, path: c.path, expires: c.expires }));
  if (usedSession && !sessionLoggedIn(cookies)) return { ok: false, code: 'session_expired', error: 'login session expired' };
  if (!items.length && !playlists.length) throw new Error('no items returned (TikTok page HTTP ' + navStatus + ' loaded without video data; often a temporary rate limit, try again shortly)');
  const out = { ok: true, kind: mode, items, creator, playlist: playlist || '', cookies, user_agent: UA, has_more: mode === 'feed' ? hasMoreOf('recommend') : hasMoreOf('post') };
  if (playlists.length) out.playlists = playlists;
  return out;
}

async function oneShot(mode, arg) {
  chromium = loadPlaywright().chromium;
  const browser = await chromium.launch(launchOptions());
  try {
    return await capture(browser, { mode, arg });
  } finally {
    await browser.close().catch(() => {});
  }
}

const WATCHDOG_MS = parseInt(process.env.TOKLIB_WATCHDOG_MS || '30000', 10) || 30000;
const LOGIN_PAGE_MAX_IDLE_MS = parseInt(process.env.TOKLIB_LOGIN_PAGE_MAX_MS || '300000', 10) || 300000;

// idleSweep closes what nothing is using. Called only while the worker is idle (no command in
// flight), so every page or context it finds besides a fresh login page is a leak.
async function idleSweep(getBrowser, getLastLoginCmdAt) {
  const now = Date.now();
  let closed = 0;
  const keepLogin = loginPage && !loginPage.isClosed() &&
    now - Math.max(loginPageAt, getLastLoginCmdAt()) < LOGIN_PAGE_MAX_IDLE_MS;
  if (loginPage && !loginPage.isClosed() && !keepLogin) { await closeLoginPage(); closed++; }
  if (sessionCtx) {
    for (const pg of sessionCtx.pages()) {
      if (pg === loginPage && keepLogin) continue;
      let url = '';
      try { url = pg.url(); } catch (e) { /* page gone */ }
      if (url === 'about:blank') continue;
      await pg.close().catch(() => {});
      closed++;
    }
  }
  const br = getBrowser();
  if (br && br.isConnected()) {
    for (const c of br.contexts()) { await c.close().catch(() => {}); closed++; }
  }
  if (closed) process.stderr.write('collector-watchdog: closed ' + closed + ' idle page/context(s)\n');
}

async function serve() {
  chromium = loadPlaywright().chromium;
  let browser = await chromium.launch(launchOptions());
  process.stderr.write('collector-ready\n');
  const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
  let chain = Promise.resolve();
  // Idle watchdog: a TikTok page left open keeps the Chromium GPU process (SwiftShader) spinning
  // forever. Only acts while no command is in flight, so it can never close a page mid-capture.
  let busy = 0;
  let lastLoginCmdAt = 0;
  const wd = setInterval(() => {
    if (busy > 0) return;
    idleSweep(() => browser, () => lastLoginCmdAt).catch(() => {});
  }, WATCHDOG_MS);
  wd.unref();
  rl.on('line', (line) => {
    chain = chain.then(async () => {
      let req = {};
      try { req = JSON.parse(line); } catch (e) { return; }
      const id = req.id || 0;
      busy++;
      if (req.cmd) lastLoginCmdAt = Date.now();
      try {
        let out;
        if (req.cmd) {
          out = await sessionCommand(req);
        } else {
          if (!browser || !browser.isConnected()) browser = await chromium.launch(launchOptions());
          out = await capture(browser, req);
        }
        out.id = id;
        process.stdout.write(JSON.stringify(out) + '\n');
      } catch (e) {
        process.stdout.write(JSON.stringify({ id, ok: false, error: String((e && e.message) || e).slice(0, 300) }) + '\n');
      } finally {
        busy--;
        if (req.cmd) lastLoginCmdAt = Date.now();
      }
    });
  });
  rl.on('close', async () => {
    clearInterval(wd);
    await chain.catch(() => {});
    try { if (sessionCtx) await sessionCtx.close(); } catch (e) { /* ignore */ }
    try { await browser.close(); } catch (e) { /* ignore */ }
    process.exit(0);
  });
}

async function main() {
  const mode = process.argv[2] || '';
  const arg = process.argv[3] || '';
  if (mode === 'serve') return serve();
  if (!['feed', 'profile', 'url', 'video', 'episodes'].includes(mode)) throw new Error('usage: collect.js feed|profile <handle>|url <url>|video <id>|episodes <dramaID>|serve');
  const out = await oneShot(mode, arg);
  process.stdout.write(JSON.stringify(out) + '\n');
}

main().then(() => {
  if (process.argv[2] !== 'serve') process.exitCode = 0;
}).catch((e) => {
  const line = JSON.stringify({ ok: false, error: String((e && e.message) || e).slice(0, 300) }) + '\n';
  process.stdout.write(line, () => { process.exitCode = 1; });
});
