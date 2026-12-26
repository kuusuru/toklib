import React, { useEffect, useRef, useState } from 'react';
import { Icon } from './icons.jsx';
import { apiJSON, cx, initialsOf, setProfileCookie } from '../lib.js';

export const NAV = [
  ['/', 'Discover', 'home'],
  ['/discover?tab=categories', 'Browse', 'browse'],
  ['/mylist', 'My List', 'mylist'],
];

export const MOBILE_NAV = [
  ['/', 'Discover', 'home'],
  ['/discover?tab=categories', 'Browse', 'browse'],
  ['/mylist', 'My List', 'mylist'],
  ['/profile', 'Profile', 'profile'],
];

function NavGlyph({ name }) {
  if (name === 'home') {
    return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="M3 11.5 12 4l9 7.5" /><path d="M5.5 10.5V20h13v-9.5" /></svg>;
  }
  if (name === 'browse') {
    return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><circle cx="12" cy="12" r="8.5" /><path d="m15.5 8.5-2 5-5 2 2-5 5-2Z" /></svg>;
  }
  if (name === 'profile') {
    return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><circle cx="12" cy="8.5" r="3.5" /><path d="M5 20a7 7 0 0 1 14 0" /></svg>;
  }
  return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="M20.8 5.8c-2.1-1.4-4.6-1.4-6.6 0L12 7.5l-2.2-1.7c-2-1.4-4.5-1.4-6.6 0C.5 7.8.5 11.2 2.7 13.5L12 22l9.3-8.5c2.2-2.3 2.2-5.7-.5-7.7Z" /></svg>;
}

export function BottomNav({ active = 'home' }) {
  const [path, setPath] = useState(() => (typeof location !== 'undefined' ? location.pathname : '/'));
  useEffect(() => {
    const onPop = () => setPath(location.pathname);
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, []);
  if (path.startsWith('/watch')) return null;
  return (
    <nav
      data-testid="mobile-tabbar"
      aria-label="Main mobile"
      className="fixed inset-x-0 bottom-0 z-40 border-t border-white/[.08] bg-[#0d080c]/92 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden"
    >
      <div className="mx-auto grid max-w-md grid-cols-4 px-1 pt-1">
        {MOBILE_NAV.map(([href, label, key]) => (
          <a
            key={href}
            href={href}
            aria-current={active === key ? 'page' : undefined}
            className={cx(
              'flex min-h-12 flex-col items-center justify-center gap-0.5 rounded-xl px-1 py-1 text-[.66rem] font-semibold no-underline transition-colors',
              active === key ? 'text-accent' : 'text-muted-foreground hover:text-white/80'
            )}
          >
            <span aria-hidden="true" className={cx('h-[18px] w-[18px] [&_svg]:h-full [&_svg]:w-full', active === key ? 'text-accent' : '')}>
              <NavGlyph name={key} />
            </span>
            <span>{label}</span>
          </a>
        ))}
      </div>
    </nav>
  );
}

function ProfileMenu({ session }) {
  const [open, setOpen] = useState(false);
  const [profiles, setProfiles] = useState(null);
  const [switching, setSwitching] = useState(false);
  const rootRef = useRef(null);

  useEffect(() => {
    if (!open) return undefined;
    const onPointer = (event) => { if (rootRef.current && !rootRef.current.contains(event.target)) setOpen(false); };
    const onKey = (event) => { if (event.key === 'Escape') setOpen(false); };
    document.addEventListener('pointerdown', onPointer);
    document.addEventListener('keydown', onKey);
    if (!profiles && session && session.signed_in) {
      apiJSON('/api/profiles').then((d) => setProfiles((d && d.profiles) || [])).catch(() => setProfiles([]));
    }
    return () => {
      document.removeEventListener('pointerdown', onPointer);
      document.removeEventListener('keydown', onKey);
    };
  }, [open, profiles, session]);

  if (!session || !session.clerk_enabled) return null;
  if (!session.signed_in) {
    return (
      <span className="flex items-center gap-1.5">
        <a href="/signin" className="inline-flex min-h-11 items-center rounded-full border border-white/15 bg-white/5 px-3.5 text-xs font-bold no-underline transition-colors hover:bg-white/10">Sign in</a>
        <a href="/signup" className="hidden min-h-11 items-center rounded-full bg-primary px-3.5 text-xs font-extrabold text-primary-foreground no-underline transition-opacity hover:opacity-90 sm:inline-flex">Sign up</a>
      </span>
    );
  }

  const name = session.profile_name || 'My profile';
  const switchProfile = async (id) => {
    if (switching) return;
    setSwitching(true);
    try {
      await fetch('/api/profiles/select', {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ profile_id: Number(id) }),
      });
      try { localStorage.setItem('toklibProfile', String(id)); } catch (e) {}
      setProfileCookie(String(id));
      location.reload();
    } catch (e) {
      setSwitching(false);
    }
  };

  return (
    <div ref={rootRef} className="relative">
      <button
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex min-h-11 items-center gap-1.5 rounded-full border border-white/12 bg-white/[.06] py-1 pl-1 pr-2.5 text-xs font-bold transition-colors hover:bg-white/12"
      >
        <span aria-hidden="true" className="grid h-7 w-7 place-items-center rounded-full bg-gradient-to-br from-primary to-rose-700 text-[.64rem] font-black text-white">
          {initialsOf(name)}
        </span>
        <span className="hidden max-w-[7rem] truncate sm:block">{name}</span>
        <span aria-hidden="true" className="text-[.6rem] text-muted-foreground">▾</span>
      </button>
      {open ? (
        <div
          role="menu"
          aria-label="Account and profile menu"
          className="absolute right-0 top-[calc(100%+8px)] z-[70] w-64 overflow-hidden rounded-2xl border border-white/15 bg-[#14141d] p-1.5 shadow-[0_24px_60px_rgba(0,0,0,0.88)] ring-1 ring-white/10"
        >
          <p className="px-2.5 pb-1 pt-1.5 text-[.66rem] font-bold uppercase tracking-[.12em] text-muted-foreground">
            Active profile
          </p>
          {profiles && profiles.length > 1 ? (
            <div className="mb-1.5 space-y-0.5 border-b border-white/[.08] pb-1.5">
              {profiles.map((p) => {
                const active = String(p.id) === String(session.profile_id);
                return (
                  <button
                    key={p.id}
                    type="button"
                    role="menuitemradio"
                    aria-checked={active}
                    disabled={switching}
                    onClick={() => (active ? setOpen(false) : switchProfile(p.id))}
                    className={cx(
                      'flex w-full items-center gap-2 rounded-xl px-2.5 py-2 text-left text-xs font-semibold transition-colors',
                      active ? 'bg-primary/15 text-white' : 'text-white/80 hover:bg-white/[.07]'
                    )}
                  >
                    <span className="grid h-6 w-6 shrink-0 place-items-center rounded-full bg-white/10 text-[.6rem] font-black">
                      {initialsOf(p.name)}
                    </span>
                    <span className="flex-1 truncate">{p.name}</span>
                    {active ? <span className="text-[.65rem] font-bold text-accent">✓</span> : null}
                  </button>
                );
              })}
            </div>
          ) : (
            <p className="mb-1 border-b border-white/[.08] px-2.5 pb-2 text-sm font-bold text-white">{name}</p>
          )}
          <a role="menuitem" href="/profile" className="block rounded-xl px-2.5 py-2 text-sm no-underline hover:bg-white/[.07]">Profile &amp; settings</a>
          <a role="menuitem" href="/mylist" className="block rounded-xl px-2.5 py-2 text-sm no-underline hover:bg-white/[.07]">Watch history &amp; My List</a>
          <a role="menuitem" href="/onboarding" className="block rounded-xl px-2.5 py-2 text-sm no-underline hover:bg-white/[.07]">Taste preferences</a>
          {session.is_admin ? (
            <a role="menuitem" href="/admin" className="block rounded-xl px-2.5 py-2 text-sm font-semibold text-amber-200 no-underline hover:bg-amber-400/10">Admin console</a>
          ) : null}
          <button
            role="menuitem"
            type="button"
            onClick={async () => { try { await fetch('/api/auth/signout', { method: 'POST' }); } catch (e) {} location.href = '/'; }}
            className="mt-1 block w-full rounded-xl border-t border-white/[.08] px-2.5 py-2 text-left text-sm text-rose-300 hover:bg-rose-500/10"
          >
            Sign out
          </button>
        </div>
      ) : null}
    </div>
  );
}

export function Header({ onSearch, active = 'home', onSession }) {
  const [session, setSession] = useState(null);

  useEffect(() => {
    let alive = true;
    let retryTimer = null;
    const load = () => {
      apiJSON('/api/session').then((d) => {
        if (!alive) return;
        setSession(d);
        if (onSession) onSession(d);
        if (d && d.signed_in === false && !retryTimer) {
          retryTimer = setTimeout(() => { retryTimer = null; load(); }, 800);
        }
      }).catch(() => {});
    };
    load();
    const onVisible = () => { if (!document.hidden) load(); };
    document.addEventListener('visibilitychange', onVisible);
    window.addEventListener('focus', onVisible);
    return () => {
      alive = false;
      clearTimeout(retryTimer);
      document.removeEventListener('visibilitychange', onVisible);
      window.removeEventListener('focus', onVisible);
    };
  }, [onSession]);

  useEffect(() => {
    const onKey = (event) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        if (onSearch) onSearch();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onSearch]);

  return (
    <>
      <header className="sticky top-0 z-30 border-b border-white/[.06] bg-[#0d080c]/88 pt-[env(safe-area-inset-top)] backdrop-blur-xl">
        <div className="mx-auto flex h-14 max-w-[1320px] items-center gap-2 px-4 md:gap-4 md:px-6">
          <a href="/" className="flex min-h-11 items-center gap-2 no-underline">
            <span aria-hidden="true" className="grid h-7 w-7 place-items-center rounded-lg bg-accent text-white shadow-sm">
              <svg viewBox="0 0 24 24" fill="currentColor" className="h-3.5 w-3.5"><polygon points="7 4 20 12 7 20 7 4" /></svg>
            </span>
            <span className="text-[1.08rem] font-extrabold tracking-tight">TokLib</span>
          </a>
          <nav aria-label="Main" className="ml-3 hidden items-center gap-1 md:flex">
            {NAV.map(([href, label, key]) => (
              <a
                key={href}
                href={href}
                aria-current={active === key ? 'page' : undefined}
                className={cx(
                  'rounded-full px-3.5 py-1.5 text-sm no-underline transition-colors',
                  active === key ? 'bg-white/12 font-bold text-white' : 'text-muted-foreground hover:text-white'
                )}
              >
                {label}
              </a>
            ))}
          </nav>
          <span className="flex-1" />
          <button
            type="button"
            onClick={onSearch}
            className="hidden h-9 w-[clamp(11rem,22vw,18rem)] items-center gap-2 rounded-full border border-white/10 bg-white/[.05] px-3.5 text-left text-xs text-muted-foreground transition-colors hover:border-white/20 hover:bg-white/[.09] md:flex"
            aria-label="Search dramas"
          >
            <Icon name="search" className="h-4 w-4 shrink-0" />
            <span className="flex-1 truncate">Search dramas…</span>
            <kbd className="rounded border border-white/10 bg-black/30 px-1.5 py-0.5 text-[.58rem] text-muted-foreground">⌘K</kbd>
          </button>
          <button
            type="button"
            aria-label="Search dramas"
            onClick={onSearch}
            className="grid h-11 w-11 place-items-center rounded-full border border-white/10 bg-white/[.06] transition-colors hover:bg-white/12 md:hidden"
          >
            <Icon name="search" />
          </button>
          <ProfileMenu session={session} />
        </div>
      </header>
      <BottomNav active={active} />
    </>
  );
}
