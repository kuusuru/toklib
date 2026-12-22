import React, { useEffect, useState } from 'react';
import { coverSrcset, cx, withWidth } from '../lib.js';

export function HeroCarousel({ items }) {
  const [index, setIndex] = useState(0);
  const [paused, setPaused] = useState(false);
  const [posterFailed, setPosterFailed] = useState(false);
  const [sideFailed, setSideFailed] = useState(false);
  const count = items.length;
  useEffect(() => {
    if (count < 2 || paused) return undefined;
    const reduce = typeof window !== 'undefined' && window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (reduce) return undefined;
    const timer = setInterval(() => setIndex((i) => (i + 1) % count), 7000);
    return () => clearInterval(timer);
  }, [count, paused]);
  useEffect(() => { setPosterFailed(false); setSideFailed(false); }, [items && items[Math.min(index, count - 1)] && items[Math.min(index, count - 1)].id]);
  if (!count) return null;
  const item = items[Math.min(index, count - 1)];
  const isFirstItem = items.length > 0 && items[0].id === item.id;
  const watchHref = item.href ? item.href + '?play=1' : '/discover';
  return (
    <section aria-label="Featured drama" onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)} onFocus={() => setPaused(true)} onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setPaused(false); }} className="relative overflow-hidden rounded-2xl border border-white/[.07] bg-card md:rounded-3xl">
      <div className="relative h-[13rem] w-full md:h-[17rem]">
        {item.cover && !posterFailed ? (
          <picture>
            {/* Phones never see the 1080 variant: the widest width offered below 640px
                is 720, so a 390px DPR-3 screen picks 122 KB instead of 307 KB. The hero
                is a full-bleed cover behind a scrim and text, so 720 stays crisp there.
                ?w= is the existing allowlist; variants only ever downscale a master. */}
            <source media="(max-width: 640px)" srcSet={coverSrcset(item.cover, [320, 480, 720])} sizes="100vw" />
            <img src={withWidth(item.cover, isFirstItem ? 1080 : 720)} srcSet={coverSrcset(item.cover, [480, 720, 1080])} sizes="(max-width: 1024px) 100vw, 1152px" alt="" loading={isFirstItem ? 'eager' : 'lazy'} fetchPriority={isFirstItem ? 'high' : 'auto'} decoding="async" onError={() => setPosterFailed(true)} className="absolute inset-0 h-full w-full object-cover object-[center_12%] opacity-80 md:object-[center_25%]" />
          </picture>
        ) : <span className="absolute inset-0 bg-gradient-to-br from-rose-900/70 to-neutral-950" />}
        <div className="hero-fade absolute inset-0" />
        {item.cover && !sideFailed ? (
          <div className="pointer-events-none absolute right-20 top-1/2 hidden w-40 -translate-y-1/2 overflow-hidden rounded-xl shadow-2xl ring-1 ring-white/25 md:block lg:right-24 lg:w-48">
            <img src={withWidth(item.cover, 320)} srcSet={coverSrcset(item.cover, [240, 320, 480])} sizes="192px" width="320" height="480" alt="" loading="lazy" fetchPriority="auto" decoding="async" onError={() => setSideFailed(true)} className="aspect-[2/3] h-full w-full object-cover" />
          </div>
        ) : null}
        <div className="absolute inset-x-0 bottom-0 flex flex-col gap-2 p-4 pb-16 md:p-6 md:pb-16 md:pr-80 lg:pr-96">
          <span className="w-fit rounded-full bg-black/60 px-3 py-1 text-xs font-bold normal-case text-white backdrop-blur">Featured</span>
          <h2 className="text-shadow-lg max-w-xl text-xl font-black leading-tight md:text-3xl">{item.title}</h2>
          {item.description ? <p className="text-shadow line-clamp-1 max-w-xl text-xs leading-relaxed text-white/75 md:text-sm">{item.description}</p> : null}
          <div className="flex flex-wrap items-center gap-2 pt-1">
            <a href={watchHref} className="inline-flex min-h-11 items-center rounded-full bg-white px-5 py-2 text-sm font-extrabold text-neutral-950 no-underline">Play now</a>
            <a href={item.href} className="inline-flex min-h-11 items-center rounded-full border border-white/20 bg-black/30 px-4 py-2 text-sm font-semibold no-underline backdrop-blur">More info</a>
            {item.ep_label ? <span className="text-[.68rem] font-semibold text-white/60">{item.ep_label}{item.views_label ? ' · ' + item.views_label : ''}</span> : null}
          </div>
        </div>
      </div>
      {count > 1 ? (
        <div className="absolute bottom-3 left-1/2 flex -translate-x-1/2 gap-1.5" role="tablist" aria-label="Featured dramas">
          {items.map((it, i) => (
            <button key={it.id} type="button" role="tab" aria-selected={i === index} aria-label={'Featured ' + (i + 1)} onClick={() => setIndex(i)} className="grid h-11 w-11 place-items-center">
              <span className={cx('block h-1.5 rounded-full transition-all', i === index ? 'w-5 bg-white' : 'w-1.5 bg-white/40 hover:bg-white/70')} />
            </button>
          ))}
        </div>
      ) : null}
    </section>
  );
}
