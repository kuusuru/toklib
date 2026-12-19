'use strict';
// Synthetic behaviour tests for the unavailable-episode panel (watch player).
// Extracts the self-contained factory from web/app.js so the exact production code runs in Node.
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appPath = path.join(__dirname, 'web', 'app.js');
const appSource = fs.readFileSync(appPath, 'utf8');
const match = appSource.match(/\/\/ WATCH_UNAVAIL_BEGIN\n([\s\S]*?)\/\/ WATCH_UNAVAIL_END/);
if (!match) throw new Error('WATCH_UNAVAIL markers missing from web/app.js');
const createWatchUnavailable = new Function(match[1] + '\nreturn createWatchUnavailable;')();

function fakeEl(sel) {
  const el = { sel, attrs: {}, children: [], listeners: {}, hidden: false, innerHTML: '', _qs: {} };
  el.setAttribute = (n, v) => { el.attrs[n] = String(v); };
  el.getAttribute = (n) => (n in el.attrs ? el.attrs[n] : null);
  el.removeAttribute = (n) => { delete el.attrs[n]; };
  el.addEventListener = (ev, fn) => { el.listeners[ev] = fn; };
  el.appendChild = (c) => { el.children.push(c); };
  el.querySelector = (s) => el._qs[s] || null;
  return el;
}

function makeEnv(opts) {
  opts = opts || {};
  const host = fakeEl('host');
  const video = { loads: 0, load() { this.loads++; } };
  const retry = fakeEl('retry');
  const next = fakeEl('next');
  next.hidden = true;
  const doc = {
    createElement: () => {
      const panel = fakeEl('panel');
      panel._qs['.unavailretry'] = retry;
      panel._qs['.unavailnext'] = next;
      return panel;
    },
  };
  const factory = createWatchUnavailable({
    host,
    video,
    doc,
    getNextHref: () => opts.next || '',
  });
  return { factory, host, video, retry, next };
}

// 1. show appends one panel, visible, with Next hidden when the episode has none.
{
  const env = makeEnv();
  env.factory.show();
  assert.strictEqual(env.host.children.length, 1, 'panel appended once');
  const panel = env.host.children[0];
  assert.strictEqual(panel.className, 'unavailpanel');
  assert.strictEqual(panel.getAttribute('role'), 'alert');
  assert.strictEqual(panel.hidden, false, 'panel visible');
  assert.strictEqual(env.next.hidden, true, 'next hidden without an href');
}

// 2. show twice reuses the same panel and never stacks a second one.
{
  const env = makeEnv();
  env.factory.show();
  env.factory.show();
  assert.strictEqual(env.host.children.length, 1, 'one panel only');
}

// 3. A Next episode link is wired when the episode has one.
{
  const env = makeEnv({ next: '/watch/7715280724953156888' });
  env.factory.show();
  assert.strictEqual(env.next.getAttribute('href'), '/watch/7715280724953156888');
  assert.strictEqual(env.next.hidden, false, 'next visible with an href');
}

// 4. Retry hides the panel and reloads the media.
{
  const env = makeEnv();
  env.factory.show();
  env.retry.listeners.click();
  assert.strictEqual(env.host.children[0].hidden, true, 'retry hides the panel');
  assert.strictEqual(env.video.loads, 1, 'retry reloads the video');
}

// 5. hide is safe before any show and after one.
{
  const env = makeEnv();
  env.factory.hide();
  env.factory.show();
  env.factory.hide();
  assert.strictEqual(env.host.children[0].hidden, true);
}

console.log('unavailable synthetic tests passed');
