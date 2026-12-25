import assert from 'node:assert';
import { installPromptMode, installPromptVisible, INSTALL_COOLDOWN_MS, INSTALL_MIN_EPISODES } from './lib.js';

const NOW = 1_700_000_000_000;
const base = {
  standalone: false,
  installed: false,
  path: '/',
  signedIn: true,
  profileSelected: true,
  episodesWatched: 3,
  mode: 'native',
  dismissedAt: 0,
  now: NOW,
};
const cases = [
  [base, true, 'eligible Home session shows native prompt'],
  [{ ...base, mode: 'ios' }, true, 'eligible Home session on iOS shows Share steps'],
  [{ ...base, standalone: true }, false, 'hidden in standalone'],
  [{ ...base, installed: true }, false, 'hidden when installed'],
  [{ ...base, path: '/watch/123' }, false, 'hidden on /watch/123'],
  [{ ...base, path: '/watch' }, false, 'hidden on /watch'],
  [{ ...base, path: '/onboarding' }, false, 'hidden on /onboarding'],
  [{ ...base, path: '/discover' }, false, 'hidden on /discover'],
  [{ ...base, signedIn: false }, false, 'hidden when signed out'],
  [{ ...base, profileSelected: false }, false, 'hidden without profile selected'],
  [{ ...base, episodesWatched: 0 }, false, 'hidden at 0 watched episodes'],
  [{ ...base, episodesWatched: 2 }, false, 'hidden at 2 watched episodes'],
  [{ ...base, mode: 'none' }, false, 'hidden when browser cannot install'],
  [{ ...base, dismissedAt: NOW - 1000 }, false, 'inside 14d cooldown'],
  [{ ...base, dismissedAt: NOW - INSTALL_COOLDOWN_MS - 1 }, true, 'cooldown expired'],
];
let failed = 0;
for (const [input, want, label] of cases) {
  const got = installPromptVisible(input);
  if (got === want) console.log('PASS ' + label);
  else { failed++; console.log('FAIL ' + label + ': got ' + got + ' want ' + want); }
}
assert.strictEqual(installPromptMode({ platform: 'ios' }), 'ios');
assert.strictEqual(installPromptMode({ platform: 'android', promptAvailable: true }), 'native');
assert.strictEqual(installPromptMode({ platform: 'android', promptAvailable: false }), 'none');
assert.strictEqual(installPromptMode({ platform: 'other', promptAvailable: false }), 'none');
assert.strictEqual(installPromptMode({ platform: 'ios', standalone: true }), 'none');
assert.strictEqual(INSTALL_COOLDOWN_MS, 14 * 24 * 60 * 60 * 1000);
assert.strictEqual(INSTALL_MIN_EPISODES, 3);
console.log(failed ? failed + ' install test(s) failed' : 'All install synthetic tests passed');
process.exit(failed ? 1 : 0);
