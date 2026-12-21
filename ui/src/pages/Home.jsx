import React, { Suspense, useEffect, useRef, useState } from 'react';
import { Header } from '../components/Header.jsx';
import { HeroCarousel } from '../components/HeroCarousel.jsx';
import { DramaCard } from '../components/DramaCard.jsx';
import { ScrollRow, SectionHead } from '../components/SectionRow.jsx';
// Loaded on demand: the dialog pulls in Radix Dialog, which first paint never needs.
const SearchDialog = React.lazy(() => import('../components/SearchDialog.jsx').then((m) => ({ default: m.SearchDialog })));
import { apiJSON, initialsOf } from '../lib.js';
import { InstallPrompt } from '../components/InstallPrompt.jsx';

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
          <SectionHead title={sec.name} subtitle={sec.slug ? 'Genre' : 'Theme'} href={sec.slug ? '/genre/' + sec.slug : '/discover'} icon="▤" id={id} />
          <ScrollRow label={sec.name}>
            {items.map((it, i) => <DramaCard key={it.id} item={it} index={i} compact />)}
          </ScrollRow>
        </>
      ) : null}
    </section>
  );
}

function fmtPosition(ms) {
  const total = Math.max(0, Math.round((Number(ms) || 0) / 1000));
  const m = Math.floor(total / 60);
  const s = total % 60;
  return m + ':' + String(s).padStart(2, '0');
}

function ContinueCard({ item }) {
  const [failed, setFailed] = useState(false);
  const href = '/watch/' + item.video_id + (item.position_ms > 0 ? '?t=' + item.position_ms : '');
  const pct = item.duration_ms && item.position_ms ? Math.min(100, Math.max(0, (item.position_ms / item.duration_ms) * 100)) : null;
  const total = Number(item.episode_total) || 0;
  const epLabel = item.part ? 'Ep ' + item.part + (total ? ' of ' + total : '') : 'Resume episode';
  return (
    <a href={href} className="group flex w-[17rem] flex-none snap-item flex-col overflow-hidden rounded-xl border border-white/10 bg-card no-underline sm:w-[26rem] sm:flex-row">
      <span className="relative block aspect-[16/10] bg-black/40 sm:aspect-video sm:w-56 sm:flex-none">
        {item.cover && !failed ? (
          <img src={item.cover} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} className="h-full w-full object-cover" />
        ) : (
          <span aria-hidden="true" className="grid h-full w-full place-items-center bg-gradient-to-br from-rose-900/60 to-slate-950 text-2xl font-black text-white/70">{initialsOf(item.title || 'Episode')}</span>
        )}
        <span className="absolute bottom-1.5 left-1.5 rounded-full bg-black/70 px-2 py-0.5 text-[.62rem] font-bold tabular-nums text-white">{fmtPosition(item.position_ms)}</span>
        {pct !== null ? (
          <span aria-hidden="true" className="absolute inset-x-0 bottom-0 h-1 bg-white/20">
            <span className="block h-full bg-rose-400" style={{ width: pct + '%' }} />
          </span>
        ) : null}
      </span>
      <span className="block min-w-0 px-2.5 py-2 sm:flex-1">
        <strong className="block truncate text-xs font-black">{item.title || 'Episode'}</strong>
        <small className="block truncate text-[.66rem] text-muted-foreground">{epLabel}</small>
        {pct !== null ? <small className="mt-1 block text-[.6rem] font-semibold text-rose-200/80">{Math.round(pct)}% watched</small> : null}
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
        <SectionHead title="Continue watching" subtitle="Pick up where you left off" href="/mylist" icon="▷" id="continue-heading" />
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
      <SectionHead title="Continue watching" subtitle="Pick up where you left off" href="/mylist" icon="▷" id="continue-heading" />
      <ScrollRow label="Continue watching">
        {items.map((item) => <ContinueCard key={item.video_id} item={item} />)}
      </ScrollRow>
    </section>
  );
}

function featuredShelfOf(data) {
  const raw = data && (data.featured_shelf || data.featured || data.seasonal);
  if (!raw) return null;
  if (Array.isArray(raw)) {
    return raw.length ? { label: 'Christmas Dramas', subtitle: 'Holiday Spotlight', items: raw } : null;
  }
  const items = Array.isArray(raw.items) ? raw.items : Array.isArray(raw.dramas) ? raw.dramas : [];
  if (!items.length) return null;
  return {
    label: raw.label || raw.name || 'Christmas Dramas',
    subtitle: raw.subtitle || 'Holiday Spotlight',
    items,
  };
}

// Seasonal shelf is backend-driven. It renders nothing when the setting is off,
// the genre is missing, or the shelf has no poster-gated items.
function SeasonalShelf({ shelf }) {
  if (!shelf) return null;
  return (
    <section aria-labelledby="seasonal-heading" className="seasonal-shelf rounded-2xl p-3 md:p-4">
      <div className="mb-3 flex items-end justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <span aria-hidden="true" className="grid h-8 w-8 place-items-center rounded-xl bg-amber-200/10 text-base text-amber-200">❄</span>
          <div>
            <p className="text-[.62rem] font-bold uppercase tracking-[.18em] text-amber-200/80">{shelf.subtitle}</p>
            <h2 id="seasonal-heading" className="text-base font-black tracking-tight md:text-lg">{shelf.label}</h2>
          </div>
        </div>
        <a href="/discover" className="flex-none rounded-full px-2.5 py-1 text-[.72rem] font-bold text-amber-100 no-underline hover:bg-amber-200/10">Show all</a>
      </div>
      <ScrollRow label={shelf.label}>
        {shelf.items.map((item, i) => <DramaCard key={item.id} item={item} index={i} rank={item.rank} compact />)}
      </ScrollRow>
    </section>
  );
}

function CategoryPills({ genres, hasSeasonal, onJump }) {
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
  return (
    <div role="group" aria-label="Filter by genre" className="hide-scrollbar -mx-4 flex gap-2 overflow-x-auto px-4 pb-1 md:-mx-6 md:px-6">
      <button type="button" aria-pressed={active === 'all'} onClick={() => { setActive('all'); window.scrollTo({ top: 0, behavior: 'smooth' }); }} className={active === 'all' ? 'flex-none rounded-full bg-primary px-3 py-1.5 text-xs font-extrabold text-primary-foreground' : 'flex-none rounded-full border border-white/10 bg-white/5 px-3 py-1.5 text-xs font-semibold text-muted-foreground'}>All</button>
      {hasSeasonal ? <button type="button" aria-pressed={active === 'christmas'} onClick={() => jump('seasonal-heading', 'christmas')} className={active === 'christmas' ? 'flex-none rounded-full bg-amber-200 px-3 py-1.5 text-xs font-extrabold text-amber-950' : 'flex-none rounded-full border border-amber-200/20 bg-amber-200/5 px-3 py-1.5 text-xs font-semibold text-amber-100'}>Christmas</button> : null}
      <a href="/trending" className="flex-none rounded-full border border-white/10 bg-white/5 px-3 py-1.5 text-xs font-semibold text-muted-foreground no-underline">Trending</a>
      <a href="/discover?tab=new" className="flex-none rounded-full border border-white/10 bg-white/5 px-3 py-1.5 text-xs font-semibold text-muted-foreground no-underline">New releases</a>
      {named.map((g) => (
        <button key={g.slug} type="button" aria-pressed={active === g.slug} onClick={() => jump('genre-' + g.slug, g.slug)} className={active === g.slug ? 'flex-none rounded-full bg-primary px-3 py-1.5 text-xs font-extrabold text-primary-foreground' : 'flex-none rounded-full border border-white/10 bg-white/5 px-3 py-1.5 text-xs font-semibold text-muted-foreground'}>{g.name}</button>
      ))}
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
  const revealRail = (id) => setOpenRails((set) => (set.has(id) ? set : new Set(set).add(id)));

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
  const categories = (data && data.categories) || [];
  const themes = (data && data.themes) || [];
  const genres = (data && data.genres) || [];
  const rails = genres.length ? genres : themes;
  const forYou = (data && data.for_you) || [];
  const trending = (data && data.trending) || [];
  const trendingSrc = (data && data.trending_source) || '';
  const catalog = data && data.catalog;
  const seasonal = featuredShelfOf(data);
  const isEmpty = data && !hero.length && !hot.length && !fresh.length && !(catalog && catalog.total);

  if (error) {
    return (
      <div className="min-h-dvh">
        <Header onSearch={() => setSearchOpen(true)} />
        <main className="mx-auto max-w-[1280px] px-4 py-16 text-center md:px-6">
          <p role="alert" className="text-rose-300">{error}</p>
          <a href="/" className="mt-4 inline-block rounded-full bg-primary px-5 py-2 text-sm font-bold no-underline text-primary-foreground">Retry</a>
        </main>
        {searchLoaded ? <Suspense fallback={null}><SearchDialog open={searchOpen} onOpenChange={setSearchOpen} /></Suspense> : null}
      </div>
    );
  }

  return (
    <div className="min-h-dvh pb-[calc(var(--tl-bottom-nav)+1rem)] md:pb-10">
      <Header onSearch={() => setSearchOpen(true)} active="home" />
      <main className="mx-auto flex max-w-[1280px] flex-col gap-8 px-4 py-4 md:gap-10 md:px-6 md:py-6">
        <h1 className="sr-only">TokLib drama hub</h1>
        <InstallPrompt />
        {!data ? (
          <div aria-busy="true" className="flex flex-col gap-4">
            <div className="h-[19rem] animate-pulse rounded-2xl bg-card md:h-[22rem]" />
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-6">{Array.from({ length: 6 }).map((_, i) => <div key={i} className="aspect-[2/3] animate-pulse rounded-xl bg-card" />)}</div>
          </div>
        ) : (
          <>
            {data.notice ? <p role="status" className="rounded-xl border border-amber-300/20 bg-amber-300/[.06] px-3 py-2 text-xs text-amber-100/90">{data.notice}</p> : null}
            {hero.length ? <HeroCarousel items={hero} /> : null}
            <ContinueRow items={cont} />
            <SeasonalShelf shelf={seasonal} />
            {keep(forYou).length ? (
              <section aria-labelledby="foryou-heading">
                <SectionHead title="For You" subtitle="From the genres you picked" href="/discover" icon="♥" id="foryou-heading" />
                <ScrollRow label="For You">
                  {keep(forYou).map((it, i) => <DramaCard key={it.id} item={it} index={i} rank={it.rank} compact />)}
                </ScrollRow>
              </section>
            ) : null}
            <CategoryPills genres={genres} hasSeasonal={!!seasonal} onJump={revealRail} />
            {categories.length ? (
              <section aria-labelledby="categories-heading">
                <SectionHead title="Browse by category" subtitle="More ways into the catalog" href="/discover?tab=categories" icon="▦" id="categories-heading" />
                <div className="flex flex-wrap gap-2">
                  {categories.slice(0, 12).map((c) => <a key={c.id} href={'/discover?tab=categories&cat=' + c.id} className="rounded-full border border-white/10 bg-white/[.06] px-3 py-1.5 text-xs font-semibold text-muted-foreground no-underline hover:bg-white/10 hover:text-foreground">{c.name}</a>)}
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
            {rails.filter((sec) => keep(sec.items).length).map((sec) => {
              const id = 'genre-' + (sec.slug || sec.name);
              return <LazyRail key={id} id={id} sec={sec} items={keep(sec.items)} force={openRails.has(id)} onNear={() => revealRail(id)} />;
            })}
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
      {searchLoaded ? <Suspense fallback={null}><SearchDialog open={searchOpen} onOpenChange={setSearchOpen} /></Suspense> : null}
    </div>
  );
}
