(() => {
  'use strict';
  const root = document.querySelector('.watchroot');
  if (!root || !window.__toklibWatch) return;
  const api = window.__toklibWatch;
  const $ = (s, r = document) => r.querySelector(s);

  const sheet = document.getElementById('episodeSheet');
  const desktop = window.matchMedia('(min-width: 900px)');

  // Auto-hiding controls: reveal on pointer move, focus, pause and keyboard use, hide
  // after 3 s of inactivity only while the episode is actually playing.
  let hideTimer = 0;
  const moreBtn = document.getElementById('watchMoreBtn');
  const moreMenu = document.getElementById('watchMoreMenu');
  const setMore = (open) => {
    if (!moreMenu || !moreBtn) return;
    moreMenu.hidden = !open;
    moreBtn.setAttribute('aria-expanded', String(!!open));
  };
  if (moreBtn && moreMenu) {
    moreBtn.addEventListener('click', (ev) => { ev.stopPropagation(); revealControls(); setMore(moreMenu.hidden); });
    document.addEventListener('pointerdown', (ev) => {
      if (!moreMenu.hidden && !moreMenu.contains(ev.target) && !moreBtn.contains(ev.target)) setMore(false);
    });
  }
  const hideControls = () => { root.classList.add('controls-hidden'); setMore(false); };
  const revealControls = () => {
    root.classList.remove('controls-hidden');
    clearTimeout(hideTimer);
    hideTimer = setTimeout(() => {
      const video = api.getVideo();
      const endCard = document.getElementById('endCard');
      if (video && !video.paused && !video.ended && !api.isSheetOpen() && !(endCard && !endCard.hidden)) hideControls();
    }, 3000);
  };
  root.addEventListener('pointermove', revealControls);
  root.addEventListener('pointerdown', revealControls, { passive: true });
  root.addEventListener('toklib:reveal', revealControls);
  // Media events during an episode handover are programmatic (promoteNow plays,
  // flip pauses, the swap pauses and plays): revealing on those popped the controls
  // back over an auto-advance. Pause reveals only for the active, unfinished video
  // while nothing is swapping; focusin ignores the video itself and the body.
  const swapping = () => !!(api.isSwapping && api.isSwapping());
  document.addEventListener('focusin', (ev) => {
    const t = ev.target;
    if (!t || t === document.body || (t.tagName && String(t.tagName).toUpperCase() === 'VIDEO')) return;
    revealControls();
  });
  document.addEventListener('play', (ev) => {
    if (swapping()) return;
    revealControls();
  }, true);
  document.addEventListener('pause', (ev) => {
    const active = api.getVideo && api.getVideo();
    if (!active || ev.target !== active || active.ended || swapping()) return;
    revealControls();
  }, true);

  // Desktop drawer: the existing episode sheet docks to the right and starts open.
  // On mobile it stays the same bottom sheet, modal and dismissed.
  let autoOpened = false;
  function syncDrawer() {
    const open = !!(sheet && !sheet.hidden && desktop.matches);
    root.classList.toggle('draweropen', open);
    if (sheet) sheet.setAttribute('aria-modal', desktop.matches ? 'false' : 'true');
  }
  if (sheet) {
    new MutationObserver(syncDrawer).observe(sheet, { attributes: true, attributeFilter: ['hidden', 'class'] });
    if (desktop.matches) { api.openSheet(); autoOpened = true; }
    const onDesktopChange = () => {
      if (desktop.matches) {
        if (!api.isSheetOpen()) { api.openSheet(); autoOpened = true; }
      } else if (autoOpened && api.isSheetOpen()) {
        autoOpened = false;
        api.closeSheet();
      }
      syncDrawer();
    };
    if (desktop.addEventListener) desktop.addEventListener('change', onDesktopChange);
    else if (desktop.addListener) desktop.addListener(onDesktopChange);
    syncDrawer();

    // Upstream-paid / locked tiles are not playable and carry no paywall CTA.
    let statusTimer = 0;
    sheet.addEventListener('click', (ev) => {
      const paidEl = ev.target && ev.target.closest ? ev.target.closest('.epbtn.paid') : null;
      if (!paidEl) return;
      ev.preventDefault();
      ev.stopPropagation();
      const num = paidEl.getAttribute('data-episode');
      const msg = num ? 'Episode ' + num + ' is unavailable to stream.' : 'This episode is unavailable to stream.';
      const note = document.getElementById('episodeSheetNote');
      if (note) note.textContent = msg;
      const status = document.getElementById('watchStatus');
      if (status) {
        status.textContent = msg;
        status.hidden = false;
        clearTimeout(statusTimer);
        statusTimer = setTimeout(() => { status.hidden = true; }, 3000);
      }
    });
  }

  // Episode range tabs inside the drawer or sheet: the shared component (episodes.js)
  // gives the same page size and behaviour as the drama page.
  const list = document.getElementById('episodeList');
  const tabs = document.getElementById('watchRangeTabs');
  if (list && tabs && window.TokLibEpisodes) {
    const ranges = window.TokLibEpisodes.mount({ grid: list, tabs, itemSelector: '.epbtn', pageSize: Number(tabs.dataset.rangeSize) || undefined });
    // The sheet starts hidden, so its width is zero at mount: centre the active pill
    // again each time it opens.
    if (ranges && sheet) {
      new MutationObserver(() => { if (!sheet.hidden) ranges.center(); })
        .observe(sheet, { attributes: true, attributeFilter: ['hidden', 'class'] });
    }
  }

  // Drag-to-dismiss on the sheet handle (mobile only): follow the finger, then
  // close past 40% of sheet height or a fast flick, else snap back.
  if (sheet) {
    const handle = sheet.querySelector('.sheethandle');
    if (handle) {
      let drag = null;
      handle.addEventListener('pointerdown', (ev) => {
        if (desktop.matches || sheet.hidden || !sheet.classList.contains('open')) return;
        drag = { id: ev.pointerId, y: ev.clientY, lastY: ev.clientY, lastT: performance.now(), vel: 0 };
        handle.setPointerCapture(ev.pointerId);
        sheet.classList.add('dragging');
      });
      handle.addEventListener('pointermove', (ev) => {
        if (!drag || ev.pointerId !== drag.id) return;
        const now = performance.now();
        drag.vel = (ev.clientY - drag.lastY) / Math.max(1, now - drag.lastT);
        drag.lastY = ev.clientY; drag.lastT = now;
        const dy = Math.max(0, ev.clientY - drag.y);
        sheet.style.transform = 'translateY(' + dy + 'px)';
      });
      const endDrag = (ev) => {
        if (!drag || ev.pointerId !== drag.id) return;
        const dy = Math.max(0, ev.clientY - drag.y);
        const flick = drag.vel > 0.5;
        drag = null;
        sheet.classList.remove('dragging');
        if (dy > sheet.offsetHeight * 0.4 || flick) {
          sheet.style.transform = 'translateY(102%)';
          setTimeout(() => {
            sheet.classList.remove('open');
            sheet.style.transform = '';
            sheet.hidden = true;
            const bd = document.getElementById('episodeBackdrop');
            if (bd) { bd.classList.remove('on'); setTimeout(() => { bd.hidden = true; }, 300); }
          }, 380);
        } else {
          sheet.style.transform = '';
        }
      };
      handle.addEventListener('pointerup', endDrag);
      handle.addEventListener('pointercancel', endDrag);
    }
  }

  // Seamless vertical swipe (mobile): drag the active episode with the finger,
  // revealing the preloaded neighbour underneath, then snap past a threshold
  // or spring back. Commit goes through api.go, so the continuous promote /
  // swap path, current-episode marking and sheet behaviour are unchanged.
  const stage = document.getElementById('watchStage');
  if (stage) {
    // The neighbour that a swipe in this direction would actually open: 'next' is the
    // warmed standby, 'prev' is the warmed third slot. Never "whichever video is not
    // active" - after a flip that is the episode we just left.
    const neighbourVideo = (dir) => {
      const el = api.getStandby ? api.getStandby(dir) : null;
      return el && el !== api.getVideo() ? el : null;
    };
    const neighbourReady = (dir) => !!(api.isStandbyReady && api.isStandbyReady(dir));
    const neighbourHref = (dir) => {
      const el = root.querySelector(dir === 'next' ? 'a[data-act="next"][href]' : 'a[data-act="prev"][href]');
      if (el) return el.getAttribute('href');
      if (dir === 'prev') return root.getAttribute('data-prev-href') || '';
      return '';
    };
    const clearInline = (el, keep) => {
      if (!el) return;
      if (!keep || keep.indexOf('transform') < 0) el.style.transform = '';
      if (!keep || keep.indexOf('transition') < 0) el.style.transition = '';
      if (!keep || keep.indexOf('opacity') < 0) el.style.opacity = '';
      if (!keep || keep.indexOf('zIndex') < 0) el.style.zIndex = '';
    };
    const SWIPE_LOCK_PX = 12;
    const SWIPE_THRESHOLD = 0.30; // of stage height
    const SWIPE_FLICK_MS = 0.7; // px per ms
    const SETTLE_FALLBACK_MS = 2500; // only if a swap never reports back
    const EXCLUDE = '.watchrail, .watchtop, button, a, input, select, [role="button"], #watchPlayBtn, .playcircle, .pauseflash, #watchLoading, #endCard, .endcard';
    let drag = null;
    let animating = false;
    let settleTimer = 0;
    let settleListener = null;
    let styled = [];
    const clearStyled = () => { for (const el of styled) clearInline(el); styled = []; };
    const stopSettling = () => {
      if (settleTimer) { clearTimeout(settleTimer); settleTimer = 0; }
      if (settleListener) { root.removeEventListener('toklib:swapped', settleListener); settleListener = null; }
    };
    const settle = () => {
      stopSettling();
      clearStyled();
      clearInline(api.getVideo());
      delete root.dataset.swiping;
      animating = false;
    };
    // The swap/flip announces toklib:swapped when it has settled; the timer is only
    // a fallback for a swap that failed before announcing.
    const waitForSettle = () => {
      stopSettling();
      settleListener = () => settle();
      root.addEventListener('toklib:swapped', settleListener, { once: true });
      settleTimer = setTimeout(settle, SETTLE_FALLBACK_MS);
    };
    stage.addEventListener('pointerdown', (ev) => {
      if (drag || animating || desktop.matches || ev.pointerType === 'mouse') return;
      if (api.isSwapping && api.isSwapping()) return;
      if ((ev.target !== stage && ev.target.tagName !== 'VIDEO') || ev.target.closest(EXCLUDE)) return;
      const endCard = document.getElementById('endCard');
      if (api.isSheetOpen() || (endCard && !endCard.hidden)) return;
      drag = { id: ev.pointerId, startY: ev.clientY, startX: ev.clientX, lastY: ev.clientY, lastT: performance.now(), vel: 0, locked: false, dy: 0 };
    });
    stage.addEventListener('pointermove', (ev) => {
      if (!drag || ev.pointerId !== drag.id) return;
      const now = performance.now();
      const dy = ev.clientY - drag.startY;
      const dx = ev.clientX - drag.startX;
      if (!drag.locked) {
        if (Math.abs(dy) <= SWIPE_LOCK_PX || Math.abs(dy) <= Math.abs(dx) * 1.2) return;
        const dir = dy < 0 ? 'next' : 'prev';
        const href = neighbourHref(dir);
        const active = api.getVideo();
        const H = stage.getBoundingClientRect().height;
        if (!href || !active || !H) { drag = null; return; }
        drag.locked = true;
        drag.dir = dir; drag.href = href; drag.active = active; drag.H = H;
        drag.standby = neighbourVideo(dir);
        // Slide the real neighbour in only when it is the warmed episode; otherwise
        // the active video still follows the finger and the spinner covers the gap.
        drag.reveal = !!(drag.standby && neighbourReady(dir));
        styled = [active];
        if (drag.reveal) styled.push(drag.standby);
        // Only a next swipe warms the next standby; prev is warmed by the third slot.
        if (dir === 'next' && api.warm) { try { api.warm(href); } catch {} }
        // Park the neighbour one screen out in the drag direction, then follow.
        active.style.transition = 'none';
        active.style.zIndex = '2';
        if (drag.reveal) {
          drag.standby.style.transition = 'none';
          drag.standby.style.transform = 'translateY(' + (dir === 'next' ? H : -H) + 'px)';
          drag.standby.style.opacity = '1';
          drag.standby.style.zIndex = '1';
        }
        stage.classList.add('swiping');
        // The touch-next gesture shares this drag: mark it so its touchend cannot
        // also advance (or advance on a spring-back) while the pointer swipe owns it.
        root.dataset.swiping = '1';
        try { stage.setPointerCapture(ev.pointerId); } catch {}
      }
      const H = drag.H;
      const clamped = Math.max(-H, Math.min(H, dy));
      drag.dy = clamped;
      drag.vel = (ev.clientY - drag.lastY) / Math.max(1, now - drag.lastT);
      drag.lastY = ev.clientY; drag.lastT = now;
      drag.active.style.transform = 'translateY(' + clamped + 'px)';
      if (drag.reveal) drag.standby.style.transform = 'translateY(' + ((drag.dir === 'next' ? H : -H) + clamped) + 'px)';
    });
    const endDrag = (ev) => {
      if (!drag || ev.pointerId !== drag.id) return;
      const d = drag;
      drag = null;
      stage.classList.remove('swiping');
      if (!d.locked) return;
      animating = true;
      const H = d.H;
      const dy = Math.max(-H, Math.min(H, ev.clientY - d.startY));
      const flick = Math.abs(d.vel) > SWIPE_FLICK_MS && Math.abs(dy) > 40;
      const commit = (Math.abs(dy) >= H * SWIPE_THRESHOLD || flick) && Math.sign(dy) === (d.dir === 'next' ? -1 : 1);
      const TRANS = 'transform .38s cubic-bezier(.32,.72,0,1)';
      d.active.style.transition = TRANS;
      if (d.reveal) d.standby.style.transition = TRANS;
      if (commit) {
        if (d.reveal) {
          d.standby.style.zIndex = '3';
          d.active.style.zIndex = '1';
          d.standby.style.transform = 'translateY(0px)';
        }
        d.active.style.transform = 'translateY(' + (d.dir === 'next' ? -H : H) + 'px)';
        setTimeout(() => {
          // go() takes the continuous path when it can, else the in-place swap; both
          // announce toklib:swapped when settled.
          api.go(d.href);
          waitForSettle();
        }, 390);
      } else {
        d.active.style.transform = 'translateY(0px)';
        if (d.reveal) d.standby.style.transform = 'translateY(' + (d.dir === 'next' ? H : -H) + 'px)';
        setTimeout(() => { clearStyled(); delete root.dataset.swiping; animating = false; }, 390);
      }
    };
    stage.addEventListener('pointerup', endDrag);
    stage.addEventListener('pointercancel', endDrag);
  }

  const volume = document.getElementById('watchVolume');
  if (volume) volume.addEventListener('input', () => api.setVolume(Number(volume.value)));

  document.addEventListener('keydown', (ev) => {
    revealControls();
    const target = ev.target;
    if (target && typeof target.closest === 'function' && target.closest('input, textarea, select, [contenteditable="true"]')) return;
    const key = ev.key;
    if (key === 'j' || key === 'J') { ev.preventDefault(); api.seekBy(-10); }
    else if (key === 'l' || key === 'L') { ev.preventDefault(); api.seekBy(10); }
    else if (key === 'k' || key === 'K') { ev.preventDefault(); api.togglePlay(); }
    else if (key === 'm' || key === 'M') { ev.preventDefault(); api.toggleMute(); }
    else if (key === 'f' || key === 'F') {
      ev.preventDefault();
      const btn = document.getElementById('watchFullscreen');
      if (btn) btn.click();
    } else if (key === 'n' || key === 'N') {
      const next = root.querySelector('a[data-act="next"][href]');
      if (next) { ev.preventDefault(); api.go(next.getAttribute('href')); }
      else {
        const locked = root.querySelector('button[data-act="next"][data-locked-next]');
        if (locked) { ev.preventDefault(); locked.click(); }
      }
    } else if (key === 'Escape' && desktop.matches && api.isSheetOpen()) {
      api.closeSheet();
    }
  });

  revealControls();

  // Fullscreen: element fullscreen where the browser has it (Android, iPad), otherwise
  // in-page immersive mode. iPhone's native video player is a system surface: it hides
  // our controls and stops the seamless next-episode handover, so we never enter it.
  const fsBtn = document.getElementById('watchFullscreen');
  const setImmersive = (on) => {
    root.classList.toggle('uihidden', on);
    if (on) root.classList.remove('controls-hidden');
  };
  if (fsBtn) fsBtn.addEventListener('click', () => {
    if (document.fullscreenElement) { document.exitFullscreen().catch(() => setImmersive(false)); return; }
    if (root.classList.contains('uihidden')) { setImmersive(false); return; }
    if (typeof root.requestFullscreen === 'function') {
      // Element fullscreen on the player root (never the native video player). The
      // episode drawer lives inside #watchRoot, so it stays visible and clickable here.
      root.requestFullscreen({ navigationUI: 'hide' }).catch(() => setImmersive(true));
      return;
    }
    setImmersive(true);
  });
  // Episode dock pill binding (the like animation now lives in app.js as tap hearts).
  const epDock = document.getElementById('watchEpDock');
  if (epDock) {
    epDock.addEventListener('click', (ev) => {
      ev.preventDefault();
      revealControls();
      if (api.isSheetOpen()) api.closeSheet(); else api.openSheet();
    });
  }
  // Save: a tap saves at once through the shared .js-bookmark handler; a 450 ms
  // press opens the save sheet with My List and the custom lists instead.
  const saveBtn = document.getElementById('watchSaveBtn');
  const saveMenu = document.getElementById('watchSaveMenu');
  if (saveBtn && saveMenu) {
    const HOLD_MS = 450;
    let holdTimer = 0;
    let held = false;
    const cancelHold = () => { if (holdTimer) { clearTimeout(holdTimer); holdTimer = 0; } };
    saveBtn.addEventListener('pointerdown', (ev) => {
      if (ev.pointerType === 'mouse' && ev.button !== 0) return;
      cancelHold();
      held = false;
      holdTimer = setTimeout(() => {
        holdTimer = 0;
        held = true;
        try { if (navigator.vibrate) navigator.vibrate(14); } catch (e) {}
        saveMenu.click();
      }, HOLD_MS);
    });
    ['pointerup', 'pointerleave', 'pointercancel'].forEach((name) => saveBtn.addEventListener(name, cancelHold));
    // The release after a hold still produces a click: swallow that one before the
    // shared bookmark handler toggles the bookmark as well.
    saveBtn.addEventListener('click', (ev) => {
      if (!held) return;
      held = false;
      ev.preventDefault();
      ev.stopImmediatePropagation();
    }, true);
    saveBtn.addEventListener('contextmenu', (ev) => { if (held) ev.preventDefault(); });
  }
})();
