(() => {
  'use strict';
  // Minimal behaviour for the shared component layer: toasts and data-attribute
  // sheet/dialog openers. Pages keep their own richer handlers where they exist.
  const toast = (message, kind) => {
    if (!message) return;
    const node = document.createElement('div');
    node.className = 'tl-toast' + (kind ? ' tl-toast-' + kind : '');
    node.setAttribute('role', kind === 'danger' ? 'alert' : 'status');
    node.textContent = message;
    document.body.append(node);
    setTimeout(() => node.remove(), 4200);
  };
  window.TLUI = { toast };
  document.addEventListener('click', (event) => {
    const target = event.target;
    if (!target || !target.closest) return;
    const opener = target.closest('[data-tl-sheet-open]');
    if (opener) {
      const sheet = document.getElementById(opener.getAttribute('data-tl-sheet-open'));
      if (sheet) {
        sheet.hidden = false;
        const first = sheet.querySelector('input, textarea, select, button');
        if (first) first.focus();
      }
      return;
    }
    const closer = target.closest('[data-tl-sheet-close]');
    if (closer) {
      const sheet = closer.closest('.tl-sheet');
      if (sheet) sheet.hidden = true;
      return;
    }
    const dialogOpener = target.closest('[data-tl-dialog-open]');
    if (dialogOpener) {
      const dialog = document.getElementById(dialogOpener.getAttribute('data-tl-dialog-open'));
      if (dialog && typeof dialog.showModal === 'function') dialog.showModal();
    }
  });
})();
