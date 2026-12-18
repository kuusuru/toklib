'use strict';
// Synthetic scheduler tests for the watch next-episode preload and the link prefetch.
// Extracts the exact factories from web/app.js so production code is what runs here.
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appSource = fs.readFileSync(path.join(__dirname, 'web', 'app.js'), 'utf8');
function extract(name, marker) {
  const re = new RegExp('// ' + marker + '_BEGIN\\n([\\s\\S]*?)// ' + marker + '_END');
  const m = appSource.match(re);
  if (!m) throw new Error(marker + ' markers missing from web/app.js');
  return new Function(m[1] + '\nreturn ' + name + ';')();
}
const createWatchNextPreload = extract('createWatchNextPreload', 'WATCH_PRELOAD');
const createLinkPrefetch = extract('createLinkPrefetch', 'LINK_PREFETCH');

const tests = [];
function test(name, fn) { tests.push([name, fn]); }
function deferred() {
  let resolve;
  const promise = new Promise((r) => { resolve = r; });
  return { promise, resolve };
}
function fakeResponse(status, body) {
  return { status, body: body === undefined ? { cancel: async () => {} } : body };
}

test('watch preload arms only at the threshold and runs exactly once', () => {
  const media = [];
  const pages = [];
  const p = createWatchNextPreload({
    threshold: 0.15,
    now: () => 100,
    getNextHref: () => '/watch/7800000000000000010',
    getCurrentId: () => '7800000000000000009',
    fetchMedia: (u, i) => { media.push([u, i]); return Promise.resolve(fakeResponse(206)); },
    fetchPage: (u, i) => { pages.push([u, i]); return Promise.resolve(fakeResponse(200)); },
    newController: () => new AbortController(),
  });
  assert.strictEqual(p.maybeStart(0.1), false);
  assert.strictEqual(media.length, 0);
  assert.strictEqual(p.maybeStart(0.15), true);
  assert.strictEqual(p.maybeStart(0.5), false);
  assert.strictEqual(media.length, 1, 'exactly one media warmup');
  assert.strictEqual(pages.length, 1, 'exactly one page warmup');
  assert.strictEqual(media[0][0], '/s/v/7800000000000000010');
  assert.strictEqual(media[0][1].headers.Range, 'bytes=0-1');
  assert.strictEqual(media[0][1].priority, 'low');
  assert.strictEqual(pages[0][0], '/watch/7800000000000000010');
  assert.strictEqual(p.state().record.next_id, '7800000000000000010');
});

test('watch preload skips last episode, locked Next, non-watch and same id', () => {
  for (const [label, href, current] of [
    ['last episode (no Next control)', '', '7800000000000000009'],
    ['locked/paid Next is a button without href', '', '7800000000000000009'],
    ['non-watch next target', '/drama/7800000000000000010', '7800000000000000009'],
    ['same id', '/watch/7800000000000000009', '7800000000000000009'],
    ['external next', 'https://evil.example/watch/7800000000000000010', '7800000000000000009'],
  ]) {
    let calls = 0;
    const p = createWatchNextPreload({
      now: () => 1,
      getNextHref: () => href,
      getCurrentId: () => current,
      fetchMedia: () => { calls++; return Promise.resolve(fakeResponse(206)); },
      fetchPage: () => { calls++; return Promise.resolve(fakeResponse(200)); },
      newController: () => new AbortController(),
    });
    assert.strictEqual(p.maybeStart(0.9), false, label);
    assert.strictEqual(calls, 0, label + ' must not fetch');
  }
});

test('watch preload aborts both warmups on pagehide and never restarts', async () => {
  const signals = [];
  const p = createWatchNextPreload({
    now: () => 5,
    getNextHref: () => '/watch/7800000000000000010?t=1000',
    getCurrentId: () => '7800000000000000009',
    fetchMedia: (u, i) => { signals.push(i.signal); return Promise.resolve(fakeResponse(206)); },
    fetchPage: (u, i) => { signals.push(i.signal); return Promise.resolve(fakeResponse(200)); },
    newController: () => new AbortController(),
  });
  assert.strictEqual(p.maybeStart(0.2), true);
  assert.strictEqual(signals.length, 2);
  assert.strictEqual(signals[0].aborted, false);
  assert.strictEqual(p.abort('pagehide'), true);
  for (const sig of signals) assert.strictEqual(sig.aborted, true, 'warmup request not aborted');
  assert.strictEqual(p.maybeStart(0.8), false, 'must not start a second warmup after abort');
  assert.strictEqual(p.state().phase, 'aborted');
  await Promise.resolve();
});

test('link prefetch dedupes per URL with TTL and only pages', () => {
  let clock = 1000;
  const fetched = [];
  const pf = createLinkPrefetch({
    ttlMs: 30000, maxInFlight: 3, now: () => clock, origin: 'https://toklib.example', locationHref: 'https://toklib.example/discover',
    fetchPage: (u) => { fetched.push(u); return Promise.resolve({ status: 200 }); },
    isSaveData: () => false, effectiveType: () => '4g', newController: () => new AbortController(),
  });
  const anchor = (href, extra) => ({
    getAttribute(name) { if (name === 'href') return href; return extra && extra[name] != null ? extra[name] : null; },
    hasAttribute() { return false; },
  });
  const event = (a) => ({ target: { closest: () => a } });
  pf.onEvent(event(anchor('/drama/7800000000000000010')));
  assert.deepStrictEqual(fetched, ['https://toklib.example/drama/7800000000000000010']);
  pf.onEvent(event(anchor('/drama/7800000000000000010')));
  assert.strictEqual(fetched.length, 1, 'duplicate within TTL must not fetch');
  clock += 30001;
  pf.onEvent(event(anchor('/drama/7800000000000000010')));
  assert.strictEqual(fetched.length, 2, 'expired TTL should allow a refetch');
  for (const [label, href] of [['media', '/s/v/7800000000000000010'], ['api', '/api/home'], ['static', '/static/app.js'], ['other page', '/login'], ['external', 'https://evil.example/drama/1'], ['hash', '#top'], ['mailto', 'mailto:x@y.z']]) {
    const before = fetched.length;
    pf.onEvent(event(anchor(href)));
    assert.strictEqual(fetched.length, before, label + ' must not be prefetched');
  }
});

test('link prefetch respects save-data, 2g and the in-flight cap', async () => {
  const pending = [];
  const mk = (opts) => createLinkPrefetch(Object.assign({
    ttlMs: 30000, maxInFlight: 3, now: () => 1, origin: 'https://toklib.example', locationHref: 'https://toklib.example/',
    fetchPage: (u) => { const d = deferred(); pending.push({ u, d }); return d.promise; },
    isSaveData: () => false, effectiveType: () => '4g', newController: () => new AbortController(),
  }, opts || {}));
  const event = (a) => ({ target: { closest: () => a } });
  const anchor = (href) => ({ getAttribute: (n) => (n === 'href' ? href : null), hasAttribute: () => false });

  const save = mk({ isSaveData: () => true });
  save.onEvent(event(anchor('/drama/1')));
  assert.strictEqual(pending.length, 0, 'save-data must skip prefetch');
  const slow = mk({ effectiveType: () => '2g' });
  slow.onEvent(event(anchor('/drama/1')));
  assert.strictEqual(pending.length, 0, '2g must skip prefetch');
  const slow2 = mk({ effectiveType: () => 'slow-2g' });
  slow2.onEvent(event(anchor('/drama/1')));
  assert.strictEqual(pending.length, 0, 'slow-2g must skip prefetch');

  const cap = mk();
  for (let i = 0; i < 5; i++) cap.onEvent(event(anchor('/drama/78000000000000000' + i)));
  assert.strictEqual(pending.length, 3, 'at most 3 in flight');
  assert.strictEqual(cap.state().in_flight, 3);
  pending[0].d.resolve({ status: 200 });
  await Promise.resolve();
  await Promise.resolve();
  assert.strictEqual(cap.state().in_flight, 2);
  cap.onEvent(event(anchor('/drama/7800000000000000099')));
  assert.strictEqual(pending.length, 4, 'a slot freed by completion can be used');
  cap.stop();
});

test('link prefetch never fetches media on hover and skip attrs are honoured', () => {
  const fetched = [];
  const pf = createLinkPrefetch({
    ttlMs: 30000, maxInFlight: 3, now: () => 1, origin: 'https://toklib.example', locationHref: 'https://toklib.example/',
    fetchPage: (u) => { fetched.push(u); return Promise.resolve({}); },
    isSaveData: () => false, effectiveType: () => '4g', newController: () => new AbortController(),
  });
  const event = (a) => ({ target: { closest: () => a } });
  const anchor = (href, attrs) => ({
    getAttribute(n) { if (n === 'href') return href; return attrs && attrs[n] != null ? attrs[n] : null; },
    hasAttribute(n) { return !!(attrs && attrs[n] != null); },
  });
  pf.onEvent(event(anchor('/watch/7800000000000000010')));
  pf.onEvent(event(anchor('/s/v/7800000000000000010')));
  pf.onEvent(event(anchor('/drama/7800000000000000010', { download: '' })));
  pf.onEvent(event(anchor('/drama/7800000000000000011', { target: '_blank' })));
  pf.onEvent(event(anchor('/drama/7800000000000000012', { 'data-no-prefetch': '' })));
  assert.deepStrictEqual(fetched, ['https://toklib.example/watch/7800000000000000010']);
});

let failed = 0;
for (const [name, fn] of tests) {
  try {
    fn();
    console.log('PASS ' + name);
  } catch (err) {
    failed++;
    console.error('FAIL ' + name + '\n' + (err && err.stack ? err.stack : err));
  }
}
if (failed) process.exit(1);
console.log('All ' + tests.length + ' prefetch scheduler tests passed');
