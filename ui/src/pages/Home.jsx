import React, { Suspense, useEffect, useRef, useState } from 'react';
import { Header } from '../components/Header.jsx';
import { HeroCarousel } from '../components/HeroCarousel.jsx';
import { DramaCard } from '../components/DramaCard.jsx';
import { ScrollRow, SectionHead } from '../components/SectionRow.jsx';
// Loaded on demand: the dialog pulls in Radix Dialog, which first paint never needs.
const SearchDialog = React.lazy(() => import('../components/SearchDialog.jsx').then((m) => ({ default: m.SearchDialog })));
const SocialShelf = React.lazy(() => import('../components/SocialShelf.jsx').then((m) => ({ default: m.SocialShelf })));
import { apiJSON, cx, featuredShelfOf, initialsOf, INSTALL_MIN_EPISODES } from '../lib.js';
const InstallPrompt = React.lazy(() => import('../components/InstallPrompt.jsx').then((m) => ({ default: m.InstallPrompt })));

// Mount a rail only when it is within one screen of the viewport. The section keeps a
// reserved height so the rails below it do not all share one sentinel position.
function useNearViewport(ref, force, margin = '400px') {
  const [near, setNear] = useState(false);
  useEffect(() => {
    if (near || force) return undefined;
    const el = ref.current;
    if (!el || typeof IntersectionObserver === 'undefined') { setNear(true); return undefined; }
    const io = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) { setNear(true); io.disconnect(); }
    }, { rootMargin: margin });
    io.observe(el);
    return () => io.disconnect();
  }, [near, force]);
  return near || force;
}

function LazyRail({ id, sec, items, force, onNear }) {
  const ref = useRef(null);
  const near = useNearViewport(ref, force);
  useEffect(() => { if (near) onNear(); }, [near, onNear]);
  return (
    <section ref={ref} id={id} aria-labelledby={id} className="cv-auto" style={near ? undefined : { minHeight: '16rem' }}>
      {near ? (
        <>
          <SectionHead title={sec.name} subtitle={sec.slug ? 'Genre' : 'Theme'} href={sec.slug ? '/genre/' + sec.slug : '/discover'} icon="grid" id={id} />
          <ScrollRow label={sec.name}>
            {items.map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
          </ScrollRow>
        </>
      ) : null}
    </section>
  );
}

function ContinueCard({ item }) {
  const [failed, setFailed] = useState(false);
  const href = '/watch/' + item.video_id + (item.position_ms > 0 ? '?t=' + item.position_ms : '');
  const pct = item.duration_ms && item.position_ms ? Math.min(100, Math.max(0, (item.position_ms / item.duration_ms) * 100)) : null;
  const total = Number(item.episode_total) || 0;
  const epLabel = item.part ? 'Ep ' + item.part + (total ? ' of ' + total : '') : 'Resume episode';
  return (
    <a href={href} className="group relative flex w-[18.5rem] flex-none snap-item items-stretch overflow-hidden rounded-xl border border-white/[.08] bg-card no-underline sm:w-[21rem]">
      <span className="relative block h-[5.6rem] w-24 flex-none overflow-hidden bg-black/40">
        {item.cover && !failed ? (
          <img src={item.cover} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} className="h-full w-full object-cover" />
        ) : (
          <span aria-hidden="true" className="grid h-full w-full place-items-center bg-gradient-to-br from-rose-900/60 to-slate-950 text-xl font-black text-white/70">{initialsOf(item.title || 'Episode')}</span>
        )}
      </span>
      <span className="flex min-w-0 flex-1 flex-col justify-center gap-1 px-3 py-2">
        <strong className="truncate text-[.82rem] font-bold leading-snug">{item.title || 'Episode'}</strong>
        <small className="truncate text-[.68rem] font-medium text-muted-foreground">{epLabel}</small>
      </span>
      {pct !== null ? (
        <span aria-hidden="true" className="absolute inset-x-0 bottom-0 h-1 bg-white/15">
          <span className="block h-full bg-primary" style={{ width: pct + '%' }} />
        </span>
      ) : null}
    </a>
  );
}

// Top 10 rail: the rank numeral leads the card, like the design.
function TopCard({ item, rank }) {
  const [failed, setFailed] = useState(false);
  return (
    <a href={item.href || '/drama/' + item.id} className="group flex w-[15rem] flex-none snap-item items-center gap-1.5 no-underline sm:w-[16.5rem]">
      <span aria-hidden="true" className="toprank">{rank}</span>
      <span className="relative block aspect-[2/3] w-[3.6rem] flex-none overflow-hidden rounded-lg border border-white/[.08] bg-card">
        {item.cover && !failed ? (
          <img src={item.cover} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} className="h-full w-full object-cover" />
        ) : (
          <span aria-hidden="true" className="grid h-full w-full place-items-center bg-gradient-to-br from-rose-950 via-card to-background text-[.7rem] font-black text-white/70">{initialsOf(item.title)}</span>
        )}
      </span>
      <span className="min-w-0 flex-1">
        <strong className="line-clamp-2 text-xs font-bold leading-snug text-white/95">{item.title}</strong>
        <span className="mt-0.5 block truncate text-[.66rem] text-muted-foreground">
          {item.ep_label ? item.ep_label + ' · ' : ''}#{rank} today
        </span>
      </span>
    </a>
  );
}

// Resume shelf: only renders when the library has Continue items. The skeleton
// reserves the same card height so the row resolving cannot shift the page.
function ContinueRow({ items }) {
  if (items === null) {
    return (
      <section aria-busy="true" aria-label="Continue watching loading">
        <SectionHead title="Continue watching" subtitle="Pick up where you left off" href="/mylist" icon="play" id="continue-heading" />
        <div className="flex gap-3 overflow-hidden" aria-hidden="true">
          {Array.from({ length: 3 }).map((_, i) => (
            <span key={i} className="block aspect-[16/10] w-[17rem] flex-none animate-pulse rounded-xl bg-card sm:aspect-video sm:w-[26rem]" />
          ))}
        </div>
      </section>
    );
  }
  if (!items.length) return null;
  return (
    <section aria-labelledby="continue-heading">
      <SectionHead title="Continue watching" subtitle="Pick up where you left off" href="/mylist" icon="play" id="continue-heading" />
      <ScrollRow label="Continue watching">
        {items.map((item) => <ContinueCard key={item.video_id} item={item} />)}
      </ScrollRow>
    </section>
  );
}

// Seasonal shelf is backend-driven. It renders nothing when the setting is off,
// the genre is missing, or the shelf has no poster-gated items.
function SeasonalShelf({ shelf }) {
  if (!shelf) return null;
  const showAll = shelf.slug ? '/genre/' + shelf.slug : '/discover';
  return (
    <section aria-labelledby="seasonal-heading" className="seasonal-shelf rounded-2xl p-3 md:p-4">
      <div className="mb-3 flex items-end justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <div>
            <p className="text-xs normal-case text-rose-200/80">{shelf.subtitle}</p>
            <h2 id="seasonal-heading" className="text-base font-bold normal-case leading-tight md:text-lg">{shelf.label}</h2>
          </div>
        </div>
        <a href={showAll} className="inline-flex min-h-11 flex-none items-center rounded-full px-3 text-[.72rem] font-bold text-rose-100 no-underline hover:bg-rose-200/10">Show all</a>
      </div>
      <ScrollRow label={shelf.label}>
        {shelf.items.map((item, i) => <DramaCard key={item.id} item={item} index={i} rank={item.rank} compact />)}
      </ScrollRow>
    </section>
  );
}

function ChristmasShelf({ shelf }) {
  if (!shelf || !shelf.items || !shelf.items.length) return null;
  const showAll = shelf.slug ? '/genre/' + shelf.slug : '/discover?q=christmas';
  return (
    <section aria-labelledby="christmas-heading" className="christmas-shelf rounded-2xl p-3.5 md:p-5">
      <div className="mb-3 flex items-end justify-between gap-3">
        <div>
          <span className="mb-1 inline-flex items-center gap-1 rounded-full border border-amber-300/30 bg-amber-300/10 px-2.5 py-0.5 text-[11px] font-extrabold uppercase tracking-wider text-amber-200">
            Holiday Collection
          </span>
          <h2 id="christmas-heading" className="text-base font-extrabold tracking-tight text-white md:text-xl">
            {shelf.name || 'Christmas Dramas'}
          </h2>
          <p className="text-xs text-white/65">Festive romances, winter twists &amp; holiday favorites</p>
        </div>
        <a href={showAll} className="inline-flex min-h-11 flex-none items-center rounded-full border border-amber-200/20 bg-white/5 px-3.5 text-xs font-bold text-amber-100 no-underline hover:bg-white/10">
          See all
        </a>
      </div>
      <ScrollRow label={shelf.name || 'Christmas Dramas'}>
        {shelf.items.map((item, i) => <DramaCard key={item.id} item={item} index={i} compact />)}
      </ScrollRow>
    </section>
  );
}

function CategoryPills({ genres, seasonal, onJump }) {
  const [active, setActive] = useState('all');
  const jump = (id, key) => {
    setActive(key);
    if (onJump) onJump(id);
    // The target rail may not be mounted yet; wait for the commit that mounts it.
    setTimeout(() => {
      const node = document.getElementById(id);
      if (node) node.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }, 0);
  };
  const named = genres.filter((g) => g.slug && g.name).slice(0, 12);
  const pill = 'inline-flex min-h-11 min-w-11 flex-none items-center justify-center rounded-full px-3.5 text-xs no-underline transition-colors';
  const on = 'bg-primary font-bold text-white';
  const off = 'border border-white/[.12] bg-white/[.04] font-semibold text-muted-foreground hover:text-white';
  return (
    <div role="group" aria-label="Filter by genre" className="-mx-4 overflow-hidden px-4 md:-mx-6 md:px-6">
      <div className="hide-scrollbar flex gap-2 overflow-x-auto pb-1">
        <button type="button" aria-pressed={active === 'all'} onClick={() => { setActive('all'); window.scrollTo({ top: 0, behavior: 'smooth' }); }} className={cx(pill, active === 'all' ? on : off)}>All</button>
        {seasonal ? <button type="button" aria-pressed={active === 'seasonal'} onClick={() => jump('seasonal-heading', 'seasonal')} className={cx(pill, active === 'seasonal' ? on : off)}>Featured</button> : null}
        <a href="/trending" className={cx(pill, off)}>Trending</a>
        <a href="/discover?tab=new" className={cx(pill, off)}>New releases</a>
        {named.map((g) => (
          <button key={g.slug} type="button" aria-pressed={active === g.slug} onClick={() => jump('genre-' + g.slug, g.slug)} className={cx(pill, active === g.slug ? on : off)}>{g.name}</button>
        ))}
      </div>
    </div>
  );
}

export function Home() {
  const [data, setData] = useState(null);
  const [cont, setCont] = useState(null);
  const [error, setError] = useState('');
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchLoaded, setSearchLoaded] = useState(false);
  const [highOnly, setHighOnly] = useState(false);
  const [openRails, setOpenRails] = useState(() => new Set());
  const [session, setSession] = useState(null);
  const revealRail = (id) => setOpenRails((set) => (set.has(id) ? set : new Set(set).add(id)));
  const showInstall = !!(session && session.signed_in && session.profile_selected && (Number(session.episodes_watched) || 0) >= INSTALL_MIN_EPISODES);

  useEffect(() => { if (searchOpen) setSearchLoaded(true); }, [searchOpen]);

  useEffect(() => {
    let alive = true;
    apiJSON('/api/home')
      .then((d) => { if (alive) setData(d); })
      .catch(() => { if (alive) setError('The drama hub could not load. Check your connection and retry.'); });
    apiJSON('/api/library')
      .then((d) => { if (alive) setCont((d && d.continue) || []); })
      .catch(() => { if (alive) setCont([]); });
    return () => { alive = false; };
  }, []);

  const hero = (data && data.hero) || [];
  const hot = (data && data.hot) || [];
  const fresh = (data && data.new) || [];
  const century = (data && data.century) || [];
  const keep = (list) => (highOnly ? list.filter((it) => it.quality === 'high') : list);
  const themes = (data && data.themes) || [];
  const genres = (data && data.genres) || [];
  const rails = genres.length ? genres : themes;
  const forYou = (data && data.for_you) || [];
  const trending = (data && data.trending) || [];
  const trendingSrc = (data && data.trending_source) || '';
  const catalog = data && data.catalog;
  const seasonal = featuredShelfOf(data);
  const rawChristmas = data && data.christmas && Array.isArray(data.christmas.items) && data.christmas.items.length ? data.christmas : null;
  const christmas = rawChristmas && (!seasonal || seasonal.slug !== 'christmas') ? rawChristmas : null;
  const isEmpty = data && !hero.length && !hot.length && !fresh.length && !(catalog && catalog.total);

  if (error) {
    return (
      <div className="min-h-dvh">
        <Header onSearch={() => setSearchOpen(true)} onSession={setSession} />
        <main className="mx-auto max-w-[1280px] px-4 py-16 text-center md:px-6">
          <p role="alert" className="text-rose-300">{error}</p>
          <a href="/" className="mt-4 inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-bold no-underline text-primary-foreground">Retry</a>
        </main>
        {searchLoaded ? <Suspense fallback={null}><SearchDialog open={searchOpen} onOpenChange={setSearchOpen} /></Suspense> : null}
      </div>
    );
  }

  return (
    <div className="min-h-dvh pb-[calc(var(--tl-bottom-nav)+1rem)] md:pb-10">
      <Header onSearch={() => setSearchOpen(true)} active="home" onSession={setSession} />
      <main className="mx-auto flex max-w-[1280px] flex-col gap-8 px-4 py-4 md:gap-10 md:px-6 md:py-6">
        <h1 className="sr-only">TokLib drama hub</h1>
        {showInstall ? <Suspense fallback={null}><InstallPrompt session={session} /></Suspense> : null}
        {!data ? (
          <div aria-busy="true" className="flex flex-col gap-7">
            <div className="flex h-[19rem] animate-pulse flex-col justify-end gap-2.5 rounded-2xl border border-white/[.06] bg-card p-5 md:h-[24rem] md:p-8">
              <div className="h-7 w-2/3 max-w-xs rounded-md bg-white/10" />
              <div className="h-3 w-1/3 max-w-[10rem] rounded bg-white/[.07]" />
              <div className="mt-1 h-10 w-28 rounded-full border border-white/15 bg-white/[.04]" />
            </div>
            <div className="flex flex-col gap-3">
              <div className="h-4 w-36 rounded bg-white/[.07]" />
              <div className="grid grid-cols-3 gap-3 md:grid-cols-6">
                {Array.from({ length: 6 }).map((_, i) => (
                  <div key={i} className="flex flex-col gap-1.5">
                    <div className="aspect-[2/3] animate-pulse rounded-xl border border-white/[.06] bg-card" />
                    <div className="h-2.5 w-4/5 rounded bg-white/[.07]" />
                    <div className="h-2 w-1/2 rounded bg-white/[.05]" />
                  </div>
                ))}
              </div>
            </div>
          </div>
        ) : (
          <>
            {data.notice ? <p role="status" className="rounded-xl border border-rose-300/20 bg-rose-300/[.06] px-3 py-2 text-xs text-rose-100/90">{data.notice}</p> : null}
            {hero.length ? <HeroCarousel items={hero} /> : null}
            <CategoryPills genres={genres} seasonal={seasonal} onJump={revealRail} />
            <ContinueRow items={cont} />
            <ChristmasShelf shelf={christmas} />
            <div className="flex flex-wrap items-center gap-2">
              <button type="button" aria-pressed={highOnly} onClick={() => setHighOnly((v) => !v)} className={highOnly ? 'inline-flex min-h-11 items-center rounded-full bg-rose-300 px-3 text-xs font-extrabold text-rose-950' : 'inline-flex min-h-11 items-center rounded-full border border-white/15 bg-white/5 px-3 text-xs font-bold'}>High quality</button>
              {highOnly ? <span className="text-[.68rem] text-muted-foreground">Showing only high-quality dramas</span> : null}
            </div>
            {keep(hot).length ? (
              <section aria-labelledby="hot-heading">
                <SectionHead title="Top 10 today" subtitle="Most-watched right now" href="/discover?tab=ranking" id="hot-heading" />
                <ScrollRow label="Top 10 today">
                  {keep(hot).slice(0, 10).map((it, i) => <TopCard key={it.id} item={it} rank={i + 1} />)}
                </ScrollRow>
              </section>
            ) : null}
            {keep(trending).length ? (
              <section aria-labelledby="trending-heading">
                <SectionHead title="Trending" subtitle={trendingSrc === 'plays_7d' ? 'Most played this week' : 'Most watched right now'} href="/trending" id="trending-heading" />
                <ScrollRow label="Trending">
                  {keep(trending).map((it, i) => <DramaCard key={it.id} item={it} index={i} rank={it.rank} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {keep(fresh).length ? (
              <section aria-labelledby="new-heading">
                <SectionHead title="New this week" subtitle="Newest first" href="/discover?tab=new" id="new-heading" />
                <ScrollRow label="New this week">
                  {keep(fresh).map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {session && session.signed_in ? <Suspense fallback={null}><SocialShelf /></Suspense> : null}
            <SeasonalShelf shelf={seasonal} />
            {keep(forYou).length ? (
              <section aria-labelledby="foryou-heading">
                <SectionHead title="For you" subtitle="From the genres you picked" href="/discover" icon="heart" id="foryou-heading" />
                <ScrollRow label="For you">
                  {keep(forYou).map((it, i) => <DramaCard key={it.id} item={it} index={i} rank={it.rank} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {keep(century).length ? (
              <section aria-labelledby="century-heading">
                <SectionHead title="Century Club" subtitle="100+ episodes. Bring snacks." icon="crown" id="century-heading" />
                <ScrollRow label="Century Club">
                  {keep(century).map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            {rails.filter((sec) => keep(sec.items).length).map((sec) => {
              const id = 'genre-' + (sec.slug || sec.name);
              return <LazyRail key={id} id={id} sec={sec} items={keep(sec.items)} force={openRails.has(id)} onNear={() => revealRail(id)} />;
            })}
            {isEmpty ? (
              <section className="rounded-2xl border-2 border-dashed border-white/5 bg-card/20 py-16 text-center">
                <p className="text-sm text-muted-foreground">The catalog is still loading. Try again in a moment.</p>
                <a href="/discover" className="mt-3 inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-bold no-underline text-primary-foreground">Open Discover</a>
              </section>
            ) : null}
            <section aria-label="Browse all" className="flex flex-wrap gap-2">
              <a href="/discover" className="inline-flex min-h-11 items-center rounded-full bg-white px-4 text-xs font-extrabold text-neutral-950 no-underline">Browse Discover</a>
              <a href="/mylist" className="inline-flex min-h-11 items-center rounded-full border border-white/15 bg-white/5 px-4 text-xs font-bold no-underline">My List</a>
            </section>
          </>
        )}
      </main>
      {searchLoaded ? <Suspense fallback={null}><SearchDialog open={searchOpen} onOpenChange={setSearchOpen} /></Suspense> : null}
    </div>
  );
}
