import React, { useEffect, useState } from 'react';
import { INSTALL_COOLDOWN_MS, installPromptMode, installPromptVisible } from '../lib.js';

const DISMISS_KEY = 'toklib:installDismissedAt';
const IOS_RE = /iPhone|iPad|iPod/;
const ANDROID_RE = /Android/i;

function detectPlatform() {
  const ua = (typeof navigator !== 'undefined' && navigator.userAgent) || '';
  if (IOS_RE.test(ua)) return 'ios';
  if (ANDROID_RE.test(ua)) return 'android';
  return 'other';
}

const BENEFITS = [
  'Launch in one tap from your home screen',
  'Full-screen vertical player with no browser bar',
  'Faster, smoother episode switching',
];

function CheckIcon() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="mt-0.5 h-4 w-4 flex-none text-primary">
      <polyline points="20 6 9 17 4 12" />
    </svg>
  );
}

function ShareIcon() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="inline h-3.5 w-3.5 align-text-bottom text-white">
      <path d="M12 15V3" />
      <path d="m8 7 4-4 4 4" />
      <path d="M5 13v6a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-6" />
    </svg>
  );
}

// Non-modal install invite card: shown only on Home, signed in with a profile
// selected, after watching >=3 distinct episodes, when installable and not dismissed.
export function InstallPrompt({ session }) {
  const [dismissedAt, setDismissedAt] = useState(() => {
    try { return Number(localStorage.getItem(DISMISS_KEY)) || 0; } catch { return 0; }
  });
  const [installed, setInstalled] = useState(false);
  const [canPrompt, setCanPrompt] = useState(() => !!(typeof window !== 'undefined' && window.TokLibInstall && window.TokLibInstall.available()));
  const [standalone] = useState(() => {
    try {
      return !!navigator.standalone || (window.matchMedia && window.matchMedia('(display-mode: standalone)').matches);
    } catch { return false; }
  });
  const [path, setPath] = useState(() => (typeof location !== 'undefined' ? location.pathname : '/'));

  useEffect(() => {
    const onInstalled = () => {
      setInstalled(true);
      try { localStorage.removeItem(DISMISS_KEY); } catch {}
    };
    const syncPrompt = () => setCanPrompt(!!(window.TokLibInstall && window.TokLibInstall.available()));
    const onPop = () => setPath(location.pathname);
    window.addEventListener('appinstalled', onInstalled);
    window.addEventListener('beforeinstallprompt', syncPrompt);
    window.addEventListener('toklib:install', syncPrompt);
    window.addEventListener('popstate', onPop);
    syncPrompt();
    return () => {
      window.removeEventListener('appinstalled', onInstalled);
      window.removeEventListener('beforeinstallprompt', syncPrompt);
      window.removeEventListener('toklib:install', syncPrompt);
      window.removeEventListener('popstate', onPop);
    };
  }, []);

  const mode = installPromptMode({
    standalone,
    installed,
    platform: detectPlatform(),
    promptAvailable: canPrompt,
  });

  const visible = installPromptVisible({
    standalone,
    installed,
    path,
    signedIn: !!(session && session.signed_in),
    profileSelected: !!(session && session.profile_selected),
    episodesWatched: (session && session.episodes_watched) || 0,
    mode,
    dismissedAt,
    now: Date.now(),
  });
  if (!visible) return null;

  const dismiss = () => {
    const at = Date.now();
    setDismissedAt(at);
    try { localStorage.setItem(DISMISS_KEY, String(at)); } catch {}
  };

  const install = () => {
    const api = window.TokLibInstall;
    if (!api) return;
    api.prompt().then((choice) => {
      if (choice === 'accepted') {
        setInstalled(true);
        dismiss();
      }
    });
  };

  return (
    <aside
      role="region"
      aria-label="Install TokLib"
      className="fixed inset-x-3 bottom-[calc(var(--tl-bottom-nav)+0.75rem)] z-40 mx-auto max-w-md rounded-2xl border border-white/15 bg-card p-4 shadow-2xl md:bottom-6 md:left-auto md:right-6 md:w-96"
    >
      <div className="flex items-start gap-3">
        <img src="/icons/icon-192.png" alt="" width="44" height="44" className="h-11 w-11 flex-none rounded-xl border border-white/10" />
        <div className="min-w-0 flex-1">
          <p className="text-sm font-bold leading-snug text-white">Install TokLib</p>
          <p className="text-xs text-muted-foreground">Free app · Instant setup</p>
        </div>
        <button
          type="button"
          aria-label="Dismiss install prompt"
          onClick={dismiss}
          className="grid h-11 w-11 flex-none items-center justify-center rounded-full text-base text-muted-foreground hover:bg-white/10 hover:text-white"
        >
          ✕
        </button>
      </div>
      <ul className="mt-3 space-y-2 text-xs text-white/85">
        {BENEFITS.map((line) => (
          <li key={line} className="flex items-start gap-2">
            <CheckIcon />
            <span>{line}</span>
          </li>
        ))}
      </ul>
      {mode === 'native' ? (
        <button
          type="button"
          onClick={install}
          className="mt-4 w-full rounded-full bg-primary px-4 py-2.5 text-sm font-bold text-primary-foreground hover:opacity-90"
        >
          Install
        </button>
      ) : (
        <div className="mt-4 rounded-xl border border-white/10 bg-white/5 px-3 py-2.5 text-xs leading-relaxed text-white/85">
          <p className="font-bold text-white">Add to your iPhone or iPad</p>
          <p className="mt-1">1. Tap <ShareIcon /> <strong className="text-white">Share</strong> in Safari</p>
          <p>2. Choose <strong className="text-white">Add to Home Screen</strong></p>
          <p>3. Tap <strong className="text-white">Add</strong></p>
        </div>
      )}
    </aside>
  );
}

export { INSTALL_COOLDOWN_MS };
