// Reusable Playback settings sheet for /watch and /profile.
// Pure persistence helpers are exposed on window.TokLibPlayback and module.exports
// so src/playback_settings_node_test.js can verify them without a DOM.
(function (root) {
  'use strict';

  var SPEED_KEY = 'toklib:playbackSpeed';
  var AUTOPLAY_KEY = 'toklib:continuous';
  var SHEET_SPEEDS = [0.75, 1, 1.25, 1.5, 2];
  var ALL_SPEEDS = [0.75, 1, 1.25, 1.5, 2, 3];

  function parseSpeed(v) {
    var n = Number(v);
    for (var i = 0; i < ALL_SPEEDS.length; i++) {
      if (ALL_SPEEDS[i] === n) return n;
    }
    return 1;
  }

  function formatSpeed(v) {
    var n = parseSpeed(v);
    return n === 1 ? '1x' : n + 'x';
  }

  function getSpeed(storage) {
    try {
      var raw = storage ? storage.getItem(SPEED_KEY) : null;
      return raw === null || raw === undefined || raw === '' ? 1 : parseSpeed(raw);
    } catch (e) {
      return 1;
    }
  }

  function setSpeed(rate, storage) {
    var v = parseSpeed(rate);
    try {
      if (storage) storage.setItem(SPEED_KEY, String(v));
    } catch (e) {}
    return v;
  }

  function getAutoplay(storage, defaultOn) {
    try {
      var raw = storage ? storage.getItem(AUTOPLAY_KEY) : null;
      if (raw === '0') return false;
      if (raw === '1') return true;
    } catch (e) {}
    return defaultOn !== false;
  }

  function setAutoplay(on, storage) {
    var v = !!on;
    try {
      if (storage) storage.setItem(AUTOPLAY_KEY, v ? '1' : '0');
    } catch (e) {}
    return v;
  }

  function storageRef() {
    try { return root && root.localStorage ? root.localStorage : null; } catch (e) { return null; }
  }

  function autoplayDefault() {
    if (typeof document === 'undefined') return true;
    var wr = document.getElementById('watchRoot');
    if (wr && wr.getAttribute('data-autoplay-default') === '0') return false;
    return true;
  }

  function currentSpeed() {
    var w = root && root.__toklibWatch;
    if (w && typeof w.getSpeed === 'function') return parseSpeed(w.getSpeed());
    return getSpeed(storageRef());
  }

  function currentAutoplay() {
    var w = root && root.__toklibWatch;
    if (w && typeof w.isAutoplay === 'function') return !!w.isAutoplay();
    return getAutoplay(storageRef(), autoplayDefault());
  }

  function emitChange() {
    if (!root || typeof root.dispatchEvent !== 'function' || typeof CustomEvent === 'undefined') return;
    root.dispatchEvent(new CustomEvent('toklib:playback-change', {
      detail: { speed: currentSpeed(), autoplay: currentAutoplay() }
    }));
  }

  function applySpeed(rate) {
    var v = setSpeed(rate, storageRef());
    var w = root && root.__toklibWatch;
    if (w && typeof w.setSpeed === 'function') w.setSpeed(v);
    emitChange();
    return v;
  }

  function applyAutoplay(on) {
    var v = setAutoplay(on, storageRef());
    var w = root && root.__toklibWatch;
    if (w && typeof w.setAutoplay === 'function') w.setAutoplay(v);
    emitChange();
    return v;
  }

  var api = {
    SPEED_KEY: SPEED_KEY,
    AUTOPLAY_KEY: AUTOPLAY_KEY,
    SHEET_SPEEDS: SHEET_SPEEDS,
    ALL_SPEEDS: ALL_SPEEDS,
    parseSpeed: parseSpeed,
    formatSpeed: formatSpeed,
    getSpeed: getSpeed,
    setSpeed: setSpeed,
    getAutoplay: getAutoplay,
    setAutoplay: setAutoplay,
    currentSpeed: currentSpeed,
    currentAutoplay: currentAutoplay,
    applySpeed: applySpeed,
    applyAutoplay: applyAutoplay
  };

  if (root) root.TokLibPlayback = api;
  if (typeof module !== 'undefined' && module.exports) module.exports = api;

  if (!root || typeof document === 'undefined' || !document.body) return;

  var backdrop = null;
  var sheet = null;
  var closeTimer = 0;
  var lastTrigger = null;

  function focusables() {
    if (!sheet) return [];
    return Array.prototype.slice.call(
      sheet.querySelectorAll('button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])')
    ).filter(function (el) { return !el.hidden; });
  }

  function syncSheet() {
    if (!sheet) return;
    var speed = currentSpeed();
    var autoplay = currentAutoplay();
    var pills = sheet.querySelectorAll('[data-pbs-speed]');
    for (var i = 0; i < pills.length; i++) {
      var active = Number(pills[i].getAttribute('data-pbs-speed')) === speed;
      pills[i].setAttribute('aria-checked', active ? 'true' : 'false');
      pills[i].classList.toggle('is-active', active);
    }
    var sw = sheet.querySelector('#pbsAutoplayToggle');
    if (sw) {
      sw.setAttribute('aria-checked', autoplay ? 'true' : 'false');
      sw.classList.toggle('is-on', autoplay);
    }
  }

  function ensureSheet() {
    if (sheet && backdrop) return;
    backdrop = document.createElement('div');
    backdrop.id = 'playbackSettingsBackdrop';
    backdrop.className = 'tl-pbs-backdrop';
    backdrop.hidden = true;
    backdrop.addEventListener('click', close);

    sheet = document.createElement('section');
    sheet.id = 'playbackSettingsSheet';
    sheet.className = 'tl-pbs-sheet';
    sheet.hidden = true;
    sheet.setAttribute('role', 'dialog');
    sheet.setAttribute('aria-modal', 'true');
    sheet.setAttribute('aria-labelledby', 'playbackSettingsTitle');

    var grab = document.createElement('div');
    grab.className = 'tl-pbs-grab';
    grab.setAttribute('aria-hidden', 'true');

    var head = document.createElement('div');
    head.className = 'tl-pbs-head';
    var title = document.createElement('h2');
    title.id = 'playbackSettingsTitle';
    title.className = 'tl-pbs-title';
    title.textContent = 'Playback settings';
    var closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'tl-pbs-close';
    closeBtn.setAttribute('aria-label', 'Close playback settings');
    closeBtn.textContent = '✕';
    closeBtn.addEventListener('click', close);
    head.appendChild(title);
    head.appendChild(closeBtn);

    var speedGroup = document.createElement('div');
    speedGroup.className = 'tl-pbs-section';
    var speedLabel = document.createElement('p');
    speedLabel.id = 'pbsSpeedLabel';
    speedLabel.className = 'tl-pbs-label';
    speedLabel.textContent = 'Playback speed';
    var pills = document.createElement('div');
    pills.className = 'tl-pbs-pills';
    pills.setAttribute('role', 'radiogroup');
    pills.setAttribute('aria-labelledby', 'pbsSpeedLabel');
    for (var i = 0; i < SHEET_SPEEDS.length; i++) {
      (function (rate) {
        var b = document.createElement('button');
        b.type = 'button';
        b.className = 'tl-pbs-pill';
        b.setAttribute('role', 'radio');
        b.setAttribute('data-pbs-speed', String(rate));
        b.setAttribute('aria-checked', 'false');
        b.textContent = formatSpeed(rate);
        b.addEventListener('click', function () {
          applySpeed(rate);
          syncSheet();
        });
        pills.appendChild(b);
      })(SHEET_SPEEDS[i]);
    }
    speedGroup.appendChild(speedLabel);
    speedGroup.appendChild(pills);

    var row = document.createElement('div');
    row.className = 'tl-pbs-row';
    var autoLabel = document.createElement('span');
    autoLabel.id = 'pbsAutoplayLabel';
    autoLabel.className = 'tl-pbs-row-label';
    autoLabel.textContent = 'Autoplay next episode';
    var sw = document.createElement('button');
    sw.type = 'button';
    sw.id = 'pbsAutoplayToggle';
    sw.className = 'tl-switch';
    sw.setAttribute('role', 'switch');
    sw.setAttribute('aria-checked', 'true');
    sw.setAttribute('aria-labelledby', 'pbsAutoplayLabel');
    var thumb = document.createElement('span');
    thumb.className = 'tl-switch-thumb';
    thumb.setAttribute('aria-hidden', 'true');
    sw.appendChild(thumb);
    sw.addEventListener('click', function () {
      applyAutoplay(!currentAutoplay());
      syncSheet();
    });
    row.appendChild(autoLabel);
    row.appendChild(sw);

    sheet.appendChild(grab);
    sheet.appendChild(head);
    sheet.appendChild(speedGroup);
    sheet.appendChild(row);
    document.body.appendChild(backdrop);
    document.body.appendChild(sheet);
  }

  function isOpen() {
    return !!(sheet && !sheet.hidden);
  }

  function onKeydown(ev) {
    if (!isOpen()) return;
    if (ev.key === 'Escape') {
      ev.preventDefault();
      ev.stopPropagation();
      close();
      return;
    }
    if (ev.key === 'Tab') {
      var list = focusables();
      if (!list.length) return;
      var first = list[0];
      var last = list[list.length - 1];
      if (ev.shiftKey) {
        if (document.activeElement === first || !sheet.contains(document.activeElement)) {
          ev.preventDefault();
          last.focus();
        }
      } else {
        if (document.activeElement === last || !sheet.contains(document.activeElement)) {
          ev.preventDefault();
          first.focus();
        }
      }
      ev.stopPropagation();
      return;
    }
    // Keep player hotkeys (Space, arrows, etc.) from firing behind the sheet.
    if (ev.key === ' ' || ev.key === 'ArrowLeft' || ev.key === 'ArrowRight' || ev.key === 'ArrowUp' || ev.key === 'ArrowDown') {
      ev.stopPropagation();
    }
  }

  function open(triggerEl) {
    ensureSheet();
    clearTimeout(closeTimer);
    lastTrigger = triggerEl || document.activeElement;
    syncSheet();
    backdrop.hidden = false;
    sheet.hidden = false;
    var raf = root.requestAnimationFrame || function (cb) { return setTimeout(cb, 0); };
    raf(function () {
      backdrop.classList.add('is-open');
      sheet.classList.add('is-open');
    });
    var activePill = sheet.querySelector('.tl-pbs-pill.is-active') || sheet.querySelector('.tl-pbs-close');
    if (activePill && typeof activePill.focus === 'function') {
      try { activePill.focus({ preventScroll: true }); } catch (e) { activePill.focus(); }
    }
  }

  function close() {
    if (!sheet || sheet.hidden) return;
    backdrop.classList.remove('is-open');
    sheet.classList.remove('is-open');
    var target = lastTrigger;
    lastTrigger = null;
    clearTimeout(closeTimer);
    closeTimer = setTimeout(function () {
      if (sheet) sheet.hidden = true;
      if (backdrop) backdrop.hidden = true;
    }, 220);
    if (target && typeof target.focus === 'function') {
      try { target.focus({ preventScroll: true }); } catch (e) { target.focus(); }
    }
  }

  api.open = open;
  api.close = close;
  api.isOpen = isOpen;
  api.sync = syncSheet;

  document.addEventListener('keydown', onKeydown, true);
  root.addEventListener('toklib:playback-change', function () {
    if (isOpen()) syncSheet();
  });
  document.addEventListener('click', function (ev) {
    var btn = ev.target && ev.target.closest ? ev.target.closest('#watchSettingsBtn, [data-open-playback-settings]') : null;
    if (btn) {
      ev.preventDefault();
      open(btn);
    }
  });
})(typeof window !== 'undefined' ? window : null);
