import assert from 'node:assert';
import { featuredShelfOf } from './lib.js';

const item = (id) => ({ id, title: 'Drama ' + id, href: '/drama/' + id });
const cases = [
  ['absent key -> no rail', {}, null],
  ['null -> no rail', { featured: null }, null],
  ['empty items -> no rail', { featured: { name: 'Holiday', items: [] } }, null],
  ['items null -> no rail', { featured: { name: 'Holiday', items: null } }, null],
  ['items without ids -> no rail', { featured: { items: [{ title: 'x' }, null] } }, null],
  ['backend object renders', { featured: { name: 'Holiday Spotlight', slug: 'christmas', items: [item('1')] } }, 'Holiday Spotlight'],
  ['array shape renders', { featured: [item('1'), item('2')] }, 'Featured'],
  ['older key renders', { seasonal: { label: 'Winter', items: [item('1')] } }, 'Winter'],
  ['genre name is the subtitle', { genres: [{ slug: 'city', name: 'City' }], featured: { name: 'Big City Nights', slug: 'city', items: [item('1')] } }, 'Big City Nights'],
  ['label falls back to the genre', { genres: [{ slug: 'city', name: 'City' }], featured: { slug: 'city', items: [item('1')] } }, 'City'],
];
let failed = 0;
for (const [label, input, want] of cases) {
  const got = featuredShelfOf(input);
  const gotLabel = got ? got.label : null;
  if (gotLabel === want) console.log('PASS ' + label);
  else { failed++; console.log('FAIL ' + label + ': got ' + JSON.stringify(got) + ' want label ' + want); }
}
const dup = featuredShelfOf({ featured: { items: [item('1'), item('1'), item('2')] } });
assert.strictEqual(dup.items.length, 2, 'duplicate ids collapse to one card');
assert.strictEqual(featuredShelfOf({ featured: { slug: 'city', items: [item('1')] } }).slug, 'city', 'slug is kept for the Show all link');
assert.strictEqual(featuredShelfOf({ featured: [item('1')] }).slug, '', 'array shape has no slug');
console.log(failed ? failed + ' featured test(s) failed' : 'All featured shelf tests passed');
if (failed) process.exit(1);
