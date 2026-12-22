const CACHE = 'toklib-shell-v5-__SW_VERSION__';
const SHELL = [
  '/',
  '/static/app.css',
  '/static/app.js',
  '/manifest.webmanifest',
  '/icons/icon-192.png',
  '/icons/apple-touch-icon.png',
];

// Offline fallback for navigations that are not the cached app shell at '/'.
function offlineNav() {
  return new Response(
    '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">' +
      '<title>TokLib is offline</title><h1>You are offline</h1>' +
      '<p>TokLib needs a connection for this page. Reconnect and try again.</p>',
    { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' } }
  );
}

async function cacheFresh(cache, url) {
  const res = await fetch(new Request(url, { cache: 'reload' }));
  if (!res || !res.ok) throw new Error('TokLib shell cache failed for ' + url);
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
  );
});

self.addEventListener('fetch', (e) => {
  const req = e.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  // Media ranges and live API state always go straight to the server.
  if (url.pathname.startsWith('/s/') || url.pathname.startsWith('/api/')) return;
  if (req.mode === 'navigate') {
    // Only '/' is cached for offline use; other pages must never be stored under it.
    const shell = url.pathname === '/';
    e.respondWith(
      fetch(req)
        .then((res) => {
          if (shell && res && res.ok) {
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
  // Static shell assets are network-first and cached per exact URL (?v= is part of the key).
  e.respondWith(
    fetch(new Request(req, { cache: 'no-cache' }))
      .then((res) => {
        if (res && res.ok) {
          const copy = res.clone();
          caches.open(CACHE).then((c) => c.put(req, copy)).catch(() => {});
        }
        return res;
      })
      .catch(() => caches.match(req).then((hit) => hit || new Response('', { status: 503 })))
  );
});
