// Page-scoped controller for /discover (browse + search, server-driven URL state).
(function () {
  'use strict';

  var page = document.getElementById('discoverPage');
  var results = document.getElementById('discResults');
  if (!page || !results) return;

  var searchInput = document.getElementById('dishSearch');
  var sortSelect = document.getElementById('discoverSort');
  var headingEl = document.getElementById('discHeading');
  var countEl = document.getElementById('discCount');
  var catSection = document.getElementById('discCatCards');
  var tabsNav = document.getElementById('discTabs');
  var chipsRow = document.querySelector('.tl-disc-chips');
  var sortRow = document.getElementById('discSortRow');

  var activeCtrl = null;
  var debounceTimer = 0;
  var lastFailedUrl = '';

  function syncInputs(q) {
    if (searchInput && searchInput.value !== q) searchInput.value = q;
  }

  function showSkeleton() {
    results.setAttribute('aria-busy', 'true');
    var html = '<div class="tl-disc-grid tl-disc-skelgrid" aria-hidden="true">';
    for (var i = 0; i < 12; i++) html += '<div class="tl-skeleton tl-disc-skel"></div>';
    html += '</div>';
    results.innerHTML = html;
  }

  function syncActiveLinks(url) {
    var params = url.searchParams;
    var q = (params.get('q') || '').trim();
    var genre = (params.get('genre') || '').trim();
    var tab = (params.get('tab') || 'popular').trim();
    var sort = (params.get('sort') || '').trim();

    if (sortSelect) {
      var effSort = sort;
      if (!effSort || effSort === 'default') {
        if (tab === 'new') effSort = 'newest';
        else if (tab === 'ranking') effSort = 'rank';
        else effSort = 'views';
      }
      if (Array.prototype.some.call(sortSelect.options, function (o) { return o.value === effSort; })) {
        sortSelect.value = effSort;
      }
    }

    var genreLinks = document.querySelectorAll('[data-disc-genre]');
    for (var i = 0; i < genreLinks.length; i++) {
      var g = genreLinks[i].getAttribute('data-disc-genre') || '';
      var on = !q && g === genre;
      genreLinks[i].classList.toggle('active', on);
      if (genreLinks[i].classList.contains('tl-chip')) {
        genreLinks[i].classList.toggle('tl-chip-active', on);
      }
      if (on) genreLinks[i].setAttribute('aria-current', 'true');
      else genreLinks[i].removeAttribute('aria-current');
    }

    var tabLinks = document.querySelectorAll('[data-disc-tab]');
    for (var j = 0; j < tabLinks.length; j++) {
      var t = tabLinks[j].getAttribute('data-disc-tab') || '';
      var tabOn = !q && !genre && t === tab;
      tabLinks[j].classList.toggle('active', tabOn);
      if (tabOn) tabLinks[j].setAttribute('aria-current', 'page');
      else tabLinks[j].removeAttribute('aria-current');
    }

    if (catSection) {
      catSection.hidden = !!q || !!genre || tab !== 'categories';
    }
    if (tabsNav) tabsNav.hidden = !!q;
    if (chipsRow) chipsRow.hidden = !!q;
    if (sortRow) sortRow.hidden = !!q;
    page.classList.toggle('is-search', !!q);
    page.classList.toggle('is-catview', !q && !genre && tab === 'categories');
  }

  function applyFragmentMeta() {
    var meta = results.querySelector('.tl-disc-frag');
    if (!meta) return;
    var heading = meta.getAttribute('data-heading');
    var countText = meta.getAttribute('data-count-text');
    var docTitle = meta.getAttribute('data-doc-title');
    var q = meta.getAttribute('data-query') || '';
    var genre = meta.getAttribute('data-genre') || '';
    var sort = meta.getAttribute('data-sort') || '';
    var tab = meta.getAttribute('data-tab') || 'popular';

    if (headingEl && heading) headingEl.textContent = heading;
    if (countEl) countEl.textContent = countText || '';
    if (docTitle) document.title = docTitle + ' · TokLib';
    if (sortSelect && sort && Array.prototype.some.call(sortSelect.options, function (o) { return o.value === sort; })) {
      sortSelect.value = sort;
    }
    page.classList.toggle('is-search', !!q);
    page.classList.toggle('is-catview', !q && !genre && tab === 'categories');
    if (catSection) catSection.hidden = !!q || !!genre || tab !== 'categories';
    if (tabsNav) tabsNav.hidden = !!q;
    if (chipsRow) chipsRow.hidden = !!q;
    if (sortRow) sortRow.hidden = !!q;
  }

  function renderError(retryUrl) {
    lastFailedUrl = retryUrl;
    results.removeAttribute('aria-busy');
    results.innerHTML =
      '<div class="tl-errorstate" role="alert">' +
      '<span class="tl-errorstate-icon" aria-hidden="true">!</span>' +
      '<h2>Could not load dramas</h2>' +
      '<p>Check your connection and try again.</p>' +
      '<button type="button" class="tl-btn tl-btn-ghost" data-discover-retry>Retry</button>' +
      '</div>';
  }

  function loadDiscover(targetUrl, historyMode) {
    var url = new URL(targetUrl, location.origin);
    url.searchParams.delete('format');
    var displayUrl = url.pathname + (url.search ? url.search : '');
    if (historyMode === 'push') {
      try { history.pushState(null, '', displayUrl); } catch (e) {}
    } else if (historyMode === 'replace') {
      try { history.replaceState(null, '', displayUrl); } catch (e) {}
    }
    syncInputs((url.searchParams.get('q') || '').trim());
    syncActiveLinks(url);

    if (activeCtrl && typeof activeCtrl.abort === 'function') {
      activeCtrl.abort();
    }
    activeCtrl = typeof AbortController !== 'undefined' ? new AbortController() : null;

    var fetchUrl = new URL(url.href);
    fetchUrl.searchParams.set('format', 'html');
    showSkeleton();

    var opts = { headers: { Accept: 'text/html' } };
    if (activeCtrl) opts.signal = activeCtrl.signal;

    fetch(fetchUrl.pathname + fetchUrl.search, opts)
      .then(function (r) {
        if (!r.ok) throw new Error('HTTP ' + r.status);
        return r.text();
      })
      .then(function (html) {
        results.removeAttribute('aria-busy');
        results.innerHTML = html;
        lastFailedUrl = '';
        applyFragmentMeta();
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') return;
        renderError(displayUrl);
      });
  }

  function handleSearchInput(val) {
    clearTimeout(debounceTimer);
    var q = String(val || '').trim();
    syncInputs(q);
    debounceTimer = setTimeout(function () {
      var url = new URL(location.href);
      if (!q) {
        url.searchParams.delete('q');
        url.searchParams.delete('episodes');
        if (url.searchParams.get('sort') === 'relevance') url.searchParams.delete('sort');
      } else {
        url.searchParams.set('q', q);
        url.searchParams.delete('tab');
        url.searchParams.delete('cat');
      }
      loadDiscover(url.pathname + url.search, 'replace');
    }, 300);
  }

  if (searchInput) {
    searchInput.addEventListener('input', function () { handleSearchInput(searchInput.value); });
  }

  if (sortSelect) {
    sortSelect.addEventListener('change', function () {
      var url = new URL(location.href);
      url.searchParams.delete('q');
      url.searchParams.delete('tab');
      url.searchParams.set('sort', sortSelect.value);
      loadDiscover(url.pathname + url.search, 'push');
    });
  }

  document.addEventListener('click', function (ev) {
    var retryBtn = ev.target.closest('[data-discover-retry]');
    if (retryBtn) {
      ev.preventDefault();
      loadDiscover(lastFailedUrl || (location.pathname + location.search), 'none');
      return;
    }

    var allCatsBtn = ev.target.closest('#allCategoriesBtn');
    if (allCatsBtn && catSection) {
      ev.preventDefault();
      var extras = catSection.querySelectorAll('.tl-catcard.is-extra');
      var expanded = allCatsBtn.getAttribute('aria-expanded') === 'true';
      var next = !expanded;
      for (var i = 0; i < extras.length; i++) extras[i].hidden = !next;
      allCatsBtn.setAttribute('aria-expanded', next ? 'true' : 'false');
      allCatsBtn.textContent = next ? 'Show fewer categories' : 'All categories';
      return;
    }

    var clearSearch = ev.target.closest('[data-clear-search]');
    if (clearSearch) {
      ev.preventDefault();
      var clean = new URL('/discover', location.origin);
      loadDiscover(clean.pathname, 'push');
      return;
    }

    var clearAll = ev.target.closest('[data-clear-filters], #filterClearAll');
    if (clearAll) {
      ev.preventDefault();
      var cur = new URL(location.href);
      cur.searchParams.delete('genre');
      cur.searchParams.delete('episodes');
      cur.searchParams.delete('sort');
      loadDiscover(cur.pathname + cur.search, 'push');
      return;
    }

    var link = ev.target.closest('a[data-disc-link]');
    if (link && !ev.metaKey && !ev.ctrlKey && !ev.shiftKey && !ev.altKey && ev.button === 0) {
      ev.preventDefault();
      loadDiscover(link.getAttribute('href'), 'push');
    }
  });

  document.addEventListener('change', function (ev) {
    var target = ev.target;
    if (!target) return;
    if (target.id === 'filterGenre' || target.id === 'filterEpisodes' || target.id === 'filterSort') {
      var url = new URL(location.href);
      var key = target.id === 'filterGenre' ? 'genre' : (target.id === 'filterEpisodes' ? 'episodes' : 'sort');
      if (!target.value || (key === 'sort' && target.value === 'relevance')) {
        url.searchParams.delete(key);
      } else {
        url.searchParams.set(key, target.value);
      }
      loadDiscover(url.pathname + url.search, 'push');
    }
  });

  window.addEventListener('popstate', function () {
    loadDiscover(location.pathname + location.search, 'none');
  });
})();
