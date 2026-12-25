// Admin-page helpers. Inline event handlers are blocked by the 'self' script CSP,
// so copy buttons and destructive-form confirms are wired here instead.
(() => {
  'use strict';
  document.addEventListener('click', (ev) => {
    const btn = ev.target.closest('[data-copy]');
    if (!btn) return;
    const text = btn.getAttribute('data-copy') || '';
    if (!text || !navigator.clipboard) return;
    const old = btn.textContent;
    navigator.clipboard.writeText(text).then(() => {
      btn.textContent = 'Copied';
      setTimeout(() => { btn.textContent = old; }, 1200);
    }).catch(() => {});
  });
  document.addEventListener('submit', (ev) => {
    const form = ev.target.closest('form[data-confirm]');
    if (form && !window.confirm(form.getAttribute('data-confirm'))) ev.preventDefault();
  });
  // Window pickers on the analytics pages submit themselves when a new range
  // is chosen; inline onchange is blocked by the script CSP.
  document.addEventListener('change', (ev) => {
    const el = ev.target.closest('select[data-autosubmit]');
    if (el && el.form) el.form.requestSubmit();
  });
})();
