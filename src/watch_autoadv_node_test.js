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
    querySelector(sel) { const cls = sel.replace(/^\./, ''); for (const c of this.children) { if (c.className && c.className.split(/\s+/).includes(cls)) return c; const found = c.querySelector && c.querySelector(sel); if (found) return found; } return null; },
    appendChild(c) { this.children.push(c); return c; },
    addEventListener(t, fn) { (this.listeners[t] = this.listeners[t] || []).push(fn); },
    removeEventListener(t, fn) { this.listeners[t] = (this.listeners[t] || []).filter((f) => f !== fn); },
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
  let currentVideo = video;
  const engine = createWatchAutoAdvance({
    root,
    video,
    getVideo: () => currentVideo,
    isAutoplayOn: opts.isAutoplayOn || (() => true),
    ...(opts.countdownMs == null ? {} : { countdownMs: opts.countdownMs }),
    episode: opts.episode == null ? 2 : opts.episode,
    getNextHref: opts.getNextHref || (() => '/watch/ep3'),
    store,
    nav: (href) => { navs.push(href); },
    now: () => now,
    document: { createElement: (tag) => makeEl(tag) },
    getNextLabel: opts.getNextLabel || (() => 'Episode ' + ((opts.episode == null ? 2 : opts.episode) + 1)),
    onCancel: opts.onCancel || (() => {}),
    reducedMotion: opts.reducedMotion || (() => false),
    schedule(fn, ms) { timers.push({ at: now + ms, fn, cancelled: false }); return timers.length; },
    cancel(id) { const t = timers[id - 1]; if (t) t.cancelled = true; },
  });
  return {
    engine, root, video, store, navs,
    swapTo(v) { currentVideo = v; },
    now: () => now,
    advance(ms) { now += ms; },
    flush(ms) {
      const limit = now + (ms == null ? 0 : ms);
      timers.sort((a, b) => a.at - b.at);
      for (const t of timers) {
        if (!t.cancelled && t.at <= limit) { t.cancelled = true; if (t.at > now) now = t.at; t.fn(); }
      }
    },
  };
}

const tests = [];
function test(name, fn) { tests.push([name, fn]); }

test('natural ended shows a 5 s up-next countdown, then navigates once', () => {
  const env = makeEnv({ episode: 2 });
  env.video.fire('play');
  assert.strictEqual(env.engine.handleEnded(), true, 'natural ended should start the countdown');
  assert.strictEqual(env.engine.isAdvanced(), true);
  assert.strictEqual(env.engine.isCounting(), true);
  assert.deepStrictEqual(env.store.dump(), { 'toklib:autoadv': '3' }, 'marker must name the next episode');
  const card = env.root.children[env.root.children.length - 1];
  assert.strictEqual(card.id, 'watchUpNext');
  assert.strictEqual(card.hidden, false);
  assert.ok(card.children[0].textContent.includes('Up next: Episode 3'), 'card names the next episode');
  assert.strictEqual(card.children[1].attrs['aria-live'], 'polite');
  assert.ok(card.children[1].textContent.includes('Next episode in 5s'), 'countdown starts at 5');
  assert.deepStrictEqual(env.navs, [], 'no instant jump');
  env.flush(4999);
  assert.deepStrictEqual(env.navs, [], 'still counting at 4.999 s');
  assert.ok(card.children[1].textContent.includes('Next episode in 1s'), 'countdown reaches 1');
  env.advance(1000); env.flush(0);
  assert.deepStrictEqual(env.navs, ['/watch/ep3'], 'navigation must target the next watch URL');
  assert.strictEqual(env.engine.isCounting(), false);
  assert.strictEqual(card.hidden, true);
  // A second ended on the same page never advances twice.
  assert.strictEqual(env.engine.handleEnded(), false, 'one advance per episode page');
  env.flush(300);
  assert.strictEqual(env.navs.length, 1);
});

test('cancel dismisses the card, keeps the end card, and a replay can count down again', () => {
  let stayed = 0;
  const env = makeEnv({ episode: 2, onCancel: () => { stayed++; } });
  env.video.fire('play');
  env.engine.handleEnded();
  const card = env.root.children[env.root.children.length - 1];
  card.children[2].fire('click');
  assert.strictEqual(env.engine.isCounting(), false);
  assert.strictEqual(card.hidden, true);
  assert.strictEqual(stayed, 1, 'cancel reports the stay');
  assert.deepStrictEqual(env.store.dump(), {});
  env.flush(6000);
  assert.deepStrictEqual(env.navs, [], 'cancelled countdown never navigates');
  env.video.fire('play');
  assert.strictEqual(env.engine.handleEnded(), true, 'replay end counts down again');
  env.flush(5000);
  assert.deepStrictEqual(env.navs, ['/watch/ep3']);
});

test('seek and play while counting stop the countdown', () => {
  const seeked = makeEnv({ episode: 2 });
  seeked.video.fire('play'); seeked.engine.handleEnded();
  seeked.video.fire('seeked');
  assert.strictEqual(seeked.engine.isCounting(), false);
  seeked.flush(6000);
  assert.deepStrictEqual(seeked.navs, []);
  const played = makeEnv({ episode: 2 });
  played.video.fire('play'); played.engine.handleEnded();
  played.video.fire('play');
  assert.strictEqual(played.engine.isCounting(), false);
  played.flush(6000);
  assert.deepStrictEqual(played.navs, []);
});

test('reduced motion shows the same card without the reduced-motion animation flag off', () => {
  const env = makeEnv({ episode: 2, reducedMotion: () => true });
  env.video.fire('play'); env.engine.handleEnded();
  const card = env.root.children[env.root.children.length - 1];
  assert.strictEqual(card.hidden, false, 'content still appears');
  assert.ok(card.classList.contains('reduced'), 'reduced flag set');
  env.flush(5000);
  assert.deepStrictEqual(env.navs, ['/watch/ep3']);
});

test('listeners follow the promoted element after a continuous swap', () => {
  const env = makeEnv({ episode: 2 });
  const standby = makeVideo();
  env.video.fire('play');
  assert.strictEqual(env.engine.handleEnded(), true, 'countdown starts on the old element');
  env.swapTo(standby);
  env.engine.rebind();
  env.video.fire('seeked');
  assert.strictEqual(env.engine.isCounting(), true, 'seeked on the old element no longer counts');
  standby.fire('seeked');
  assert.strictEqual(env.engine.isCounting(), false, 'seeked on the new element cancels');
  env.flush(6000);
  assert.deepStrictEqual(env.navs, []);
});

test('countdownMs 0 disables the countdown but still advances', () => {
  const env = makeEnv({ episode: 2, countdownMs: 0 });
  env.video.fire('play');
  assert.strictEqual(env.engine.handleEnded(), true);
  assert.strictEqual(env.engine.isCounting(), false);
  assert.ok(!env.root.children.some((c) => c.id === 'watchUpNext'), 'no up-next card');
  env.flush(250);
  assert.deepStrictEqual(env.navs, ['/watch/ep3'], 'legacy delay path advances');
});

test('countdownMs 8000 counts for eight seconds', () => {
  const env = makeEnv({ episode: 2, countdownMs: 8000 });
  env.video.fire('play');
  env.engine.handleEnded();
  const card = env.root.children[env.root.children.length - 1];
  assert.ok(card.children[1].textContent.includes('Next episode in 8s'), 'countdown starts at 8');
  env.flush(7999);
  assert.deepStrictEqual(env.navs, [], 'still counting at 7.999 s');
  env.advance(1000); env.flush(0);
  assert.deepStrictEqual(env.navs, ['/watch/ep3']);
});

test('autoplay off keeps the end card: no countdown, no navigation', () => {
  const env = makeEnv({ episode: 2, isAutoplayOn: () => false });
  env.video.fire('play');
  assert.strictEqual(env.engine.handleEnded(), false, 'autoplay off means no advance');
  assert.strictEqual(env.engine.isCounting(), false);
  assert.ok(!env.root.children.some((c) => c.id === 'watchUpNext'), 'no up-next card');
  env.flush(6000);
  assert.deepStrictEqual(env.navs, []);
});

test('tip Replay acts on the current video element after a swap', () => {
  const env = makeEnv({ episode: 2 });
  const standby = makeVideo();
  env.engine.showTip(3);
  const tip = env.root.children[env.root.children.length - 1];
  env.swapTo(standby);
  tip.children[1].fire('click');
  assert.strictEqual(standby.currentTime, 0, 'replay seeks the promoted element');
  assert.strictEqual(standby.plays, 1);
  assert.strictEqual(env.video.plays, 0, 'old element untouched');
});

test('next label reflects a skipped paid episode', () => {
  const env = makeEnv({ episode: 2, getNextLabel: () => 'Episode 4' });
  env.video.fire('play'); env.engine.handleEnded();
  const card = env.root.children[env.root.children.length - 1];
  assert.ok(card.children[0].textContent.includes('Up next: Episode 4'));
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
  env.flush(2600); env.advance(260); env.flush(0);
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

test('play now jumps immediately, once, and stops the countdown', () => {
  const env = makeEnv({ episode: 2 });
  env.video.fire('play');
  env.engine.handleEnded();
  const card = env.root.children[env.root.children.length - 1];
  card.children[3].fire('click');
  assert.deepStrictEqual(env.navs, ['/watch/ep3'], 'play now navigates at once');
  assert.strictEqual(env.engine.isCounting(), false);
  assert.strictEqual(card.hidden, true);
  env.flush(6000);
  assert.deepStrictEqual(env.navs, ['/watch/ep3'], 'the countdown never fires a second navigation');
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
