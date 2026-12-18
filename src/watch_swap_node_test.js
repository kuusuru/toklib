'use strict';
// Synthetic behaviour tests for the in-place episode swap (watch player).
// Extracts the self-contained factory from web/app.js so the exact production code runs in Node.
const fs = require('fs');
const path = require('path');
const assert = require('assert');

const appPath = path.join(__dirname, 'web', 'app.js');
const appSource = fs.readFileSync(appPath, 'utf8');
const match = appSource.match(/\/\/ WATCH_SWAP_BEGIN\n([\s\S]*?)\/\/ WATCH_SWAP_END/);
if (!match) throw new Error('WATCH_SWAP markers missing from web/app.js');
const createWatchSwap = new Function(match[1] + '\nreturn createWatchSwap;')();

function fakeEl(selector) {
  const el = {
    selector,
    attrs: {},
    innerHTML: '',
    textContent: '',
    classes: new Set(),
  };
  el.classList = {
    add: (c) => el.classes.add(c),
    remove: (c) => el.classes.delete(c),
    contains: (c) => el.classes.has(c),
  };
  el.setAttribute = (n, v) => { el.attrs[n] = String(v); };
  el.getAttribute = (n) => (n in el.attrs ? el.attrs[n] : null);
  el.removeAttribute = (n) => { delete el.attrs[n]; };
  return el;
}
function makeDoc(spec) {
  const byId = {};
  const bySel = {};
  for (const [kind, sel, el] of spec) {
    if (kind === 'id') byId[sel] = el;
    else bySel[sel] = el;
  }
  return {
    getElementById: (id) => byId[id] || null,
    querySelector: (sel) => bySel[sel] || null,
  };
}

function makeEnv(opts) {
  opts = opts || {};
  const timers = [];
  const pushes = [];
  const fails = [];
  const swaps = [];
  const fetches = [];
  const loc = { href: 'KEEP' };
  const video = fakeEl('video');
  video._el = video;
  video.paused = false;
  video.ended = false;
  const root = fakeEl('root');
  root._el = root;
  root.setAttribute('data-id', opts.id || '7715280724953156881');
  root.setAttribute('data-episode', opts.episode || '3');
  const rail = fakeEl('.watchrail');
  rail._el = rail;
  const endCard = fakeEl('#endCard');
  endCard._el = endCard;
  const topStrong = fakeEl('top');
  topStrong._el = topStrong;
  const topSmall = fakeEl('small');
  topSmall._el = topSmall;
  const note = fakeEl('note');
  note._el = note;
  const list = fakeEl('list');
  list._el = list;
  root.querySelector = (sel) => ({ '.watchrail': rail, '#endCard': endCard, '.watchtoptext strong': topStrong, '.watchtoptext small': topSmall, '.watchnote': note, '#episodeList': list }[sel] || null);
  const spin = fakeEl('spin');
  spin._el = spin;
  spin.hidden = true;
  const engine = createWatchSwap({
    root,
    video,
    stage: fakeEl('stage'),
    fetchPage: (u, i) => {
      fetches.push(u);
      if (opts.fetch) return opts.fetch(u, i);
      return Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve(opts.html || '<html></html>') });
    },
    parse: opts.parse,
    schedule: (fn, ms) => { timers.push({ at: ms, fn, cancelled: false }); return timers.length; },
    cancel: (id) => { if (timers[id - 1]) timers[id - 1].cancelled = true; },
    reducedMotion: opts.reducedMotion || (() => false),
    onSwap: (info) => { swaps.push(info); },
    onFail: (t) => { fails.push(t); },
    push: (href) => { pushes.push(href); },
    getSpinner: () => spin,
    getLiveList: () => list,
  });
  return {
    engine, root, video, rail, endCard, topStrong, topSmall, note, list, spin,
    pushes, fails, swaps, fetches, loc, timers,
    flush() { for (const t of timers) if (!t.cancelled) { t.cancelled = true; t.fn(); } },
  };
}

function freshDoc(episode, id) {
  const freshRoot = fakeEl('freshRoot');
  freshRoot._el = freshRoot;
  freshRoot.setAttribute('data-id', id);
  freshRoot.setAttribute('data-episode', String(episode));
  freshRoot.setAttribute('data-prev-href', '/watch/7715280724953156880');
  freshRoot.setAttribute('data-start-ms', '0');
  freshRoot.setAttribute('data-duration', '273');
  const freshVideo = fakeEl('fv');
  freshVideo._el = freshVideo;
  freshVideo.setAttribute('src', '/s/v/' + id);
  freshVideo.setAttribute('poster', '/s/c/' + id);
  freshRoot.querySelector = (sel) => (sel === 'video' ? freshVideo : null);
  const freshRail = fakeEl('frail');
  freshRail._el = freshRail;
  freshRail.innerHTML = '<a class="railbtn" href="/watch/7715280724953156884" data-act="next">Next</a>';
  freshRoot.querySelector = (sel) => (sel === 'video' ? freshVideo : sel === '.watchrail' ? freshRail : null);
  const freshEnd = fakeEl('fend');
  freshEnd._el = freshEnd;
  freshEnd.innerHTML = '<a class="bigplay" href="/watch/7715280724953156884">Next episode</a>';
  const freshList = fakeEl('flist');
  freshList._el = freshList;
  freshList.innerHTML = '<a class="epbtn" href="/watch/7715280724953156884">4</a>';
  const fTop = fakeEl('ft');
  fTop._el = fTop;
  fTop.textContent = 'New title';
  const fSmall = fakeEl('fs');
  fSmall._el = fSmall;
  fSmall.textContent = 'Episode 4';
  const fNote = fakeEl('fn');
  fNote._el = fNote;
  fNote.textContent = 'Episode 4 / 116';
  return makeDoc([
    ['id', 'watchRoot', freshRoot],
    ['id', 'endCard', freshEnd],
    ['id', 'episodeList', freshList],
    ['sel', '.watchtoptext strong', fTop],
    ['sel', '.watchtoptext small', fSmall],
    ['sel', '.watchnote', fNote],
  ]);
}

const tests = [];
function test(name, fn) { tests.push([name, fn]); }

test('swap updates the live player in place and pushes the URL', async () => {
  const env = makeEnv({ html: '<html></html>', parse: () => freshDoc(4, '7715280724953156882') });
  const r = await env.engine.swap('/watch/7715280724953156882');
  assert.strictEqual(r, true);
  assert.deepStrictEqual(env.fetches, ['/watch/7715280724953156882'], 'fetches the target page once');
  assert.deepStrictEqual(env.pushes, ['/watch/7715280724953156882'], 'pushState targets the new episode URL');
  assert.strictEqual(env.swaps.length, 1);
  assert.strictEqual(env.swaps[0].id, '7715280724953156882', 'onSwap reports the new episode id');
  assert.strictEqual(env.swaps[0].episode, 4);
  assert.strictEqual(env.video.getAttribute('src'), '/s/v/7715280724953156882', 'video src swapped in place');
  assert.strictEqual(env.video.getAttribute('poster'), '/s/c/7715280724953156882');
  assert.strictEqual(env.root.getAttribute('data-episode'), '4');
  assert.strictEqual(env.rail.innerHTML, '<a class="railbtn" href="/watch/7715280724953156884" data-act="next">Next</a>', 'rail markup replaced');
  assert.strictEqual(env.endCard.innerHTML, '<a class="bigplay" href="/watch/7715280724953156884">Next episode</a>');
  assert.strictEqual(env.list.innerHTML, '<a class="epbtn" href="/watch/7715280724953156884">4</a>');
  assert.strictEqual(env.topStrong.textContent, 'New title');
  assert.strictEqual(env.loc.href, 'KEEP', 'no full navigation: same document');
});

test('same episode, busy guard and popstate behaviour', async () => {
  const env = makeEnv({ parse: () => freshDoc(4, '7715280724953156882') });
  const same = await env.engine.swap('/watch/7715280724953156881');
  assert.strictEqual(same, false, 'same episode is a no-op');
  assert.strictEqual(env.fetches.length, 0);
  // popstate swap does not push again.
  const popped = await env.engine.swap('/watch/7715280724953156882', { pop: true });
  assert.strictEqual(popped, true);
  assert.deepStrictEqual(env.pushes, [], 'pop swap must not pushState');
  // busy: a second swap while one is in flight is ignored.
  let release;
  const slow = makeEnv({ fetch: () => new Promise((res) => { release = () => res({ ok: true, status: 200, text: () => Promise.resolve('<html></html>') }); }), parse: () => freshDoc(4, '7715280724953156882') });
  const p1 = slow.engine.swap('/watch/7715280724953156882');
  const p2 = slow.engine.swap('/watch/7715280724953156883');
  assert.strictEqual(await p2, false, 'concurrent swap ignored while busy');
  release();
  assert.strictEqual(await p1, true);
});

test('fetch failure falls back to a full navigation and reports the target', async () => {
  const env = makeEnv({ fetch: () => Promise.resolve({ ok: false, status: 500, text: () => Promise.resolve('') }) });
  const r = await env.engine.swap('/watch/7715280724953156882');
  assert.strictEqual(r, false);
  assert.deepStrictEqual(env.fails, ['/watch/7715280724953156882']);
});

test('reduced motion skips the crossfade; normal motion fades and the spinner waits 300 ms', async () => {
  const calm = makeEnv({ reducedMotion: () => true, parse: () => freshDoc(4, '7715280724953156882') });
  await calm.engine.swap('/watch/7715280724953156882');
  assert.strictEqual(calm.video.classList.contains('fading'), false, 'reduced motion must not crossfade');
  const busy = makeEnv({ parse: () => freshDoc(4, '7715280724953156882') });
  const p = busy.engine.swap('/watch/7715280724953156882');
  const spinTimer = busy.timers.find((t) => t.at === 300);
  assert.ok(spinTimer, 'spinner scheduled at the 300 ms threshold');
  await p;
  busy.flush();
  assert.strictEqual(busy.spin.hidden, true, 'spinner hidden once the swap settles');
  assert.strictEqual(busy.video.classList.contains('fading'), false, 'crossfade released after the fade window');
});

let failed = 0;
const queue = [];
for (const [name, fn] of tests) queue.push(async () => {
  try {
    await fn();
    console.log('PASS ' + name);
  } catch (err) {
    failed++;
    console.log('FAIL ' + name);
    console.log(String(err && err.stack || err).split('\n').slice(0, 4).join('\n'));
  }
});
(async () => {
  for (const run of queue) await run();
  if (failed) {
    console.log(failed + ' swap test(s) failed');
    process.exit(1);
  }
  console.log('All ' + tests.length + ' swap synthetic tests passed');
})();
