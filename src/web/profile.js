// Page-scoped controller for /profile (phone + desktop side-menu settings).
(function () {
  'use strict';

  var root = document.getElementById('profileRoot');
  if (!root) return;

  var profileId = Number(root.getAttribute('data-profile-id')) || 0;
  var PB = window.TokLibPlayback;

  function setAllText(selector, text) {
    var nodes = document.querySelectorAll(selector);
    for (var i = 0; i < nodes.length; i++) nodes[i].textContent = text;
  }

  // ---- Playback settings sync (shares keys with /watch sheet) ----
  function syncPlaybackUI() {
    if (!PB) return;
    var speed = PB.currentSpeed();
    var autoplay = PB.currentAutoplay();
    var summary = PB.formatSpeed(speed) + ' · Autoplay ' + (autoplay ? 'on' : 'off');
    setAllText('[data-playback-summary]', summary);

    var pills = document.querySelectorAll('[data-prof-speed]');
    for (var i = 0; i < pills.length; i++) {
      var active = Number(pills[i].getAttribute('data-prof-speed')) === speed;
      pills[i].setAttribute('aria-checked', active ? 'true' : 'false');
      pills[i].classList.toggle('is-active', active);
    }
    var sw = document.getElementById('profAutoplayToggle');
    if (sw) {
      sw.setAttribute('aria-checked', autoplay ? 'true' : 'false');
      sw.classList.toggle('is-on', autoplay);
    }
  }

  document.addEventListener('click', function (ev) {
    var pill = ev.target.closest('[data-prof-speed]');
    if (pill && PB) {
      PB.applySpeed(Number(pill.getAttribute('data-prof-speed')));
      syncPlaybackUI();
    }
  });
  var profAuto = document.getElementById('profAutoplayToggle');
  if (profAuto && PB) {
    profAuto.addEventListener('click', function () {
      PB.applyAutoplay(!PB.currentAutoplay());
      syncPlaybackUI();
    });
  }
  window.addEventListener('toklib:playback-change', syncPlaybackUI);
  syncPlaybackUI();

  // ---- Desktop side-menu tabs (#account, #playback, #privacy) ----
  var TABS = ['account', 'playback', 'privacy'];
  function activeTabFromHash() {
    var h = (location.hash || '').replace(/^#/, '');
    return TABS.indexOf(h) >= 0 ? h : 'account';
  }
  function showTab(tab, updateHash) {
    if (TABS.indexOf(tab) < 0) tab = 'account';
    var btns = document.querySelectorAll('[data-prof-tab]');
    for (var i = 0; i < btns.length; i++) {
      var on = btns[i].getAttribute('data-prof-tab') === tab;
      btns[i].classList.toggle('is-active', on);
      btns[i].setAttribute('aria-current', on ? 'page' : 'false');
    }
    var panels = document.querySelectorAll('[data-prof-panel]');
    for (var j = 0; j < panels.length; j++) {
      panels[j].classList.toggle('is-active', panels[j].getAttribute('data-prof-panel') === tab);
    }
    if (updateHash && location.hash !== '#' + tab) {
      try { history.replaceState(null, '', '#' + tab); } catch (e) { location.hash = tab; }
    }
  }
  var tabBtns = document.querySelectorAll('[data-prof-tab]');
  for (var t = 0; t < tabBtns.length; t++) {
    tabBtns[t].addEventListener('click', function (ev) {
      ev.preventDefault();
      showTab(this.getAttribute('data-prof-tab'), true);
    });
  }
  window.addEventListener('hashchange', function () { showTab(activeTabFromHash(), false); });
  showTab(activeTabFromHash(), false);

  // ---- Phone Account sheet ----
  var acctBackdrop = document.getElementById('accountSheetBackdrop');
  var acctSheet = document.getElementById('accountSheet');
  var lastAcctTrigger = null;
  function acctFocusables() {
    if (!acctSheet) return [];
    return Array.prototype.slice.call(
      acctSheet.querySelectorAll('button:not([disabled]), a[href], input:not([disabled])')
    );
  }
  function openAccountSheet(trigger) {
    if (!acctSheet || !acctBackdrop) return;
    lastAcctTrigger = trigger || document.activeElement;
    acctBackdrop.hidden = false;
    acctSheet.hidden = false;
    requestAnimationFrame(function () {
      acctBackdrop.classList.add('is-open');
      acctSheet.classList.add('is-open');
    });
    var inp = acctSheet.querySelector('input[type="text"]');
    if (inp) inp.focus();
  }
  function closeAccountSheet() {
    if (!acctSheet || acctSheet.hidden) return;
    acctBackdrop.classList.remove('is-open');
    acctSheet.classList.remove('is-open');
    setTimeout(function () {
      acctSheet.hidden = true;
      acctBackdrop.hidden = true;
    }, 200);
    if (lastAcctTrigger && lastAcctTrigger.focus) lastAcctTrigger.focus();
    lastAcctTrigger = null;
  }
  var openAcctBtn = document.getElementById('openAccountSheet');
  if (openAcctBtn) openAcctBtn.addEventListener('click', function () { openAccountSheet(openAcctBtn); });
  if (acctBackdrop) acctBackdrop.addEventListener('click', closeAccountSheet);
  var closeAcctBtn = document.getElementById('closeAccountSheet');
  if (closeAcctBtn) closeAcctBtn.addEventListener('click', closeAccountSheet);
  document.addEventListener('keydown', function (ev) {
    if (!acctSheet || acctSheet.hidden) return;
    if (ev.key === 'Escape') {
      ev.preventDefault();
      closeAccountSheet();
      return;
    }
    if (ev.key === 'Tab') {
      var list = acctFocusables();
      if (!list.length) return;
      var first = list[0], last = list[list.length - 1];
      if (ev.shiftKey && document.activeElement === first) { ev.preventDefault(); last.focus(); }
      else if (!ev.shiftKey && document.activeElement === last) { ev.preventDefault(); first.focus(); }
    }
  });

  // ---- Edit profile forms (phone sheet + desktop panel) ----
  function syncProfileIdentity(p) {
    if (!p) return;
    var name = p.name || '';
    var initial = (name.trim().charAt(0) || 'P').toUpperCase();
    setAllText('[data-profile-name]', name);
    setAllText('[data-profile-initial]', initial);
    var kidsBadges = document.querySelectorAll('[data-profile-kids-badge]');
    for (var i = 0; i < kidsBadges.length; i++) kidsBadges[i].hidden = !p.is_kids;
    var nameInputs = document.querySelectorAll('[data-profile-name-input]');
    for (var j = 0; j < nameInputs.length; j++) nameInputs[j].value = name;
    var kidsInputs = document.querySelectorAll('[data-profile-kids-input]');
    for (var k = 0; k < kidsInputs.length; k++) kidsInputs[k].checked = !!p.is_kids;
  }

  var editForms = document.querySelectorAll('[data-profile-edit-form]');
  for (var f = 0; f < editForms.length; f++) {
    editForms[f].addEventListener('submit', function (ev) {
      ev.preventDefault();
      var form = this;
      var status = form.querySelector('[data-form-status]');
      var nameEl = form.querySelector('[data-profile-name-input]');
      var kidsEl = form.querySelector('[data-profile-kids-input]');
      var btn = form.querySelector('button[type="submit"]');
      if (btn) btn.disabled = true;
      if (status) status.textContent = 'Saving…';
      fetch('/api/profiles/update', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          id: profileId,
          name: nameEl ? nameEl.value : '',
          is_kids: kidsEl ? !!kidsEl.checked : false
        })
      }).then(function (r) {
        return r.json().then(function (d) { return { ok: r.ok, d: d }; });
      }).then(function (res) {
        if (!res.ok || !res.d || !res.d.profile) {
          if (status) status.textContent = (res.d && res.d.error) || 'Could not update profile.';
          return;
        }
        syncProfileIdentity(res.d.profile);
        if (status) status.textContent = 'Profile saved.';
      }).catch(function () {
        if (status) status.textContent = 'Could not update profile. Try again.';
      }).finally(function () {
        if (btn) btn.disabled = false;
      });
    });
  }

  // ---- Clear watch history (real DELETE /api/history + live stats refresh) ----
  function refreshStats() {
    fetch('/api/profile/stats', { headers: { accept: 'application/json' } })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (d) {
        if (!d || !d.stats) return;
        setAllText('[data-stat="episodes"]', String(d.stats.episodes_watched || 0));
        setAllText('[data-stat="finished"]', String(d.stats.dramas_finished || 0));
        setAllText('[data-stat="hours"]', String(d.stats.hours_label || '0'));
        var genres = Array.isArray(d.favourite_genres) ? d.favourite_genres : [];
        var containers = document.querySelectorAll('[data-fav-genres]');
        for (var i = 0; i < containers.length; i++) {
          var box = containers[i];
          box.innerHTML = '';
          if (!genres.length) {
            var p = document.createElement('p');
            p.className = 'tl-sub';
            p.textContent = 'No watch history yet. Watch a few dramas to see your favourite genres. ';
            var a = document.createElement('a');
            a.href = '/discover';
            a.textContent = 'Explore Discover';
            p.appendChild(a);
            box.appendChild(p);
          } else {
            var wrap = document.createElement('div');
            wrap.className = 'tl-prof-genres';
            for (var g = 0; g < genres.length; g++) {
              var chip = document.createElement('a');
              chip.className = 'tl-chip';
              chip.href = '/discover?genre=' + encodeURIComponent(genres[g].slug);
              chip.textContent = genres[g].name;
              wrap.appendChild(chip);
            }
            box.appendChild(wrap);
          }
        }
      }).catch(function () {});
  }

  var clearBtn = document.getElementById('clearHistoryBtn');
  if (clearBtn) {
    clearBtn.addEventListener('click', function () {
      if (!window.confirm('Clear all watch history for this profile? This cannot be undone.')) return;
      var status = document.getElementById('privacyStatus');
      clearBtn.disabled = true;
      if (status) status.textContent = 'Clearing history…';
      fetch('/api/history', { method: 'DELETE' }).then(function (r) {
        if (!r.ok) throw new Error('failed');
        if (status) status.textContent = 'Watch history cleared.';
        refreshStats();
      }).catch(function () {
        if (status) status.textContent = 'Could not clear watch history right now.';
      }).finally(function () {
        clearBtn.disabled = false;
      });
    });
  }

  // ---- Sign out ----
  var signOutBtns = document.querySelectorAll('[data-profile-signout]');
  for (var s = 0; s < signOutBtns.length; s++) {
    signOutBtns[s].addEventListener('click', function () {
      var btn = this;
      btn.disabled = true;
      fetch('/api/auth/signout', { method: 'POST' })
        .catch(function () {})
        .finally(function () {
          try {
            if (window.Clerk && typeof window.Clerk.signOut === 'function') {
              window.Clerk.signOut().finally(function () { location.href = '/'; });
              return;
            }
          } catch (e) {}
          location.href = '/';
        });
    });
  }
})();
