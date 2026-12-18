import React, { useEffect, useState } from 'react';
import { Header } from '../components/Header.jsx';
import { HeroCarousel } from '../components/HeroCarousel.jsx';
import { DramaCard } from '../components/DramaCard.jsx';
import { ScrollRow, SectionHead } from '../components/SectionRow.jsx';
import { SearchDialog } from '../components/SearchDialog.jsx';
import { apiJSON } from '../lib.js';

function LoginPanel({ login }) {
  const active = login && login.state === 'active';
  return (
    <section aria-label="Account" className="rounded-2xl border border-white/[.07] bg-card/60 p-4">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h2 className="text-sm font-black">Account</h2>
          <p className="text-xs text-muted-foreground">{active ? 'Signed in to TikTok on this server.' : 'Sign in to TikTok to load live dramas.'}</p>
        </div>
        <a href={(login && login.href) || '/login'} className="rounded-full border border-white/15 bg-white/5 px-3 py-1.5 text-xs font-semibold no-underline">{active ? 'Signed in' : login && login.label ? login.label : 'Sign in'}</a>
      </div>
    </section>
  );
}

function fmtPosition(ms) {
  const total = Math.max(0, Math.round((Number(ms) || 0) / 1000));
  const m = Math.floor(total / 60);
  const s = total % 60;
  return m + ':' + String(s).padStart(2, '0');
}

// Resume: the most recent saved positions, newest first, each linking straight back into
// the episode at the saved second. This is what makes opening the hub jump back into the
// last drama you were watching.
function ContinueRow({ items }) {
  if (!items || !items.length) return null;
  return (
    <section aria-labelledby="continue-heading">
      <SectionHead title="Continue watching" subtitle="Pick up where you left off" href="/mylist" icon="▷" />
      <ScrollRow label="Continue watching">
        {items.map((p) => {
          const href = '/watch/' + p.video_id + (p.position_ms > 0 ? '?t=' + p.position_ms : '');
          return (
            <a key={p.video_id} href={href} className="group w-[15rem] flex-none overflow-hidden rounded-xl border border-white/10 bg-card no-underline">
              <span className="relative block aspect-video bg-black/40">
                {p.cover ? <img src={p.cover} alt="" loading="lazy" className="h-full w-full object-cover" /> : null}
                <span className="absolute bottom-1.5 left-1.5 rounded-full bg-black/70 px-2 py-0.5 text-[.62rem] font-bold tabular-nums text-white">{fmtPosition(p.position_ms)}</span>
              </span>
              <span className="block px-2.5 py-2">
                <strong className="block truncate text-xs font-black">{p.title || (p.handle ? '@' + p.handle : 'Episode')}</strong>
                <small className="block truncate text-[.66rem] text-muted-foreground">{p.part ? 'Ep ' + p.part : 'Resume episode'}</small>
              </span>
            </a>
          );
        })}
      </ScrollRow>
    </section>
  );
}

function CatalogStats({ catalog }) {
  if (!catalog) return null;
  const parts = [
    ['Dramas', catalog.total],
    ['Ranked', catalog.ranked],
    ['HOT', catalog.hot],
    ['NEW', catalog.new],
    ['Limited free', catalog.limited_free],
    ['Paid filtered', catalog.paid_filtered],
    ['Categories', catalog.categories_count],
  ];
  return (
    <section aria-label="Catalog coverage" className="rounded-2xl border border-white/[.07] bg-card/40 p-4">
      <div className="mb-2 flex items-center justify-between gap-2">
        <h2 className="text-sm font-black">Live catalog</h2>
        <span className="text-[.62rem] font-semibold uppercase tracking-widest text-muted-foreground">{catalog.refreshing ? 'Refreshing' : catalog.full_synced_at ? 'Full coverage' : 'Building'}</span>
      </div>
      <dl className="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-7">
        {parts.map(([label, value]) => (
          <div key={label} className="rounded-xl border border-white/[.06] bg-black/20 px-2 py-1.5">
            <dt className="text-[.58rem] font-bold uppercase tracking-wide text-muted-foreground">{label}</dt>
            <dd className="text-base font-black tabular-nums">{Number(value) || 0}</dd>
          </div>
        ))}
      </dl>
      <p className="mt-2 text-[.62rem] leading-relaxed text-muted-foreground">
        Real TikTok listings only. Explicit paid/locked dramas are filtered out; isLimitedFree stays as a TikTok badge because those dramas can still have free episodes, and paid episodes remain blocked in the player.
        {catalog.incomplete && catalog.incomplete.length ? ' Partial pages: ' + catalog.incomplete.slice(0, 4).join(', ') + (catalog.incomplete.length > 4 ? ' +' + (catalog.incomplete.length - 4) + ' more' : '') + '.' : ''}
        {catalog.last_error ? ' Last error: ' + catalog.last_error : ''}
      </p>
    </section>
  );
}

export function Home() {
  const [data, setData] = useState(null);
  const [cont, setCont] = useState([]);
  const [error, setError] = useState('');
  const [searchOpen, setSearchOpen] = useState(false);
  const [highOnly, setHighOnly] = useState(false);

  useEffect(() => {
    let alive = true;
    apiJSON('/api/home')
      .then((d) => { if (alive) setData(d); })
      .catch(() => { if (alive) setError('The drama hub could not load. Check your connection and retry.'); });
    // Resume data is best-effort: a failure never blocks the hub.
    apiJSON('/api/library')
      .then((d) => { if (alive) setCont((d && d.continue) || []); })
      .catch(() => {});
    return () => { alive = false; };
  }, []);

  const login = data ? { state: data.login_state, label: data.login_label, href: data.login_href } : null;
  const hero = (data && data.hero) || [];
  const hot = (data && data.hot) || [];
  const fresh = (data && data.new) || [];
  const century = (data && data.century) || [];
  // High quality filter: keeps only dramas whose metadata tier is high.
  const keep = (list) => (highOnly ? list.filter((it) => it.quality === 'high') : list);
  const categories = (data && data.categories) || [];
  const themes = (data && data.themes) || [];
  const catalog = data && data.catalog;
  const isEmpty = data && !hero.length && !hot.length && !fresh.length && !(catalog && catalog.total);

  if (error) {
    return (
      <div className="min-h-dvh">
        <Header login={null} onSearch={() => setSearchOpen(true)} />
        <main className="mx-auto max-w-6xl px-4 py-16 text-center">
          <p role="alert" className="text-rose-300">{error}</p>
          <a href="/" className="mt-4 inline-block rounded-full bg-primary px-5 py-2 text-sm font-bold no-underline text-primary-foreground">Retry</a>
        </main>
        <SearchDialog open={searchOpen} onOpenChange={setSearchOpen} />
      </div>
    );
  }

  return (
    <div className="min-h-dvh pb-24 md:pb-10">
      <Header login={login} onSearch={() => setSearchOpen(true)} active="home" />
      <main className="mx-auto flex max-w-6xl flex-col gap-8 px-4 py-4 md:gap-10 md:py-6">
        {!data ? (
          <div aria-busy="true" className="flex flex-col gap-4">
            <div className="h-[19rem] animate-pulse rounded-2xl bg-card md:h-[22rem]" />
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-6">{Array.from({ length: 6 }).map((_, i) => <div key={i} className="aspect-[3/4] animate-pulse rounded-xl bg-card" />)}</div>
          </div>
        ) : (
          <>
            {data.notice ? <p role="status" className="rounded-xl border border-amber-300/20 bg-amber-300/[.06] px-3 py-2 text-xs text-amber-100/90">{data.notice}</p> : null}
            {hero.length ? <HeroCarousel items={hero} /> : null}
            <ContinueRow items={cont} />
            <LoginPanel login={login} />
            <div className="flex flex-wrap items-center gap-2">
              <button type="button" aria-pressed={highOnly} onClick={() => setHighOnly((v) => !v)} className={highOnly ? 'rounded-full bg-emerald-300 px-3 py-1.5 text-xs font-extrabold text-emerald-950' : 'rounded-full border border-white/15 bg-white/5 px-3 py-1.5 text-xs font-bold'}>High quality</button>
              {highOnly ? <span className="text-[.68rem] text-muted-foreground">Showing only high-quality dramas</span> : null}
            </div>
            {keep(hot).length ? (
              <section aria-labelledby="hot-heading">
                <SectionHead title="What's Hot" subtitle="Most-watched right now" href="/discover?tab=ranking" icon="◆" />
                <ScrollRow label="What's Hot">
                  {keep(hot).map((it, i) => <DramaCard key={it.id} item={it} index={i} rank={it.rank} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {categories.length ? (
              <section aria-label="Categories">
                <SectionHead title="Categories" subtitle="TikTok drama themes" href="/discover?tab=categories" icon="▦" />
                <div className="flex flex-wrap gap-2">
                  {categories.slice(0, 18).map((c) => (
                    <a key={c.id} href={'/discover?tab=categories&cat=' + c.id} className="rounded-full border border-white/10 bg-white/[.06] px-3 py-1.5 text-xs font-semibold no-underline hover:bg-white/10">{c.name}</a>
                  ))}
                </div>
              </section>
            ) : null}
            {keep(fresh).length ? (
              <section aria-labelledby="new-heading">
                <SectionHead title="New dramas" subtitle="Newest first" href="/discover?tab=new" icon="✦" />
                <ScrollRow label="New dramas">
                  {keep(fresh).map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {keep(century).length ? (
              <section aria-labelledby="century-heading">
                <SectionHead title="Century Club" subtitle="100+ episodes. Bring snacks." icon="💯" />
                <ScrollRow label="Century Club">
                  {keep(century).map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {themes.map((sec) => (
              <section key={sec.name} aria-labelledby={'theme-' + sec.name}>
                <SectionHead title={sec.name} subtitle="Theme" href="/discover" icon="▤" />
                <ScrollRow label={sec.name}>
                  {sec.items.map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ))}
            {catalog ? <CatalogStats catalog={catalog} /> : null}
            {isEmpty ? (
              <section className="rounded-2xl border-2 border-dashed border-white/5 bg-card/20 py-16 text-center">
                <p className="text-sm text-muted-foreground">{data.logged_in ? 'The catalog is still empty. Try refreshing in a moment.' : 'Sign in to load live TikTok dramas.'}</p>
                <a href={data.logged_in ? '/discover' : '/login'} className="mt-3 inline-block rounded-full bg-primary px-5 py-2 text-sm font-bold no-underline text-primary-foreground">{data.logged_in ? 'Open Discover' : 'Sign in'}</a>
              </section>
            ) : null}
            <section aria-label="Browse all" className="flex flex-wrap gap-2">
              <a href="/discover" className="rounded-full bg-white px-4 py-2 text-xs font-extrabold text-neutral-950 no-underline">Browse Discover</a>
              <a href="/for-you" className="rounded-full border border-white/15 bg-white/5 px-4 py-2 text-xs font-bold no-underline">Open For You feed</a>
              <a href="/mylist" className="rounded-full border border-white/15 bg-white/5 px-4 py-2 text-xs font-bold no-underline">My List</a>
            </section>
          </>
        )}
      </main>
      <SearchDialog open={searchOpen} onOpenChange={setSearchOpen} />
    </div>
  );
}
