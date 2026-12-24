'use strict';
// Synthetic behaviour tests for seamless continuous playback (watch player standby).
// Extracts the self-contained factory from web/app.js so the exact production code runs in Node.
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appPath = path.join(__dirname, 'web', 'app.js');
const appSource = fs.readFileSync(appPath, 'utf8');
const match = appSource.match(/\/\/ WATCH_CONTINUOUS_BEGIN\n([\s\S]*?)\/\/ WATCH_CONTINUOUS_END/);
if (!match) throw new Error('WATCH_CONTINUOUS markers missing from web/app.js');
const createWatchContinuous = new Function(match[1] + '\nreturn createWatchContinuous;')();

const tick = () => new Promise((r) => setImmediate(r));

function fakeVideo(name) {
  const el = {
    name,
    attrs: {},
    classes: new Set(),
    listeners: {},
    readyState: 0,
    muted: false,
    playbackRate: 1,
    currentTime: 0,
    paused: true,
    ended: false,
    played: 0,
    loads: 0,
    pauses: 0,
    srcWrites: 0,
    playResult: null,
  };
  el.classList = {
    add: (c) => el.classes.add(c),
    remove: (c) => el.classes.delete(c),
    contains: (c) => el.classes.has(c),
  };
  el.setAttribute = (n, v) => {
    if (n === 'src') el.srcWrites++;
    el.attrs[n] = String(v);
  };
  el.getAttribute = (n) => (n in el.attrs ? el.attrs[n] : null);
  el.removeAttribute = (n) => { delete el.attrs[n]; };
  el.addEventListener = (ev, fn) => { (el.listeners[ev] = el.listeners[ev] || []).push(fn); };
  el.removeEventListener = (ev, fn) => { el.listeners[ev] = (el.listeners[ev] || []).filter((f) => f !== fn); };
  el.fire = (ev) => {
    const list = (el.listeners[ev] || []).slice();
    el.listeners[ev] = (el.listeners[ev] || []).filter((f) => list.indexOf(f) < 0);
    for (const f of list) f({ target: el });
  };
  el.fireKeep = (ev) => { for (const f of (el.listeners[ev] || []).slice()) f({ target: el }); };
  el.play = () => {
    el.paused = false;
    el.played++;
    return el.playResult || Promise.resolve();
  };
  el.pause = () => { el.paused = true; el.pauses++; };
  el.load = () => { el.loads++; };
  el.setAttribute('src', '/s/v/current');
  el.srcWrites = 0;
  return el;
}

function fakeStorage() {
  const m = new Map();
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
  };
}

function makeEnv(opts) {
  opts = opts || {};
  const active = fakeVideo('active');
  const standby = fakeVideo('standby');
  const timers = [];
  const calls = [];
  const media = [];
  const env = {
    active,
    standby,
    timers,
    calls,
    media,
    currentId: '11111',
    nextHref: opts.nextHref === undefined ? '/watch/22222' : opts.nextHref,
    cur: () => (env._cur || active),
  };
  env._cur = active;
  env.engine = createWatchContinuous({
    root: { getAttribute: (n) => (opts.rootAttr && n in opts.rootAttr ? opts.rootAttr[n] : null) },
    getActive: () => env.cur(),
    getStandby: () => (env.cur() === active ? standby : active),
    preparePage: (href) => {
      calls.push('prepare:' + href);
      if (opts.prepare) return opts.prepare(href);
      return Promise.resolve({ href, src: '/s/v/' + href.split('/').pop(), drama: '111', episode: 2, startMs: 0, duration: 60 });
    },
    commitPage: (prep, o) => {
      calls.push('commit:' + prep.href + (o && o.pop ? ':pop' : ''));
      return true;
    },
    fetchMedia: (u, i) => {
      media.push({ url: u, hdr: i && i.headers });
      return Promise.resolve({ status: 206, body: { cancel: () => Promise.resolve() } });
    },
    getNextHref: () => env.nextHref,
    getCurrentId: () => env.currentId,
    saveStarted: (prep) => calls.push('saveStarted:' + prep.href),
    saveCurrent: (el) => calls.push('saveCurrent:' + el.name + ':' + el.currentTime),
    bindVideo: (el) => calls.push('bind:' + el.name),
    unbindVideo: (el) => calls.push('unbind:' + el.name),
    onActive: (el) => { env._cur = el; calls.push('active:' + el.name); },
    onFallback: (href) => calls.push('fallback:' + href),
    onFail: (reason) => calls.push('fail:' + reason),
    activeMuted: () => !!opts.muted,
    storage: opts.storage || fakeStorage(),
    schedule: (fn, ms) => { timers.push({ fn, ms, cancelled: false }); return timers.length; },
    cancel: (id) => { if (timers[id - 1]) timers[id - 1].cancelled = true; },
    now: () => 1000,
    connectionBlocked: opts.connectionBlocked || (() => false),
  });
  return env;
}

function drainTimer(env, ms) {
  const t = env.timers.find((x) => x.ms === ms && !x.cancelled);
  assert.ok(t, 'timer ' + ms + ' scheduled');
  t.cancelled = true;
  t.fn();
}
const tests = [];
function test(name, fn) { tests.push([name, fn]); }

test('warm starts at 10% progress or 15 s remaining, only after playback', async () => {
  const env = makeEnv();
  assert.strictEqual(env.engine.maybeWarm(0.05, 120), false, 'too early before playing');
  env.engine.onPlaying();
  assert.strictEqual(env.engine.maybeWarm(0.05, 120), false, 'still too early');
  assert.strictEqual(env.engine.maybeWarm(0.10, 120), true, '10% starts the warm');
  await tick();
  assert.ok(env.calls.includes('prepare:/watch/22222'), 'next page prepared');
  assert.strictEqual(env.standby.getAttribute('src'), '/s/v/22222', 'standby src set once');
  assert.strictEqual(env.standby.srcWrites, 1, 'exactly one src write');
  assert.strictEqual(env.standby.muted, true, 'standby muted for autoplay');
  assert.strictEqual(env.standby.loads, 1, 'standby load called');
  assert.deepStrictEqual(env.media[0], { url: '/s/v/22222', hdr: { Range: 'bytes=0-65535' } }, 'media warmed with a first-64-KiB range');
});

test('remaining time alone starts the warm (15 s left)', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  assert.strictEqual(env.engine.maybeWarm(0.02, 14), true);
});

test('save-data / 2g skips the warm', async () => {
  const env = makeEnv({ connectionBlocked: () => true });
  env.engine.onPlaying();
  assert.strictEqual(env.engine.maybeWarm(0.5, 5), false);
  assert.strictEqual(env.calls.filter((c) => c.indexOf('prepare:') === 0).length, 0);
});

test('ready needs HAVE_FUTURE_DATA, then the flip waits for a played frame', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  // canplay only fires at HAVE_FUTURE_DATA in a real browser; the handler still
  // checks readyState, so a lower state must not mark the standby ready.
  env.standby.readyState = 3;
  env.standby.fire('canplay');
  assert.strictEqual(env.engine.state().phase, 'ready');
  assert.strictEqual(env.engine.promote('/watch/22222', {}), true, 'promote takes over the warmed href');
  assert.strictEqual(env.standby.played, 1, 'standby started');
  assert.strictEqual(env.cur(), env.active, 'no flip before a decoded frame');
  env.standby.fire('playing');
  assert.strictEqual(env.cur(), env.standby, 'standby is active after the flip');
  assert.strictEqual(env.engine.isPromoting(), true, 'flip settles under the watchdog');
  drainTimer(env, 700);
  assert.strictEqual(env.engine.isPromoting(), false, 'watchdog settled');
  assert.strictEqual(env.active.getAttribute('src'), null, 'old decoder released after the watchdog');
  assert.strictEqual(env.standby.muted, false, 'unmuted at the flip when the viewer is not muted');
  assert.strictEqual(env.standby.srcWrites, 1, 'the flip never rewrites src');
  const commitAt = env.calls.indexOf('commit:/watch/22222');
  const saveAt = env.calls.indexOf('saveStarted:/watch/22222');
  assert.ok(commitAt >= 0 && saveAt > commitAt, 'DOM/URL commit lands before the new progress row');
  assert.ok(env.calls.indexOf('unbind:active') > commitAt, 'old handlers removed after the commit');
});

test('flip saves the outgoing episode at its final position before the commit', async () => {
  const env = makeEnv();
  env.active.currentTime = 118;
  env.active.duration = 120;
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  env.standby.readyState = 3;
  env.standby.fire('canplay');
  env.engine.promote('/watch/22222', {});
  env.standby.fire('playing');
  const saveAt = env.calls.indexOf('saveCurrent:active:118');
  const commitAt = env.calls.indexOf('commit:/watch/22222');
  const startAt = env.calls.indexOf('saveStarted:/watch/22222');
  assert.ok(saveAt >= 0, 'final position saved on flip: ' + env.calls.join(','));
  assert.ok(saveAt < commitAt && saveAt < startAt, 'final save precedes the commit and the new-episode start');
});

test('a different href aborts the warm and uses the normal swap', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  assert.strictEqual(env.engine.promote('/watch/99999', {}), false);
  assert.strictEqual(env.standby.getAttribute('src'), null, 'standby released');
});

test('standby error fails the warm and the promote falls back', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  env.standby.fire('error');
  assert.strictEqual(env.engine.state().phase, 'failed');
  assert.strictEqual(env.engine.promote('/watch/22222', {}), false);
});

test('play() rejection reports the failure and falls back', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  env.standby.readyState = 3;
  env.standby.fire('canplay');
  env.standby.playResult = Promise.reject(new Error('blocked'));
  env.engine.promote('/watch/22222', {});
  await tick();
  assert.ok(env.calls.includes('fail:play_rejected'), 'rejection is reported');
  assert.ok(env.calls.includes('fallback:/watch/22222'), 'caller falls back to the swap path');
});

test('the chain continues: after a flip the warm can start for N+2', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  env.standby.readyState = 3;
  env.standby.fire('canplay');
  env.engine.promote('/watch/22222', {});
  env.standby.fire('playing');
  drainTimer(env, 700);
  env.currentId = '22222';
  env.nextHref = '/watch/33333';
  assert.strictEqual(env.engine.maybeWarm(0.2, 40), true, 'N+2 warm starts after the flip');
  await tick();
  assert.ok(env.calls.includes('prepare:/watch/33333'));
});

test('a transient pause of the promoted element falls back to the unlocked old element', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  env.standby.readyState = 3;
  env.standby.fire('canplay');
  env.engine.promote('/watch/22222', {});
  env.standby.fire('playing');
  assert.strictEqual(env.cur(), env.standby, 'promoted before the pause');
  const activePlays = env.active.played;
  env.standby.fire('pause');
  assert.strictEqual(env.cur(), env.active, 'old element is active again');
  assert.strictEqual(env.standby.muted, true, 'standby re-muted');
  assert.strictEqual(env.active.muted, false, 'old element takes the viewer mute state');
  assert.ok(env.active.played > activePlays, 'old element replayed');
  assert.ok(env.standby.pauses >= 1, 'promoted element paused');
  assert.ok(env.standby.classes.has('standby') && env.active.classes.has('active'), 'classes swapped back');
  assert.strictEqual(env.engine.isPromoting(), false, 'watchdog settled by the fallback');
  assert.strictEqual(env.engine.maybeWarm(0.5, 30), false, 'same warm is not retried');
});

test('onNextPause is removed after firing and after the watchdog settles', async () => {
  const env = makeEnv();
  env.engine.onPlaying();
  env.engine.maybeWarm(0.5, 30);
  await tick();
  env.standby.readyState = 3;
  env.standby.fire('canplay');
  env.engine.promote('/watch/22222', {});
  env.standby.fire('playing');
  assert.ok((env.standby.listeners.pause || []).length >= 1, 'one-shot pause handler attached');
  env.standby.fireKeep('pause');
  assert.strictEqual((env.standby.listeners.pause || []).length, 0, 'handler removed after firing');
  const env2 = makeEnv();
  env2.engine.onPlaying();
  env2.engine.maybeWarm(0.5, 30);
  await tick();
  env2.standby.readyState = 3;
  env2.standby.fire('canplay');
  env2.engine.promote('/watch/22222', {});
  env2.standby.fire('playing');
  drainTimer(env2, 700);
  assert.strictEqual((env2.standby.listeners.pause || []).length, 0, 'handler removed by the watchdog');
});

test('data-autoplay-default 0 starts off unless a stored choice wins', () => {
  const off = makeEnv({ rootAttr: { 'data-autoplay-default': '0' } });
  assert.strictEqual(off.engine.isEnabled(), false, 'server default 0 starts off');
  const storage = fakeStorage();
  storage.setItem('toklib:continuous', '1');
  const stored = makeEnv({ rootAttr: { 'data-autoplay-default': '0' }, storage });
  assert.strictEqual(stored.engine.isEnabled(), true, 'stored choice beats the server default');
  const on = makeEnv({ rootAttr: { 'data-autoplay-default': '1' } });
  assert.strictEqual(on.engine.isEnabled(), true, 'server default 1 starts on');
});

test('the setting defaults on and persists off', () => {
  const storage = fakeStorage();
  const env = makeEnv({ storage });
  assert.strictEqual(env.engine.isEnabled(), true, 'default on');
  env.engine.setEnabled(false);
  assert.strictEqual(storage.getItem('toklib:continuous'), '0');
  const env2 = makeEnv({ storage });
  assert.strictEqual(env2.engine.isEnabled(), false, 'persisted off');
});

let failed = 0;
const queue = [];
for (const [name, fn] of tests) queue.push(async () => {
  try {
    await fn();
    console.log('PASS ' + name);
  } catch (err) {
    failed++;
    console.log('FAIL ' + name);
    console.log(String((err && err.stack) || err).split('\n').slice(0, 4).join('\n'));
  }
});
(async () => {
  for (const run of queue) await run();
  if (failed) {
    console.log(failed + ' continuous test(s) failed');
    process.exit(1);
  }
  console.log('All ' + tests.length + ' continuous synthetic tests passed');
})();
