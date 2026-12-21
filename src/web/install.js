// Install offer capture for Chrome on Android.
// beforeinstallprompt can fire before any deferred app script runs, so this file
// is loaded synchronously in <head>. It is a file and not an inline script because
// the page CSP allows same-origin scripts only.
(function () {
  'use strict';
  var deferred = null;
  function notify() {
    try {
      window.dispatchEvent(new Event('toklib:install'));
    } catch (e) {
      // Very old browsers: the hub still checks availability on mount.
    }
  }
  window.TokLibInstall = {
    available: function () { return !!deferred; },
    prompt: function () {
      var ev = deferred;
      if (!ev) return Promise.resolve(null);
      deferred = null;
      notify();
      try {
        ev.prompt();
      } catch (e) {
        return Promise.resolve(null);
      }
      return Promise.resolve(ev.userChoice).catch(function () { return null; });
    }
  };
  window.addEventListener('beforeinstallprompt', function (ev) {
    // Chrome would show its own mini info bar; we show the hub card instead.
    ev.preventDefault();
    deferred = ev;
    notify();
  });
  window.addEventListener('appinstalled', function () {
    deferred = null;
    notify();
  });
})();
