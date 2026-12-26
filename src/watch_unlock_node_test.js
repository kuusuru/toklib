'use strict';
// Synthetic behaviour tests for the iOS autoplay prime (watch player unlock).
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appPath = path.join(__dirname, 'web', 'app.js');
const appSource = fs.readFileSync(appPath, 'utf8');
const match = appSource.match(/\/\/ WATCH_UNLOCK_BEGIN\n([\s\S]*?)\/\/ WATCH_UNLOCK_END/);
if (!match) throw new Error('WATCH_UNLOCK markers missing from web/app.js');
const createWatchUnlock = new Function(match[1] + '\nreturn createWatchUnlock;')();

function fakeEl(name, src) {
  return {
    name, muted: false, plays: 0, pauses: 0, attrs: src ? { src } : {}, currentSrc: src || '',
    getAttribute(n) { return n in this.attrs ? this.attrs[n] : null; },
    play() { this.plays++; return Promise.resolve(); },
    pause() { this.pauses++; },
  };
}

const tests = [];
function test(name, fn) { tests.push([name, fn]); }

test('unlock primes only src-bearing elements, exactly once', async () => {
  const active = fakeEl('active', '/s/v/1');
  const standby = fakeEl('standby'); // no src yet
  const unlock = createWatchUnlock({ getElements: () => [active, standby] });
  assert.strictEqual(unlock.unlock(), true);
  assert.strictEqual(unlock.unlock(), false, 'double tap primes once');
  assert.strictEqual(active.plays, 1);
  assert.strictEqual(standby.plays, 0, 'src-less standby untouched');
  await Promise.resolve();
  assert.strictEqual(active.muted, false, 'original mute state restored');
  assert.strictEqual(active.pauses, 1, 'primed then paused once');
});

test('unlock leaves an already-playing element untouched', async () => {
  const active = fakeEl('active', '/s/v/1');
  active.paused = false;
  const standby = fakeEl('standby', '/s/v/2');
  standby.paused = true;
  const unlock = createWatchUnlock({ getElements: () => [active, standby] });
  assert.strictEqual(unlock.unlock(), true);
  assert.strictEqual(active.plays, 0, 'playing element must not be re-played');
  assert.strictEqual(active.pauses, 0, 'playing element must not be paused');
  assert.strictEqual(active.muted, false, 'playing element mute untouched');
  assert.strictEqual(standby.plays, 1, 'paused standby still primed');
  await Promise.resolve();
  assert.strictEqual(standby.pauses, 1, 'paused standby paused after prime');
});

(async () => {
  let failed = 0;
  for (const [name, fn] of tests) {
    try { await fn(); console.log('PASS ' + name); }
    catch (err) { failed++; console.log('FAIL ' + name); console.log(String((err && err.stack) || err).split('\n').slice(0, 4).join('\n')); }
  }
  console.log(failed ? failed + ' unlock test(s) failed' : 'All unlock synthetic tests passed');
  process.exit(failed ? 1 : 0);
})();
