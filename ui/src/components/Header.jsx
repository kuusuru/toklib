import React, { useEffect, useState } from 'react';
import { apiJSON, cx } from '../lib.js';

export const NAV = [
  ['/', 'Home', 'home'],
  ['/discover', 'Discover', 'discover'],
  ['/mylist', 'My List', 'mylist'],
];

// One unified mobile bottom nav: fixed, safe-area aware, 44px targets, hidden on /watch.
export function BottomNav({ active = 'home' }) {
  const [path, setPath] = useState(() => (typeof location !== 'undefined' ? location.pathname : '/'));
  useEffect(() => {
    const onPop = () => setPath(location.pathname);
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, []);
  if (path.startsWith('/watch')) return null;
  return (
    <nav aria-label="Main mobile" className="fixed inset-x-0 bottom-0 z-40 border-t border-white/5 bg-background/90 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden">
      <div className="mx-auto flex max-w-md items-stretch justify-around px-2 py-1">
        {NAV.map(([href, label, key]) => (
          <a key={href} href={href} aria-current={active === key ? 'page' : undefined} className={cx('flex min-h-11 min-w-[4.2rem] flex-col items-center justify-center gap-0.5 rounded-lg px-2 py-1 text-[.64rem] font-semibold no-underline', active === key ? 'text-foreground' : 'text-muted-foreground')}>
            <span aria-hidden="true" className="text-base leading-none">{key === 'home' ? '⌂' : key === 'discover' ? '◎' : '♡'}</span>
            <span>{label}</span>
          </a>
        ))}
      </div>
    </nav>
  );
}

export function Header({ onSearch, active = 'home', path = '/' }) {
  // The account entry point comes from the public session state: a TokLib account
  // (Clerk), never a TikTok login.
  const [session, setSession] = useState(null);
  useEffect(() => {
    let alive = true;
    let retryTimer = null;
    const load = () => {
      apiJSON('/api/session').then((d) => {
        if (!alive) return;
        setSession(d);
        // A first signed_in=false can beat the server session sync after Clerk
        // sign-in: retry once shortly after, then trust the result.
        if (d && d.signed_in === false && !retryTimer) {
          retryTimer = setTimeout(() => { retryTimer = null; load(); }, 800);
        }
      }).catch(() => {});
    };
    load();
    // Sign-in happens on another page/tab; re-check when this page returns.
    const onVisible = () => { if (!document.hidden) load(); };
    document.addEventListener('visibilitychange', onVisible);
    window.addEventListener('focus', onVisible);
    return () => {
      alive = false;
      clearTimeout(retryTimer);
      document.removeEventListener('visibilitychange', onVisible);
      window.removeEventListener('focus', onVisible);
    };
  }, []);
  return (
    <>
    <header className="sticky top-0 z-40 border-b border-white/5 bg-background/75 pt-[env(safe-area-inset-top)] backdrop-blur-xl">
      <div className="mx-auto flex h-14 max-w-6xl items-center gap-2 px-4">
        <a href="/" className="flex items-center gap-2 no-underline">
          <span aria-hidden="true" className="grid h-7 w-7 place-items-center rounded-lg bg-gradient-to-br from-primary to-rose-700 text-[.72rem] font-black text-white">TL</span>
          <span className="text-lg font-extrabold tracking-tight">TokLib</span>
        </a>
        <nav aria-label="Main" className="ml-3 hidden items-center gap-1 md:flex">
          {NAV.map(([href, label, key]) => (
            <a key={href} href={href} className={cx('rounded-full px-3 py-1.5 text-sm no-underline transition-colors', active === key ? 'bg-white/10 font-bold text-foreground' : 'text-muted-foreground hover:text-foreground')}>{label}</a>
          ))}
        </nav>
        <span className="flex-1" />
        {session && session.clerk_enabled ? (
          session.signed_in
            ? <a href="/profiles" className="max-w-[9rem] truncate rounded-full border border-white/10 bg-white/5 px-3 py-1.5 text-xs font-bold no-underline">{session.profile_name || 'My profile'}</a>
            : <span className="flex items-center gap-1.5">
                <a href="/signin" className="rounded-full border border-white/10 bg-white/5 px-3 py-1.5 text-xs font-bold no-underline">Sign in</a>
                <a href="/signup" className="rounded-full bg-primary px-3 py-1.5 text-xs font-extrabold text-primary-foreground no-underline">Sign up</a>
              </span>
        ) : null}
        <button type="button" aria-label="Search dramas" onClick={onSearch} className="grid h-9 w-9 place-items-center rounded-full border border-white/10 bg-white/5 text-base transition-colors hover:bg-white/10">⌕</button>
      </div>
    </header>
    <BottomNav active={active} />
    </>
  );
}
