'use strict';
// Synthetic behaviour tests for the /watch/{id} swipe-up / scroll-down next-episode gesture.
// Extracts the self-contained gesture factory from web/app.js so the exact production code runs in Node.
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appPath = path.join(__dirname, 'web', 'app.js');
const appSource = fs.readFileSync(appPath, 'utf8');
const match = appSource.match(/\/\/ WATCH_GESTURE_BEGIN\n([\s\S]*?)\/\/ WATCH_GESTURE_END/);
if (!match) throw new Error('WATCH_GESTURE markers missing from web/app.js');
const createWatchNextGestures = new Function(match[1] + '\nreturn createWatchNextGestures;')();

function eligibleTarget() {
  return { closest() { return null; } };
}
function excludedTarget(marker) {
  return { closest(selector) { return selector.includes(marker) ? {} : null; } };
}
function fakeAnchor(href) {
  const a = {
    tagName: 'A',
    href,
    clicks: 0,
    getAttribute(name) { return name === 'href' ? a.href : null; },
    click() { a.clicks++; if (a.onClick) a.onClick(); },
  };
  return a;
}
function fakeLockedButton(locked, state) {
  const b = {
    tagName: 'BUTTON',
    dataset: { lockedNext: String(locked) },
    clicks: 0,
    click() {
      b.clicks++;
      state.sheetOpen = true;
      state.note = 'Episode ' + b.dataset.lockedNext + ' is paid/locked and skipped.';
    },
  };
  return b;
}
function makeEnv(opts) {
  opts = opts || {};
  let now = opts.start || 1000;
  let control = opts.control === undefined ? fakeAnchor('/watch/ep2') : opts.control;
  const sheetState = { open: !!opts.sheetOpen, overlay: !!opts.overlayOpen, note: '' };
  const previews = [];
  const timers = [];
  const fakeRoot = { clientHeight: 800 };
  const engine = createWatchNextGestures({
    root: fakeRoot,
    clock: () => now,
    schedule(fn, ms) { timers.push({ at: now + ms, fn, cancelled: false }); return timers.length; },
    cancel(id) { if (timers[id - 1]) timers[id - 1].cancelled = true; },
    getNextControl: () => control,
    getPrevControl: opts.getPrevControl || (() => null),
    isSheetOpen: () => sheetState.open,
    isOverlayOpen: () => sheetState.overlay,
    onPreview: (dir, ratio) => previews.push([dir, ratio]),
  });
  return {
    engine,
    sheetState,
    previews,
    getControl: () => control,
    setControl: (c) => { control = c; },
    now: () => now,
    advance(ms) { now += ms; },
    arm() { now = Math.max(now, opts.start || 1000) + 500; },
    flushTimers() {
      timers.sort((a, b) => a.at - b.at);
      for (let i = 0; i < timers.length; i++) {
        const t = timers[i];
        if (!t.cancelled && t.at <= now) { t.cancelled = true; t.fn(); }
      }
    },
  };
}
function touchStart(target, x, y, id, counter) {
  return {
    target,
    touches: [{ identifier: id == null ? 1 : id, clientX: x, clientY: y }],
    cancelable: true,
    preventDefault() { if (counter) counter.value++; },
  };
}
function touchMove(target, x, y, id, counter) {
  return {
    target,
    touches: [{ identifier: id == null ? 1 : id, clientX: x, clientY: y }],
    cancelable: true,
    preventDefault() { if (counter) counter.value++; },
  };
}
function touchEnd(target, x, y, id, counter) {
  return {
    target,
    changedTouches: [{ identifier: id == null ? 1 : id, clientX: x, clientY: y }],
    cancelable: true,
    preventDefault() { if (counter) counter.value++; },
  };
}
function swipe(engine, target, x0, y0, x1, y1, opts) {
  opts = opts || {};
  const counter = opts.counter || { value: 0 };
  engine.handleTouchStart(touchStart(target, x0, y0, opts.id, counter));
  if (opts.moves !== false) {
    const steps = opts.steps || 4;
    for (let i = 1; i <= steps; i++) {
      const x = x0 + ((x1 - x0) * i) / steps;
      const y = y0 + ((y1 - y0) * i) / steps;
      engine.handleTouchMove(touchMove(target, x, y, opts.id, counter));
    }
  }
  engine.handleTouchEnd(touchEnd(target, x1, y1, opts.id, counter));
  return counter;
}
function wheel(engine, target, deltaY, opts) {
  opts = opts || {};
  const counter = opts.counter || { value: 0 };
  const ev = {
    target,
    deltaY,
    deltaMode: opts.deltaMode || 0,
    ctrlKey: !!opts.ctrlKey,
    cancelable: true,
    preventDefault() { counter.value++; },
  };
  const fired = engine.handleWheel(ev);
  return { fired, counter };
}

const tests = [];
function test(name, fn) { tests.push([name, fn]); }

test('arming after page load and deliberate swipe threshold', () => {
  const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2') });
  const control = env.getControl();
  const target = eligibleTarget();
  // Before ARM_DELAY_MS (500ms) both touch and wheel are ignored.
  assert.strictEqual(env.engine.isArmed(), false);
  swipe(env.engine, target, 100, 650, 100, 420);
  wheel(env.engine, target, 240);
  assert.strictEqual(control.clicks, 0, 'gesture before arming must not fire');
  env.advance(500);
  assert.strictEqual(env.engine.isArmed(), true);
  // Small jitter inside the video is ignored (below 64px threshold).
  swipe(env.engine, target, 100, 600, 100, 563);
  assert.strictEqual(control.clicks, 0, 'below-threshold jitter must not fire');
  // Diagonal movement without vertical dominance is ignored (dy=70, dx=50, 70 <= 75).
  swipe(env.engine, target, 100, 600, 150, 530);
  assert.strictEqual(control.clicks, 0, 'diagonal swipe must not fire');
  // Deliberate upward swipe: dy=110, vertical-dominant, consumes touchmove and fires once.
  const counter = { value: 0 };
  swipe(env.engine, target, 100, 650, 112, 540, { counter });
  assert.strictEqual(control.clicks, 1, 'deliberate swipe should click existing Next control');
  assert.ok(counter.value > 0, 'touchmove should be consumed on watch player');
  assert.strictEqual(env.engine.isAdvancing(), true);
});

test('wheel threshold, gap reset and one advance per wheel burst', () => {
  const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep3') });
  const control = env.getControl();
  const target = eligibleTarget();
  env.arm();
  const c = { value: 0 };
  // Below threshold does not fire.
  let r = wheel(env.engine, target, 50, { counter: c });
  assert.strictEqual(r.fired, false);
  assert.strictEqual(control.clicks, 0);
  // Quiet gap resets the accumulator: 50 + 50 across a gap must not trigger.
  env.advance(300);
  r = wheel(env.engine, target, 50, { counter: c });
  assert.strictEqual(r.fired, false);
  assert.strictEqual(control.clicks, 0, 'accumulator must reset after quiet gap');
  // Same-gesture accumulation reaches 80px and fires once; trailing events in the burst are ignored.
  env.advance(300);
  r = wheel(env.engine, target, 30, { counter: c });
  assert.strictEqual(r.fired, false);
  assert.strictEqual(control.clicks, 0);
  r = wheel(env.engine, target, 30, { counter: c });
  assert.strictEqual(r.fired, false, '30 + 30 stays below the 80px threshold');
  assert.strictEqual(control.clicks, 0);
  r = wheel(env.engine, target, 30, { counter: c });
  assert.strictEqual(r.fired, true, 'third event reaches 90px accumulated');
  assert.strictEqual(control.clicks, 1);
  assert.strictEqual(env.engine.isAdvancing(), true);
  for (let i = 0; i < 6; i++) wheel(env.engine, target, 120, { counter: c });
  assert.strictEqual(control.clicks, 1, 'rapid trailing wheel events must not double-advance');
  assert.ok(c.value > 0, 'eligible scroll-down should be consumed on watch player');
  // Upward wheel never advances.
  const up = makeEnv({ start: 2000, control: fakeAnchor('/watch/ep4') });
  up.arm();
  wheel(up.engine, eligibleTarget(), -140);
  assert.strictEqual(up.getControl().clicks, 0, 'scroll up must not advance');
  // Ctrl+wheel (browser zoom) ignored.
  wheel(up.engine, eligibleTarget(), 140, { ctrlKey: true });
  assert.strictEqual(up.getControl().clicks, 0, 'ctrl+wheel must not advance');
});

test('one advance per fast flick and while navigation is in progress', () => {
  const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2') });
  const control = env.getControl();
  env.arm();
  const target = eligibleTarget();
  // Simulate a navigation that is started but has not unloaded the page yet.
  let navigations = 0;
  control.onClick = () => { navigations++; };
  swipe(env.engine, target, 100, 780, 100, 400);
  assert.strictEqual(navigations, 1);
  // Rapid repeated touches and wheel events while advancing are ignored.
  for (let i = 0; i < 4; i++) swipe(env.engine, target, 100, 780, 100, 380);
  for (let i = 0; i < 5; i++) wheel(env.engine, target, 160);
  assert.strictEqual(navigations, 1, 'only one advance per gesture / during load');
  assert.strictEqual(env.engine.isAdvancing(), true);
});

test('scrubber and player control exclusions (touch start and wheel target)', () => {
  const controls = [
    '#watchScrub', '.watchbottom', '.watchrail', '.watchtop', '#watchPlayBtn',
    '.wctl', '.railbtn', '#sheetMore', '#endCard', 'button', 'input', 'a',
  ];
  for (const marker of controls) {
    const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2') });
    const control = env.getControl();
    env.arm();
    const target = excludedTarget(marker);
    const counter = swipe(env.engine, target, 100, 780, 100, 400);
    assert.strictEqual(control.clicks, 0, 'touch swipe starting at ' + marker + ' must not advance');
    assert.strictEqual(counter.value, 0, 'excluded touch start must not consume/prevent default at ' + marker);
    const w = wheel(env.engine, target, 150);
    assert.strictEqual(control.clicks, 0, 'wheel over ' + marker + ' must not advance');
    assert.strictEqual(w.counter.value, 0, 'excluded wheel target must not be prevented at ' + marker);
  }
  // Starting on the video surface itself is allowed.
  const ok = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2') });
  ok.arm();
  swipe(ok.engine, eligibleTarget(), 100, 780, 100, 420);
  assert.strictEqual(ok.getControl().clicks, 1);
});

test('episode sheet / More dramas open and scrolling exclusions', () => {
  // Sheet open: eligible-looking target is ignored and not prevented while sheet is open.
  const openEnv = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2'), sheetOpen: true });
  openEnv.arm();
  const target = eligibleTarget();
  let c = swipe(openEnv.engine, target, 100, 780, 100, 420);
  assert.strictEqual(openEnv.getControl().clicks, 0, 'swipe while Episodes sheet open must not advance');
  assert.strictEqual(c.value, 0, 'sheet-open gestures must not be intercepted');
  let w = wheel(openEnv.engine, target, 200);
  assert.strictEqual(openEnv.getControl().clicks, 0, 'wheel while Episodes sheet open must not advance');
  assert.strictEqual(w.counter.value, 0, 'sheet-open wheel must not be prevented');
  // Sheet scrolling target (episode list / More dramas) is excluded even if sheet state flips mid-gesture.
  const sheetTarget = excludedTarget('#episodeSheet');
  for (const marker of ['#episodeSheet', '#sheetMore', '#episodeBackdrop']) {
    const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2') });
    env.arm();
    const excluded = excludedTarget(marker);
    swipe(env.engine, excluded, 100, 700, 100, 450);
    wheel(env.engine, excluded, 180);
    assert.strictEqual(env.getControl().clicks, 0, marker + ' scroll must not advance');
  }
  // A gesture started on the video is cancelled if the sheet opens before touchend.
  const midEnv = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2') });
  midEnv.arm();
  midEnv.engine.handleTouchStart(touchStart(target, 100, 700, 1));
  midEnv.engine.handleTouchMove(touchMove(target, 100, 600, 1));
  midEnv.sheetState.open = true;
  midEnv.engine.handleTouchEnd(touchEnd(target, 100, 450, 1));
  assert.strictEqual(midEnv.getControl().clicks, 0, 'sheet opened mid-gesture must cancel advance');
  // End card overlay is excluded while open.
  const endEnv = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2'), overlayOpen: true });
  endEnv.arm();
  swipe(endEnv.engine, target, 100, 780, 100, 420);
  wheel(endEnv.engine, target, 180);
  assert.strictEqual(endEnv.getControl().clicks, 0, 'gesture while end card open must not advance');
});

test('scroll up / swipe down goes to the previous episode, one change per gesture', () => {
  const target = eligibleTarget();
  // Wheel up triggers Prev once; the rest of the burst and a reversed wheel are ignored.
  const prev1 = fakeAnchor('/watch/ep1');
  const next1 = fakeAnchor('/watch/ep3');
  const env = makeEnv({ start: 1000, control: next1, getPrevControl: () => prev1 });
  env.arm();
  let r = wheel(env.engine, target, -150);
  assert.strictEqual(r.fired, true, 'wheel up should trigger Prev');
  assert.strictEqual(prev1.clicks, 1);
  assert.strictEqual(next1.clicks, 0);
  for (let i = 0; i < 4; i++) wheel(env.engine, target, -150);
  assert.strictEqual(prev1.clicks, 1, 'one change per wheel gesture');
  r = wheel(env.engine, target, 150);
  assert.strictEqual(r.fired, false, 'reversed wheel within one gesture must not fire Next');
  assert.strictEqual(next1.clicks, 0);
  // Swipe down triggers Prev (fresh page env, as a real navigation would give).
  const prev2 = fakeAnchor('/watch/ep1');
  const env2 = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep3'), getPrevControl: () => prev2 });
  env2.arm();
  swipe(env2.engine, target, 100, 400, 100, 700);
  assert.strictEqual(prev2.clicks, 1, 'swipe down should click Prev');
  // Swipe up triggers Next (fresh page env).
  const next2 = fakeAnchor('/watch/ep3');
  const env3 = makeEnv({ start: 1000, control: next2, getPrevControl: () => fakeAnchor('/watch/ep1') });
  env3.arm();
  swipe(env3.engine, target, 100, 700, 100, 400);
  assert.strictEqual(next2.clicks, 1, 'swipe up should click Next');
});

test('episode 1 has no Prev control and scroll up stays put', () => {
  const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2'), getPrevControl: () => null });
  env.arm();
  const target = eligibleTarget();
  wheel(env.engine, target, -150);
  wheel(env.engine, target, -150);
  swipe(env.engine, target, 100, 400, 100, 700);
  assert.strictEqual(env.getControl().clicks, 0, 'episode 1 scroll up must not change episode');
  assert.strictEqual(env.engine.isAdvancing(), false, 'no Prev control should leave the engine idle');
});

test('last episode has no Next control and never wraps to episode 1', () => {
  const env = makeEnv({ start: 1000, control: null });
  env.arm();
  const target = eligibleTarget();
  swipe(env.engine, target, 100, 780, 100, 400);
  swipe(env.engine, target, 100, 780, 100, 400);
  wheel(env.engine, target, 150);
  wheel(env.engine, target, 150);
  assert.strictEqual(env.getControl(), null);
  assert.strictEqual(env.engine.isAdvancing(), false, 'no Next control should remain on last episode');
});

test('paid/locked next reuses existing locked Next button and never navigates to paid media', () => {
  const controlState = { sheetOpen: false, note: '' };
  // Model the locked Next button: no anchor, no /watch/ or /s/v/ paid href at all.
  const locked = fakeLockedButton(2, controlState);
  locked.click = function () {
    locked.clicks++;
    controlState.sheetOpen = true;
    controlState.note = 'Episode ' + locked.dataset.lockedNext + ' is paid/locked and skipped.';
  };
  const env = makeEnv({ start: 1000, control: locked });
  env.arm();
  const target = eligibleTarget();
  // Swipe on episode 1 where episode 2 is paid: triggers the existing locked Next click.
  swipe(env.engine, target, 100, 780, 100, 400);
  assert.strictEqual(locked.clicks, 1, 'locked Next control should be clicked once');
  assert.strictEqual(controlState.sheetOpen, true, 'locked Next opens the episodes sheet like manual Next');
  assert.strictEqual(controlState.note, 'Episode 2 is paid/locked and skipped.');
  assert.strictEqual(locked.getAttribute, undefined, 'locked control must not be an anchor with paid watch URL');
  // Further gestures while sheet is open are ignored (no repeat click, no streaming).
  swipe(env.engine, target, 100, 780, 100, 400);
  wheel(env.engine, target, 150);
  assert.strictEqual(locked.clicks, 1);
  // Close sheet and wait out the cooldown: gesture can use Next again, still the locked control only.
  controlState.sheetOpen = false;
  env.advance(500);
  env.flushTimers();
  assert.strictEqual(env.engine.isAdvancing(), false);
  swipe(env.engine, target, 100, 780, 100, 400);
  assert.strictEqual(locked.clicks, 2);
  assert.strictEqual(controlState.note, 'Episode 2 is paid/locked and skipped.');
});

test('gesture source has no animations / hover-only gating and excludes controls', () => {
  const block = match[1];
  for (const want of [
    'ARM_DELAY_MS', 'SWIPE_MIN_PX', 'WHEEL_THRESHOLD_PX', 'WHEEL_GESTURE_GAP_MS',
    '#watchScrub', '.watchbottom', '.watchrail', '#episodeSheet', '#sheetMore', '#endCard',
    'getNextControl', 'getPrevControl', 'control.click()', 'touchstart', 'touchmove', 'touchend', 'wheel',
  ]) {
    assert.ok(block.includes(want), 'gesture block missing ' + want);
  }
  for (const banned of ['scrollIntoView', "behavior: 'smooth'", 'requestAnimationFrame', '@media', 'hover:hover']) {
    assert.ok(!block.includes(banned), 'gesture block should not force animation/hover: ' + banned);
  }
});

test('touch cancel clears the swipe preview', () => {
  const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2') });
  env.arm();
  const target = eligibleTarget();
  env.engine.handleTouchStart(touchStart(target, 100, 600));
  env.engine.handleTouchMove(touchMove(target, 100, 540));
  assert.ok(env.previews.some((p) => p[0] === 'next'), 'preview shown during a half swipe');
  env.engine.handleTouchCancel();
  assert.deepStrictEqual(env.previews[env.previews.length - 1], [null, 0], 'cancel must clear the preview');
});

test('firefox line-mode wheel and sequential scroll with inertia absorption', () => {
  const env = makeEnv({ start: 1000, control: fakeAnchor('/watch/ep2'), getPrevControl: () => fakeAnchor('/watch/ep1') });
  env.arm();
  const target = eligibleTarget();
  // Firefox sends deltaMode === 1 with deltaY === 3 (~102px after x34 scaling).
  let r = wheel(env.engine, target, 3, { deltaMode: 1 });
  assert.strictEqual(r.fired, true, 'single Firefox line-mode wheel notch should trigger Next');
  assert.strictEqual(env.getControl().clicks, 1);

  // Swap completes: release() clears advancing but keeps consumed so inertia cannot double-skip.
  env.engine.release();
  const ep3 = fakeAnchor('/watch/ep3');
  env.setControl(ep3);
  for (let i = 0; i < 5; i++) {
    env.advance(20);
    r = wheel(env.engine, target, 120);
    assert.strictEqual(r.fired, false, 'inertia event within gap must not double-skip');
  }
  assert.strictEqual(ep3.clicks, 0);

  // After a >220ms quiet pause, scrolling down again advances to Ep 3.
  env.advance(250);
  r = wheel(env.engine, target, 120);
  assert.strictEqual(r.fired, true, 'next deliberate wheel gesture after quiet gap should advance');
  assert.strictEqual(ep3.clicks, 1);

  // Release and scroll back up after quiet pause -> triggers Prev once.
  const prev = fakeAnchor('/watch/ep2');
  const upEnv = makeEnv({ start: 2000, control: fakeAnchor('/watch/ep4'), getPrevControl: () => prev });
  upEnv.arm();
  r = wheel(upEnv.engine, target, -120);
  assert.strictEqual(r.fired, true, 'wheel up after quiet gap should trigger Prev');
  assert.strictEqual(prev.clicks, 1);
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
console.log('All ' + tests.length + ' watch gesture synthetic tests passed');
