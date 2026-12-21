import React, { useEffect, useRef, useState } from 'react';
import { apiJSON, cx, initialsOf } from '../lib.js';

export const NAV = [
  ['/', 'Discover', 'home'],
  ['/discover?tab=categories', 'Browse', 'browse'],
  ['/mylist', 'My List', 'mylist'],
];

export const MOBILE_NAV = [
  ['/', 'Home', 'home'],
  ['/discover', 'Discover', 'discover'],
  ['/mylist', 'My List', 'mylist'],
];

function NavGlyph({ name }) {
  if (name === 'home') return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="M3 11.5 12 4l9 7.5" /><path d="M5.5 10.5V20h13v-9.5" /></svg>;
  if (name === 'discover') return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><circle cx="12" cy="12" r="8.5" /><path d="m15.5 8.5-2 5-5 2 2-5 5-2Z" /></svg>;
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
    <nav data-testid="mobile-tabbar" aria-label="Main mobile" className="fixed inset-x-0 bottom-0 z-40 border-t border-white/5 bg-background/95 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden">
      <div className="mx-auto flex max-w-md items-stretch justify-around px-2 pt-1">
        {MOBILE_NAV.map(([href, label, key]) => (
          <a key={href} href={href} aria-current={active === key ? 'page' : undefined} className={cx('flex min-h-11 min-w-[4.2rem] flex-col items-center justify-center gap-0.5 rounded-lg px-2 py-1 text-[.64rem] font-semibold no-underline', active === key ? 'text-foreground' : 'text-muted-foreground')}>
            <span aria-hidden="true" className="h-4 w-4 [&_svg]:h-4 [&_svg]:w-4"><NavGlyph name={key === 'home' ? 'home' : key === 'discover' ? 'discover' : 'list'} /></span>
            <span>{label}</span>
          </a>
        ))}
      </div>
    </nav>
  );
}

function ProfileMenu({ session }) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef(null);

  useEffect(() => {
    if (!open) return undefined;
    const onPointer = (event) => { if (rootRef.current && !rootRef.current.contains(event.target)) setOpen(false); };
    const onKey = (event) => { if (event.key === 'Escape') setOpen(false); };
    document.addEventListener('pointerdown', onPointer);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('pointerdown', onPointer);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  if (!session || !session.clerk_enabled) return null;
  if (!session.signed_in) {
    return (
      <span className="flex items-center gap-1.5">
        <a href="/signin" className="rounded-full border border-white/10 bg-white/5 px-3 py-1.5 text-xs font-bold no-underline">Sign in</a>
        <a href="/signup" className="hidden rounded-full bg-primary px-3 py-1.5 text-xs font-extrabold text-primary-foreground no-underline sm:inline-flex">Sign up</a>
      </span>
    );
  }

  const name = session.profile_name || 'My profile';
  return (
    <div ref={rootRef} className="relative">
      <button type="button" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((v) => !v)} className="flex min-h-9 items-center gap-1.5 rounded-full border border-white/10 bg-white/5 py-1 pl-1 pr-2 text-xs font-bold">
        <span aria-hidden="true" className="grid h-7 w-7 place-items-center rounded-full bg-primary text-[.62rem] font-black text-primary-foreground">{initialsOf(name)}</span>
        <span className="hidden max-w-[7rem] truncate sm:block">{name}</span>
        <span aria-hidden="true" className="text-[.58rem] text-muted-foreground">▾</span>
      </button>
      {open ? (
        <div role="menu" aria-label="Profile menu" className="absolute right-0 top-[calc(100%+8px)] z-50 w-56 overflow-hidden rounded-xl border border-white/10 bg-popover p-1.5 shadow-2xl">
          <p className="px-2.5 py-1.5 text-[.68rem] font-bold uppercase tracking-[.14em] text-muted-foreground">Signed in as {name}</p>
          <a role="menuitem" href="/profiles" className="block rounded-lg px-2.5 py-2 text-sm no-underline hover:bg-muted/60">Switch profile</a>
          <a role="menuitem" href="/profiles#account" className="block rounded-lg px-2.5 py-2 text-sm no-underline hover:bg-muted/60">Account &amp; settings</a>
          <a role="menuitem" href="/mylist" className="block rounded-lg px-2.5 py-2 text-sm no-underline hover:bg-muted/60">Watch history</a>
          {session.is_admin ? <a role="menuitem" href="/admin" className="block rounded-lg px-2.5 py-2 text-sm no-underline hover:bg-muted/60">Admin console</a> : null}
          <button role="menuitem" type="button" onClick={async () => { try { await fetch('/api/auth/signout', { method: 'POST' }); } catch (e) {} location.href = '/'; }} className="mt-1 block w-full rounded-lg border-t border-white/5 px-2.5 py-2 text-left text-sm text-rose-200 hover:bg-rose-400/10">Sign out</button>
        </div>
      ) : null}
    </div>
  );
}

export function Header({ onSearch, active = 'home' }) {
  const [session, setSession] = useState(null);
  const [scrolled, setScrolled] = useState(false);

  useEffect(() => {
    let alive = true;
    let retryTimer = null;
    const load = () => {
      apiJSON('/api/session').then((d) => {
        if (!alive) return;
        setSession(d);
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
  }, []);

  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 8);
    onScroll();
    window.addEventListener('scroll', onScroll, { passive: true });
    return () => window.removeEventListener('scroll', onScroll);
  }, []);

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
      <header className={cx('sticky top-0 z-30 border-b border-white/5 pt-[env(safe-area-inset-top)] transition-colors', scrolled ? 'bg-background/95 backdrop-blur-xl' : 'bg-background/75 backdrop-blur-xl')}>
        <div className="mx-auto flex h-14 max-w-[1280px] items-center gap-2 px-4 md:gap-4 md:px-6">
          <a href="/" className="flex items-center gap-2 no-underline">
            <span aria-hidden="true" className="grid h-7 w-7 place-items-center rounded-lg bg-gradient-to-br from-primary to-rose-700 text-[.72rem] font-black text-white">TL</span>
            <span className="text-lg font-extrabold tracking-tight">TokLib</span>
          </a>
          <nav aria-label="Main" className="ml-2 hidden items-center gap-1 md:flex">
            {NAV.map(([href, label, key]) => (
              <a key={href} href={href} className={cx('rounded-full px-3 py-1.5 text-sm no-underline transition-colors', active === key ? 'bg-white/10 font-bold text-foreground' : 'text-muted-foreground hover:text-foreground')}>{label}</a>
            ))}
          </nav>
          <span className="flex-1" />
          <button type="button" onClick={onSearch} className="hidden h-9 w-[clamp(10rem,22vw,17rem)] items-center gap-2 rounded-full border border-white/10 bg-white/5 px-3 text-left text-xs text-muted-foreground transition-colors hover:bg-white/10 md:flex" aria-label="Search dramas">
            <span aria-hidden="true">⌕</span>
            <span className="flex-1 truncate">Search dramas</span>
            <kbd className="rounded border border-white/10 bg-black/20 px-1.5 py-0.5 text-[.58rem] text-muted-foreground">⌘K</kbd>
          </button>
          <button type="button" aria-label="Search dramas" onClick={onSearch} className="grid h-9 w-9 place-items-center rounded-full border border-white/10 bg-white/5 text-base transition-colors hover:bg-white/10 md:hidden">⌕</button>
          <ProfileMenu session={session} />
        </div>
      </header>
      <BottomNav active={active} />
    </>
  );
}
