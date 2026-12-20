import React, { useEffect, useState } from 'react';
import { Header } from '../components/Header.jsx';
import { HeroCarousel } from '../components/HeroCarousel.jsx';
import { DramaCard } from '../components/DramaCard.jsx';
import { ScrollRow, SectionHead } from '../components/SectionRow.jsx';
import { SearchDialog } from '../components/SearchDialog.jsx';
import { apiJSON } from '../lib.js';
import { InstallPrompt } from '../components/InstallPrompt.jsx';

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
  // items === null while /api/library is in flight: reserve the exact row height
  // so the hub does not jump when the row resolves (CLS fix).
  if (items === null) {
    return (
      <section aria-busy="true" aria-label="Continue watching loading">
        <SectionHead title="Continue watching" subtitle="Pick up where you left off" href="/mylist" icon="▷" id="continue-heading" />
        <div className="flex gap-3 overflow-hidden" aria-hidden="true">
          {Array.from({ length: 3 }).map((_, i) => (
            <span key={i} className="block aspect-[3/4] w-[15rem] flex-none animate-pulse rounded-xl bg-card sm:aspect-video sm:w-[28rem]" />
          ))}
        </div>
      </section>
    );
  }
  if (!items.length) return null;
  return (
    <section aria-labelledby="continue-heading">
      <SectionHead title="Continue watching" subtitle="Pick up where you left off" href="/mylist" icon="▷" id="continue-heading" />
      <ScrollRow label="Continue watching">
        {items.map((p) => {
          const href = '/watch/' + p.video_id + (p.position_ms > 0 ? '?t=' + p.position_ms : '');
          const pct = p.duration_ms && p.position_ms ? Math.min(100, Math.max(0, (p.position_ms / p.duration_ms) * 100)) : null;
          const initials = (p.title || 'E').split(/\s+/).slice(0, 2).map((w) => w.charAt(0)).join('').toUpperCase();
          return (
            <a key={p.video_id} href={href} className="group flex w-[15rem] flex-none snap-item flex-col overflow-hidden rounded-xl border border-white/10 bg-card no-underline sm:w-[28rem] sm:flex-row">
              <span className="relative block aspect-[3/4] bg-black/40 sm:aspect-video sm:w-56 sm:flex-none">
                {p.cover ? (
                  <img src={p.cover} alt="" loading="lazy" decoding="async" className="h-full w-full object-cover" />
                ) : (
                  <span aria-hidden="true" className="grid h-full w-full place-items-center bg-gradient-to-br from-rose-900/60 to-slate-950 text-4xl font-black text-white/70">{initials}</span>
                )}
                <span className="absolute bottom-1.5 left-1.5 rounded-full bg-black/70 px-2 py-0.5 text-[.62rem] font-bold tabular-nums text-white">{fmtPosition(p.position_ms)}</span>
                {pct !== null ? (
                  <span aria-hidden="true" className="absolute inset-x-0 bottom-0 h-1 bg-white/20">
                    <span className="block h-full bg-rose-400" style={{ width: pct + '%' }} />
                  </span>
                ) : null}
              </span>
              <span className="block px-2.5 py-2 sm:flex-1">
                <strong className="block truncate text-xs font-black">{p.title || 'Episode'}</strong>
                <small className="block truncate text-[.66rem] text-muted-foreground">{p.part ? 'Ep ' + p.part : 'Resume episode'}</small>
              </span>
            </a>
          );
        })}
      </ScrollRow>
    </section>
  );
}

export function Home() {
  const [data, setData] = useState(null);
  const [cont, setCont] = useState(null);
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

  const hero = (data && data.hero) || [];
  const hot = (data && data.hot) || [];
  const fresh = (data && data.new) || [];
  const century = (data && data.century) || [];
  // High quality filter: keeps only dramas whose metadata tier is high.
  const keep = (list) => (highOnly ? list.filter((it) => it.quality === 'high') : list);
  const categories = (data && data.categories) || [];
  const themes = (data && data.themes) || [];
  const genres = (data && data.genres) || [];
  // Genre rails are the canonical browse tags; raw theme rails are only a fallback for an
  // older catalog that has themes but no derived genres yet.
  const rails = genres.length ? genres : themes;
  const forYou = (data && data.for_you) || [];
  const trending = (data && data.trending) || [];
  const trendingSrc = (data && data.trending_source) || '';
  const catalog = data && data.catalog;
  const isEmpty = data && !hero.length && !hot.length && !fresh.length && !(catalog && catalog.total);

  if (error) {
    return (
      <div className="min-h-dvh">
        <Header onSearch={() => setSearchOpen(true)} />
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
      <Header onSearch={() => setSearchOpen(true)} active="home" />
      <main className="mx-auto flex max-w-6xl flex-col gap-8 px-4 py-4 md:gap-10 md:py-6">
        <h1 className="sr-only">TokLib drama hub</h1>
        <InstallPrompt />
        {!data ? (
          <div aria-busy="true" className="flex flex-col gap-4">
            <div className="h-[19rem] animate-pulse rounded-2xl bg-card md:h-[22rem]" />
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-6">{Array.from({ length: 6 }).map((_, i) => <div key={i} className="aspect-[3/4] animate-pulse rounded-xl bg-card" />)}</div>
          </div>
        ) : (
          <>
            {data.notice ? <p role="status" className="rounded-xl border border-amber-300/20 bg-amber-300/[.06] px-3 py-2 text-xs text-amber-100/90">{data.notice}</p> : null}
            {hero.length ? <HeroCarousel items={hero} /> : null}
            {keep(forYou).length ? (
              <section aria-labelledby="foryou-heading">
                <SectionHead title="For You" subtitle="From the genres you picked" href="/discover" icon="♥" id="foryou-heading" />
                <ScrollRow label="For You">
                  {keep(forYou).map((it, i) => <DramaCard key={it.id} item={it} index={i} rank={it.rank} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            <ContinueRow items={cont} />
            {categories.length ? (
              <section aria-label="Discover by category">
                <SectionHead title="Discover by category" subtitle="Browse drama themes" href="/discover?tab=categories" icon="▦" id="categories-heading" />
                <div className="flex flex-wrap gap-2">
                  {categories.slice(0, 18).map((c) => (
                    <a key={c.id} href={'/discover?tab=categories&cat=' + c.id} className="rounded-full border border-white/10 bg-white/[.06] px-3 py-1.5 text-xs font-semibold no-underline hover:bg-white/10">{c.name}</a>
                  ))}
                </div>
              </section>
            ) : null}
            <div className="flex flex-wrap items-center gap-2">
              <button type="button" aria-pressed={highOnly} onClick={() => setHighOnly((v) => !v)} className={highOnly ? 'rounded-full bg-emerald-300 px-3 py-1.5 text-xs font-extrabold text-emerald-950' : 'rounded-full border border-white/15 bg-white/5 px-3 py-1.5 text-xs font-bold'}>High quality</button>
              {highOnly ? <span className="text-[.68rem] text-muted-foreground">Showing only high-quality dramas</span> : null}
            </div>
            {keep(hot).length ? (
              <section aria-labelledby="hot-heading">
                <SectionHead title="What's Hot" subtitle="Most-watched right now" href="/discover?tab=ranking" icon="◆" id="hot-heading" />
                <ScrollRow label="What's Hot">
                  {keep(hot).map((it, i) => <DramaCard key={it.id} item={it} index={i} rank={it.rank} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {keep(trending).length ? (
              <section aria-labelledby="trending-heading">
                <SectionHead title="Trending" subtitle={trendingSrc === 'plays_7d' ? 'Most played this week' : 'Most watched right now'} href="/trending" icon="▲" id="trending-heading" />
                <ScrollRow label="Trending">
                  {keep(trending).map((it, i) => <DramaCard key={it.id} item={it} index={i} rank={it.rank} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {keep(fresh).length ? (
              <section aria-labelledby="new-heading">
                <SectionHead title="New dramas" subtitle="Newest first" href="/discover?tab=new" icon="✦" id="new-heading" />
                <ScrollRow label="New dramas">
                  {keep(fresh).map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {keep(century).length ? (
              <section aria-labelledby="century-heading">
                <SectionHead title="Century Club" subtitle="100+ episodes. Bring snacks." icon="💯" id="century-heading" />
                <ScrollRow label="Century Club">
                  {keep(century).map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {rails.filter((sec) => keep(sec.items).length).map((sec) => (
              <section key={(sec.slug || sec.name)} aria-labelledby={'genre-' + (sec.slug || sec.name)}>
                <SectionHead title={sec.name} subtitle={sec.slug ? 'Genre' : 'Theme'} href={sec.slug ? '/genre/' + sec.slug : '/discover'} icon="▤" id={'genre-' + (sec.slug || sec.name)} />
                <ScrollRow label={sec.name}>
                  {keep(sec.items).map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ))}
            {isEmpty ? (
              <section className="rounded-2xl border-2 border-dashed border-white/5 bg-card/20 py-16 text-center">
                <p className="text-sm text-muted-foreground">The catalog is still loading. Try again in a moment.</p>
                <a href="/discover" className="mt-3 inline-block rounded-full bg-primary px-5 py-2 text-sm font-bold no-underline text-primary-foreground">Open Discover</a>
              </section>
            ) : null}
            <section aria-label="Browse all" className="flex flex-wrap gap-2">
              <a href="/discover" className="rounded-full bg-white px-4 py-2 text-xs font-extrabold text-neutral-950 no-underline">Browse Discover</a>
              <a href="/mylist" className="rounded-full border border-white/15 bg-white/5 px-4 py-2 text-xs font-bold no-underline">My List</a>
            </section>
          </>
        )}
      </main>
      <SearchDialog open={searchOpen} onOpenChange={setSearchOpen} />
    </div>
  );
}
