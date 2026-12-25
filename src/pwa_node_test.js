// Synthetic test for the pure decision helpers in web/pwa.js: a bare window, no DOM,
// no browser. Run by TestPWADecisionsNodeBehavior.
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const sandbox = { window: {}, console };
sandbox.window.window = sandbox.window;
vm.createContext(sandbox);
vm.runInContext(fs.readFileSync(path.join(__dirname, 'web', 'pwa.js'), 'utf8'), sandbox);

const api = sandbox.window.TokLibPWA;
assert.ok(api, 'TokLibPWA is exposed');
for (const fn of ['platform', 'installVisible', 'installMode', 'notifyGate']) {
  assert.strictEqual(typeof api[fn], 'function', fn + ' is a function');
}

// --- platform ---
assert.strictEqual(api.platform('Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)'), 'ios');
assert.strictEqual(api.platform('Mozilla/5.0 (iPad; CPU OS 16_0 like Mac OS X)'), 'ios');
assert.strictEqual(api.platform('Mozilla/5.0 (Linux; Android 14; Pixel 8)'), 'android');
assert.strictEqual(api.platform('Mozilla/5.0 (Windows NT 10.0; Win64; x64)'), 'other');
assert.strictEqual(api.platform(''), 'other');

// --- installVisible ---
const DAY = 24 * 60 * 60 * 1000;
const now = 1_000 * DAY;
assert.strictEqual(api.installVisible({ standalone: true, now }), false, 'installed app hides the offer');
assert.strictEqual(api.installVisible({ installed: true, now }), false, 'installed flag hides the offer');
assert.strictEqual(api.installVisible({ path: '/watch/123', now }), false, 'watch player hides the offer');
assert.strictEqual(api.installVisible({ path: '/discover', now }), true, 'public page shows the offer');
assert.strictEqual(api.installVisible({ dismissedAt: now - 2 * DAY, now }), false, 'dismiss inside cooldown hides it');
assert.strictEqual(api.installVisible({ dismissedAt: now - 15 * DAY, now }), true, 'dismiss past cooldown shows it again');
assert.strictEqual(api.installVisible({ dismissedAt: 0, now }), true, 'never dismissed shows it');
assert.strictEqual(api.INSTALL_COOLDOWN_MS, 14 * DAY, 'cooldown is 14 days');

// --- installMode ---
assert.strictEqual(api.installMode({ promptAvailable: true, platform: 'android' }), 'android-native');
assert.strictEqual(api.installMode({ promptAvailable: false, platform: 'android' }), 'android-manual');
assert.strictEqual(api.installMode({ platform: 'ios' }), 'ios');
assert.strictEqual(api.installMode({ platform: 'other' }), 'other');
assert.strictEqual(api.installMode({ promptAvailable: true, platform: 'ios' }), 'ios', 'iOS always gets the share steps');
assert.strictEqual(api.installMode({ promptAvailable: true, standalone: true }), 'none');
assert.strictEqual(api.installMode({ promptAvailable: true, installed: true }), 'none');

// --- notifyGate: opt-in only after install (standalone) ---
assert.strictEqual(api.notifyGate({ standalone: false }), 'not-installed');
assert.strictEqual(api.notifyGate({ standalone: true, shownThisRun: true }), 'already-offered');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'granted' }), 'granted');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'denied' }), 'blocked');
assert.strictEqual(api.notifyGate({ standalone: true, unsupported: true }), 'unsupported');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'default', now }), 'offer');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'default', dismissedAt: now - DAY, now }), 'dismissed');
assert.strictEqual(api.notifyGate({ standalone: true, permission: 'default', dismissedAt: now - 20 * DAY, now }), 'offer');

console.log('pwa decision synthetic tests passed');
