// Synthetic test for the pure decision helpers in web/pwa.js: a bare window, no DOM,
// no browser. Run by TestPWADecisionsNodeBehavior.
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const sandbox = { window: {}, console };
sandbox.window.window = sandbox.window;
vm.createContext(sandbox);
vm.runInContext(fs.readFileSync(path.join(__dirname, 'web', 'pwa.js'), 'utf8'), sandbox);

const api = sandbox.window.TokLibPWA;
assert.ok(api, 'TokLibPWA is exposed');
for (const fn of ['platform', 'installVisible', 'installMode', 'notifyGate']) {
  assert.strictEqual(typeof api[fn], 'function', fn + ' is a function');
}

// --- platform ---
assert.strictEqual(api.platform('Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)'), 'ios');
assert.strictEqual(api.platform('Mozilla/5.0 (iPad; CPU OS 16_0 like Mac OS X)'), 'ios');
assert.strictEqual(api.platform('Mozilla/5.0 (Linux; Android 14; Pixel 8)'), 'android');
assert.strictEqual(api.platform('Mozilla/5.0 (Windows NT 10.0; Win64; x64)'), 'other');
assert.strictEqual(api.platform(''), 'other');

// --- installVisible ---
const DAY = 24 * 60 * 60 * 1000;
const now = 1_000 * DAY;
const base = { path: '/', signedIn: true, profileSelected: true, episodesWatched: 3, installMode: 'android-native', dismissedAt: 0, now };
assert.strictEqual(api.INSTALL_MIN_EPISODES, 3, 'minimum episodes is 3');
assert.strictEqual(api.installVisible({ ...base, standalone: true }), false, 'installed app hides the offer');
assert.strictEqual(api.installVisible({ ...base, installed: true }), false, 'installed flag hides the offer');
assert.strictEqual(api.installVisible({ ...base, path: '/watch/123' }), false, 'watch player hides the offer');
assert.strictEqual(api.installVisible({ ...base, path: '/discover' }), false, 'discover hides the offer');
assert.strictEqual(api.installVisible({ ...base, path: '/onboarding' }), false, 'onboarding hides the offer');
assert.strictEqual(api.installVisible({ ...base, signedIn: false }), false, 'signed-out hides the offer');
assert.strictEqual(api.installVisible({ ...base, profileSelected: false }), false, 'no selected profile hides the offer');
assert.strictEqual(api.installVisible({ ...base, episodesWatched: 0 }), false, '0 watched episodes hides the offer');
assert.strictEqual(api.installVisible({ ...base, episodesWatched: 2 }), false, '2 watched episodes hides the offer');
assert.strictEqual(api.installVisible({ ...base, installMode: 'none' }), false, 'unsupported browser hides the offer');
assert.strictEqual(api.installVisible({ ...base, dismissedAt: now - 2 * DAY }), false, 'dismiss inside cooldown hides it');
assert.strictEqual(api.installVisible({ ...base, dismissedAt: now - 15 * DAY }), true, 'dismiss past cooldown shows it again');
assert.strictEqual(api.installVisible(base), true, 'eligible Home session shows it');
assert.strictEqual(api.installVisible({ ...base, installMode: 'ios' }), true, 'eligible iOS Home session shows share steps');
assert.strictEqual(api.INSTALL_COOLDOWN_MS, 14 * DAY, 'cooldown is 14 days');

// --- installMode ---
assert.strictEqual(api.installMode({ promptAvailable: true, platform: 'android' }), 'android-native');
assert.strictEqual(api.installMode({ promptAvailable: false, platform: 'android' }), 'none');
assert.strictEqual(api.installMode({ promptAvailable: true, platform: 'other' }), 'android-native');
assert.strictEqual(api.installMode({ platform: 'ios' }), 'ios');
assert.strictEqual(api.installMode({ platform: 'other' }), 'none');
assert.strictEqual(api.installMode({ promptAvailable: true, platform: 'ios' }), 'ios', 'iOS always gets the share steps');
assert.strictEqual(api.installMode({ promptAvailable: true, standalone: true }), 'none');
assert.strictEqual(api.installMode({ promptAvailable: true, installed: true }), 'none');

// --- notifyGate: opt-in only after install (standalone) ---
assert.strictEqual(api.notifyGate({ standalone: false }), 'not-installed');
assert.strictEqual(api.notifyGate({ standalone: true, shownThisRun: true }), 'already-offered');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'granted' }), 'granted');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'denied' }), 'blocked');
assert.strictEqual(api.notifyGate({ standalone: true, unsupported: true }), 'unsupported');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'default', now }), 'offer');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'default', dismissedAt: now - DAY, now }), 'dismissed');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'default', dismissedAt: now - 20 * DAY, now }), 'offer');

// --- service worker caching decisions ---
// The worker must never store a redirected response under '/': a signed-in GET /
// redirects to /profiles, and caching that HTML would leak one user's profile names
// and kids flags to the next user on the same browser while offline.
async function runServiceWorkerTests() {
  const swSrc = fs.readFileSync(path.join(__dirname, 'web', 'sw.js'), 'utf8');
  const cacheStore = new Map();
  const listeners = {};
  let fetchImpl = async () => { throw new Error('unexpected fetch'); };

  class FakeRequest {
    constructor(input) { this.url = typeof input === 'string' ? input : input.url; }
  }
  class FakeResponse {
    constructor(body, init) {
      this.body = body;
      this.status = (init && init.status) || 200;
      this.ok = this.status >= 200 && this.status < 300;
      this.redirected = false;
      this.headers = { get: () => null };
    }
    clone() {
      const copy = new FakeResponse(this.body, { status: this.status });
      copy.redirected = this.redirected;
      copy.headers = this.headers;
      return copy;
    }
  }
  function response(opts) {
    const init = Object.assign({ status: 200, redirected: false, body: 'ok', cookie: '' }, opts || {});
    const make = () => {
      const res = new FakeResponse(init.body, { status: init.status });
      res.redirected = init.redirected;
      res.headers = { get: (n) => (String(n).toLowerCase() === 'set-cookie' ? init.cookie : null) };
      return res;
    };
    return make();
  }
  function openCache(name) {
    if (!cacheStore.has(name)) cacheStore.set(name, new Map());
    const map = cacheStore.get(name);
    return {
      async put(key, res) { map.set(typeof key === 'string' ? key : key.url, res); },
      async match(key) { return map.get(typeof key === 'string' ? key : key.url); },
    };
  }
  const caches = {
    async open(name) { return openCache(name); },
    async keys() { return Array.from(cacheStore.keys()); },
    async delete(name) { return cacheStore.delete(name); },
    async match(key) {
      const k = typeof key === 'string' ? key : key.url;
      for (const map of cacheStore.values()) {
        if (map.has(k)) return map.get(k);
      }
      return undefined;
    },
  };
  const self = {
    location: { origin: 'https://toklib.test' },
    clients: {
      matchAll: async () => [{ postMessage() {} }],
      claim: async () => {},
    },
    skipWaiting: async () => {},
    addEventListener(type, fn) { listeners[type] = fn; },
  };
  vm.runInNewContext(swSrc, {
    self, caches, URL,
    Request: FakeRequest,
    Response: FakeResponse,
    fetch: (...args) => fetchImpl(...args),
    console,
  });

  function fire(type, event) {
    let promise;
    event.waitUntil = (p) => { promise = p; };
    event.respondWith = (p) => { promise = p; };
    listeners[type](event);
    return promise;
  }
  const tick = () => new Promise((resolve) => setImmediate(resolve));

  // install: a signed-in '/' fetch follows the 302 to /profiles (redirected=true)
  fetchImpl = async (req) => {
    const pathname = new URL(req.url, 'https://toklib.test').pathname;
    if (pathname === '/') return response({ redirected: true, body: '<html>profiles</html>' });
    return response({ body: 'asset:' + pathname });
  };
  await fire('install', {});
  const cacheNames = Array.from(cacheStore.keys());
  assert.strictEqual(cacheNames.length, 1, 'one shell cache after install');
  assert.ok(cacheNames[0].startsWith('toklib-shell-v5-'), 'cache name keeps the shell version prefix');
  const cache = cacheStore.get(cacheNames[0]);
  assert.ok(!cache.has('/'), 'redirected / must not be cached during install');
  assert.ok(cache.has('/static/app.css'), 'direct shell assets are still cached');

  // activate purges every older shell cache, including one that may already hold a
  // redirected '/' entry; the cache name itself changes with the shell version.
  const oldCache = openCache('toklib-shell-v5-oldhash');
  await oldCache.put('/', response({ redirected: true, body: '<html>profiles</html>' }));
  await fire('activate', {});
  await tick();
  assert.ok(!cacheStore.has('toklib-shell-v5-oldhash'), 'old shell cache is purged on activate');
  assert.ok(cacheStore.has(cacheNames[0]), 'current shell cache is kept on activate');

  const navRequest = { method: 'GET', url: 'https://toklib.test/', mode: 'navigate' };

  // navigate: redirected '/' response is passed through but never cached
  fetchImpl = async () => response({ redirected: true, body: '<html>profiles</html>' });
  const redirectedRes = await fire('fetch', { request: navRequest });
  assert.strictEqual(redirectedRes.redirected, true, 'redirected response still reaches the browser');
  await tick();
  assert.ok(!cache.has('/'), 'redirected navigate / must not be cached');

  // navigate: a direct 200 home response is cached for offline use
  fetchImpl = async () => response({ redirected: false, body: '<html>home</html>' });
  const directRes = await fire('fetch', { request: navRequest });
  assert.strictEqual(directRes.redirected, false);
  await tick();
  assert.ok(cache.has('/'), 'direct / must be cached');
  assert.strictEqual(cache.get('/').body, '<html>home</html>', 'cached / holds the direct home HTML');

  // navigate: a later redirect cannot overwrite the direct cached home
  fetchImpl = async () => response({ redirected: true, body: '<html>profiles</html>' });
  await fire('fetch', { request: navRequest });
  await tick();
  assert.strictEqual(cache.get('/').body, '<html>home</html>', 'redirect does not replace the cached home');
}

runServiceWorkerTests().then(() => {
  console.log('pwa decision synthetic tests passed');
}).catch((err) => {
  console.error(err);
  process.exit(1);
});
