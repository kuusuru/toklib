// HQ gate admin: override publish/quarantine buttons and live counts.
// Loaded only on /admin/hq, so the shell budget never pays for it.
(function () {
  'use strict';

  function api(url, opts) {
    return fetch(url, Object.assign({ headers: { Accept: 'application/json' } }, opts || {}))
      .then(function (r) {
        return r.json().then(function (body) {
          if (!r.ok) throw new Error(body && body.error ? body.error : ('HTTP ' + r.status));
          return body;
        });
      });
  }

  function statusEl() { return document.getElementById('hqStatus'); }
  function flash(msg) { var el = statusEl(); if (el) el.textContent = msg; }

  function paintRow(row, state) {
    var status = row.querySelector('[data-hq-status]');
    if (status) status.textContent = state.status;
    var reason = row.querySelector('[data-hq-reason]');
    if (reason) reason.textContent = state.reason || '';
    row.querySelectorAll('[data-hq-action]').forEach(function (btn) {
      btn.disabled = btn.getAttribute('data-hq-action') === (state.status === 'published' ? 'publish' : state.status === 'quarantined' ? 'quarantine' : '');
    });
  }

  document.addEventListener('click', function (ev) {
    var btn = ev.target.closest('[data-hq-action]');
    if (!btn || btn.disabled) return;
    var row = btn.closest('[data-hq-row]');
    if (!row) return;
    var input = row.querySelector('[data-hq-reason-input]');
    var action = btn.getAttribute('data-hq-action');
    btn.disabled = true;
    api('/api/admin/hq/override', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ drama_id: row.getAttribute('data-hq-row'), action: action, reason: input ? input.value.trim() : '' })
    }).then(function (data) {
      if (!data || !data.state) throw new Error('no state in response');
      paintRow(row, data.state);
      flash('Saved: ' + data.state.status + (data.state.reason ? ' — ' + data.state.reason : ''));
      refreshCounts();
    }).catch(function (err) {
      btn.disabled = false;
      flash('Could not ' + action + ': ' + err.message);
    });
  });

  function refreshCounts() {
    api('/api/admin/hq/status').then(function (data) {
      if (!data || !data.counts) return;
      document.querySelectorAll('[data-hq-count]').forEach(function (el) {
        var v = data.counts[el.getAttribute('data-hq-count')];
        if (typeof v === 'number') el.textContent = v;
      });
    }).catch(function () {});
  }

  var refresh = document.getElementById('hqRefresh');
  if (refresh) refresh.addEventListener('click', function () { flash('Refreshing counts…'); refreshCounts(); });
})();
