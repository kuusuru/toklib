import assert from 'node:assert';
import { installPromptVisible, INSTALL_COOLDOWN_MS } from './lib.js';

const NOW = 1_700_000_000_000;
const cases = [
  [{ standalone: false, path: '/', dismissedAt: 0, now: NOW }, true, 'visible by default'],
  [{ standalone: true, path: '/', dismissedAt: 0, now: NOW }, false, 'hidden in standalone'],
  [{ standalone: false, path: '/watch/123', dismissedAt: 0, now: NOW }, false, 'hidden on /watch'],
  [{ standalone: false, path: '/watch', dismissedAt: 0, now: NOW }, true, '/watch without slash still shows (route is /watch/<id>)'],
  [{ standalone: false, path: '/', dismissedAt: NOW - 1000, now: NOW }, false, 'inside 14d cooldown'],
  [{ standalone: false, path: '/', dismissedAt: NOW - INSTALL_COOLDOWN_MS - 1, now: NOW }, true, 'cooldown expired'],
];
let failed = 0;
for (const [input, want, label] of cases) {
  const got = installPromptVisible(input);
  if (got === want) console.log('PASS ' + label);
  else { failed++; console.log('FAIL ' + label + ': got ' + got + ' want ' + want); }
}
assert.strictEqual(INSTALL_COOLDOWN_MS, 14 * 24 * 60 * 60 * 1000);
console.log(failed ? failed + ' install test(s) failed' : 'All install synthetic tests passed');
process.exit(failed ? 1 : 0);
