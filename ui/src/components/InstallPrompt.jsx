import React, { useEffect, useState } from 'react';
import { INSTALL_COOLDOWN_MS, installPromptVisible } from '../lib.js';

const DISMISS_KEY = 'toklib:installDismissedAt';
const IOS_RE = /iPhone|iPad|iPod/;

// Non-modal install banner: a dismissible card, never a dialog, never blocks the page.
export function InstallPrompt() {
  const [dismissedAt, setDismissedAt] = useState(() => {
    try { return Number(localStorage.getItem(DISMISS_KEY)) || 0; } catch { return 0; }
  });
  const [installed, setInstalled] = useState(false);
  const [canPrompt, setCanPrompt] = useState(() => !!(typeof window !== 'undefined' && window.TokLibInstall && window.TokLibInstall.available()));
  const [standalone, setStandalone] = useState(() => {
    try {
      return !!navigator.standalone || (window.matchMedia && window.matchMedia('(display-mode: standalone)').matches);
    } catch { return false; }
  });
  const [path, setPath] = useState(() => (typeof location !== 'undefined' ? location.pathname : '/'));

  useEffect(() => {
    const onInstalled = () => { setInstalled(true); try { localStorage.removeItem(DISMISS_KEY); } catch {} };
    // The Chrome install offer can arrive after this card mounts: sync whenever it does.
    const syncPrompt = () => setCanPrompt(!!(window.TokLibInstall && window.TokLibInstall.available()));
    window.addEventListener('appinstalled', onInstalled);
    window.addEventListener('beforeinstallprompt', syncPrompt);
    window.addEventListener('toklib:install', syncPrompt);
    syncPrompt();
    return () => {
      window.removeEventListener('appinstalled', onInstalled);
      window.removeEventListener('beforeinstallprompt', syncPrompt);
      window.removeEventListener('toklib:install', syncPrompt);
    };
  }, []);

  const visible = !installed && installPromptVisible({ standalone, path, dismissedAt, now: Date.now() });
  if (!visible) return null;
  const isIOS = IOS_RE.test(navigator.userAgent || '') && !standalone;

  const dismiss = () => {
    const at = Date.now();
    setDismissedAt(at);
    try { localStorage.setItem(DISMISS_KEY, String(at)); } catch {}
  };
  const install = () => {
    const api = window.TokLibInstall;
    if (!api) return;
    api.prompt().then((choice) => { if (choice === 'accepted') dismiss(); });
  };

  return (
    <aside aria-label="Install TokLib" className="mx-4 mt-4 flex items-start gap-3 rounded-2xl border border-white/10 bg-card/80 px-4 py-3 md:mx-auto md:max-w-6xl">
      <span aria-hidden="true" className="grid h-9 w-9 flex-none place-items-center rounded-lg bg-gradient-to-br from-primary to-rose-700 text-xs font-black text-white">TL</span>
      <div className="min-w-0 flex-1">
        <p className="text-sm font-bold">Install TokLib</p>
        {isIOS ? (
          <p className="text-xs leading-relaxed text-muted-foreground">
            Tap <span aria-hidden="true">⎋</span> Share, then <strong className="text-foreground">Add to Home Screen</strong> to install.
          </p>
        ) : canPrompt ? (
          <p className="text-xs leading-relaxed text-muted-foreground">Add TokLib to your home screen for one-tap watching.</p>
        ) : (
          <p className="text-xs leading-relaxed text-muted-foreground">
            Open this page in Chrome, tap the menu (<span aria-hidden="true">⋮</span>), then <strong className="text-foreground">Add to Home screen</strong>.
          </p>
        )}
        {!isIOS && canPrompt ? <button type="button" onClick={install} className="mt-2 rounded-full bg-primary px-4 py-2 text-xs font-extrabold text-primary-foreground">Install</button> : null}
      </div>
      <button type="button" aria-label="Dismiss install prompt" onClick={dismiss} className="grid h-11 w-11 flex-none place-items-center rounded-full text-base text-muted-foreground hover:bg-white/10 hover:text-foreground">✕</button>
    </aside>
  );
}

export { INSTALL_COOLDOWN_MS };
