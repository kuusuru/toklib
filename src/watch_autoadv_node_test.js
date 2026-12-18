'use strict';
// Synthetic behaviour tests for the /watch/{id} auto-advance on natural playback end.
// Extracts the self-contained factory from web/app.js so the exact production code runs in Node.
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appPath = path.join(__dirname, 'web', 'app.js');
const appSource = fs.readFileSync(appPath, 'utf8');
const match = appSource.match(/\/\/ WATCH_AUTOADV_BEGIN\n([\s\S]*?)\/\/ WATCH_AUTOADV_END/);
if (!match) throw new Error('WATCH_AUTOADV markers missing from web/app.js');
const createWatchAutoAdvance = new Function(match[1] + '\nreturn createWatchAutoAdvance;')();

function makeEl(tag) {
  const classes = new Set();
  return {
    tagName: tag,
    id: '',
    className: '',
    hidden: false,
    textContent: '',
    innerHTML: '',
    children: [],
    attrs: {},
    listeners: {},
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      contains(c) { return classes.has(c); },
      toggle(c, on) { if (on === undefined) on = !classes.has(c); if (on) classes.add(c); else classes.delete(c); return on; },
    },
    setAttribute(k, v) { this.attrs[k] = v; },
    appendChild(c) { this.children.push(c); return c; },
    addEventListener(t, fn) { (this.listeners[t] = this.listeners[t] || []).push(fn); },
    fire(t) { (this.listeners[t] || []).forEach((fn) => fn()); },
  };
}
function makeVideo() {
  const v = makeEl('VIDEO');
  v.seeking = false;
  v.currentTime = 0;
  v.plays = 0;
  v.play = () => { v.plays++; return { catch() {} }; };
  return v;
}
function makeStore(initial) {
  const map = new Map(initial || []);
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => { map.set(k, String(v)); },
    removeItem: (k) => { map.delete(k); },
    dump: () => Object.fromEntries(map),
  };
}
function makeEnv(opts) {
  opts = opts || {};
  let now = opts.start || 1000;
  const timers = [];
  const navs = [];
  const root = makeEl('MAIN');
  const video = opts.video || makeVideo();
  const store = opts.store === undefined ? makeStore() : opts.store;
  const engine = createWatchAutoAdvance({
    root,
    video,
    episode: opts.episode == null ? 2 : opts.episode,
    getNextHref: opts.getNextHref || (() => '/watch/ep3'),
    store,
    nav: (href) => { navs.push(href); },
    now: () => now,
    document: { createElement: (tag) => makeEl(tag) },
    schedule(fn, ms) { timers.push({ at: now + ms, fn, cancelled: false }); return timers.length; },
  });
  return {
    engine, root, video, store, navs,
    now: () => now,
    advance(ms) { now += ms; },
    flush(ms) {
      const limit = now + (ms == null ? 0 : ms);
      timers.sort((a, b) => a.at - b.at);
      for (const t of timers) {
        if (!t.cancelled && t.at <= limit) { t.cancelled = true; t.fn(); }
      }
    },
  };
}

const tests = [];
function test(name, fn) { tests.push([name, fn]); }

test('natural ended with a free next navigates once and marks the next episode', () => {
  const env = makeEnv({ episode: 2 });
  env.video.fire('play');
  assert.strictEqual(env.engine.handleEnded(), true, 'natural ended should auto-advance');
  assert.strictEqual(env.engine.isAdvanced(), true);
  assert.deepStrictEqual(env.store.dump(), { 'toklib:autoadv': '3' }, 'marker must name the next episode');
  env.flush(300);
  assert.deepStrictEqual(env.navs, ['/watch/ep3'], 'navigation must target the next watch URL');
  // A second ended on the same page never advances twice.
  assert.strictEqual(env.engine.handleEnded(), false, 'one advance per episode page');
  env.flush(300);
  assert.strictEqual(env.navs.length, 1);
});

test('tooltip appears on the arrived page and auto-dismisses', () => {
  const env = makeEnv({ episode: 3, store: makeStore([['toklib:autoadv', '3']]) });
  assert.strictEqual(env.engine.pendingTip(), true, 'arrived page should show the tooltip');
  const tip = env.root.children[0];
  assert.ok(tip, 'tooltip element must be appended to the watch root');
  assert.strictEqual(tip.id, 'watchAdvance');
  assert.strictEqual(tip.attrs['aria-live'], 'polite');
  assert.strictEqual(tip.attrs['role'], 'status');
  assert.ok(tip.children[0].textContent.includes('Moved to episode 3'), 'tooltip names the episode');
  assert.strictEqual(tip.hidden, false);
  assert.strictEqual(env.store.dump()['toklib:autoadv'], undefined, 'marker consumed once shown');
  // The fake clock does not advance `now` when a timer fires, so the nested 260 ms hide
  // timer also lands inside this window; the real-browser fade is proven by the Firefox
  // live driver (opacity transition then hidden).
  env.flush(2600);
  assert.ok(tip.classList.contains('fade'), 'tooltip fades out at ~2.6 s like the pause flash');
  assert.strictEqual(tip.hidden, true, 'tooltip auto-dismisses after ~2.6 s');
  // A page whose marker does not match its episode never shows the tooltip.
  const other = makeEnv({ episode: 4, store: makeStore([['toklib:autoadv', '3']]) });
  assert.strictEqual(other.engine.pendingTip(), false);
  assert.strictEqual(other.root.children.length, 0);
});

test('guard: paused end or seeking video does not advance; playing end does', () => {
  // Seek-to-end while paused: the seek comes after the pause, so no auto-advance.
  const paused = makeEnv({ episode: 2 });
  paused.video.fire('play');
  paused.video.fire('pause');
  paused.video.fire('seeked');
  assert.strictEqual(paused.engine.handleEnded(), false, 'seek-to-end while paused must not auto-advance');
  // Playing but mid-seek: not a natural end.
  const env2 = makeEnv({ episode: 2 });
  env2.video.fire('play');
  env2.video.seeking = true;
  assert.strictEqual(env2.engine.handleEnded(), false, 'seeking video must not auto-advance');
  // Natural playing end advances. Firefox fires pause just before ended; that pause
  // is part of the end (no later seek), so it still counts as natural.
  const env4 = makeEnv({ episode: 2 });
  env4.video.fire('play');
  env4.video.fire('pause');
  assert.strictEqual(env4.engine.handleEnded(), true, 'natural playing end advances');
});

test('paid/locked or last episode keeps the end card (no next href)', () => {
  const locked = makeEnv({ episode: 1, getNextHref: () => '' });
  assert.strictEqual(locked.engine.handleEnded(), false, 'paid/locked next must not auto-advance');
  const last = makeEnv({ episode: 116, getNextHref: () => '' });
  assert.strictEqual(last.engine.handleEnded(), false, 'last episode must not auto-advance');
  assert.deepStrictEqual(last.store.dump(), {});
  // A non-watch href (defensive) is never treated as an episode.
  const odd = makeEnv({ episode: 2, getNextHref: () => '/drama/x' });
  assert.strictEqual(odd.engine.handleEnded(), false);
});

let failed = 0;
for (const [name, fn] of tests) {
  try {
    fn();
    console.log('PASS ' + name);
  } catch (err) {
    failed++;
    console.log('FAIL ' + name);
    console.log(String(err && err.stack || err).split('\n').slice(0, 4).join('\n'));
  }
}
if (failed) {
  console.log(failed + ' auto-advance test(s) failed');
  process.exit(1);
}
console.log('All ' + tests.length + ' auto-advance synthetic tests passed');
