import React from 'react';
import { cx } from '../lib.js';

export const NAV = [
  ['/', 'Home', 'home'],
  ['/for-you', 'For You', 'foryou'],
  ['/discover', 'Discover', 'discover'],
  ['/mylist', 'My List', 'mylist'],
];

export function Header({ login, onSearch, active = 'home', path = '/' }) {
  return (
    <header className="sticky top-0 z-40 border-b border-white/5 bg-background/75 backdrop-blur-xl">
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
        <button type="button" aria-label="Search dramas" onClick={onSearch} className="grid h-9 w-9 place-items-center rounded-full border border-white/10 bg-white/5 text-base transition-colors hover:bg-white/10">⌕</button>
        <a href={login && login.href ? login.href : '/login'} className={cx('rounded-full border px-3 py-1.5 text-xs font-semibold no-underline', login && login.state === 'active' ? 'border-accent/50 bg-accent/15 text-accent' : 'border-white/15 bg-white/5 text-muted-foreground')}>
          {login && login.label ? login.label : 'Sign in'}
        </a>
      </div>
      <nav aria-label="Main mobile" className="flex items-center justify-around border-t border-white/5 px-2 py-1 md:hidden">
        {NAV.map(([href, label, key]) => (
          <a key={href} href={href} className={cx('flex min-w-[4.2rem] flex-col items-center gap-0.5 rounded-lg px-2 py-1 text-[.64rem] font-semibold no-underline', active === key ? 'text-foreground' : 'text-muted-foreground')}>
            <span aria-hidden="true" className="text-base leading-none">{key === 'home' ? '⌂' : key === 'foryou' ? '▶' : key === 'discover' ? '◎' : '♡'}</span>
            <span>{label}</span>
          </a>
        ))}
      </nav>
    </header>
  );
}
