// TokLib PWA layer. Runs deferred on every public page, after app.js.
// Pure decision helpers are exported on window.TokLibPWA (and module.exports for the
// node test, src/pwa_node_test.js) so the rules can be checked without a browser.
//
// What it owns:
//   1. Install decision helpers: Home renders the single install card
//      (ui/src/components/InstallPrompt.jsx) using the deferred beforeinstallprompt
//      offer captured by install.js on window.TokLibInstall, or Share > Add to Home
//      Screen steps on iPhone/iPad. Hidden when already installed, not on Home,
//      onboarding, signed out, <3 distinct watched episodes, unsupported, or dismissed.
//   2. Update notice: the new service worker announces itself on activate; if its
//      shell differs from the version this page loaded, a dismissible bar offers
//      Reload. Never an auto-reload mid-watch.
//   3. Offline banner: lights up when the browser loses connection and clears when it
//      returns. The offline screen itself is in sw.js.
//   4. Notifications opt-in: offered only after TokLib is installed (standalone), and
//      only once the user accepts the first-run explanation. Nothing is subscribed to
//      a push server until the backend exposes one; turning it on grants the browser
//      permission and remembers the choice.
(function (root) {
  'use strict';

  var IOS_RE = /iPhone|iPad|iPod/;
  var ANDROID_RE = /Android/i;
  var INSTALL_DISMISS_KEY = 'toklib:installDismissedAt';
  var INSTALL_COOLDOWN_MS = 14 * 24 * 60 * 60 * 1000;
  var INSTALL_MIN_EPISODES = 3;
  var NOTIFY_DISMISS_KEY = 'toklib:notifyDismissedAt';
  var NOTIFY_PREF_KEY = 'toklib:notifyChoice';

  function platform(ua) {
    ua = String(ua || '');
    if (IOS_RE.test(ua)) return 'ios';
    if (ANDROID_RE.test(ua)) return 'android';
    return 'other';
  }

  // How an install can happen on this device right now.
  // android-native: Chrome/Edge deferred prompt is available.
  // ios: Safari share sheet path.
  // none: already installed or browser cannot install.
  function installMode(o) {
    o = o || {};
    if (o.standalone || o.installed) return 'none';
    if (o.platform === 'ios') return 'ios'; // Safari never fires beforeinstallprompt
    if (o.promptAvailable) return 'android-native';
    return 'none';
  }

  // Install offer visibility. Shown only on Home, signed in with a profile selected,
  // after watching at least 3 distinct episodes, when not standalone/installed, when
  // installable, and outside the 14-day cooldown after dismiss.
  function installVisible(o) {
    o = o || {};
    if (o.standalone) return false;
    if (o.installed) return false;
    if (o.path !== '/') return false;
    if (!o.signedIn || !o.profileSelected) return false;
    if ((Number(o.episodesWatched) || 0) < INSTALL_MIN_EPISODES) return false;
    var mode = o.installMode;
    if (mode === undefined && (o.platform !== undefined || o.promptAvailable !== undefined)) {
      mode = installMode(o);
    }
    if (mode === 'none') return false;
    var at = Number(o.dismissedAt) || 0;
    if (at && (Number(o.now) || Date.now()) - at < INSTALL_COOLDOWN_MS) return false;
    return true;
  }

  // Notifications opt-in: only offered after the app is installed (standalone), never on
  // the public page, and never again after a dismiss inside the cooldown.
  function notifyGate(o) {
    o = o || {};
    if (!o.standalone) return 'not-installed';
    if (o.shownThisRun) return 'already-offered';
    if (o.permission === 'granted') return 'granted';
    if (o.permission === 'denied') return 'blocked';
    if (o.unsupported) return 'unsupported';
    var at = Number(o.dismissedAt) || 0;
    if (at && (Number(o.now) || Date.now()) - at < INSTALL_COOLDOWN_MS) return 'dismissed';
    return 'offer';
  }

  var api = {
    platform: platform,
    installVisible: installVisible,
    installMode: installMode,
    notifyGate: notifyGate,
    INSTALL_COOLDOWN_MS: INSTALL_COOLDOWN_MS,
    INSTALL_MIN_EPISODES: INSTALL_MIN_EPISODES,
    KEYS: { installDismiss: INSTALL_DISMISS_KEY, notifyDismiss: NOTIFY_DISMISS_KEY, notifyPref: NOTIFY_PREF_KEY }
  };
  if (root) root.TokLibPWA = api;
  if (typeof module !== 'undefined' && module.exports) module.exports = api;

  // ---- Browser wiring (skipped in node and in any non-DOM context) ----
  if (!root || typeof document === 'undefined' || !document.body) return;
  var NAV = root.TokLibPWA;
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var store = function (k, v) {
    try {
      if (v === undefined) return localStorage.getItem(k);
      if (v === null) localStorage.removeItem(k); else localStorage.setItem(k, String(v));
    } catch (e) { return null; }
  };

  function isStandalone() {
    try {
      return !!(root.navigator && root.navigator.standalone) ||
        !!(root.matchMedia && root.matchMedia('(display-mode: standalone)').matches);
    } catch (e) { return false; }
  }

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text) n.textContent = text;
    return n;
  }

  function closeBtn(label, onClose) {
    var b = el('button', 'tl-pwa-x', '✕');
    b.type = 'button';
    b.setAttribute('aria-label', label);
    b.addEventListener('click', onClose);
    return b;
  }

  // ---- 2. Update notice ----
  // The version this page loaded is in its app.js URL (?v=<shellVersion>).
  function loadedVersion() {
    var s = document.querySelector('script[src*="/static/app.js"]');
    var m = s && /[?&]v=([0-9a-f]+)/.exec(s.getAttribute('src') || '');
    return m ? m[1] : '';
  }
  var pageVersion = loadedVersion();

  function showUpdateNotice() {
    if ($('#tlPwaUpdate')) return;
    var bar = el('div', 'tl-pwa-update');
    bar.id = 'tlPwaUpdate';
    bar.setAttribute('role', 'status');
    bar.setAttribute('aria-live', 'polite');
    var msg = el('span', 'tl-pwa-update-text', 'A new version of TokLib is ready.');
    var reload = el('button', 'tl-btn tl-btn-primary tl-btn-sm', 'Reload');
    reload.type = 'button';
    reload.addEventListener('click', function () { location.reload(); });
    bar.appendChild(msg);
    bar.appendChild(reload);
    bar.appendChild(closeBtn('Dismiss update notice', function () { bar.remove(); }));
    document.body.appendChild(bar);
  }

  if (root.navigator && root.navigator.serviceWorker) {
    root.navigator.serviceWorker.addEventListener('message', function (ev) {
      var d = ev.data || {};
      if (d.type !== 'toklib:sw-activated') return;
      // Version is CACHE name 'toklib-shell-v5-<hash>'; compare the trailing hash.
      var m = /([0-9a-f]{12})$/.exec(String(d.version || ''));
      if (m && pageVersion && m[1] !== pageVersion) showUpdateNotice();
    });
  }

  // ---- 3. Offline banner ----
  var offlineBar = null;
  function syncOffline() {
    var off = root.navigator && root.navigator.onLine === false;
    if (off) {
      if (!offlineBar) {
        offlineBar = el('div', 'tl-pwa-offline');
        offlineBar.setAttribute('role', 'status');
        offlineBar.setAttribute('aria-live', 'polite');
        offlineBar.innerHTML = '<span class="tl-pwa-offline-dot" aria-hidden="true"></span><span>You are offline. Watching stops until you reconnect.</span>';
        document.body.appendChild(offlineBar);
      }
    } else if (offlineBar) {
      offlineBar.remove(); offlineBar = null;
    }
  }
  root.addEventListener('online', syncOffline);
  root.addEventListener('offline', syncOffline);

  // ---- 4. Notifications opt-in (after install only) ----
  var notifyShownOnce = false;
  function offerNotifications() {
    if (notifyShownOnce) return;
    var perm = (root.Notification && root.Notification.permission) || 'default';
    var gate = NAV.notifyGate({
      standalone: isStandalone(),
      shownThisRun: notifyShownOnce,
      permission: perm,
      unsupported: !('Notification' in root) || !('serviceWorker' in root.navigator || {}),
      dismissedAt: Number(store(NOTIFY_DISMISS_KEY)) || 0,
      now: Date.now()
    });
    if (gate !== 'offer') return;
    notifyShownOnce = true;

    var sheet = el('section', 'tl-pwa-notify tl-sheet');
    sheet.setAttribute('role', 'dialog');
    sheet.setAttribute('aria-modal', 'true');
    sheet.setAttribute('aria-labelledby', 'tlPwaNotifyTitle');
    sheet.innerHTML =
      '<div class="tl-pwa-notify-inner">' +
      '<h2 id="tlPwaNotifyTitle">Get told when new dramas land</h2>' +
      '<p>One alert when a drama you follow adds a new episode. You can turn this off any time in your phone settings.</p>' +
      '<div class="tl-pwa-notify-actions">' +
      '<button type="button" class="tl-btn tl-btn-primary tl-btn-block" data-notify="on">Turn on alerts</button>' +
      '<button type="button" class="tl-btn tl-btn-ghost tl-btn-block" data-notify="off">Not now</button>' +
      '</div></div>';
    document.body.appendChild(sheet);

    var finish = function (granted) {
      sheet.remove();
      if (granted === 'off') store(NOTIFY_DISMISS_KEY, Date.now());
      if (granted === 'on') store(NOTIFY_PREF_KEY, 'on');
    };
    $('[data-notify="on"]', sheet).addEventListener('click', function () {
      if (!root.Notification || !root.Notification.requestPermission) { finish('off'); return; }
      root.Notification.requestPermission().then(function (res) { finish(res === 'granted' ? 'on' : 'off'); }).catch(function () { finish('off'); });
    });
    $('[data-notify="off"]', sheet).addEventListener('click', function () { finish('off'); });
  }

  // ---- Boot ----
  root.addEventListener('appinstalled', function () {
    store(INSTALL_DISMISS_KEY, null);
    // Installing is the moment the opt-in may be offered, once the app is in standalone.
    setTimeout(offerNotifications, 600);
  });
  syncOffline();
  // On a launched home-screen app, offer the notification opt-in after the first paint settles.
  if (isStandalone()) setTimeout(offerNotifications, 1200);
})(typeof window !== 'undefined' ? window : null);
