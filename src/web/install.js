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
      var res;
      try {
        res = ev.prompt();
      } catch (e) {
        return Promise.resolve(null);
      }
      if (res && typeof res.catch === 'function') {
        res.catch(function () {});
      }
      var choiceSource = ev.userChoice != null ? ev.userChoice : res;
      return Promise.resolve(choiceSource).then(function (choice) {
        if (typeof choice === 'string') return choice;
        if (choice && typeof choice.outcome === 'string') return choice.outcome;
        return null;
      }).catch(function () { return null; });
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
