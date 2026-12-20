'use strict';
// Behaviour tests for the /watch/{id} keyboard + double-tap shortcuts.
// Extracts the self-contained factory from web/app.js so the exact production code runs here.
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appSource = fs.readFileSync(path.join(__dirname, 'web', 'app.js'), 'utf8');
const match = appSource.match(/\/\/ WATCH_SHORTCUTS_BEGIN\n([\s\S]*?)\/\/ WATCH_SHORTCUTS_END/);
if (!match) throw new Error('WATCH_SHORTCUTS markers missing from web/app.js');
const createWatchShortcuts = new Function(match[1] + '\nreturn createWatchShortcuts;')();

function fakeTimers() {
  let id = 0;
  const queue = new Map();
  let at = 0;
  return {
    now: () => at,
    schedule(fn, ms) { const t = ++id; queue.set(t, { fn, at: at + ms }); return t; },
    cancel(t) { queue.delete(t); },
    advance(ms) {
      at += ms;
      for (const [t, job] of [...queue]) if (job.at <= at) { queue.delete(t); job.fn(); }
    },
    pending: () => queue.size,
  };
}

function setup(extra) {
  const timers = fakeTimers();
  const calls = { play: 0, seek: [], like: 0 };
  let blocked = false;
  const sc = createWatchShortcuts(Object.assign({
    now: timers.now,
    schedule: timers.schedule,
    cancel: timers.cancel,
    togglePlay: () => { calls.play++; },
    seekBy: (s) => { calls.seek.push(s); },
    like: () => { calls.like++; },
    isBlocked: () => blocked,
  }, extra || {}));
  return { sc, timers, calls, setBlocked: (b) => { blocked = b; } };
}

function key(k, target) {
  let prevented = false;
  const ev = { key: k, target: target || null, preventDefault() { prevented = true; } };
  return { ev, prevented: () => prevented };
}

// Space toggles play; typing in a field is left alone.
{
  const { sc, calls } = setup();
  const space = key(' ');
  assert.strictEqual(sc.keydown(space.ev), true);
  assert.strictEqual(space.prevented(), true, 'space must not scroll the page');
  assert.strictEqual(calls.play, 1);
  const input = { closest: (sel) => (sel.includes('input') ? {} : null) };
  assert.strictEqual(sc.keydown(key(' ', input).ev), false);
  assert.strictEqual(calls.play, 1, 'space inside an input must not toggle');
}

// Arrows seek by the step, both directions.
{
  const { sc, calls } = setup();
  sc.keydown(key('ArrowRight').ev);
  sc.keydown(key('ArrowLeft').ev);
  assert.deepStrictEqual(calls.seek, [5, -5]);
}

// A blocked player (sheet open, swapping) ignores shortcuts.
{
  const { sc, calls, setBlocked } = setup();
  setBlocked(true);
  assert.strictEqual(sc.keydown(key(' ').ev), false);
  sc.tap({}, true);
  assert.strictEqual(calls.play, 0);
  assert.strictEqual(calls.like, 0);
}

// Touch: one tap defers the toggle; a second tap inside the window likes and cancels it.
{
  const { sc, timers, calls } = setup();
  assert.strictEqual(sc.tap({}, true), true, 'touch tap is consumed');
  assert.strictEqual(calls.play, 0, 'single tap waits for the double-tap window');
  assert.strictEqual(timers.pending(), 1);
  timers.advance(120);
  sc.tap({}, true);
  assert.strictEqual(calls.like, 1);
  assert.strictEqual(timers.pending(), 0, 'double tap cancels the pending toggle');
  timers.advance(1000);
  assert.strictEqual(calls.play, 0, 'no play toggle after a double tap');
}

// Touch: a lone tap fires its toggle once the window expires.
{
  const { sc, timers, calls } = setup();
  sc.tap({}, true);
  timers.advance(400);
  assert.strictEqual(calls.play, 1);
  assert.strictEqual(timers.pending(), 0);
}

// Touch: two taps outside the window are two single taps.
{
  const { sc, timers, calls } = setup();
  sc.tap({}, true);
  timers.advance(500);
  sc.tap({}, true);
  timers.advance(500);
  assert.strictEqual(calls.like, 0);
  assert.strictEqual(calls.play, 2);
}

// Desktop: a click toggles immediately, no deferral.
{
  const { sc, timers, calls } = setup();
  assert.strictEqual(sc.tap({}, false), false);
  assert.strictEqual(calls.play, 1);
  assert.strictEqual(timers.pending(), 0);
}

// cancelPending drops a scheduled toggle (page hide / swap).
{
  const { sc, timers, calls } = setup();
  sc.tap({}, true);
  sc.cancelPending();
  timers.advance(1000);
  assert.strictEqual(calls.play, 0);
}

// Touch: a double tap on the side thirds seeks instead of liking.
{
  const { sc, timers, calls } = setup();
  const target = { getBoundingClientRect: () => ({ left: 0, width: 300 }) };
  sc.tap({ clientX: 30, target }, true);
  timers.advance(120);
  sc.tap({ clientX: 30, target }, true);
  assert.deepStrictEqual(calls.seek, [-5], 'left third seeks back');
  assert.strictEqual(calls.like, 0, 'side double tap must not like');
  sc.tap({ clientX: 270, target }, true);
  timers.advance(120);
  sc.tap({ clientX: 270, target }, true);
  assert.deepStrictEqual(calls.seek, [-5, 5], 'right third seeks forward');
}

console.log('watch shortcuts: 9/9 pass');
