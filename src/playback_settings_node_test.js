// Synthetic test for src/web/playback-settings.js (bare node sandbox, no DOM).
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const src = fs.readFileSync(path.join(__dirname, 'web', 'playback-settings.js'), 'utf8');
const sandbox = { window: {}, console };
sandbox.window.window = sandbox.window;
vm.createContext(sandbox);
vm.runInContext(src, sandbox);

const api = sandbox.window.TokLibPlayback;
assert.ok(api, 'TokLibPlayback is exposed');
assert.deepStrictEqual(Array.from(api.SHEET_SPEEDS), [0.75, 1, 1.25, 1.5, 2], 'sheet exposes 5 speed pills');
assert.strictEqual(api.SPEED_KEY, 'toklib:playbackSpeed');
assert.strictEqual(api.AUTOPLAY_KEY, 'toklib:continuous');

function makeStorage(initial) {
  const map = new Map(Object.entries(initial || {}));
  return {
    getItem(k) { return map.has(k) ? map.get(k) : null; },
    setItem(k, v) { map.set(k, String(v)); },
  };
}

// Speed validation and persistence
const s1 = makeStorage();
assert.strictEqual(api.getSpeed(s1), 1, 'default speed is 1');
assert.strictEqual(api.setSpeed(1.5, s1), 1.5, 'stores 1.5');
assert.strictEqual(api.getSpeed(s1), 1.5, 'reads back 1.5');
assert.strictEqual(api.setSpeed(99, s1), 1, 'rejects invalid speed');
assert.strictEqual(api.getSpeed(s1), 1, 'invalid falls back to 1');
assert.strictEqual(api.formatSpeed(1), '1x');
assert.strictEqual(api.formatSpeed(1.25), '1.25x');

// Autoplay uses shared toklib:continuous key
const s2 = makeStorage();
assert.strictEqual(api.getAutoplay(s2, true), true, 'default true');
assert.strictEqual(api.getAutoplay(s2, false), false, 'respects server default false');
api.setAutoplay(false, s2);
assert.strictEqual(s2.getItem('toklib:continuous'), '0');
assert.strictEqual(api.getAutoplay(s2, true), false, 'persisted false wins over default true');
api.setAutoplay(true, s2);
assert.strictEqual(s2.getItem('toklib:continuous'), '1');
assert.strictEqual(api.getAutoplay(s2, false), true, 'persisted true wins over default false');

// Ensure no fake subtitle/caption toggle exists in the sheet implementation.
assert.ok(!/subtitle|caption/i.test(src), 'playback-settings.js must not include fake subtitles/captions');

console.log('playback settings synthetic tests passed');
