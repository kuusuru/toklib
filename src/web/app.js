(() => {
  'use strict';
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));
  // The install offer is captured by /static/install.js, loaded in <head> before
  // this file, so a beforeinstallprompt that fires early is never lost.
  // Creator/account surfaces exist only on the token-gated admin page.
  const ADMIN = document.body.dataset.admin === '1';

  if ('serviceWorker' in navigator) {
    navigator.serviceWorker.register('/sw.js', { updateViaCache: 'none' })
      .then((reg) => { reg.update().catch(() => {}); })
      .catch(() => {});
    // A new worker taking control means a deploy finished: reload once so an installed PWA
    // or an open tab drops the old bundle at once. The timestamp guard makes it at most one
    // reload per version bump, never a loop.
    const SW_RELOAD_KEY = 'toklibSwReloadAt';
    let swReloading = false;
    navigator.serviceWorker.addEventListener('controllerchange', () => {
      if (swReloading) return;
      const now = Date.now();
      let last = 0;
      try { last = Number(sessionStorage.getItem(SW_RELOAD_KEY)) || 0; } catch (_) {}
      if (now - last < 30000) return;
      swReloading = true;
      try { sessionStorage.setItem(SW_RELOAD_KEY, String(now)); } catch (_) {}
      location.reload();
    });
  }

  $$('form.paste').forEach((form) => {
    form.addEventListener('submit', () => {
      const btn = form.querySelector('button[type="submit"]');
      if (!btn || btn.disabled) return;
      btn.disabled = true;
      btn.textContent = 'Opening…';
      form.setAttribute('aria-busy', 'true');
    });
  });

  const drawer = $('#drawer');
  const openDrawer = (open) => {
    if (!drawer) return;
    drawer.hidden = !open;
    if (open) loadLibrary();
  };
  const menuBtn = $('#menuBtn');
  if (menuBtn) menuBtn.addEventListener('click', () => openDrawer(!!(drawer && drawer.hidden)));
  const closeBtn = $('#closeDrawer');
  if (closeBtn) closeBtn.addEventListener('click', () => openDrawer(false));

  async function api(path, opts) {
    const r = await fetch(path, opts);
    if (!r.ok) {
      const e = new Error('request failed');
      e.status = r.status;
      throw e;
    }
    return r.json();
  }

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }

  function fmtTime(ms) {
    const s = Math.max(0, Math.floor(ms / 1000));
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  }

  async function loadLibrary() {
    const cont = $('#continueList');
    const marks = $('#bookmarkList');
    if (!cont || !marks) return;
    let data;
    try { data = await api('/api/library'); } catch { return; }
    cont.textContent = '';
    const rows = data.continue || [];
    if (!rows.length) cont.append(el('li', 'muted', 'Nothing yet. Tap play on a video and it shows here.'));
    for (const r of rows) {
      if (!/^[0-9]{5,25}$/.test(r.video_id || '')) continue;
      const li = el('li');
      const a = el('a');
      a.href = `/resolve?url=${encodeURIComponent(r.video_id)}&t=${Number(r.position_ms) || 0}`;
      const img = el('img');
      img.src = `/s/c/${r.video_id}`;
      img.alt = '';
      img.loading = 'lazy';
      const box = el('span', 't');
      const total = r.episode_total || 0;
      const epLabel = r.part ? `Ep ${r.part}${total ? ` of ${total}` : ''}` : 'Resume episode';
      const pct = r.duration_ms && r.position_ms ? Math.min(100, Math.round(r.position_ms * 100 / r.duration_ms)) : 0;
      box.append(
        el('strong', '', r.title || 'Episode'),
        el('small', '', `${epLabel} · ${fmtTime(r.position_ms)}${r.caption ? ' · ' + r.caption : ''}`)
      );
      const fill = el('i');
      fill.style.width = pct + '%';
      const bar = el('span', 'contbar');
      bar.append(fill);
      box.append(bar);
      a.append(img, box);
      li.append(a);
      cont.append(li);
    }
    marks.textContent = '';
    const bms = data.bookmarks || [];
    if (!bms.length) marks.append(el('li', 'muted', 'No saved creators or dramas yet.'));
    for (const b of bms) {
      const li = el('li');
      const a = el('a');
      if (b.kind === 'series' && /^s_[a-f0-9]{10}$/.test(b.key || '')) {
        a.href = `/series/${b.key}`;
      } else if (b.kind === 'drama' && /^[0-9]{5,25}$/.test(b.key || '')) {
        a.href = `/drama/${b.key}`;
      } else if (b.kind === 'creator' && /^[A-Za-z0-9_.]{1,64}$/.test(b.key || '')) {
        a.href = `/resolve?url=${encodeURIComponent('@' + b.key)}`;
      } else {
        continue;
      }
      const box = el('span', 't');
      box.append(
        el('strong', '', String(b.label || b.key)),
        el('small', '', b.kind === 'drama' ? (b.subtitle || 'Saved drama') : b.kind === 'series' ? 'Drama queue' : '@' + b.key)
      );
      a.append(box);
      li.append(a);
      marks.append(li);
    }
  }

  const qrImg = $('#qrImg');
  if (qrImg) {
    let ticks = 0;
    let qrFails = 0;
    let qrNext = 8;
    qrImg.addEventListener('error', () => {
      qrFails++;
      qrNext = Math.min(120, 8 * qrFails);
      const msg = $('#loginMsg');
      if (msg) msg.textContent = 'Could not refresh the QR code, retrying in ' + qrNext + 's…';
    });
    qrImg.addEventListener('load', () => {
      qrFails = 0;
      qrNext = 8;
      const msg = $('#loginMsg');
      if (msg) msg.textContent = 'Waiting for scan…';
    });
    const pollLogin = async () => {
      try {
        const j = await api('/admin/api/login/status');
        if (j.state === 'active') {
          const box = $('#qrBox');
          if (box) box.hidden = true;
          const msg = $('#loginMsg');
          if (msg) msg.textContent = 'Signed in. Opening your feed…';
          setTimeout(() => { location.href = '/admin/feed'; }, 900);
          return;
        }
        const badge = $('#loginBadge');
        if (badge && j.label) badge.textContent = j.label;
        const msg = $('#loginMsg');
        if (msg && j.notice === 'scanned') {
          msg.textContent = 'QR code scanned — confirm in your TikTok app…';
        } else if (msg && j.notice === 'stale') {
          msg.textContent = 'That approval did not complete. Getting a fresh QR code…';
          qrImg.src = '/admin/login/qr.png?t=' + Date.now();
        }
      } catch {}
      ticks++;
      if (ticks >= qrNext) {
        ticks = 0;
        if (!qrImg.complete || qrImg.naturalWidth === 0) qrImg.src = '/admin/login/qr.png?t=' + Date.now();
      }
      if (ticks > 0 && ticks % 50 === 0) qrImg.src = '/admin/login/qr.png?t=' + Date.now();
      setTimeout(pollLogin, 2000);
    };
    setTimeout(pollLogin, 1500);
  }

  const pwLogin = $('#pwLogin');
  if (pwLogin) {
    const pwMsg = $('#pwMsg');
    const pwCodeForm = $('#pwCodeForm');
    const pwCode = $('#pwCode');
    const pwForm = $('#pwForm');
    const pwReset = $('#pwReset');
    let pwBusy = false;
    let pwResetMode = false;
    const setPwMsg = (t) => { if (pwMsg) pwMsg.textContent = t || ''; };
    const postPw = async (body) => {
      pwBusy = true;
      pwLogin.disabled = true;
      setPwMsg('Asking TikTok to sign in…');
      try {
        const res = await fetch('/admin/api/login/password', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        });
        const j = await res.json().catch(() => ({}));
        if (j.logged_in || j.state === 'active' || (j.ok && !j.step)) {
          setPwMsg('Signed in. Opening your feed…');
          const box = $('#qrBox');
          if (box) box.hidden = true;
          const msg = $('#loginMsg');
          if (msg) msg.textContent = 'Signed in. Opening your feed…';
          setTimeout(() => { location.href = '/admin/feed'; }, 700);
          return;
        }
        if (j.step === 'code' || j.step === 'code_sent') {
          if (pwCodeForm) pwCodeForm.hidden = false;
          setPwMsg(j.message || 'Enter the verification code TikTok sent you.');
          if (pwCode) pwCode.focus();
          return;
        }
        setPwMsg(j.message || j.error || 'TikTok did not complete the sign-in. Try again or use the QR code.');
      } catch {
        setPwMsg('Could not reach sign-in. Try again.');
      } finally {
        pwBusy = false;
        pwLogin.disabled = false;
      }
    };
    if (!pwForm) {
      pwLogin.addEventListener('click', () => { if (!pwBusy) postPw({}); });
    } else {
      pwForm.addEventListener('submit', (e) => {
        e.preventDefault();
        if (pwBusy) return;
        pwResetMode = false;
        const u = $('#pwUser');
        const p = $('#pwPass');
        postPw({ username: u ? u.value.trim() : '', password: p ? p.value : '' });
      });
    }
    if (pwReset) {
      pwReset.addEventListener('click', () => {
        if (pwBusy) return;
        pwResetMode = true;
        postPw({ reset: true });
      });
    }
    if (pwCodeForm) {
      pwCodeForm.addEventListener('submit', (e) => {
        e.preventDefault();
        if (pwBusy) return;
        const body = { code: pwCode ? pwCode.value.trim() : '' };
        if (pwResetMode) body.reset = true;
        else {
          const u = $('#pwUser');
          const p = $('#pwPass');
          body.username = u ? u.value.trim() : '';
          body.password = p ? p.value : '';
        }
        postPw(body);
      });
    }
  }

  if ($('#pasteInput')) $('#pasteInput').focus({ preventScroll: true });
  window.__toklibCore = { $, $$, api, el, fmtTime, flash, shareCurrent, loadLibrary };

  function flash(msg) {
    let t = document.getElementById('appToast');
    if (!t) {
      t = el('p', 'apptoast');
      t.id = 'appToast';
      t.setAttribute('role', 'status');
      t.setAttribute('aria-live', 'polite');
      document.body.append(t);
    }
    t.textContent = msg || '';
    t.hidden = !msg;
    clearTimeout(flash.timer);
    if (msg) flash.timer = setTimeout(() => { t.hidden = true; }, 2600);
  }

  async function shareCurrent(title) {
    const url = location.href;
    if (navigator.share) {
      try {
        await navigator.share({ title: title || document.title, url });
        return;
      } catch (e) {
        if (e && e.name === 'AbortError') return;
      }
    }
    let copied = false;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(url);
        copied = true;
      }
    } catch {}
    if (!copied) {
      // Older or locked-down browsers have no clipboard API: copy through a
      // throwaway selection so Share still ends in a visible result.
      try {
        const ta = el('textarea', '', url);
        ta.value = url;
        ta.setAttribute('readonly', '');
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.append(ta);
        ta.select();
        copied = document.execCommand('copy');
        ta.remove();
      } catch { copied = false; }
    }
    flash(copied ? 'Link copied to clipboard' : 'Could not share right now.');
  }

  async function toggleBookmark(btn) {
    const kind = btn.dataset.kind || '', key = btn.dataset.key || '';
    if (!kind || !key) return;
    try {
      const res = await api('/api/bookmark', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ kind, key, label: btn.dataset.label || '', subtitle: btn.dataset.subtitle || '' }),
      });
      const saved = !!res.added;
      btn.classList.toggle('saved', saved);
      btn.setAttribute('aria-pressed', saved ? 'true' : 'false');
      const label = btn.querySelector('.actlabel,.raillabel');
      if (label) label.textContent = saved ? 'Saved' : 'My List';
      else btn.setAttribute('aria-label', saved ? 'Saved' : 'Save');
      flash(saved ? 'Added to My List' : 'Removed from My List');
    } catch (e) {
      if (e && e.status === 401) {
        // Signed out: say why, then take them to sign in instead of failing silently.
        flash('Sign in to use My List');
        setTimeout(() => { location.href = '/signin'; }, 900);
        return;
      }
      flash('Could not update My List right now.');
    }
  }

  document.addEventListener('click', (ev) => {
    const bm = ev.target.closest('.js-bookmark');
    if (bm) { ev.preventDefault(); toggleBookmark(bm); return; }
    const sh = ev.target.closest('.js-share');
    if (sh) { ev.preventDefault(); shareCurrent(sh.dataset.title || ''); return; }
    const dt = ev.target.closest('.js-desc-toggle');
    if (dt) {
      const p = document.getElementById('dramaDesc');
      if (!p) return;
      const expanded = p.classList.toggle('clamped') === false;
      dt.textContent = expanded ? 'Show less' : 'Show more';
      dt.setAttribute('aria-expanded', expanded ? 'true' : 'false');
    }
  });

  const reviewForm = $('#reviewForm');
  if (reviewForm) {
    const rs = $('#reviewStatus'), url = '/api/dramas/' + encodeURIComponent(reviewForm.dataset.drama || '') + '/review';
    reviewForm.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const rating = Number(new FormData(reviewForm).get('rating'));
      if (!rating) { if (rs) rs.textContent = 'Pick a star rating first.'; return; }
      try { await api(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ rating, body: reviewForm.querySelector('textarea[name="body"]').value }) }); location.reload(); }
      catch { if (rs) rs.textContent = 'Could not save your review. Try again.'; }
    });
    const del = $('#reviewDelete');
    if (del) del.addEventListener('click', async () => { try { await api(url, { method: 'DELETE' }); location.reload(); } catch { if (rs) rs.textContent = 'Could not delete your review. Try again.'; } });
  }
  // WATCH_GESTURE_BEGIN
  // Swipe/scroll on the full-height watch player moves between episodes: swipe up or
  // scroll down triggers the Next control, swipe down or scroll up triggers the
  // Previous control (Mikaeel 18 Dec, via Tariq). Both directions share one
  // consumed flag so a single gesture changes episodes at most once. No animations
  // or pointer-hover requirements are used; reduced-motion contexts work as-is.
  function createWatchNextGestures(opts) {
    const ARM_DELAY_MS = 500;
    const SWIPE_MIN_PX = 64;
    const SWIPE_DOMINANCE = 1.5;
    const SWIPE_CONSUME_PX = 12;
    const WHEEL_THRESHOLD_PX = 80;
    const WHEEL_GESTURE_GAP_MS = 220;
    const LOCKED_COOLDOWN_MS = 450;
    const EXCLUDE_SELECTOR = '#watchScrub, .watchbottom, .watchrail, .watchtop, #watchPlayBtn, .wctl, .railbtn, #episodeSheet, #episodeBackdrop, #sheetMore, #endCard, .endcard, button, a, input, select, textarea, [role="button"], [contenteditable="true"]';

    const root = opts.root;
    const clock = opts.clock || (() => Date.now());
    const schedule = opts.schedule || ((fn, ms) => setTimeout(fn, ms));
    const cancel = opts.cancel || ((id) => clearTimeout(id));
    const getNextControl = opts.getNextControl || (() => null);
    const getPrevControl = opts.getPrevControl || (() => null);
    const isSheetOpen = opts.isSheetOpen || (() => false);
    const isOverlayOpen = opts.isOverlayOpen || (() => false);
    const onPreview = opts.onPreview || (() => {});
    const armedAt = clock() + ARM_DELAY_MS;
    const state = {
      advancing: false,
      touch: null,
      wheelAccum: 0,
      wheelLastAt: -Infinity,
      consumed: false,
      releaseTimer: 0,
    };

    function isExcludedTarget(target) {
      if (!target || typeof target.closest !== 'function') return true;
      return !!target.closest(EXCLUDE_SELECTOR);
    }

    function blocked() {
      return !!state.advancing || !!isSheetOpen() || !!isOverlayOpen();
    }

    function trigger(dir) {
      if (blocked() || clock() < armedAt || state.consumed) return false;
      const control = dir === 'prev' ? getPrevControl() : getNextControl();
      if (!control || typeof control.click !== 'function') return false;
      if (control.tagName === 'A' && !control.getAttribute('href')) return false;
      state.consumed = true;
      state.advancing = true;
      state.touch = null;
      state.wheelAccum = 0;
      try {
        control.click();
      } catch (err) {
        state.advancing = false;
        state.consumed = false;
        return false;
      }
      if (control.tagName !== 'A') {
        if (state.releaseTimer) cancel(state.releaseTimer);
        state.releaseTimer = schedule(() => {
          state.releaseTimer = 0;
          state.advancing = false;
          state.touch = null;
          state.wheelAccum = 0;
          state.consumed = false;
        }, LOCKED_COOLDOWN_MS);
      }
      return true;
    }

    function touchStart(ev) {
      if (blocked() || clock() < armedAt || !ev || !ev.touches || ev.touches.length !== 1) {
        state.touch = null;
        return;
      }
      if (isExcludedTarget(ev.target)) {
        state.touch = null;
        return;
      }
      const t = ev.touches[0];
      state.consumed = false;
      state.touch = {
        id: t.identifier == null ? 0 : t.identifier,
        startX: Number(t.clientX) || 0,
        startY: Number(t.clientY) || 0,
        lastX: Number(t.clientX) || 0,
        lastY: Number(t.clientY) || 0,
      };
    }

    function touchMove(ev) {
      const tr = state.touch;
      if (!tr) return;
      if (blocked() || clock() < armedAt || !ev || !ev.touches || ev.touches.length !== 1) {
        state.touch = null;
        return;
      }
      const t = ev.touches[0];
      if ((t.identifier == null ? 0 : t.identifier) !== tr.id) {
        state.touch = null;
        return;
      }
      tr.lastX = Number(t.clientX) || 0;
      tr.lastY = Number(t.clientY) || 0;
      const dy = tr.startY - tr.lastY;
      const dx = Math.abs(tr.lastX - tr.startX);
      if (Math.abs(dy) >= SWIPE_CONSUME_PX && Math.abs(dy) > dx * 1.2) {
        if (ev.cancelable !== false && typeof ev.preventDefault === 'function') ev.preventDefault();
        // Half swipe: show the neighbour's first frame; releasing early snaps back.
        if (Math.abs(dy) >= SWIPE_CONSUME_PX * 3 && Math.abs(dy) > dx * SWIPE_DOMINANCE) onPreview(dy > 0 ? 'next' : 'prev', Math.min(1, Math.abs(dy) / SWIPE_MIN_PX));
      } else if (tr.previewing) { tr.previewing = false; onPreview(null, 0); }
      if (Math.abs(dy) >= SWIPE_CONSUME_PX * 3 && Math.abs(dy) > dx * SWIPE_DOMINANCE) tr.previewing = true;
    }

    function touchEnd(ev) {
      const tr = state.touch;
      if (!tr) return;
      state.touch = null;
      if (tr.previewing) onPreview(null, 0);
      if (blocked() || clock() < armedAt) return;
      let endX = tr.lastX;
      let endY = tr.lastY;
      if (ev && ev.changedTouches && ev.changedTouches.length) {
        for (let i = 0; i < ev.changedTouches.length; i++) {
          const c = ev.changedTouches[i];
          if ((c.identifier == null ? 0 : c.identifier) === tr.id) {
            endX = Number(c.clientX) || 0;
            endY = Number(c.clientY) || 0;
            break;
          }
        }
      }
      const dy = tr.startY - endY;
      const dx = Math.abs(endX - tr.startX);
      if (Math.abs(dy) < SWIPE_MIN_PX || Math.abs(dy) <= dx * SWIPE_DOMINANCE) return;
      trigger(dy > 0 ? 'next' : 'prev');
    }

    function touchCancel() {
      // A cancelled touch never reaches touchEnd: run the same preview cleanup.
      if (state.touch) onPreview(null, 0);
      state.touch = null;
    }

    function wheel(ev) {
      if (!ev || ev.ctrlKey) return false;
      const now = clock();
      if (now - state.wheelLastAt > WHEEL_GESTURE_GAP_MS) {
        state.wheelAccum = 0;
        state.consumed = false;
      }
      state.wheelLastAt = now;
      let dy = Number(ev.deltaY) || 0;
      if (ev.deltaMode === 1) dy *= 16;
      else if (ev.deltaMode === 2) dy *= (root && root.clientHeight) || 800;
      if (dy === 0) return false;
      if (blocked() || now < armedAt || isExcludedTarget(ev.target)) {
        state.wheelAccum = 0;
        return false;
      }
      if (ev.cancelable !== false && typeof ev.preventDefault === 'function') ev.preventDefault();
      if (state.consumed) return false;
      // Signed accumulator: scrolling down (dy > 0) goes to the next episode,
      // scrolling up (dy < 0) goes to the previous one.
      if (dy > 0 && state.wheelAccum < 0) state.wheelAccum = 0;
      else if (dy < 0 && state.wheelAccum > 0) state.wheelAccum = 0;
      state.wheelAccum += dy;
      if (Math.abs(state.wheelAccum) < WHEEL_THRESHOLD_PX) return false;
      const dir = state.wheelAccum > 0 ? 'next' : 'prev';
      state.wheelAccum = 0;
      return trigger(dir);
    }

    function bind() {
      if (!root || typeof root.addEventListener !== 'function') return;
      root.addEventListener('touchstart', touchStart, { passive: true });
      root.addEventListener('touchmove', touchMove, { passive: false });
      root.addEventListener('touchend', touchEnd, { passive: true });
      root.addEventListener('touchcancel', touchCancel, { passive: true });
      root.addEventListener('wheel', wheel, { passive: false });
    }

    return {
      bind,
      handleTouchStart: touchStart,
      handleTouchMove: touchMove,
      handleTouchEnd: touchEnd,
      handleTouchCancel: touchCancel,
      handleWheel: wheel,
      isArmed: () => clock() >= armedAt,
      isAdvancing: () => !!state.advancing,
      constants: {
        ARM_DELAY_MS,
        SWIPE_MIN_PX,
        SWIPE_DOMINANCE,
        SWIPE_CONSUME_PX,
        WHEEL_THRESHOLD_PX,
        WHEEL_GESTURE_GAP_MS,
        LOCKED_COOLDOWN_MS,
        EXCLUDE_SELECTOR,
      },
    };
  }
  // WATCH_GESTURE_END

  // WATCH_SHORTCUTS_BEGIN
  // Keyboard and gesture shortcuts for the watch player (Mikaeel 18 Dec, via Soren):
  // Space toggles play, Left/Right (and Down/Up) seek, and a double tap on the left or
  // right third seeks back or forward while a centre double tap likes. On touch a single
  // tap's play toggle is deferred by the double-tap window so a double tap never pauses;
  // on desktop clicks toggle immediately and a double click likes.
  // Swipe-to-next lives in the gesture factory above. Timers are injectable for tests.
  function createWatchShortcuts(opts) {
    const schedule = opts.schedule || ((fn, ms) => setTimeout(fn, ms));
    const cancel = opts.cancel || ((id) => clearTimeout(id));
    const now = opts.now || (() => Date.now());
    const togglePlay = opts.togglePlay || (() => {});
    const seekBy = opts.seekBy || (() => {});
    const like = opts.like || (() => {});
    const isBlocked = opts.isBlocked || (() => false);
    const DOUBLE_TAP_MS = opts.doubleTapMs || 260;
    const SEEK_STEP_S = opts.seekStepS || 5;
    let pending = 0;
    let lastTapAt = -Infinity;

    function typingTarget(target) {
      if (!target || typeof target.closest !== 'function') return false;
      return !!target.closest('input, textarea, select, [contenteditable="true"]');
    }

    // Which third of the stage a tap landed in: -1 back, 1 forward, 0 centre.
    function tapZone(ev) {
      const x = ev ? Number(ev.clientX) : NaN;
      const el = ev && ev.target;
      const box = el && typeof el.getBoundingClientRect === 'function' ? el.getBoundingClientRect() : null;
      if (!isFinite(x) || !box || !box.width) return 0;
      const frac = (x - box.left) / box.width;
      if (frac < 0.34) return -1;
      if (frac > 0.66) return 1;
      return 0;
    }

    function keydown(ev) {
      if (!ev || typingTarget(ev.target) || isBlocked()) return false;
      const key = ev.key;
      if (key === ' ' || key === 'Spacebar' || ev.code === 'Space') {
        if (ev.preventDefault) ev.preventDefault();
        togglePlay();
        return true;
      }
      if (key === 'ArrowRight' || key === 'ArrowUp') {
        if (ev.preventDefault) ev.preventDefault();
        seekBy(SEEK_STEP_S);
        return true;
      }
      if (key === 'ArrowLeft' || key === 'ArrowDown') {
        if (ev.preventDefault) ev.preventDefault();
        seekBy(-SEEK_STEP_S);
        return true;
      }
      return false;
    }

    // tap returns true when it consumed the event (touch always does, so the caller never
    // also toggles play on top of the deferred single tap).
    function tap(ev, isTouch) {
      if (isBlocked()) return false;
      if (isTouch) {
        const at = now();
        if (at - lastTapAt < DOUBLE_TAP_MS) {
          lastTapAt = -Infinity;
          if (pending) { cancel(pending); pending = 0; }
          const zone = tapZone(ev);
          if (zone < 0) seekBy(-SEEK_STEP_S);
          else if (zone > 0) seekBy(SEEK_STEP_S);
          else like(ev);
          return true;
        }
        lastTapAt = at;
        if (pending) cancel(pending);
        pending = schedule(() => { pending = 0; lastTapAt = -Infinity; togglePlay(); }, DOUBLE_TAP_MS);
        return true;
      }
      togglePlay();
      return false;
    }

    function cancelPending() {
      if (pending) { cancel(pending); pending = 0; }
      lastTapAt = -Infinity;
    }

    return { keydown, tap, cancelPending, constants: { DOUBLE_TAP_MS, SEEK_STEP_S } };
  }
  // WATCH_SHORTCUTS_END

  // WATCH_AUTOADV_BEGIN
  // Auto-advance to the next episode on natural playback end (Mikaeel 18 Dec, via
  // Tariq). Rule implemented: advance only when the video was actually playing and
  // is not seeking at 'ended' time, so seeking to the end while paused (or dragging
  // the scrubber) never advances. A per-load flag plus a sessionStorage marker stop
  // a second advance for the same page and let the new page show the tooltip.
  function createWatchAutoAdvance(opts) {
    const TIP_MS = 2600;
    const UP_NEXT_MS = 5000;
    const KEY = 'toklib:autoadv';
    const root = opts.root;
    const video = opts.video;
    // Follow the active element: a continuous swap promotes the standby, so the
    // listeners must move with it (P3.6 Low b). getVideo is re-queried on rebind.
    const getVideo = opts.getVideo || (() => video);
    const episode = opts.episode || 0;
    const getEpisode = opts.getEpisode || (() => episode);
    const getNextHref = opts.getNextHref || (() => '');
    const getNextLabel = opts.getNextLabel || (() => 'Episode ' + (getEpisode() + 1));
    const onCancel = opts.onCancel || (() => {});
    const reducedMotion = opts.reducedMotion || (() => false);
    const isAutoplayOn = opts.isAutoplayOn || (() => true);
    const store = opts.store !== undefined ? opts.store : (typeof sessionStorage !== 'undefined' ? sessionStorage : null);
    const nav = opts.nav || ((href) => { location.href = href; });
    const now = opts.now || (() => Date.now());
    const schedule = opts.schedule || ((fn, ms) => setTimeout(fn, ms));
    const cancelTimer = opts.cancel || ((id) => clearTimeout(id));
    // A prepared standby advances immediately; the page-navigation path keeps 250 ms.
    // The up-next countdown (default 5 s, constant, no env) replaces that delay when on.
    const delayMs = opts.delayMs == null ? 250 : Math.max(0, Number(opts.delayMs) || 0);
    const countdownMs = opts.countdownMs == null ? UP_NEXT_MS : Math.max(0, Number(opts.countdownMs) || 0);
    const doc = opts.document || (typeof document !== 'undefined' ? document : null);
    let playing = false, lastPauseAt = -Infinity, lastSeekedAt = -Infinity, autoAdvanced = false, tip = null, timer = 0;
    let upNext = null, upNextCount = null, upNextTimer = 0, counting = false, remaining = 0, pendingHref = '';
    function stopCountdownTimers() { if (upNextTimer) { cancelTimer(upNextTimer); upNextTimer = 0; } }
    function hideUpNext() { if (upNext) upNext.hidden = true; }
    function cancelCountdown() {
      if (!counting) return false;
      stopCountdownTimers(); counting = false; remaining = 0; pendingHref = '';
      hideUpNext();
      // Staying on this episode: a replay or a second natural end can count down again.
      autoAdvanced = false;
      try { store && store.removeItem(KEY); } catch (e) {}
      onCancel();
      return true;
    }
    function showUpNext(label, href) {
      if (!upNext) {
        upNext = doc.createElement('div');
        upNext.id = 'watchUpNext';
        upNext.className = 'watchupnext';
        const lbl = doc.createElement('p');
        lbl.className = 'watchupnext-label';
        upNextCount = doc.createElement('p');
        upNextCount.className = 'watchupnext-count';
        upNextCount.setAttribute('aria-live', 'polite');
        const btn = doc.createElement('button');
        btn.type = 'button';
        btn.className = 'watchupnext-cancel';
        btn.textContent = 'Cancel';
        btn.addEventListener('click', () => cancelCountdown());
        const play = doc.createElement('button');
        play.type = 'button';
        play.className = 'watchupnext-play';
        play.textContent = 'Play now';
        play.addEventListener('click', () => {
          if (!counting) return;
          stopCountdownTimers();
          counting = false;
          const h = pendingHref;
          pendingHref = '';
          hideUpNext();
          if (h) nav(h);
        });
        upNext.appendChild(lbl); upNext.appendChild(upNextCount); upNext.appendChild(btn); upNext.appendChild(play);
        root.appendChild(upNext);
      }
      const lbl = upNext.querySelector('.watchupnext-label') || upNext.children[0];
      if (lbl) lbl.textContent = 'Up next: ' + (label || 'Next episode');
      upNext.classList.toggle('reduced', !!reducedMotion());
      upNext.hidden = false;
      counting = true; remaining = Math.ceil(countdownMs / 1000); pendingHref = href;
      if (upNextCount) upNextCount.textContent = 'Next episode in ' + remaining + 's';
      const tick = () => {
        if (!counting) return;
        remaining--;
        if (remaining > 0) {
          if (upNextCount) upNextCount.textContent = 'Next episode in ' + remaining + 's';
          upNextTimer = schedule(tick, 1000);
        } else {
          counting = false; const h = pendingHref; pendingHref = '';
          hideUpNext();
          if (h) nav(h);
        }
      };
      upNextTimer = schedule(tick, 1000);
    }
    const onPlay = () => { playing = true; if (counting) cancelCountdown(); };
    const onPause = () => { playing = false; lastPauseAt = now(); };
    const onSeeked = () => { lastSeekedAt = now(); if (counting) cancelCountdown(); };
    let boundVideo = null;
    function bindActive() {
      const current = getVideo();
      if (current === boundVideo) return;
      if (boundVideo && boundVideo.removeEventListener) {
        boundVideo.removeEventListener('play', onPlay);
        boundVideo.removeEventListener('pause', onPause);
        boundVideo.removeEventListener('seeked', onSeeked);
      }
      boundVideo = null;
      if (current && current.addEventListener) {
        current.addEventListener('play', onPlay);
        current.addEventListener('pause', onPause);
        current.addEventListener('seeked', onSeeked);
        boundVideo = current;
      }
    }
    bindActive();
    function showTip(n) {
      if (!tip) {
        tip = doc.createElement('div');
        tip.id = 'watchAdvance';
        tip.className = 'watchadvance';
        tip.setAttribute('role', 'status');
        tip.setAttribute('aria-live', 'polite');
        root.appendChild(tip);
      }
      tip.textContent = '';
      tip.classList.remove('fade');
      const msg = doc.createElement('span');
      msg.textContent = 'Moved to episode ' + n;
      const rp = doc.createElement('button');
      rp.type = 'button';
      rp.className = 'watchadvance-replay';
      // Compact inline icon+label (Mikaeel 18 Dec via Soren): the old ↺ text glyph fell
      // back to the system emoji font and the button wrapped into an oversized circle.
      rp.innerHTML = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="1 4 1 10 7 10"/><path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10"/></svg><span>Replay</span>';
      rp.addEventListener('click', () => {
        const current = getVideo();
        if (!current) return;
        current.currentTime = 0;
        const p = current.play();
        if (p && p.catch) p.catch(() => {});
      });
      tip.appendChild(msg);
      tip.appendChild(rp);
      tip.hidden = false;
      clearTimeout(timer);
      // Fades out like the pause flash: .fade transitions opacity, then hides.
      timer = schedule(() => {
        if (!tip) return;
        tip.classList.add('fade');
        schedule(() => { if (tip) tip.hidden = true; }, 260);
      }, TIP_MS);
    }
    function pendingTip() {
      try {
        const pending = store && store.getItem(KEY);
        if (pending !== null && getEpisode() === Number(pending)) {
          store.removeItem(KEY);
          showTip(getEpisode());
          return true;
        }
      } catch (e) {}
      return false;
    }
    function handleEnded() {
      bindActive();
      // Natural end means: not mid-seek, and either still playing at end or the
      // pause that fired with the end was not preceded by a later seek (a user
      // who paused and then dragged to the end seeks after the pause).
      if (counting) return true;
      const natural = !getVideo().seeking && (playing || lastPauseAt > lastSeekedAt) && !autoAdvanced;
      const href = getNextHref();
      // Autoplay off (user toggle or admin default 0 with no stored choice): the
      // end card stays and no countdown starts.
      if (!isAutoplayOn()) return false;
      if (natural && href && href.indexOf('/watch/') === 0) {
        autoAdvanced = true;
        try { store && store.setItem(KEY, String(getEpisode() + 1)); } catch (e) {}
        if (countdownMs > 0 && doc) showUpNext(getNextLabel(), href);
        else schedule(() => nav(href), delayMs);
        return true;
      }
      return false;
    }
    return {
      handleEnded,
      pendingTip,
      showTip,
      cancelCountdown,
      rebind: bindActive,
      isCounting: () => counting,
      remaining: () => remaining,
      reset: () => { stopCountdownTimers(); counting = false; remaining = 0; pendingHref = ''; hideUpNext(); autoAdvanced = false; },
      isAdvanced: () => autoAdvanced,
      constants: { TIP_MS, KEY, UP_NEXT_MS },
    };
  }
  // WATCH_AUTOADV_END

  // WATCH_UNLOCK_BEGIN
  // iOS PWA autoplay prime: muted play then pause, once, on the first gesture.
  // Never touch a standby with no src yet, and never prime twice (a double tap
  // fires pointerdown and touchend for the same gesture).
  function createWatchUnlock(opts) {
    const getElements = opts.getElements || (() => []);
    let unlocked = false;
    const priming = new Set();
    function unlock() {
      if (unlocked) return false;
      unlocked = true;
      for (const el of (getElements() || []).filter(Boolean)) {
        if (!el.getAttribute || (!el.getAttribute('src') && !el.currentSrc)) continue;
        const wasMuted = el.muted;
        try {
          el.muted = true;
          priming.add(el);
          const p = el.play();
          // A real (unmuted) play can start from the same gesture, after this prime.
          // Pausing it in done() would swallow the user's first tap on Play, so leave
          // it alone once something has taken the element over.
          const done = () => {
            priming.delete(el);
            if (!el.muted) return;
            try { el.pause(); } catch (e) {}
            el.muted = wasMuted;
          };
          if (p && p.then) p.then(done).catch(() => { priming.delete(el); el.muted = wasMuted; });
          else done();
        } catch (e) { priming.delete(el); el.muted = wasMuted; }
      }
      return true;
    }
    return { unlock, isUnlocked: () => unlocked, isPriming: (el) => priming.has(el) };
  }
  // WATCH_UNLOCK_END

  // WATCH_SWAP_BEGIN
  // In-place episode swap (Mikaeel 18 Dec, via Tariq): episode switching updates the
  // existing player instead of loading a new page. One player DOM and one <video>:
  // fetch the target watch page, mirror its video src/poster, titles, rail, end card
  // and episode list into the live DOM, pushState the URL, and crossfade (opacity
  // only, ~180 ms, skipped under prefers-reduced-motion). Back/forward restore via
  // popstate. A spinner appears only if the swap is not ready within ~300 ms.
  function createWatchSwap(opts) {
    const SPINNER_MS = 300;
    const FADE_MS = 180;
    const root = opts.root;
    // The active <video> can change when continuous playback hands over to its
    // prepared buffer, so every touch goes through getVideo, never a captured element.
    const getVideo = opts.getVideo || (() => opts.video);
    const stage = opts.stage;
    const fetchPage = opts.fetchPage || ((u, i) => fetch(u, i));
    const parse = opts.parse || ((html) => new DOMParser().parseFromString(html, 'text/html'));
    const schedule = opts.schedule || ((fn, ms) => setTimeout(fn, ms));
    const cancel = opts.cancel || ((id) => clearTimeout(id));
    const reducedMotion = opts.reducedMotion || (() => false);
    const onSwap = opts.onSwap || (() => {});
    const onFail = opts.onFail || (() => {});
    const push = opts.push || ((href) => { try { history.pushState({ toklibWatch: true }, '', href); } catch (e) {} });
    const getSpinner = opts.getSpinner || (() => null);
    const getLiveList = opts.getLiveList || (() => (typeof document !== 'undefined' ? document.getElementById('episodeList') : null));
    let busy = false;
    let spinTimer = 0;
    let fadeTimer = 0;

    function mirrorAttrs(live, fresh, names) {
      for (const n of names) {
        const v = fresh.getAttribute(n);
        if (v == null) live.removeAttribute(n);
        else live.setAttribute(n, v);
      }
    }

    function apply(freshRoot, doc, o) {
      o = o || {};
      const video = getVideo();
      const wasPlaying = !!(video && !video.paused && !video.ended);
      mirrorAttrs(root, freshRoot, ['data-id', 'data-drama', 'data-series', 'data-episode', 'data-total', 'data-prev-href', 'data-start-ms', 'data-duration', 'data-caption']);
      const freshVideo = freshRoot.querySelector('video');
      if (freshVideo && !o.skipVideoSrc) mirrorAttrs(video, freshVideo, o.skipPoster ? ['src'] : ['src', 'poster']);
      const pairs = [
        [doc.querySelector('.watchtoptext strong'), root.querySelector('.watchtoptext strong')],
        [doc.querySelector('.watchtoptext small'), root.querySelector('.watchtoptext small')],
        [doc.querySelector('.watchnote'), root.querySelector('.watchnote')],
        [doc.querySelector('.eppilltext'), root.querySelector('.eppilltext')],
      ];
      for (const [f, l] of pairs) if (f && l) l.textContent = f.textContent;
      // The tab title is part of the page identity: Next, a drawer jump and the
      // seamless handover all swap the URL and the video, so mirror it too.
      if (doc.title) document.title = doc.title;
      const freshRail = freshRoot.querySelector('.watchrail');
      const liveRail = root.querySelector('.watchrail');
      if (freshRail && liveRail) liveRail.innerHTML = freshRail.innerHTML;
      // Centre cluster: mirror prev/next only; the play button node (and its
      // listener) is kept, unlike the rail which is re-bound by delegation.
      const freshCentre = freshRoot.querySelector('.watchcenter');
      const liveCentre = root.querySelector('.watchcenter');
      if (freshCentre && liveCentre) {
        const playBtn = liveCentre.querySelector('#watchPlayBtn');
        for (const sel of ['[data-act="prev"]', '[data-act="next"]']) {
          const f = freshCentre.querySelector(sel);
          const l = liveCentre.querySelector(sel);
          if (f && l) l.replaceWith(f.cloneNode(true));
          else if (f && playBtn) {
            const clone = f.cloneNode(true);
            if (sel.indexOf('prev') >= 0) liveCentre.insertBefore(clone, playBtn);
            else liveCentre.insertBefore(clone, playBtn.nextSibling);
          } else if (!f && l) l.remove();
        }
      }
      const freshEnd = doc.getElementById('endCard');
      const liveEnd = root.querySelector('#endCard');
      if (freshEnd && liveEnd) liveEnd.innerHTML = freshEnd.innerHTML;
      const freshList = doc.getElementById('episodeList');
      const liveList = getLiveList();
      if (freshList && liveList) liveList.innerHTML = freshList.innerHTML;
      return wasPlaying;
    }

    function fade() {
      if (reducedMotion()) return false;
      const video = getVideo();
      video.classList.add('fading');
      fadeTimer = schedule(() => { video.classList.remove('fading'); }, FADE_MS);
      return true;
    }

    function swap(href, opt) {
      opt = opt || {};
      if (busy) return Promise.resolve(false);
      const m = String(href || '').match(/^(?:https?:\/\/[^/]+)?(\/watch\/[0-9]{5,25})(?:[?#].*)?$/);
      if (!m) return Promise.resolve(false);
      const target = m[1];
      const currentHref = '/watch/' + (root.getAttribute('data-id') || '');
      if (target === currentHref && !opt.force) return Promise.resolve(false);
      busy = true;
      const spin = getSpinner();
      spinTimer = schedule(() => { if (spin) spin.hidden = false; }, SPINNER_MS);
      let p;
      try {
        p = Promise.resolve(fetchPage(target, { credentials: 'same-origin' }))
          .then((r) => { if (!r || !r.ok) throw new Error('swap status'); return r.text(); })
          .then((html) => {
            const doc = parse(html);
            const freshRoot = doc.getElementById('watchRoot');
            if (!freshRoot) throw new Error('swap: no watch root');
            const wasPlaying = apply(freshRoot, doc, { skipPoster: !!opt.autoplay });
            if (!opt.pop) push(target);
            // A natural advance must not fade to black: the next frame is already
            // decoded by the time this runs (dual-video path or a fast fill).
            if (!opt.autoplay) fade();
            onSwap({ id: root.getAttribute('data-id'), episode: Number(root.getAttribute('data-episode')) || 0, wasPlaying: wasPlaying || !!opt.autoplay });
            return true;
          });
      } catch (e) {
        p = Promise.reject(e);
      }
      return p.catch(() => {
        onFail(target);
        try { location.href = target; } catch (e) {}
        return false;
      }).then((v) => {
        cancel(spinTimer);
        if (spin) spin.hidden = true;
        busy = false;
        return v;
      });
    }

    // prepare fetches and parses a watch page without touching the live DOM. The caller
    // loads its local media URL into the standby element and later commits this page.
    function prepare(href) {
      const m = String(href || '').match(/^(?:https?:\/\/[^/]+)?(\/watch\/[0-9]{5,25})(?:[?#].*)?$/);
      if (!m) return Promise.reject(new Error('prepare: bad href'));
      const target = m[1];
      return Promise.resolve(fetchPage(target, { credentials: 'same-origin' }))
        .then((r) => { if (!r || !r.ok) throw new Error('prepare status'); return r.text(); })
        .then((html) => {
          const doc = parse(html);
          const freshRoot = doc.getElementById('watchRoot');
          if (!freshRoot) throw new Error('prepare: no watch root');
          const freshVideo = freshRoot.querySelector('video');
          return {
            href: target,
            doc: doc,
            freshRoot: freshRoot,
            src: freshVideo ? freshVideo.getAttribute('src') || '' : '',
            poster: freshVideo ? freshVideo.getAttribute('poster') || '' : '',
            drama: freshRoot.getAttribute('data-drama') || '',
            id: freshRoot.getAttribute('data-id') || '',
            episode: Number(freshRoot.getAttribute('data-episode')) || 0,
            startMs: Number(freshRoot.getAttribute('data-start-ms')) || 0,
            duration: Number(freshRoot.getAttribute('data-duration')) || 0,
          };
        });
    }

    // commit mirrors a prepared page into the live DOM and pushes its URL. It never
    // writes the video src: in the dual-video path the standby already has it, and in
    // the single path the caller sets it once.
    function commit(prep, opt) {
      opt = opt || {};
      if (!prep) return false;
      apply(prep.freshRoot, prep.doc, { skipVideoSrc: true });
      if (!opt.pop) push(prep.href);
      onSwap({ id: root.getAttribute('data-id'), episode: Number(root.getAttribute('data-episode')) || 0, wasPlaying: true, continuous: true });
      return true;
    }

    return {
      swap,
      prepare,
      commit,
      isBusy: () => busy,
      constants: { SPINNER_MS, FADE_MS },
    };
  }
  // WATCH_SWAP_END

  // WATCH_CONTINUOUS_BEGIN
  // Seamless episode-to-episode playback (member, 19 Dec via Soren; plan
  // SEAMLESS-PLAYBACK-PLAN-2026-12-19.md). While the active episode plays, the next one
  // is warmed into a standby <video>: the next watch page is parsed, its local media URL
  // is written to the standby once (muted, preload auto) and the server fill is warmed.
  // At the boundary the standby already has HAVE_FUTURE_DATA, so its first played frame
  // flips the roles with a short opacity crossfade: no src reload, no poster, no black
  // frame. One go() path serves natural end, manual jumps and Back. The natural-end seek
  // guard stays in createWatchAutoAdvance. End of drama keeps the asking end card, and a
  // standby that cannot play falls back to the single-element swap and the unavailable
  // panel.
  function createWatchContinuous(opts) {
    const SETTINGS_KEY = 'toklib:continuous';
    const START_AT = 0.10;       // warm at 10% progress...
    const REMAINING_S = 15;      // ...or 15 s left, whichever comes first
    const READY_STATE = 3;       // HAVE_FUTURE_DATA: a frame can be presented
    const DEADLINE_MS = 12000;   // standby must be ready within this
    const root = opts.root;
    const getActive = opts.getActive;
    const getStandby = opts.getStandby;
    const preparePage = opts.preparePage;
    const commitPage = opts.commitPage;
    const fetchMedia = opts.fetchMedia || ((u, i) => fetch(u, i));
    const getNextHref = opts.getNextHref || (() => '');
    const getCurrentId = opts.getCurrentId || (() => '');
    const saveStarted = opts.saveStarted || (() => {});
    const saveCurrent = opts.saveCurrent || (() => {});
    const bindVideo = opts.bindVideo || (() => {});
    const unbindVideo = opts.unbindVideo || (() => {});
    const onActive = opts.onActive || (() => {});
    const onFlip = opts.onFlip || (() => {});
    const onFallback = opts.onFallback || (() => {});
    const getPrevStandby = opts.getPrevStandby || (() => null);
    const getPrevHref = opts.getPrevHref || (() => '');
    const onPrevReady = opts.onPrevReady || (() => {});
    const onFail = opts.onFail || (() => {});
    const activeMuted = opts.activeMuted || (() => true);
    const storage = opts.storage !== undefined ? opts.storage : (typeof localStorage !== 'undefined' ? localStorage : null);
    const schedule = opts.schedule || ((fn, ms) => setTimeout(fn, ms));
    const cancel = opts.cancel || ((id) => clearTimeout(id));
    const now = opts.now || (() => (typeof performance !== 'undefined' ? performance.now() : Date.now()));
    const connectionBlocked = opts.connectionBlocked || (() => {
      try {
        const c = typeof navigator !== 'undefined' ? navigator.connection : null;
        return !!(c && (c.saveData || /(^|-)2g$/.test(String(c.effectiveType || ''))));
      } catch (e) { return false; }
    });
    let enabled = readEnabled();
    let phase = 'idle'; // idle | fetching | loading | ready | promoting | flipping | failed
    let prep = null;    // { href, page, src }
    let pending = null;  // { href, opt }: a go() waiting for readiness
    let started = false; // the active episode has played at least once
    let failedHref = '';
    let deadline = 0;
    let token = 0;
    let flipWatchdog = 0;
    let prevToken = 0;
    let prevPrep = null; // { href, src, poster, el }
    let prevReady = false;
    const record = {};

    function readEnabled() {
      try {
        // One-time reset (round 2): an old saved "off" predates the default-on
        // decision; drop it once so autoplay starts on, then respect the user.
        if (storage && !storage.getItem(SETTINGS_KEY + ':reset-v1')) {
          // Only the old "off" is stale; a stored "on" is a real choice.
          if (storage.getItem(SETTINGS_KEY) === '0') storage.removeItem(SETTINGS_KEY);
          storage.setItem(SETTINGS_KEY + ':reset-v1', '1');
        }
        const v = storage && storage.getItem(SETTINGS_KEY);
        if (v !== null && v !== undefined) return v === '1';
        // No stored choice: honour the server-rendered autoplay default.
        return !(root && typeof root.getAttribute === 'function') || root.getAttribute('data-autoplay-default') !== '0';
      } catch (e) { return true; }
    }
    function setEnabled(on) {
      enabled = !!on;
      try { storage && storage.setItem(SETTINGS_KEY, enabled ? '1' : '0'); } catch (e) {}
      if (!enabled) abort('disabled');
      return enabled;
    }
    function mark(k, v) { record[k] = v; }
    function state() { return { phase, enabled, href: prep ? prep.href : '', ready: phase === 'ready', record: Object.assign({}, record) }; }
    function clearDeadline() { if (deadline) { cancel(deadline); deadline = 0; } }
    function clearFlipWatchdog() { if (flipWatchdog) { cancel(flipWatchdog); flipWatchdog = 0; } }
    function release(el) {
      if (!el) return;
      try { el.pause(); } catch (e) {}
      try { el.removeAttribute('src'); el.load(); } catch (e) {}
    }
    function abort(reason) {
      token++;
      clearDeadline();
      clearFlipWatchdog();
      if (prep || phase !== 'idle') {
        release(getStandby());
        mark('aborted', reason || true);
      }
      prep = null;
      pending = null;
      phase = 'idle';
    }
    function fail(reason) {
      const p = prep;
      const wait = pending;
      token++;
      clearDeadline();
      clearFlipWatchdog();
      release(getStandby());
      mark('failed', reason || true);
      failedHref = p ? p.href : '';
      prep = null;
      pending = null;
      phase = 'failed';
      onFail(reason, p && p.href);
      if (wait) onFallback(wait.href, wait.opt);
      return false;
    }
    function markReady(my, readyT0) {
      if (my !== token || phase !== 'loading') return false;
      clearDeadline();
      phase = 'ready';
      mark('ready_ms', now() - readyT0);
      if (pending) promoteNow();
      return true;
    }
    function start(href, opt) {
      if (!enabled || !preparePage) return false;
      if (phase !== 'idle' && phase !== 'failed') return false;
      const m = String(href || '').match(/^\/watch\/([0-9]{5,25})(?:[?#].*)?$/);
      if (!m || m[1] === String(getCurrentId() || '')) return false;
      const target = '/watch/' + m[1];
      const my = ++token;
      phase = 'fetching';
      prep = { href: target, page: null, src: '' };
      mark('href', target);
      const t0 = now();
      Promise.resolve(preparePage(target)).then((page) => {
        if (my !== token || !enabled) return false;
        if (!page || !page.src) { fail('no_src'); return false; }
        const b = getStandby();
        if (!b) { fail('no_standby'); return false; }
        prep.page = page;
        prep.src = page.src;
        const active = getActive();
        b.muted = true; // hidden standby is always muted, so autoplay is allowed
        b.playbackRate = (active && active.playbackRate) || 1;
        if (page.poster) b.setAttribute('poster', page.poster); // first-frame still for swipe preview
        b.setAttribute('src', page.src); // the one and only src write for this episode
        mark('src_set', true);
        mark('page_ms', now() - t0);
        try { b.load(); } catch (e) {}
        phase = 'loading';
        const readyT0 = now();
        deadline = schedule(() => { if (my === token && phase === 'loading') fail('deadline'); }, DEADLINE_MS);
        b.addEventListener('canplay', () => {
          if (b.readyState >= READY_STATE) markReady(my, readyT0);
        }, { once: true });
        b.addEventListener('error', () => {
          if (my === token && (phase === 'loading' || phase === 'ready' || phase === 'promoting')) fail('standby_error');
        }, { once: true });
        if (b.readyState >= READY_STATE) markReady(my, readyT0);
        // Warm the server fill while the current episode plays: this resolves the
        // episode metadata when the row is missing, fills the disk cache, and starts
        // the drama's Telegram cold upload on the same server request. MP4 warms the
        // first 64 KiB (faststart moov + first seconds, range requests); HLS warms
        // the playlist and its first segment.
        try {
          const src = String(page.src || '');
          if (/\.m3u8/i.test(src)) {
            Promise.resolve(fetchMedia(src, { priority: 'low', credentials: 'same-origin' })).then((res) => {
              mark('media_status', res && res.status);
              if (!res || !res.ok) return;
              return res.text().then((text) => {
                const seg = String(text).split(/\r?\n/).find((l) => l && l[0] !== '#');
                if (!seg) return;
                const url = new URL(seg, src).href;
                return fetchMedia(url, { headers: { Range: 'bytes=0-8191' }, priority: 'low', credentials: 'same-origin' })
                  .then((r2) => mark('media_seg_status', r2 && r2.status)).catch(() => {});
              });
            }).catch((e) => mark('media_error', String((e && e.name) || e)));
          } else {
            Promise.resolve(fetchMedia(src, { headers: { Range: 'bytes=0-65535' }, priority: 'low', credentials: 'same-origin' }))
              .then((res) => { mark('media_status', res && res.status); if (res && res.body && res.body.cancel) res.body.cancel().catch(() => {}); })
              .catch((e) => mark('media_error', String((e && e.name) || e)));
          }
        } catch (e) { mark('media_error', String((e && e.name) || e)); }
        return true;
      }).catch((e) => { if (my === token) fail(String((e && e.name) || e)); });
      return true;
    }
    // Third slot: the previous episode, warmed the same way as next but held
    // paused at 0:00 so a Back tap or a half swipe shows its first frame.
    function startPrev(href) {
      if (!preparePage) return false;
      const m = String(href || '').match(/^\/watch\/([0-9]{5,25})(?:[?#].*)?$/);
      if (!m || m[1] === String(getCurrentId() || '')) return false;
      const target = '/watch/' + m[1];
      if (prevPrep && prevPrep.href === target) return prevReady;
      const el = getPrevStandby();
      if (!el) return false;
      const my = ++prevToken;
      prevReady = false;
      Promise.resolve(preparePage(target)).then((page) => {
        if (my !== prevToken || !page || !page.src) return;
        prevPrep = { href: target, src: page.src, poster: page.poster || '', el };
        el.muted = true;
        el.playsInline = true;
        if (page.poster) el.setAttribute('poster', page.poster);
        try { el.pause(); el.removeAttribute('src'); } catch (e) {}
        el.setAttribute('src', page.src);
        try { el.load(); } catch (e) {}
        try { el.currentTime = 0; } catch (e) {}
        el.addEventListener('canplay', () => { if (my === prevToken && el.readyState >= READY_STATE) { prevReady = true; onPrevReady(true); } }, { once: true });
        el.addEventListener('error', () => { if (my === prevToken) { prevReady = false; onPrevReady(false); } }, { once: true });
        if (el.readyState >= READY_STATE) { prevReady = true; onPrevReady(true); }
        try { Promise.resolve(fetchMedia(page.src, { headers: { Range: 'bytes=0-8191' }, priority: 'low', credentials: 'same-origin' })).catch(() => {}); } catch (e) {}
      }).catch(() => {});
      return false;
    }
    function warmNext() {
      if (!enabled) return false;
      const href = getNextHref();
      if (!href) return false;
      // A warm started before the flip may still target the now-current episode.
      if (prep && prep.href === '/watch/' + String(getCurrentId() || '')) abort('current');
      if (phase !== 'idle' && phase !== 'failed') return false;
      return start(href, { natural: true });
    }
    function warmPrev() {
      const href = getPrevHref();
      if (!href) return false;
      return startPrev(href);
    }
    function warmBoth() { warmNext(); warmPrev(); }
    function maybeWarm(progress, remaining) {
      if (!enabled) return false;
      const active = getActive();
      if (!started && !(active && active.currentTime > 1)) return false;
      const p = Number(progress), rem = Number(remaining);
      if (!((isFinite(p) && p >= START_AT) || (isFinite(rem) && rem > 0 && rem <= REMAINING_S))) return false;
      if (connectionBlocked()) { mark('skipped', 'connection'); return false; }
      const href = getNextHref();
      if (!href) return false;
      const m = String(href).match(/^\/watch\/([0-9]{5,25})(?:[?#].*)?$/);
      if (!m) return false;
      const target = '/watch/' + m[1];
      if (target === failedHref) return false;
      if (phase !== 'idle' && phase !== 'failed') return warmNext();
      return start(target, { natural: true });
    }
    function promoteNow() {
      if (phase !== 'ready' || !prep) return false;
      const b = getStandby();
      if (!b) { fail('no_standby'); return false; }
      phase = 'promoting';
      mark('promote', true);
      try { b.currentTime = 0; } catch (e) {}
      b.addEventListener('playing', () => { if (phase === 'promoting') flip(); }, { once: true });
      let p = null;
      try { p = b.play(); } catch (e) { fail('play_threw'); return false; }
      if (p && p.catch) p.catch(() => { if (phase === 'promoting') fail('play_rejected'); });
      return true;
    }
    function promote(href, opt) {
      opt = opt || {};
      if (!enabled) return false;
      const m = String(href || '').match(/^\/watch\/([0-9]{5,25})(?:[?#].*)?$/);
      if (!m) return false;
      const target = '/watch/' + m[1];
      if (target === '/watch/' + String(getCurrentId() || '')) return false;
      if (!prep || prep.href !== target) {
        // Not the warmed episode (Back, sheet jump, Prev): drop the warm and let the
        // caller use the normal in-place swap.
        if (phase !== 'idle' && phase !== 'failed') abort('navigated');
        return false;
      }
      pending = { href: href, opt: opt };
      if (phase === 'ready') { promoteNow(); return true; }
      if (phase === 'fetching' || phase === 'loading') { mark('waiting', true); return true; }
      return false;
    }
    function flip() {
      if (phase !== 'promoting' || !prep) return false;
      const old = getActive();
      const next = getStandby();
      const page = prep.page;
      const href = prep.href;
      const wait = pending || {};
      clearDeadline();
      clearFlipWatchdog();
      phase = 'flipping';
      // Save the outgoing episode at its final position BEFORE pausing it: its
      // pause handler early-returns while promoting, so without this the last
      // save is the stale 5 s timeupdate and a short episode can land <95%.
      try { saveCurrent(old); } catch (e) {}
      // The ending episode is silent before the standby is unmuted, so there is no
      // double audio; its pause handler still sees it as the active element.
      try { old.pause(); } catch (e) {}
      onActive(next);
      commitPage(page, { pop: !!(wait.opt && wait.opt.pop) });
      bindVideo(next);
      unbindVideo(old);
      next.classList.add('active');
      next.classList.remove('standby');
      old.classList.remove('active');
      old.classList.add('standby');
      next.muted = activeMuted();
      saveStarted(prep);
      mark('flipped', true);
      started = true;
      // Keep the old element until a short watchdog confirms the promoted element
      // really stays playing: iOS sometimes pauses a just-unmuted element even after
      // the first frame, and that pause must fall back to the unlocked old element
      // instead of dropping the episode. Only then is the old decoder released.
      let settled = false;
      const onNextPause = () => {
        if (settled || next.ended) return;
        settled = true;
        next.removeEventListener('pause', onNextPause);
        clearFlipWatchdog();
        try { next.pause(); } catch (e) {}
        try { next.muted = true; } catch (e) {}
        next.classList.remove('active');
        next.classList.add('standby');
        old.classList.remove('standby');
        old.classList.add('active');
        rebindOld();
        onActive(old);
        old.muted = activeMuted();
        try { const p = old.play(); if (p && p.catch) p.catch(() => {}); } catch (e) {}
        mark('flip_fallback', true);
        failedHref = href;
        prep = null;
        pending = null;
        phase = 'idle';
        onFlip();
      };
      function rebindOld() { bindVideo(old); unbindVideo(next); }
      try { next.addEventListener('pause', onNextPause); } catch (e) {}
      flipWatchdog = schedule(() => {
        if (settled) return;
        settled = true;
        next.removeEventListener('pause', onNextPause);
        flipWatchdog = 0;
        try { release(old); } catch (e) {}
        prep = null;
        pending = null;
        failedHref = '';
        phase = 'idle';
        warmBoth(); // the new episode is live: buffer its next and previous now
      }, 700);
      onFlip();
      return true;
    }
    function onPlaying() { started = true; }
    function retry() {
      if (!enabled) return false;
      failedHref = '';
      phase = 'idle';
      const href = getNextHref();
      if (!href) return false;
      if (!start(href, { retry: true })) return false;
      pending = { href: href, opt: {} };
      return true;
    }
    function isPromoting() { return phase === 'promoting' || phase === 'flipping'; }
    return { start, maybeWarm, onPlaying, promote, setEnabled, isEnabled: () => enabled, retry, abort, state, isPromoting, warmNext, warmPrev, warmBoth, startPrev, prevReady: () => prevReady, prevHref: () => prevPrep ? prevPrep.href : '', constants: { SETTINGS_KEY, START_AT, REMAINING_S, READY_STATE, DEADLINE_MS } };
  }
  // WATCH_CONTINUOUS_END

  // WATCH_UNAVAIL_BEGIN
  // Honest failure state for an episode whose media cannot be served: instead of a dead
  // player, a persistent panel with the reason, a Retry that reloads the media, and a
  // Next episode link when one exists. The server marks these answers with
  // X-Toklib-Media: unavailable.
  function createWatchUnavailable(opts) {
    const host = opts.host;
    const video = opts.video;
    const getNextHref = opts.getNextHref || (() => '');
    const doc = opts.doc || document;
    const onRetry = opts.onRetry || (() => { try { video.load(); } catch (e) {} });
    let panel = null;
    let retryEl = null;
    let nextEl = null;
    function retry() {
      hide();
      onRetry();
    }
    function ensure() {
      if (panel) return panel;
      panel = doc.createElement('div');
      panel.className = 'unavailpanel';
      panel.setAttribute('role', 'alert');
      panel.innerHTML = '<strong>This episode is unavailable right now.</strong><p>The source is not serving this video. Try again, or continue with the next episode.</p><div class="unavailactions"><button type="button" class="unavailretry">Retry</button><a class="unavailnext" hidden>Next episode</a></div>';
      retryEl = panel.querySelector('.unavailretry');
      nextEl = panel.querySelector('.unavailnext');
      if (retryEl) retryEl.addEventListener('click', retry);
      host.appendChild(panel);
      return panel;
    }
    function show() {
      ensure();
      panel.hidden = false;
      const href = getNextHref();
      if (nextEl) {
        if (href) { nextEl.setAttribute('href', href); nextEl.hidden = false; }
        else { nextEl.removeAttribute('href'); nextEl.hidden = true; }
      }
    }
    function hide() {
      if (panel) panel.hidden = true;
    }
    return { show: show, hide: hide };
  }
  // WATCH_UNAVAIL_END

  // WATCH_PRELOAD_BEGIN
  // One-episode-ahead warmup: when the current episode is ~15% watched, fire a 2-byte Range GET
  // at the next free episode so M3's single-flight fill pulls the object in the background, and
  // fetch the next watch page HTML. It only runs when the Next control is a real /watch/{id}
  // anchor (never a locked/paid button, never the last episode) and exactly once per page.
  function createWatchNextPreload(opts) {
    const threshold = opts.threshold == null ? 0.15 : Number(opts.threshold);
    const getNextHref = opts.getNextHref || (() => '');
    const getCurrentId = opts.getCurrentId || (() => '');
    const getNextPlay = opts.getNextPlay || (() => '');
    const fetchMedia = opts.fetchMedia || ((u, i) => fetch(u, i));
    const fetchPage = opts.fetchPage || ((u, i) => fetch(u, i));
    const newController = opts.newController || (() => new AbortController());
    const now = opts.now || (() => (typeof performance !== 'undefined' ? performance.now() : Date.now()));
    const record = {};
    let phase = 'idle';
    let controller = null;
    let nextId = '';
    let nextHref = '';

    function mark(name, value) { record[name] = value; }

    function start() {
      if (phase !== 'idle') return false;
      const href = String(getNextHref() || '');
      const m = href.match(/^\/watch\/([0-9]{5,25})(?:[?#].*)?$/);
      if (!m) return false;
      if (m[1] === String(getCurrentId() || '')) return false;
      nextId = m[1];
      nextHref = href;
      phase = 'started';
      try {
        if (typeof sessionStorage !== 'undefined') sessionStorage.setItem('toklib:preload', JSON.stringify({ id: nextId, at: Date.now() }));
      } catch (e) {}
      controller = newController();
      const signal = controller ? controller.signal : undefined;
      const mediaT0 = now();
      mark('next_id', nextId);
      mark('next_href', nextHref);
      try {
        Promise.resolve(fetchMedia(getNextPlay() || ('/s/v/' + nextId), { headers: { Range: 'bytes=0-1' }, priority: 'low', credentials: 'same-origin', signal }))
          .then((res) => {
            mark('media_status', res && res.status);
            mark('media_first_byte_ms', now() - mediaT0);
            try {
              const entries = typeof performance !== 'undefined' && performance.getEntriesByName ? performance.getEntriesByName(location.origin + '/s/v/' + nextId) : [];
              const e = entries[entries.length - 1];
              if (e && e.responseStart >= e.requestStart) mark('media_resource_first_byte_ms', e.responseStart - e.requestStart);
            } catch (e) {}
            if (res && res.body && res.body.cancel) res.body.cancel().catch(() => {});
          })
          .catch((e) => mark('media_error', String((e && e.name) || e)));
      } catch (e) {
        mark('media_error', String((e && e.name) || e));
      }
      const pageT0 = now();
      try {
        Promise.resolve(fetchPage(nextHref, { priority: 'low', credentials: 'same-origin', signal }))
          .then((res) => { mark('page_status', res && res.status); mark('page_ms', now() - pageT0); })
          .catch((e) => mark('page_error', String((e && e.name) || e)));
      } catch (e) {
        mark('page_error', String((e && e.name) || e));
      }
      return true;
    }

    function maybeStart(progress) {
      if (phase !== 'idle') return false;
      const p = Number(progress);
      if (!isFinite(p) || p < threshold) return false;
      return start();
    }

    function abort(reason) {
      if (phase === 'started' && controller) {
        try { controller.abort(); } catch (e) {}
        phase = 'aborted';
        mark('aborted', reason || true);
        return true;
      }
      if (phase === 'idle') phase = 'aborted';
      return false;
    }

    function state() {
      return { phase, next_id: nextId, next_href: nextHref, record: Object.assign({}, record) };
    }
    function reset() {
      if (controller) { try { controller.abort(); } catch (e) {} }
      phase = 'idle';
      nextId = '';
      nextHref = '';
      return true;
    }
    return { maybeStart, start, abort, reset, state, threshold };
  }
  // WATCH_PRELOAD_END

  // LINK_PREFETCH_BEGIN
  // Instant-style page prefetch on hover/touch/focus for same-origin drama/episode/watch links.
  // Deduped per URL for a TTL, capped in flight, skipped on save-data / 2g, and it never fetches
  // /s/ media (only pages).
  function createLinkPrefetch(opts) {
    const ttlMs = opts.ttlMs == null ? 45000 : Number(opts.ttlMs);
    const maxInFlight = opts.maxInFlight == null ? 3 : Number(opts.maxInFlight);
    const now = opts.now || (() => Date.now());
    const fetchPage = opts.fetchPage || ((u, i) => fetch(u, i));
    const isSaveData = opts.isSaveData || (() => !!(navigator.connection && navigator.connection.saveData));
    const effectiveType = opts.effectiveType || (() => String((navigator.connection && navigator.connection.effectiveType) || ''));
    const origin = opts.origin || location.origin;
    const newController = opts.newController || (() => new AbortController());
    const seen = new Map();
    const controllers = new Set();
    let inFlight = 0;
    let stopped = false;

    function eligible(a) {
      if (!a || !a.getAttribute || a.getAttribute('download') != null || a.getAttribute('target') === '_blank' || a.getAttribute('data-no-prefetch') != null) return '';
      const raw = a.getAttribute('href') || '';
      if (!raw || raw.startsWith('#') || /^(mailto|tel|javascript):/i.test(raw)) return '';
      let u;
      try { u = new URL(raw, opts.locationHref || location.href); } catch (e) { return ''; }
      if (u.origin !== origin) return '';
      const p = u.pathname;
      if (p.startsWith('/s/') || p.startsWith('/api/') || p.startsWith('/static/') || p.startsWith('/icons/') || p === '/sw.js' || p === '/manifest.webmanifest') return '';
      if (!/^\/(drama|watch|series|discover|mylist)(\/|$)/.test(p)) return '';
      u.hash = '';
      return u.toString();
    }

    function canPrefetch() {
      if (stopped || isSaveData()) return false;
      const et = effectiveType().toLowerCase();
      return !(et === 'slow-2g' || et === '2g');
    }

    function prefetch(href) {
      if (!href || !canPrefetch() || inFlight >= maxInFlight) return false;
      const at = seen.get(href);
      if (at && now() - at < ttlMs) return false;
      seen.set(href, now());
      for (const [k, ts] of seen) if (now() - ts >= ttlMs) seen.delete(k);
      inFlight++;
      const c = newController();
      controllers.add(c);
      const done = () => { inFlight--; controllers.delete(c); };
      try {
        Promise.resolve(fetchPage(href, { priority: 'low', credentials: 'same-origin', signal: c.signal })).then(done, done);
      } catch (e) {
        done();
      }
      return true;
    }

    function onEvent(ev) {
      const target = ev && ev.target;
      const a = target && target.closest ? target.closest('a[href]') : null;
      const href = eligible(a);
      if (href) prefetch(href);
    }

    function bind(root) {
      const r = root || document;
      if (!r || !r.addEventListener) return;
      for (const type of ['pointerover', 'touchstart', 'focusin']) r.addEventListener(type, onEvent, { passive: true });
    }

    function stop() {
      stopped = true;
      for (const c of controllers) { try { c.abort(); } catch (e) {} }
      controllers.clear();
    }

    function state() { return { in_flight: inFlight, seen: seen.size, stopped }; }
    return { bind, prefetch, eligible, stop, state, onEvent };
  }
  // LINK_PREFETCH_END

  function initWatch(root) {
    const videoA = document.getElementById('watchVideo');
    if (!videoA) return;
    const videoB = document.getElementById('watchVideoB');
    if (!videoB) return;
    const videoC = document.getElementById('watchVideoC');
    const previewEl = document.getElementById('watchPreview');
    // One owner for the swipe preview: hide it, drop any painted frame and reset the
    // finger-follow styles. Runs on every episode change and on a cancelled touch, so
    // a preview can never outlive the drag that painted it.
    function clearPreview() {
      if (!previewEl) return;
      previewEl.hidden = true;
      previewEl.innerHTML = '';
      previewEl.style.transform = '';
      previewEl.style.opacity = '';
    }
    // Swap/flip settle signal: player.js waits for it instead of a blind timeout.
    function announceSwapped() {
      try { root.dispatchEvent(new CustomEvent('toklib:swapped')); } catch (e) {}
    }
    // The active element changes when continuous playback promotes its standby.
    let video = videoA;
    const standbyEl = () => (video === videoA ? videoB : videoA);
    const stage = document.getElementById('watchStage');
    const playBtn = document.getElementById('watchPlayBtn');
    const playIcon = document.getElementById('watchPlayIcon');
    const scrub = document.getElementById('watchScrub');
    const curLabel = document.getElementById('watchTimeCur');
    const totalLabel = document.getElementById('watchTimeTotal');
    const speedBtn = document.getElementById('watchSpeed');
    const muteBtn = document.getElementById('watchMute');
    const endCard = document.getElementById('endCard');
    const endReplay = document.getElementById('endReplay');
    const sheet = document.getElementById('episodeSheet');
    const backdrop = document.getElementById('episodeBackdrop');
    const closeSheetBtn = document.getElementById('closeEpisodes');
    const epNote = document.getElementById('episodeSheetNote');
    const speeds = [0.75, 1, 1.25, 1.5, 2, 3];
    let speedIdx = 1, muted = false, saveTimer = 0, unlocked = false;
    let startMs = Number(root.dataset.startMs) || 0;
    let episode = Number(root.dataset.episode) || 0;
    let series = root.dataset.series || '';
    let caption = root.dataset.caption || '';
    let durationHint = Number(root.dataset.duration) || 0;
    const fmt = (sec) => {
      if (!isFinite(sec) || sec < 0) sec = 0;
      const s = Math.floor(sec);
      const m = Math.floor(s / 60), r = s % 60;
      return m + ':' + String(r).padStart(2, '0');
    };
    // Monochrome inline-SVG glyphs: the old ▶/⏸ text characters fell back to the
    // system emoji font in Firefox and painted as blue iOS-style icons.
    const PLAY_SVG = '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><polygon points="7 4 20 12 7 20 7 4"/></svg>';
    const PAUSE_SVG = '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><rect x="5.5" y="4" width="4.4" height="16" rx="1.2"/><rect x="14.1" y="4" width="4.4" height="16" rx="1.2"/></svg>';
    const pauseFlash = document.getElementById('watchPauseFlash');
    const loadingEl = document.getElementById('watchLoading');
    function showLoading() { if (loadingEl) loadingEl.hidden = false; }
    function hideLoading() { if (loadingEl) loadingEl.hidden = true; }
    // Show until the active element is actually playing (or already has a frame);
    // errors hide it too, and a flip never flashes it for a ready standby.
    if (video && video.readyState >= 3) hideLoading(); else showLoading();
    let flashTimer = 0;
    function flashPause() {
      if (!pauseFlash) return;
      pauseFlash.classList.add('show');
      clearTimeout(flashTimer);
      flashTimer = setTimeout(() => { pauseFlash.classList.remove('show'); }, 620);
    }
    function hidePauseFlash() {
      clearTimeout(flashTimer);
      if (pauseFlash) pauseFlash.classList.remove('show');
    }
    function setPlayIcon(playing) {
      if (playIcon) playIcon.innerHTML = playing ? PAUSE_SVG : PLAY_SVG;
      if (playBtn) playBtn.setAttribute('aria-label', playing ? 'Pause' : 'Play');
      if (stage) stage.classList.toggle('playing', playing);
    }
    function setDuration(sec) {
      if (isFinite(sec) && sec > 0) {
        if (totalLabel) totalLabel.textContent = fmt(sec);
        video.dataset.realDuration = String(sec);
      } else if (durationHint > 0 && totalLabel) totalLabel.textContent = fmt(durationHint);
    }
    function saveProgressFor(el) {
      const target = el || video;
      if (!target || !isFinite(target.duration) || target.duration <= 0) return;
      const payload = { video_id: root.dataset.id, caption, series_id: series, part: episode, position_ms: Math.round(target.currentTime * 1000), duration_ms: Math.round(target.duration * 1000) };
      fetch('/api/progress', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload), keepalive: true }).catch(() => {});
    }
    function saveProgress() { saveProgressFor(video); }
    function currentDur() {
      return isFinite(video.duration) && video.duration > 0 ? video.duration : (Number(video.dataset.realDuration) || durationHint || 0);
    }
    function updateTime() {
      const dur = currentDur();
      if (curLabel) curLabel.textContent = fmt(video.currentTime);
      if (scrub && document.activeElement !== scrub && dur > 0) scrub.value = String(Math.round((video.currentTime / dur) * 1000));
    }
    setDuration(durationHint);
    function onLoadedMeta() {
      setDuration(video.duration);
      if (startMs > 0 && !unlocked) {
        try { video.currentTime = Math.min(startMs / 1000, Math.max(0, video.duration - 0.25)); } catch (e) {}
        unlocked = true;
      }
      updateTime();
    }
    function onTimeUpdate() {
      updateTime();
      const t = Date.now();
      if (t - saveTimer > 5000) { saveTimer = t; saveProgress(); }
      const dur = video.duration;
      if (dur > 0 && isFinite(dur)) {
        watchPreload.maybeStart(video.currentTime / dur);
        watchContinuous.maybeWarm(video.currentTime / dur, dur - video.currentTime);
      }
    }
    function onPlay() {
      hideLoading();
      setPlayIcon(true);
      if (endCard) endCard.hidden = true;
      hidePauseFlash();
      watchContinuous.onPlaying();
    }
    function onPause() {
      // Transient pause of the outgoing element during a promotion/flip: the
      // promoted element is already playing, so the icon must not flip back.
      if (watchContinuous.isPromoting()) return;
      setPlayIcon(false);
      saveProgress();
      // Transient pause indicator: flash the pause glyph, then fade it out. Skip the
      // flash on natural end (the end card / auto-advance owns that moment), during
      // an episode swap (the src change fires a spurious pause while busy) and during
      // a continuous flip (the standby takes over).
      const dur = currentDur();
      const atEnd = video.ended || (dur > 0 && video.currentTime >= dur - 0.35);
      if (!atEnd && !watchSwap.isBusy() && !watchContinuous.isPromoting()) flashPause();
    }
    function onEnded() {
      setPlayIcon(false);
      saveProgress();
      if (watchAutoAdv.handleEnded()) return;
      if (endCard) endCard.hidden = false;
    }
    function onPlayingActive() { hideLoading(); watchUnavailable.hide(); }
    function onMediaError() { hideLoading(); setPlayIcon(false); watchUnavailable.show(); }
    function onCanPlay(ev) { if (ev && ev.target && ev.target.readyState >= 3) hideLoading(); }
    function onRateChange() { if (video.playbackRate !== speeds[speedIdx]) applySpeed(); }
    const videoHandlers = [
      ['loadedmetadata', onLoadedMeta],
      ['timeupdate', onTimeUpdate],
      ['play', onPlay],
      ['pause', onPause],
      ['ended', onEnded],
      ['playing', onPlayingActive],
      ['canplay', onCanPlay],
      ['error', onMediaError],
      ['ratechange', onRateChange],
    ];
    let rebindAutoAdv = () => {};
    let autoplayGate = () => true;
    function bindVideo(el) { if (el) for (const h of videoHandlers) el.addEventListener(h[0], h[1]); rebindAutoAdv(); }
    function unbindVideo(el) { if (el) for (const h of videoHandlers) el.removeEventListener(h[0], h[1]); }
    // Auto-advance to the next episode on natural playback end (Mikaeel 18 Dec, via
    // Tariq); see createWatchAutoAdvance for the seek guard and one-advance rule.
    const watchAutoAdv = createWatchAutoAdvance({
      root,
      video,
      getVideo: () => video,
      isAutoplayOn: () => autoplayGate(),
      episode,
      delayMs: 0,
      countdownMs: 0, // seamless handover: no "next episode in Xs" card
      getEpisode: () => episode,
      nav: (href) => { go(href, { autoplay: true, natural: true }); },
      getNextHref: () => {
        const n = root.querySelector('a[data-act="next"][href]');
        return n ? n.getAttribute('href') : '';
      },
      getNextLabel: () => {
        const n = root.querySelector('a[data-act="next"][href]');
        const href = n ? n.getAttribute('href') : '';
        let num = 0;
        if (href && typeof root.querySelectorAll === 'function') {
          for (const a of root.querySelectorAll('#episodeList a')) {
            if (a.getAttribute('href') === href) { num = Number(a.getAttribute('data-episode')) || 0; break; }
          }
        }
        return 'Episode ' + (num > 0 ? num : episode + 1);
      },
      onCancel: () => { if (endCard) endCard.hidden = false; },
      reducedMotion: () => !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches),
    });
    rebindAutoAdv = () => watchAutoAdv.rebind();
    watchAutoAdv.pendingTip();
    // A failed media request shows a persistent unavailable panel (with Retry and Next)
    // instead of a dead player; playing again hides it.
    const watchUnavailable = createWatchUnavailable({
      host: stage || root,
      video,
      getNextHref: () => {
        const n = root.querySelector('a[data-act="next"][href]');
        return n ? n.getAttribute('href') : '';
      },
      onRetry: () => {
        // Fresh watch page instead of the same stale media URL.
        const id = root.getAttribute('data-id') || '';
        if (id) { watchSwap.swap('/watch/' + id, { force: true }); return; }
        try { video.load(); } catch (e) {}
      },
    });
    function togglePlay() {
      // The iOS autoplay prime can leave the element muted-playing under this same
      // gesture: treat that as "not playing yet" so the first tap starts real playback
      // instead of pausing the prime.
      const priming = !!(watchUnlock.isPriming && watchUnlock.isPriming(video));
      if (video.paused || video.ended || priming) {
        if (video.ended) { video.currentTime = 0; if (endCard) endCard.hidden = true; }
        if (!unlocked || priming) { unlocked = true; video.muted = muted; }
        const p = video.play();
        if (p && p.catch) p.catch(() => { setPlayIcon(false); });
      } else {
        video.pause();
      }
    }
    if (playBtn) playBtn.addEventListener('click', togglePlay);
    // Shortcuts: Space toggles, arrows seek, a centre double tap likes and side double
    // taps seek. A heart burst confirms the like and the liked episodes persist locally
    // (liking is on-device, not a TikTok write, so it never needs a network call).
    const LIKE_KEY = 'toklib:liked';
    let liked = {};
    try { liked = JSON.parse(localStorage.getItem(LIKE_KEY) || '{}') || {}; } catch (e) {}
    const HEART_SVG = '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 21s-7.5-4.6-10-9.2C.4 8.6 2.2 5 5.7 5c2 0 3.3 1.1 4.3 2.5C11 6.1 12.3 5 14.3 5 17.8 5 19.6 8.6 22 11.8 19.5 16.4 12 21 12 21z"/></svg>';
    const MAX_TAP_HEARTS = 12;
    // TikTok-style: one heart per tap, spawned where the finger landed, capped so a
    // long tap-spam cannot pile up nodes. Each heart removes itself on animationend.
    function spawnHeartAt(x, y) {
      const host = stage || root;
      if (!host) return;
      const existing = host.querySelectorAll('.tapheart');
      for (let i = 0; i <= existing.length - MAX_TAP_HEARTS; i++) existing[i].remove();
      const h = document.createElement('span');
      h.className = 'tapheart';
      h.setAttribute('aria-hidden', 'true');
      h.style.left = x + 'px';
      h.style.top = y + 'px';
      h.style.setProperty('--r', (Math.random() * 34 - 17).toFixed(1) + 'deg');
      h.innerHTML = HEART_SVG;
      h.addEventListener('animationend', () => h.remove(), { once: true });
      setTimeout(() => h.remove(), 1000); // reduced motion has no animationend
      host.appendChild(h);
    }
    function paintLike() {
      const btn = root.querySelector('#watchLikeBtn');
      if (!btn) return;
      const on = !!liked[root.dataset.id || ''];
      btn.classList.toggle('liked', on);
      btn.setAttribute('aria-pressed', String(on));
      btn.setAttribute('aria-label', on ? 'Liked' : 'Like');
    }
    // The rail button toggles (opts.toggle). Stage taps force a like and spawn a heart
    // at the finger: a 650 ms spam window means rapid taps keep popping hearts and can
    // never flip the episode back to unliked.
    let lastLikeAt = 0;
    function doLike(opts) {
      opts = opts || {};
      const id = root.dataset.id || '';
      const now = Date.now();
      const spam = now - lastLikeAt < 650;
      lastLikeAt = now;
      if (opts.toggle) {
        if (liked[id]) delete liked[id]; else liked[id] = true;
      } else {
        liked[id] = true;
      }
      try { localStorage.setItem(LIKE_KEY, JSON.stringify(liked)); } catch (e) {}
      const on = !!liked[id];
      if (on) {
        let x = opts.clientX, y = opts.clientY;
        if (!isFinite(x) || !isFinite(y)) {
          const box = stage && stage.getBoundingClientRect ? stage.getBoundingClientRect() : null;
          x = box ? box.left + box.width / 2 : 0;
          y = box ? box.top + box.height / 2 : 0;
        }
        spawnHeartAt(x, y);
      }
      if (opts.toggle || !spam) flash(on ? 'Liked' : 'Removed from liked');
      paintLike();
    }
    paintLike();
    function seekBy(sec) {
      if (!isFinite(video.duration) || video.duration <= 0) return;
      video.currentTime = Math.min(Math.max(0, video.currentTime + sec), Math.max(0, video.duration - 0.2));
      updateTime();
      flash(sec > 0 ? 'Forward ' + sec + 's' : 'Back ' + Math.abs(sec) + 's');
    }
    const watchShortcuts = createWatchShortcuts({
      togglePlay,
      seekBy,
      like: (ev) => doLike({ forceLike: true, clientX: ev && ev.clientX, clientY: ev && ev.clientY }),
      isBlocked: () => !!(watchSwap.isBusy() || (sheet && !sheet.hidden) || (endCard && !endCard.hidden)),
    });
    const coarsePointer = () => !!(window.matchMedia && window.matchMedia('(pointer: coarse)').matches);
    if (stage) stage.addEventListener('click', (ev) => {
      if (ev.target.closest('.watchrail') || ev.target.closest('a') || ev.target.closest('button')) return;
      if (root.classList.contains('uihidden') || root.classList.contains('controls-hidden')) { revealUi(); return; }
      if (watchShortcuts.tap(ev, coarsePointer())) return;
    });
    // Desktop counterpart of the touch double tap: a double click likes.
    if (stage) stage.addEventListener('dblclick', (ev) => {
      if (ev.target.closest('.watchrail') || ev.target.closest('a') || ev.target.closest('button')) return;
      doLike({ forceLike: true, clientX: ev.clientX, clientY: ev.clientY });
    });
    document.addEventListener('keydown', (ev) => { watchShortcuts.keydown(ev); });
    // Scrub preview: while dragging the scrubber, a small frame thumbnail (a muted second
    // <video> seeking to the target time, drawn to a canvas) shows where you would land.
    // Same-origin media, so the canvas is not tainted.
    const scrubPreview = document.createElement('div');
    scrubPreview.className = 'scrubpreview';
    scrubPreview.hidden = true;
    const pvCanvas = document.createElement('canvas');
    pvCanvas.width = 160;
    pvCanvas.height = 90;
    const pvLabel = document.createElement('span');
    pvLabel.className = 'scrubpreviewtime';
    scrubPreview.append(pvCanvas, pvLabel);
    root.append(scrubPreview);
    const pvVideo = document.createElement('video');
    pvVideo.muted = true;
    pvVideo.playsInline = true;
    pvVideo.preload = 'metadata';
    pvVideo.src = video.currentSrc || video.src || '';
    let pvReady = false, pvPending = -1;
    pvVideo.addEventListener('loadedmetadata', () => { pvReady = true; if (pvPending >= 0) pvVideo.currentTime = pvPending; });
    pvVideo.addEventListener('seeked', () => {
      const c = pvCanvas.getContext && pvCanvas.getContext('2d');
      if (!c || !pvVideo.videoWidth || !pvVideo.videoHeight) return;
      const scale = Math.max(pvCanvas.width / pvVideo.videoWidth, pvCanvas.height / pvVideo.videoHeight);
      const dw = pvVideo.videoWidth * scale, dh = pvVideo.videoHeight * scale;
      c.drawImage(pvVideo, (pvCanvas.width - dw) / 2, (pvCanvas.height - dh) / 2, dw, dh);
    });
    function previewAt(frac) {
      const dur = currentDur();
      if (!(dur > 0)) return;
      const t = Math.min(Math.max(0, frac * dur), Math.max(0, dur - 0.1));
      pvLabel.textContent = fmt(t);
      pvPending = t;
      if (pvReady) pvVideo.currentTime = t;
    }
    if (scrub) {
      scrub.addEventListener('pointerdown', () => { scrubPreview.hidden = false; previewAt(Number(scrub.value) / 1000); });
      scrub.addEventListener('input', () => {
        const dur = currentDur();
        if (dur > 0) { video.currentTime = (Number(scrub.value) / 1000) * dur; updateTime(); }
        if (!scrubPreview.hidden) previewAt(Number(scrub.value) / 1000);
      });
      const hidePreview = () => { scrubPreview.hidden = true; };
      scrub.addEventListener('pointerup', hidePreview);
      scrub.addEventListener('pointercancel', hidePreview);
      scrub.addEventListener('blur', hidePreview);
    }
    // Playback rate carries across episode swaps and auto-advance (Mikaeel 18 Dec via
    // Soren): the element rate and the button label are re-applied whenever the rate
    // drifts from the user's choice, so a src change can never silently reset it to 1x.
    function applySpeed() {
      video.playbackRate = speeds[speedIdx];
      if (speedBtn) speedBtn.textContent = speeds[speedIdx] === 1 ? '1x' : speeds[speedIdx] + 'x';
    }
    if (speedBtn) speedBtn.addEventListener('click', () => {
      speedIdx = (speedIdx + 1) % speeds.length;
      applySpeed();
    });
    function setMuted(m) {
      muted = m;
      video.muted = m;
      if (muteBtn) { muteBtn.textContent = m ? 'Unmute' : 'Mute'; muteBtn.setAttribute('aria-label', m ? 'Unmute' : 'Mute'); }
    }
    if (muteBtn) muteBtn.addEventListener('click', () => setMuted(!muted));
    let sheetTimer, backdropTimer;
    const openSheet = () => {
      clearTimeout(sheetTimer); clearTimeout(backdropTimer);
      sheet.hidden = false;
      if (backdrop) backdrop.hidden = false;
      requestAnimationFrame(() => { sheet.classList.add('open'); if (backdrop) backdrop.classList.add('on'); });
    };
    const closeSheet = () => {
      sheet.classList.remove('open'); sheetTimer = setTimeout(() => sheet.hidden = true, 380);
      backdrop.classList.remove('on'); backdropTimer = setTimeout(() => backdrop.hidden = true, 300);
    };
    // In-place episode swap: one player DOM, one <video>, pushState URL, crossfade.
    const spinEl = document.createElement('div');
    spinEl.id = 'watchSwapSpin';
    spinEl.className = 'watchswapspin';
    spinEl.hidden = true;
    spinEl.setAttribute('role', 'status');
    spinEl.setAttribute('aria-label', 'Loading episode');
    (stage || root).appendChild(spinEl);
    const watchSwap = createWatchSwap({
      root,
      video,
      getVideo: () => video,
      stage,
      getSpinner: () => spinEl,
      reducedMotion: () => !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches),
      onSwap: (info) => {
        episode = Number(root.dataset.episode) || 0;
        startMs = Number(root.dataset.startMs) || 0;
        durationHint = Number(root.dataset.duration) || 0;
        caption = root.dataset.caption || '';
        series = root.dataset.series || '';
        if (startMs > 0 && !info.continuous) unlocked = false;
        if (info.continuous) unlocked = true;
        setDuration(durationHint);
        updateTime();
        watchPreload.reset();
        watchAutoAdv.reset();
        try { if (typeof watchContinuous !== 'undefined' && watchContinuous.warmBoth) watchContinuous.warmBoth(); } catch (e) {}
        // The post-flip toast belongs to the old page-navigation path only.
        if (!info.continuous) watchAutoAdv.pendingTip();
        if (epNote && sheet && !sheet.hidden) epNote.textContent = episode > 0 ? ('Episode ' + episode + ' · ' + sheet.querySelectorAll('#episodeList .epbtn').length + ' episodes') : '';
        applySpeed();
        // Ride-along: the scrub preview follows the episode that is actually active.
        pvReady = false;
        pvVideo.src = video.currentSrc || video.src || '';
        if (video && video.readyState >= 3) hideLoading(); else if (!info.continuous) showLoading();
        if (info.continuous) setPlayIcon(true);
        paintLike();
        clearPreview();
        announceSwapped();
        if (info.wasPlaying) {
          const p = video.play();
          if (p && p.catch) p.catch(() => { setPlayIcon(false); });
        }
      },
    });
    // One path for every episode change: natural end, rail/sheet/end-card jumps and
    // Back. The continuous engine takes over when the standby is ready; otherwise the
    // existing single-element swap runs unchanged.
    function go(href, opt) {
      opt = opt || {};
      watchAutoAdv.reset();
      clearPreview();
      const took = watchContinuous.promote(href, opt);
      if (!took) watchSwap.swap(href, opt);
      // No "Moved to episode N" pill on an in-place move.
      try { sessionStorage.removeItem('toklib:autoadv'); } catch (e) {}
      return took;
    }
    window.addEventListener('popstate', () => {
      go(location.pathname + location.search, { pop: true });
    });
    // Collapsible control rail (Mikaeel 18 Dec, via Soren): the chevron handle collapses
    // the rail off-screen (tap or iOS-style edge drag) and leaves an edge tab to bring it
    // back; the collapsed state persists for the session.
    // Fullscreen hide-all-buttons (Mikaeel 18 Dec, via Soren): hides the rail and bottom
    // bar and enters fullscreen; tap or hover reveals them again; the rail edge tab stays
    // as the bring-back affordance.
    function setUiHidden(h) { root.classList.toggle('uihidden', h); }
    // Every reveal path resets the auto-hide timer in player.js too: without this a
    // tap could bring the controls back and the old 3 s timer hide them again at once,
    // leaving buttons that look visible but cannot be tapped.
    function revealUi() { setUiHidden(false); root.classList.remove('controls-hidden'); root.dispatchEvent(new CustomEvent('toklib:reveal')); }
    // The fullscreen button itself is handled in player.js (page-scoped): element
    // fullscreen where the browser has it, in-page immersive mode on iPhone, where the
    // native video player would hide our controls and the next-episode handover.
    root.addEventListener('pointermove', () => { if (root.classList.contains('uihidden')) revealUi(); });
    root.addEventListener('pointerdown', () => { if (root.classList.contains('uihidden')) revealUi(); }, { passive: true });
    document.addEventListener('fullscreenchange', () => { if (!document.fullscreenElement) revealUi(); });
    // One delegated click handler for every in-place episode target plus the rail
    // buttons that used to be bound directly, so swapped-in rail/sheet markup keeps
    // working without re-binding or duplicating listeners.
    root.addEventListener('click', (ev) => {
      const t = ev.target.closest('a[data-act="prev"][href], a[data-act="next"][href], a.epbtn[href^="/watch/"], #endCard a.bigplay[href^="/watch/"]');
      if (t) {
        ev.preventDefault();
        go(t.getAttribute('href'));
        return;
      }
      const lk = ev.target.closest('[data-act="like"]');
      if (lk) { doLike({ toggle: true }); return; }
      const ep = ev.target.closest('button[data-act="episodes"]');
      if (ep) {
        openSheet();
        if (epNote) epNote.textContent = episode > 0 ? ('Episode ' + episode + ' · ' + sheet.querySelectorAll('#episodeList .epbtn').length + ' episodes') : '';
        return;
      }
      const nx = ev.target.closest('button[data-act="next"][data-locked-next]');
      if (nx) {
        openSheet();
        if (epNote) epNote.textContent = 'Episode ' + nx.dataset.lockedNext + ' is paid/locked and skipped.';
      }
    });
    if (endCard) endCard.addEventListener('click', (ev) => {
      // Delegated: the end card innerHTML is re-mirrored on every swap, so the
      // Replay / skip nodes are new each time but this handler survives.
      const skip = ev.target.closest('#nextDramaSkip');
      if (skip) {
        const box = endCard.querySelector('#nextDrama');
        if (box) box.hidden = true;
        return;
      }
      const rp = ev.target.closest('#endReplay');
      if (!rp) return;
      video.currentTime = 0;
      endCard.hidden = true;
      unlocked = true;
      video.muted = muted;
      const p = video.play();
      if (p && p.catch) p.catch(() => {});
    });
    if (closeSheetBtn) closeSheetBtn.addEventListener('click', closeSheet);
    if (backdrop) backdrop.addEventListener('click', closeSheet);
    if (sheet) sheet.addEventListener('click', (ev) => {
      const t = ev.target.closest('a.epbtn[href^="/watch/"]');
      if (t) {
        ev.preventDefault();
        closeSheet();
        go(t.getAttribute('href'));
      }
    });
    document.addEventListener('keydown', (ev) => {
      if (ev.key === 'Escape' && sheet && !sheet.hidden) closeSheet();
    });
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) { saveProgress(); video.pause(); }
    });
    window.addEventListener('pagehide', saveProgress);
    const watchGestures = createWatchNextGestures({
      root,
      getNextControl: () => root.querySelector('[data-act="next"]'),
      getPrevControl: () => root.querySelector('a[data-act="prev"][href]'),
      isSheetOpen: () => !!((sheet && !sheet.hidden) || (backdrop && !backdrop.hidden)),
      isOverlayOpen: () => !!(endCard && !endCard.hidden) || root.dataset.swiping === '1',
      onPreview: (dir) => { if (!dir) clearPreview(); },
    });
    watchGestures.bind();

    const watchPreload = createWatchNextPreload({
      getNextHref: () => {
        const n = root.querySelector('a[data-act="next"][href]');
        return n ? n.getAttribute('href') : '';
      },
      getCurrentId: () => root.dataset.id || '',
      getNextPlay: () => root.dataset.nextPlay || '',
      fetchMedia: (u, i) => fetch(u, i),
      fetchPage: (u, i) => fetch(u, i),
      newController: () => new AbortController(),
    });
    const watchMarks = {};
    let preloadInfo = null;
    try { preloadInfo = JSON.parse(sessionStorage.getItem('toklib:preload') || 'null'); } catch (e) {}
    if (preloadInfo && preloadInfo.id === (root.dataset.id || '')) {
      try { sessionStorage.removeItem('toklib:preload'); } catch (e) {}
      video.addEventListener('loadeddata', () => { watchMarks.since_preload_ms = Date.now() - Number(preloadInfo.at || Date.now()); }, { once: true });
    }
    video.addEventListener('loadeddata', () => { watchMarks.loadeddata = performance.now(); });
    video.addEventListener('playing', () => { watchMarks.playing = performance.now(); });
    window.addEventListener('pagehide', () => watchPreload.abort('pagehide'), { once: true });
    // Continuous playback: warm standby episode, frame-true flip, one toggle.
    function saveProgressStarted() {
      const dur = isFinite(video.duration) && video.duration > 0 ? video.duration : durationHint;
      const payload = { video_id: root.dataset.id, caption, series_id: series, part: episode, position_ms: 0, duration_ms: Math.round((dur || 0) * 1000) };
      fetch('/api/progress', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload), keepalive: true }).catch(() => {});
    }
    const watchContinuous = createWatchContinuous({
      root,
      getActive: () => video,
      getStandby: standbyEl,
      preparePage: (href) => watchSwap.prepare(href),
      commitPage: (prep, o) => watchSwap.commit(prep, o),
      fetchMedia: (u, i) => fetch(u, i),
      getNextHref: () => {
        const n = root.querySelector('a[data-act="next"][href]');
        return n ? n.getAttribute('href') : '';
      },
      getCurrentId: () => root.dataset.id || '',
      saveStarted: saveProgressStarted,
      saveCurrent: (el) => saveProgressFor(el),
      bindVideo: bindVideo,
      unbindVideo: unbindVideo,
      onActive: (el) => { video = el; rebindAutoAdv(); },
      onFallback: (href, opt) => watchSwap.swap(href, opt),
      onFlip: () => { clearPreview(); announceSwapped(); if (video && video.readyState >= 3) hideLoading(); else showLoading(); },
      activeMuted: () => muted,
      getPrevStandby: () => videoC,
      getPrevHref: () => root.dataset.prevHref || (root.querySelector('a[data-act="prev"][href]') || {}).href || '',
      onPrevReady: () => {},
    });
    watchContinuous.warmBoth(); // episode start: buffer next and previous immediately
    const contBtn = document.getElementById('watchContinuous');
    function paintContinuous() {
      if (!contBtn) return;
      const on = watchContinuous.isEnabled();
      // The button holds an SVG icon: never write textContent or the icon is wiped
      // and the label overlaps it. State is carried by aria and the .on class.
      contBtn.setAttribute('aria-pressed', on ? 'true' : 'false');
      contBtn.classList.toggle('on', on);
      contBtn.setAttribute('aria-label', on ? 'Autoplay on' : 'Autoplay off');
      contBtn.setAttribute('title', on ? 'Autoplay on' : 'Autoplay off');
    }
    if (contBtn) contBtn.addEventListener('click', () => { watchContinuous.setEnabled(!watchContinuous.isEnabled()); paintContinuous(); });
    paintContinuous();
    // iOS PWA autoplay: prime both elements once, on the first user gesture, with a
    // muted play then pause, so a later unmuted play is not blocked.
    const watchUnlock = createWatchUnlock({ getElements: () => [videoA, videoB, videoC].filter(Boolean) });
    const unlockOnce = () => watchUnlock.unlock();
    ['pointerdown', 'touchend', 'keydown'].forEach((ev) => document.addEventListener(ev, unlockOnce, { once: true }));
    autoplayGate = () => watchContinuous.isEnabled();
    window.__toklibWatchPerf = () => {
      const nav = performance.getEntriesByType('navigation')[0];
      return Object.assign(watchPreload.state(), {
        marks: Object.assign({}, watchMarks),
        nav_ttfb_ms: nav ? nav.responseStart - nav.requestStart : null,
        continuous: watchContinuous.state(),
      });
    };
    bindVideo(video);
    try {
      unlocked = true;
      video.muted = muted;
      const p = video.play();
      // iOS autoplay rejection: the frame (if any) is already in, so drop the
      // spinner instead of leaving it up until the first tap.
      if (p && p.catch) p.catch(() => hideLoading());
    } catch { hideLoading(); }
    updateTime();
    // Small surface for the page-scoped player.js: it owns layout, drawer and extra
    // controls without duplicating the playback state machine.
    window.__toklibWatch = {
      getVideo: () => video,
      togglePlay,
      seekBy,
      go,
      warm: (href) => watchContinuous.start(href, {}),
      openSheet,
      closeSheet,
      isSheetOpen: () => !!(sheet && !sheet.hidden),
      // Swipe neighbours: only the episode actually warmed for that direction is
      // worth sliding in, never whichever element happens to sit in standby.
      getStandby: (dir) => (dir === 'prev' ? videoC : standbyEl()),
      isStandbyReady: (dir) => {
        const idOf = (href) => (String(href || '').match(/\/watch\/([0-9]{5,25})/) || [])[1] || '';
        if (dir === 'prev') {
          const anchor = root.querySelector('a[data-act="prev"][href]');
          const want = idOf(root.dataset.prevHref || (anchor && anchor.getAttribute('href')));
          return !!(want && videoC && videoC.readyState >= 3 && idOf(watchContinuous.prevHref()) === want);
        }
        const anchor = root.querySelector('a[data-act="next"][href]');
        const want = idOf(anchor && anchor.getAttribute('href'));
        const st = watchContinuous.state();
        return !!(want && st.ready && idOf(st.href) === want);
      },
      // True while any episode handover is in flight: the controls must not pop
      // back just because a swap fires programmatic play/pause events.
      isSwapping: () => !!(watchSwap.isBusy() || watchContinuous.isPromoting() || watchAutoAdv.isAdvanced()),
      like: doLike,
      liked: () => !!liked[root.dataset.id || ''],
      isMuted: () => muted,
      toggleMute: () => setMuted(!muted),
      setVolume: (val) => {
        const v = Math.min(1, Math.max(0, Number(val) || 0));
        video.volume = v;
        if (v === 0 && !muted) setMuted(true);
        else if (v > 0 && muted) setMuted(false);
      },
    };
  }

  // Instant-style page prefetch on hover/touch/focus. Disabled with ?noprefetch=1 for the bench
  // and automatically skipped on save-data / 2g inside the scheduler.
  if (!/[?&]noprefetch=1/.test(location.search)) {
    const linkPrefetch = createLinkPrefetch({});
    linkPrefetch.bind(document);
    window.__toklibPrefetch = linkPrefetch;
    window.addEventListener('pagehide', () => linkPrefetch.stop(), { once: true });
  }

  // Clerk sign-in (server pages): the SDK comes from the instance's own frontend
  // origin, which the CSP allows only when sign-in is configured.
  const clerkRoot = document.getElementById('clerkSignIn') || document.getElementById('clerkSignUp');
  const clerkPk = (clerkRoot && clerkRoot.dataset.clerkPk) || document.body.dataset.clerkPk || '';
  const clerkScript = (clerkRoot && clerkRoot.dataset.clerkScript) || document.body.dataset.clerkScript || '';
  const clerkUiScript = (clerkRoot && clerkRoot.dataset.clerkUi) || document.body.dataset.clerkUi || '';
  // Profile cookie contract (server reads it in viewerForUser): numeric id,
  // Path=/, SameSite=Lax, 1 year, Secure only on https.
  const profileCookieSuffix = '; Path=/; SameSite=Lax' + (location.protocol === 'https:' ? '; Secure' : '');
  function setProfileCookie(id) {
    if (!id) { clearProfileCookie(); return; }
    try { document.cookie = 'toklib_profile=' + encodeURIComponent(id) + '; Max-Age=' + (365 * 24 * 60 * 60) + profileCookieSuffix; } catch (e) {}
  }
  function clearProfileCookie() {
    try { document.cookie = 'toklib_profile=; Max-Age=0' + profileCookieSuffix; } catch (e) {}
  }
  let clerkInstance = null;
  let navigated = false;
  if (clerkPk && clerkScript) {
    const loadScript = (src, attrs) => new Promise((resolve, reject) => {
      const sc = document.createElement('script');
      sc.src = src;
      sc.async = true;
      sc.crossOrigin = 'anonymous';
      Object.entries(attrs || {}).forEach(([k, v]) => sc.setAttribute(k, v));
      sc.onload = () => resolve();
      sc.onerror = () => reject(new Error('script load failed'));
      document.head.append(sc);
    });
    const loadClerk = async () => {
      // Clerk v6 keeps the UI components in their own bundle: load it first and hand
      // the constructor to load(), otherwise mountSignIn throws.
      if (clerkUiScript && !window.__internal_ClerkUICtor) {
        await loadScript(clerkUiScript).catch(() => {});
      }
      if (!window.Clerk) {
        await loadScript(clerkScript, { 'data-clerk-publishable-key': clerkPk });
      }
      const opts = { publishableKey: clerkPk };
      if (window.__internal_ClerkUICtor) opts.ui = { ClerkUI: window.__internal_ClerkUICtor };
      await window.Clerk.load(opts);
      return window.Clerk;
    };
    // The server session outlives Clerk's short-lived cookie: exchange a fresh token
    // for it before leaving the sign-in page, and only navigate when it is stored.
    const syncServerSession = async (clerk) => {
      try {
        const token = clerk.session ? await clerk.session.getToken() : null;
        if (!token) return false;
        const res = await fetch('/api/auth/session', {
          method: 'POST',
          credentials: 'same-origin',
          headers: { Authorization: 'Bearer ' + token },
        });
        return res.ok;
      } catch (e) { return false; }
    };
    const leaveAfterSync = (clerk, redirect) => {
      syncServerSession(clerk).then((ok) => {
        if (ok) { location.href = redirect; return; }
        // A failed/slow sync must not lock the page: allow the next user event to retry.
        navigated = false;
        flash('Sign-in could not be saved. Try again.');
      });
    };
    if (clerkRoot) {
      clerkRoot.setAttribute('aria-busy', 'true');
      clerkRoot.innerHTML = '<p class="muted" role="status">Loading sign in…</p>';
    }
    const clerkTimeout = new Promise((_, rej) => setTimeout(() => rej(new Error('sign-in load timed out')), 10000));
    Promise.race([loadClerk(), clerkTimeout]).then((clerk) => {
      if (clerkRoot) clerkRoot.setAttribute('aria-busy', 'false');
      clerkInstance = clerk;
      // Admin sign-in lands on /admin; the viewer's own sign-in lands on /profiles.
      const redirect = (clerkRoot && clerkRoot.dataset.clerkRedirect) || '/profiles';
      if (clerkRoot) {
        // iOS keeps a Home Screen app's cookies apart from Safari's, so an OAuth
        // round trip through Safari never comes back. Email sign-in stays inside.
        if (window.navigator.standalone === true) {
          const note = document.createElement('p');
          note.className = 'pwa-signin-note';
          note.textContent = 'In the Home Screen app, sign in with email: iOS keeps Safari sign-in separate from this app.';
          clerkRoot.parentNode.insertBefore(note, clerkRoot);
        }
        if (clerk.user) { leaveAfterSync(clerk, redirect); return; }
        clerk.addListener(({ user }) => {
          if (user && !navigated) { navigated = true; leaveAfterSync(clerk, redirect); }
        });
        // afterSignInUrl/afterSignUpUrl point at the same redirect the listener
        // uses, so a Google/OAuth return does not fall back to /. /profiles only
        // reads the server session (it does not sync it), so a native navigation
        // that lands before syncServerSession finishes bounces back to /signin,
        // where the clerk.user check above re-syncs and forwards again.
        const mountOpts = { signInUrl: '/signin', signUpUrl: '/signup', afterSignInUrl: redirect, afterSignUpUrl: redirect };
        if (clerkRoot.dataset.clerkMode === 'signup') clerk.mountSignUp(clerkRoot, mountOpts);
        else clerk.mountSignIn(clerkRoot, mountOpts);
      }
    }).catch(() => {
      if (clerkRoot) {
        clerkRoot.setAttribute('aria-busy', 'false');
        clerkRoot.innerHTML = '<p class="muted" role="status">Sign in is taking a moment.</p><button type="button" class="tl-btn tl-btn-primary tl-btn-block" onclick="location.reload()">Try again</button>';
      }
      flash('Sign-in could not load. Try again in a moment.');
    });
  }
  // Sign out revokes the server session first, then ends the Clerk session. Bound
  // outside loadClerk() so they work even when Clerk fails to load.
  const serverSignOut = () => fetch('/api/auth/signout', { method: 'POST', credentials: 'same-origin' }).catch(() => {});
  const signOutViewer = () => {
    clearProfileCookie();
    serverSignOut().then(() => (clerkInstance ? clerkInstance.signOut() : Promise.resolve())).then(() => { location.href = '/signin'; });
  };
  const out = document.getElementById('signOutBtn');
  if (out) out.addEventListener('click', signOutViewer);
  document.querySelectorAll('[data-signout]').forEach((btn) => btn.addEventListener('click', signOutViewer));
  const adminOut = document.getElementById('adminSignOut');
  if (adminOut) adminOut.addEventListener('click', () => {
    clearProfileCookie();
    serverSignOut().then(() => (clerkInstance ? clerkInstance.signOut() : Promise.resolve())).then(() => { location.href = '/admin/login'; });
  });

  // Profile picker: the choice lives in localStorage and rides along as X-Profile-Id.
  const profileGrid = document.getElementById('profileGrid');
  if (profileGrid) {
    const picked = localStorage.getItem('toklibProfile');
    if (picked && !profileGrid.querySelector('[data-profile-id="' + picked + '"]')) {
      // The picked profile no longer exists: drop both stores.
      localStorage.removeItem('toklibProfile');
      clearProfileCookie();
    } else if (picked) setProfileCookie(picked);
    const manageBtn = document.getElementById('manageProfilesBtn');
    if (manageBtn) manageBtn.addEventListener('click', () => {
      const on = document.body.classList.toggle('editing-profiles');
      manageBtn.setAttribute('aria-pressed', String(on));
      manageBtn.textContent = on ? 'Done' : 'Manage profiles';
    });
    document.querySelectorAll('[data-close-sheet]').forEach((b) => b.addEventListener('click', () => { const s = b.closest('.bottomsheet'); if (s) s.hidden = true; }));
    const addTile = document.getElementById('addProfileTile');
    if (addTile) addTile.addEventListener('click', () => { const s = document.getElementById('addSheet'); if (s) s.hidden = false; });
    profileGrid.addEventListener('click', (ev) => {
      const card = ev.target.closest('[data-profile-id]');
      if (!card) return;
      if (document.body.classList.contains('editing-profiles')) {
        const idEl = document.getElementById('renameProfileId');
        const nameEl = document.getElementById('renameProfileName');
        const kidsEl = document.getElementById('renameProfileKids');
        const sheet = document.getElementById('renameSheet');
        const status = document.getElementById('renameProfileStatus');
        const delBtn = document.getElementById('deleteProfileBtn');
        const hint = document.getElementById('deleteProfileHint');
        if (idEl) idEl.value = card.dataset.profileId;
        if (nameEl) nameEl.value = card.dataset.profileName || '';
        if (kidsEl) kidsEl.checked = card.dataset.profileKids === '1';
        if (status) status.textContent = '';
        if (delBtn) delBtn.disabled = card.dataset.profileActive === '1';
        if (hint) hint.hidden = card.dataset.profileActive !== '1';
        if (sheet) sheet.hidden = false;
        return;
      }
      const rememberBox = document.getElementById('rememberProfile');
      const remember = !!(rememberBox && rememberBox.checked);
      localStorage.setItem('toklibProfile', card.dataset.profileId);
      fetch('/api/profiles/select', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: Number(card.dataset.profileId), remember }) })
        .catch(() => setProfileCookie(card.dataset.profileId))
        .then(() => { location.href = '/'; });
    });
    const newForm = document.getElementById('newProfileForm');
    if (newForm) newForm.addEventListener('submit', (ev) => {
      ev.preventDefault();
      const name = document.getElementById('newProfileName').value.trim();
      const kids = document.getElementById('newProfileKids');
      if (!name) return;
      fetch('/api/profiles', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name, is_kids: !!(kids && kids.checked) }) })
        .then((res) => { if (res.ok) location.reload(); else flash('Could not add the profile.'); })
        .catch(() => flash('Could not add the profile.'));
    });
    // Delete confirm: a second sheet, because deleting a profile is permanent.
    const delBtn = document.getElementById('deleteProfileBtn');
    const delSheet = document.getElementById('deleteProfileSheet');
    const delConfirm = document.getElementById('confirmDeleteProfile');
    const delStatus = document.getElementById('deleteProfileStatus');
    if (delBtn && delSheet) delBtn.addEventListener('click', () => {
      const idEl = document.getElementById('renameProfileId');
      const nameEl = document.getElementById('renameProfileName');
      const nameOut = document.getElementById('deleteProfileName');
      if (nameOut) nameOut.textContent = (nameEl && nameEl.value.trim()) || 'this profile';
      if (delStatus) delStatus.textContent = '';
      delSheet.dataset.profileId = idEl ? idEl.value : '';
      delSheet.hidden = false;
    });
    if (delConfirm) delConfirm.addEventListener('click', async () => {
      const id = Number(delSheet && delSheet.dataset.profileId);
      if (!id) return;
      delConfirm.disabled = true;
      try {
        await api('/api/profiles/delete', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id, confirm: true }) });
        location.reload();
      } catch (e) {
        if (delStatus) delStatus.textContent = e.status === 409
          ? 'This profile cannot be deleted right now. Switch to another profile first.'
          : 'Could not delete the profile. Try again.';
        delConfirm.disabled = false;
      }
    });
  }

  // Every same-origin API call carries the picked profile.
  const pickedProfile = localStorage.getItem('toklibProfile');
  if (pickedProfile) {
    const plainFetch = window.fetch.bind(window);
    window.fetch = (input, init) => {
      // Resolve the real target first: startsWith('/') would also match protocol-relative
      // URLs, and a URL object has no .url.
      let target = null;
      try {
        const raw = typeof input === 'string' ? input : (input && input.url) || String(input);
        target = new URL(raw, location.href);
      } catch (_) {
        target = null;
      }
      if (target && target.origin === location.origin) {
        init = Object.assign({}, init);
        const h = new Headers(init.headers || (typeof input !== 'string' ? input.headers : undefined));
        h.set('X-Profile-Id', pickedProfile);
        init.headers = h;
      }
      return plainFetch(input, init);
    };
  }

  // Onboarding: genre picks from the existing genre list only.
  const onboardingEl = document.getElementById('onboardingGenres');
  if (onboardingEl) {
    fetch('/api/onboarding/genres')
      .then((res) => res.json())
      .then((d) => {
        const picks = new Set((d.picks || []).map(Number));
        const genreIcon = (name) => {
          const n = String(name || '').toLowerCase();
          if (/romance|love|marriage/.test(n)) return 'M12 21.35l-1.45-1.32C5.4 15.36 2 12.28 2 8.5 2 5.42 4.42 3 7.5 3c1.74 0 3.41.81 4.5 2.09C13.09 3.81 14.76 3 16.5 3 19.58 3 22 5.42 22 8.5c0 3.78-3.4 6.86-8.55 11.54L12 21.35z';
          if (/horror|thriller|mystery|suspense/.test(n)) return 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20Zm-3.5 5.5a1.8 1.8 0 1 1 0 3.6 1.8 1.8 0 0 1 0-3.6Zm7 0a1.8 1.8 0 1 1 0 3.6 1.8 1.8 0 0 1 0-3.6ZM12 18c-1.4 0-2.6-1.1-2.6-2.5h5.2C14.6 16.9 13.4 18 12 18z';
          if (/action|adventure|war|spy|crime/.test(n)) return 'M13 2 4 14h6l-1 8 9-12h-6l1-8z';
          if (/comedy|funny/.test(n)) return 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20Zm-3.5 7a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3Zm7 0a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3ZM7 14.5c1.2 2 2.9 3 5 3s3.8-1 5-3h-2c-.7 1-1.6 1.5-3 1.5s-2.3-.5-3-1.5H7z';
          if (/fantasy|magic|supernatural|wuxia|historical|epic/.test(n)) return 'M12 2l2.4 6.1L21 9l-5.3 4.5L17.5 20 12 16.8 6.5 20l1.8-6.5L3 9l6.6-.9L12 2z';
          if (/family|kids|child/.test(n)) return 'M12 12a5 5 0 1 0 0-10 5 5 0 0 0 0 10zm-7 10c0-3.3 3.1-5 7-5s7 1.7 7 5v1H5v-1z';
          if (/drama|melodrama/.test(n)) return 'M4 5h16a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1zm2 4h12v2H6V9zm0 4h8v2H6v-2z';
          return 'M12 2a7 7 0 0 1 7 7c0 2.4-1.2 4.5-3 5.8V20h-8v-5.2C6.2 13.5 5 11.4 5 9a7 7 0 0 1 7-7zm0 2a5 5 0 0 0-5 5c0 1.8.9 3.4 2.4 4.4V8.5A3.5 3.5 0 0 1 12 5a3.5 3.5 0 0 1 3.5 3.5v1.4A4.9 4.9 0 0 0 17 9a5 5 0 0 0-5-5z';
        };
        for (const g of d.genres || []) {
          const label = document.createElement('label');
          label.className = 'profilecard tl-genrepick';
          const cb = document.createElement('input');
          cb.type = 'checkbox'; cb.value = String(g.id); cb.checked = picks.has(Number(g.id));
          const ico = document.createElement('span'); ico.className = 'tl-genre-ico'; ico.setAttribute('aria-hidden', 'true');
          const svg = document.createElement('svg');
          svg.setAttribute('viewBox', '0 0 24 24'); svg.setAttribute('fill', 'currentColor');
          const path = document.createElement('path');
          path.setAttribute('d', genreIcon(g.name)); svg.appendChild(path); ico.appendChild(svg);
          const name = document.createElement('span'); name.className = 'tl-genre-name'; name.textContent = g.name;
          label.append(cb, ico, name);
          onboardingEl.appendChild(label);
        }
      })
      .catch(() => {});
    const save = document.getElementById('onboardingSave');
    if (save) save.addEventListener('click', () => {
      const ids = Array.from(onboardingEl.querySelectorAll('input[type=checkbox]:checked')).map((cb) => Number(cb.value));
      fetch('/api/onboarding/genres', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ genre_ids: ids }) })
        .then(() => { location.href = '/'; })
        .catch(() => { location.href = '/'; });
    });
  }

  // Discover: live results as you type, no Search button. Debounced fetch of the
  // discoverItems fragment; clearing restores the list that was on the page.
  const dishInput = document.getElementById('dishSearch');
  const discResults = document.getElementById('discResults');
  if (dishInput && discResults) {
    const initialHTML = discResults.innerHTML;
    let discTimer = 0, discSeq = 0;
    dishInput.addEventListener('input', () => {
      clearTimeout(discTimer);
      const q = dishInput.value.trim();
      if (!q) { discSeq++; discResults.removeAttribute('aria-busy'); discResults.innerHTML = initialHTML; return; }
      discTimer = setTimeout(() => {
        const seq = ++discSeq;
        discResults.setAttribute('aria-busy', 'true');
        fetch('/discover?q=' + encodeURIComponent(q) + '&format=html', { headers: { Accept: 'text/html' } })
          .then((r) => r.ok ? r.text() : Promise.reject(new Error(r.status)))
          .then((html) => { if (seq === discSeq) { discResults.innerHTML = html; applyDiscoverSort(); } })
          .catch(() => { if (seq === discSeq) discResults.innerHTML = '<div class="tl-errorstate" role="alert"><span class="tl-errorstate-icon" aria-hidden="true">!</span><h2>Search did not load</h2><p>Check your connection and type again.</p></div>'; })
          .finally(() => { if (seq === discSeq) discResults.removeAttribute('aria-busy'); });
      }, 300);
    });
  }

  // Discover sort: /discover has no server sort parameter, so the control
  // reorders the rendered rows by their real numbers. The choice lives in the
  // URL (?sort=) so it survives a reload and the back button.
  const sortSelect = document.getElementById('discoverSort');
  function applyDiscoverSort() {
    if (!sortSelect) return;
    const list = document.querySelector('#discResults .dramalist');
    if (!list) return;
    const rows = Array.from(list.children).filter((n) => n.classList && n.classList.contains('dramarow'));
    rows.forEach((row, i) => { if (row.dataset.orig === undefined) row.dataset.orig = String(i); });
    const num = (row, key) => Number(row.dataset[key]) || 0;
    const cmp = {
      views: (a, b) => num(b, 'views') - num(a, 'views'),
      episodes: (a, b) => num(b, 'episodes') - num(a, 'episodes'),
      newest: (a, b) => num(b, 'release') - num(a, 'release'),
      title: (a, b) => String(a.dataset.title || '').localeCompare(String(b.dataset.title || ''), 'en', { sensitivity: 'base' }),
    }[sortSelect.value];
    const ordered = rows.slice().sort(cmp || ((a, b) => num(a, 'orig') - num(b, 'orig')));
    ordered.forEach((row) => list.append(row));
    list.classList.toggle('is-sorted', !!cmp);
  }
  if (sortSelect) {
    const initialSort = new URLSearchParams(location.search).get('sort');
    if (initialSort && Array.from(sortSelect.options).some((o) => o.value === initialSort)) sortSelect.value = initialSort;
    applyDiscoverSort();
    sortSelect.addEventListener('change', () => {
      const url = new URL(location.href);
      if (sortSelect.value === 'default') url.searchParams.delete('sort');
      else url.searchParams.set('sort', sortSelect.value);
      history.replaceState(null, '', url);
      applyDiscoverSort();
    });
  }

  const watchRootEl = document.getElementById('watchRoot');
  if (watchRootEl) initWatch(watchRootEl);

  // Site-wide consistent profile menu on every Go SSR page (/onboarding, /mylist, /discover, /profiles, /drama, etc.)
  const profileSlot = document.getElementById('siteProfileSlot');
  if (profileSlot) {
    api('/api/session').then((s) => {
      if (!s || !s.clerk_enabled) return;
      if (!s.signed_in) {
        const a = el('a', 'modeswitch', 'Sign in'); a.href = '/signin';
        profileSlot.append(a); return;
      }
      const name = s.profile_name || 'Profile';
      const init = name.trim().split(/\s+/).slice(0, 2).map((w) => w.charAt(0)).join('').toUpperCase() || 'TL';
      const wrap = el('div', 'siteprofile');
      const btn = el('button', 'siteprofile-btn'); btn.type = 'button';
      btn.setAttribute('aria-haspopup', 'menu'); btn.setAttribute('aria-expanded', 'false');
      const av = el('span', 'siteprofile-av', init); av.setAttribute('aria-hidden', 'true');
      const nm = el('span', '', name); nm.style.cssText = 'max-width:6.5rem;overflow:hidden;text-overflow:ellipsis;white-space:nowrap';
      const ch = el('span', '', '▾'); ch.style.opacity = '.7';
      btn.append(av, nm, ch);
      const menu = el('div', 'siteprofile-menu'); menu.setAttribute('role', 'menu'); menu.hidden = true;
      const lbl = el('p', 'siteprofile-lbl', 'Active profile');
      const cur = el('p', '', name); cur.style.cssText = 'margin:0;padding:.2rem .7rem .45rem;font-weight:800;font-size:.9rem';
      const swBox = el('div', '');
      menu.append(lbl, cur, swBox, el('div', 'siteprofile-sep'));
      const addLink = (href, text, color) => {
        const a = el('a', '', text); a.href = href; a.setAttribute('role', 'menuitem');
        if (color) a.style.color = color;
        menu.append(a);
      };
      addLink('/profiles', 'Profile & settings');
      addLink('/mylist', 'Watch history & My List');
      addLink('/onboarding', 'Taste preferences');
      if (s.is_admin) addLink('/admin', 'Admin console', '#fde68a');
      menu.append(el('div', 'siteprofile-sep'));
      const out = el('button', '', 'Sign out'); out.type = 'button'; out.style.color = '#fda4af';
      out.addEventListener('click', async () => { try { await fetch('/api/auth/signout', { method: 'POST' }); } catch {} location.href = '/'; });
      menu.append(out);
      let loadedP = false;
      btn.addEventListener('click', (ev) => {
        ev.stopPropagation();
        menu.hidden = !menu.hidden;
        btn.setAttribute('aria-expanded', String(!menu.hidden));
        if (!menu.hidden && !loadedP) {
          loadedP = true;
          api('/api/profiles').then((d) => {
            const list = (d && d.profiles) || [];
            if (list.length <= 1) return;
            cur.hidden = true;
            list.forEach((p) => {
              const active = String(p.id) === String(s.profile_id);
              const b = el('button', '', (active ? '✓ ' : '') + (p.name || 'Profile'));
              b.type = 'button';
              if (active) b.style.background = 'rgba(254,44,85,.16)';
              b.addEventListener('click', async () => {
                if (active) { menu.hidden = true; return; }
                await fetch('/api/profiles/select', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ profile_id: Number(p.id) }) });
                try { localStorage.setItem('toklibProfile', String(p.id)); } catch {}
                setProfileCookie(String(p.id));
                location.reload();
              });
              swBox.append(b);
            });
          }).catch(() => {});
        }
      });
      document.addEventListener('pointerdown', (ev) => { if (!menu.hidden && !wrap.contains(ev.target)) { menu.hidden = true; btn.setAttribute('aria-expanded', 'false'); } });
      document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape' && !menu.hidden) { menu.hidden = true; btn.setAttribute('aria-expanded', 'false'); } });
      wrap.append(btn, menu);
      profileSlot.append(wrap);
    }).catch(() => {});
  }

})();

// Card posters (continue watching, saved grids) swap to the designed placeholder
// instead of the browser's broken-image icon. Capture catches non-bubbling error
// events from images rendered later too.
(() => {
  const fallback = (img) => {
    if (!(img instanceof HTMLImageElement) || !img.closest('.moreposter')) return;
    img.hidden = true;
    const box = img.parentElement;
    if (!box) return;
    let fb = box.querySelector('.posterfallback');
    if (!fb) {
      fb = document.createElement('span');
      fb.className = 'posterfallback';
      fb.setAttribute('aria-hidden', 'true');
      fb.textContent = '\u25b6';
      box.append(fb);
    }
    fb.hidden = false;
  };
  document.addEventListener('error', (ev) => fallback(ev.target), true);
  document.querySelectorAll('.moreposter img').forEach((img) => {
    if (img.complete && !img.naturalWidth) fallback(img);
  });
// Mark watched: one episode, previous episodes, or the whole series (server resolves
// the cached series; marking is idempotent, unmark clears just this episode).
document.querySelectorAll('.watchedmenu').forEach((menu) => {
  menu.addEventListener('click', async (ev) => {
    const btn = ev.target.closest('[data-watched-mode]');
    if (!btn || !menu.open) return;
    const series = menu.dataset.series, part = Number(menu.dataset.part) || 0, mode = btn.dataset.watchedMode;
    if (!series || !part) return;
    if (mode !== 'one' && mode !== 'unmark' && !window.confirm(mode === 'series' ? 'Mark the entire series watched?' : 'Mark this episode and every previous episode watched?')) return;
    try {
      const res = await fetch(mode === 'unmark' ? '/api/watched/unmark' : '/api/watched', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ series_id: series, part, mode }) });
      if (!res.ok) throw new Error('watched save failed');
      flash(mode === 'unmark' ? 'Unmarked.' : 'Marked watched.');
      menu.open = false;
      location.reload();
    } catch { flash('Could not mark watched. Try again.'); }
  });
});

})();
