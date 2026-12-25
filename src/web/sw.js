const CACHE = 'toklib-shell-v5-__SW_VERSION__';
const SHELL = [
  '/',
  '/static/app.css',
  '/static/app.js',
  '/manifest.webmanifest',
  '/icons/icon-192.png',
  '/icons/apple-touch-icon.png',
];

function offlineNav() {
  return new Response(
  '<!doctype html><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1"><title>You are offline</title><style>body{margin:0;min-height:100dvh;display:grid;place-items:center;background:#0d080c;color:#fff;font-family:system-ui;text-align:center}</style><main style="padding:0 20px"><h1>You are offline</h1><p>TokLib needs a connection.</p><a href="/" style="display:inline-block;padding:12px 22px;border-radius:99px;background:#fe2c55;color:#fff;font-weight:800;text-decoration:none">Try again</a></main>',
  { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' } }
  );
}

function announceVersion() {
  return self.clients.matchAll({ type: 'window', includeUncontrolled: true })
  .then((l) => l.forEach((c) => c.postMessage({ type: 'toklib:sw-activated', version: CACHE })));
}

async function cacheFresh(cache, url) {
  const res = await fetch(new Request(url, { cache: 'reload' }));
  if (!res.ok) throw Error('cache ' + url);
  if (res.redirected) return;
  await cache.put(url, res);
}

self.addEventListener('install', (e) => {
  e.waitUntil(
  caches.open(CACHE)
  .then(async (cache) => {
    for (const url of SHELL) await cacheFresh(cache, url);
  })
  .then(() => self.skipWaiting())
  );
});

self.addEventListener('activate', (e) => {
  e.waitUntil(
  caches.keys()
  .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
  .then(() => self.clients.claim())
  .then(announceVersion)
  );
});

self.addEventListener('fetch', (e) => {
  const req = e.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  if (url.pathname.startsWith('/s/') || url.pathname.startsWith('/api/')) return;
  if (req.mode === 'navigate') {
    const shell = url.pathname === '/';
    e.respondWith(
    fetch(req)
    .then((res) => {
      if (shell && res && res.ok && !res.redirected && !res.headers.get('set-cookie')?.match(/session/i)) {
        const copy = res.clone();
        caches.open(CACHE).then((c) => c.put('/', copy)).catch(() => {});
      }
      return res;
    })
    .catch(() => shell
    ? caches.match('/').then((hit) => hit || offlineNav())
    : Promise.resolve(offlineNav()))
    );
    return;
  }
  e.respondWith(
  fetch(new Request(req, { cache: 'no-cache' }))
  .then((res) => {
    if (res && res.ok && !res.redirected && !/^\/(login|sso-callback|logout|admin)(\/|$)/.test(url.pathname) && !res.headers.get('set-cookie')?.match(/session/i)) {
      const copy = res.clone();
      caches.open(CACHE).then((c) => c.put(req, copy)).catch(() => {});
    }
    return res;
  })
  .catch(() => caches.match(req).then((hit) => hit || new Response('', { status: 503 })))
  );
});
