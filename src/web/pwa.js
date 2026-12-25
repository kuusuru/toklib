// TokLib PWA layer. Runs deferred on every public page, after app.js.
// Pure decision helpers are exported on window.TokLibPWA (and module.exports for the
// node test, src/pwa_node_test.js) so the rules can be checked without a browser.
//
// What it owns:
//   1. Install prompt: Android/Chrome installs from the deferred beforeinstallprompt
//      offer via window.TokLibInstall; iPhone/iPad get the Share > Add to Home Screen
//      steps (Safari has no install API). Hidden when already installed or dismissed.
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
  var NOTIFY_DISMISS_KEY = 'toklib:notifyDismissedAt';
  var NOTIFY_PREF_KEY = 'toklib:notifyChoice';

  function platform(ua) {
    ua = String(ua || '');
    if (IOS_RE.test(ua)) return 'ios';
    if (ANDROID_RE.test(ua)) return 'android';
    return 'other';
  }

  // Install offer visibility. Hidden when already installed (standalone), on the watch
  // player, inside the cooldown after a dismiss, or once accepted.
  function installVisible(o) {
    o = o || {};
    if (o.standalone) return false;
    if (o.installed) return false;
    if (typeof o.path === 'string' && o.path.indexOf('/watch/') === 0) return false;
    var at = Number(o.dismissedAt) || 0;
    if (at && (Number(o.now) || Date.now()) - at < INSTALL_COOLDOWN_MS) return false;
    return true;
  }

  // How an install can happen on this device right now.
  // android-native: Chrome/Edge deferred prompt is available.
  // android-manual: Android browser with no deferred prompt (Chrome menu path).
  // ios: Safari share sheet path.
  // other: generic hint.
  function installMode(o) {
    o = o || {};
    if (o.standalone || o.installed) return 'none';
    if (o.platform === 'ios') return 'ios'; // Safari never fires beforeinstallprompt
    if (o.promptAvailable) return 'android-native';
    if (o.platform === 'android') return 'android-manual';
    return 'other';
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

  // ---- 1. Install prompt ----
  var installCard = null;
  function buildInstallCard() {
    // The home hub renders its own React install card (ui/src/components/InstallPrompt.jsx).
    if (location.pathname === '/' && document.getElementById('toklib-root')) return null;
    var mode = NAV.installMode({
      standalone: isStandalone(),
      installed: false,
      promptAvailable: !!(root.TokLibInstall && root.TokLibInstall.available()),
      platform: NAV.platform(root.navigator && root.navigator.userAgent)
    });
    if (!installVisible({ standalone: isStandalone(), path: location.pathname, dismissedAt: Number(store(INSTALL_DISMISS_KEY)) || 0, now: Date.now() })) return null;
    if (mode === 'none') return null;

    var card = el('aside', 'tl-pwa-install');
    card.setAttribute('aria-label', 'Install TokLib');
    card.setAttribute('role', 'region');

    var icon = el('img', 'tl-pwa-install-icon');
    icon.src = '/icons/icon-192.png';
    icon.width = 36; icon.height = 36; icon.alt = '';
    card.appendChild(icon);

    var body = el('div', 'tl-pwa-install-body');
    var title = el('p', 'tl-pwa-install-title', 'Install TokLib');
    var text = el('p', 'tl-pwa-install-text');
    body.appendChild(title);

    if (mode === 'android-native') {
      text.textContent = 'Add TokLib to your home screen for one-tap watching.';
      var btn = el('button', 'tl-btn tl-btn-primary tl-btn-sm tl-pwa-install-btn', 'Install');
      btn.type = 'button';
      btn.addEventListener('click', function () {
        var api = root.TokLibInstall;
        if (!api) return;
        api.prompt().then(function (choice) {
          if (choice === 'accepted') {
            store(INSTALL_DISMISS_KEY, Date.now());
            card.remove(); installCard = null;
          }
        });
      });
      body.appendChild(text);
      body.appendChild(btn);
    } else if (mode === 'ios') {
      text.innerHTML = 'Tap <span class="tl-pwa-share" aria-hidden="true">↑</span> Share, then <strong>Add to Home Screen</strong>.';
      body.appendChild(text);
    } else if (mode === 'android-manual') {
      text.innerHTML = 'Open this page in Chrome, tap the menu <span aria-hidden="true">⋮</span>, then <strong>Add to Home screen</strong>.';
      body.appendChild(text);
    } else {
      text.textContent = 'Add TokLib to your home screen for one-tap watching.';
      body.appendChild(text);
    }
    card.appendChild(body);
    card.appendChild(closeBtn('Dismiss install prompt', function () {
      store(INSTALL_DISMISS_KEY, Date.now());
      card.remove(); installCard = null;
    }));
    return card;
  }

  function refreshInstall() {
    var card = buildInstallCard();
    if (installCard) { installCard.remove(); installCard = null; }
    if (card) {
      installCard = card;
      document.body.appendChild(card);
    }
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
  refreshInstall();
  // The Chrome offer can arrive after this script runs.
  root.addEventListener('toklib:install', refreshInstall);
  root.addEventListener('beforeinstallprompt', refreshInstall);
  root.addEventListener('appinstalled', function () {
    store(INSTALL_DISMISS_KEY, null);
    if (installCard) { installCard.remove(); installCard = null; }
    // Installing is the moment the opt-in may be offered, once the app is in standalone.
    setTimeout(offerNotifications, 600);
  });
  syncOffline();
  // On a launched home-screen app, offer the notification opt-in after the first paint settles.
  if (isStandalone()) setTimeout(offerNotifications, 1200);
})(typeof window !== 'undefined' ? window : null);
