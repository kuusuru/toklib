// Synthetic test for the early install capture in web/install.js: a fake window,
// no browser. Run by TestInstallCaptureNodeBehavior.
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const listeners = {};
const dispatched = [];
const sandbox = {
  Promise,
  Event: class { constructor(type) { this.type = type; } },
  window: {
    addEventListener(name, fn) { listeners[name] = fn; },
    dispatchEvent(ev) { dispatched.push(ev.type); },
  },
};
sandbox.window.window = sandbox.window;
vm.createContext(sandbox);
vm.runInContext(fs.readFileSync(path.join(__dirname, 'web', 'install.js'), 'utf8'), sandbox);

const api = sandbox.window.TokLibInstall;
assert.ok(api, 'TokLibInstall is exposed');
assert.strictEqual(api.available(), false, 'nothing captured yet');
assert.ok(listeners['beforeinstallprompt'], 'listens for beforeinstallprompt');
assert.ok(listeners['appinstalled'], 'listens for appinstalled');

let prevented = 0;
let prompted = 0;
const offer = (userChoice) => {
  listeners['beforeinstallprompt']({
    preventDefault() { prevented++; },
    prompt() { prompted++; },
    userChoice,
  });
};

offer(Promise.resolve({ outcome: 'accepted', platform: 'web' }));
assert.strictEqual(prevented, 1, 'Chrome mini info bar is suppressed');
assert.strictEqual(api.available(), true, 'the offer is kept');
assert.deepStrictEqual(dispatched, ['toklib:install'], 'the hub is told the offer arrived');

api.prompt().then((choice) => {
  assert.strictEqual(prompted, 1, 'the native prompt runs once');
  assert.strictEqual(choice, 'accepted', 'accepted outcome object resolves outcome string');
  assert.strictEqual(api.available(), false, 'a used offer is cleared');
  return api.prompt();
}).then((second) => {
  assert.strictEqual(second, null, 'a second prompt resolves without a native call');
  assert.strictEqual(prompted, 1, 'never re-prompts');
  offer(Promise.resolve({ outcome: 'dismissed', platform: '' }));
  return api.prompt();
}).then((dismissed) => {
  assert.strictEqual(dismissed, 'dismissed', 'dismissed outcome object resolves outcome string');
  offer(Promise.resolve('accepted'));
  return api.prompt();
}).then((legacy) => {
  assert.strictEqual(legacy, 'accepted', 'legacy string userChoice still resolves string');
  offer(Promise.resolve({ platform: 'web' }));
  return api.prompt();
}).then((malformed) => {
  assert.strictEqual(malformed, null, 'malformed userChoice resolves null');
  offer(Promise.reject(new Error('boom')));
  return api.prompt();
}).then((rejected) => {
  assert.strictEqual(rejected, null, 'rejected userChoice resolves null');
  offer(Promise.resolve({ outcome: 'accepted', platform: 'web' }));
  assert.strictEqual(api.available(), true, 'new offer is available before appinstalled');
  const before = dispatched.length;
  listeners['appinstalled']();
  assert.strictEqual(api.available(), false, 'installed clears the offer');
  assert.strictEqual(dispatched.length, before + 1, 'appinstalled notifies listeners');
  console.log('install capture synthetic tests passed');
}).catch((err) => {
  console.error(err);
  process.exit(1);
});
