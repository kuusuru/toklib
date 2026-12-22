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

  const currentId = items && items[Math.min(index, count - 1)] && items[Math.min(index, count - 1)].id;
  useEffect(() => { setPosterFailed(false); setSideFailed(false); }, [currentId]);

  if (!count) return null;
  const item = items[Math.min(index, count - 1)];
  const isFirstItem = items.length > 0 && items[0].id === item.id;
  const watchHref = item.href ? item.href + '?play=1' : '/discover';

  return (
    <section
      aria-label="Featured drama spotlight"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)}
      onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setPaused(false); }}
      className="relative overflow-hidden rounded-2xl border border-white/[.08] bg-card shadow-2xl md:rounded-3xl"
    >
      <div className="relative h-[18rem] w-full sm:h-[20rem] md:h-[23rem]">
        {item.cover && !posterFailed ? (
          <picture>
            <source media="(max-width: 640px)" srcSet={coverSrcset(item.cover, [320, 480, 720])} sizes="100vw" />
            <img
              src={withWidth(item.cover, isFirstItem ? 1080 : 720)}
              srcSet={coverSrcset(item.cover, [480, 720, 1080])}
              sizes="(max-width: 1024px) 100vw, 1280px"
              alt=""
              loading={isFirstItem ? 'eager' : 'lazy'}
              fetchPriority={isFirstItem ? 'high' : 'auto'}
              decoding="async"
              onError={() => setPosterFailed(true)}
              className="absolute inset-0 h-full w-full object-cover object-[center_18%] opacity-85"
            />
          </picture>
        ) : (
          <span className="absolute inset-0 bg-gradient-to-br from-rose-950/80 via-card to-background" />
        )}
        <div className="hero-fade absolute inset-0" />

        {item.cover && !sideFailed ? (
          <div className="pointer-events-none absolute right-14 top-1/2 hidden w-44 -translate-y-1/2 overflow-hidden rounded-2xl shadow-2xl ring-1 ring-white/20 md:block lg:right-20 lg:w-52">
            <img
              src={withWidth(item.cover, 320)}
              srcSet={coverSrcset(item.cover, [240, 320, 480])}
              sizes="208px"
              width="320"
              height="480"
              alt=""
              loading="lazy"
              decoding="async"
              onError={() => setSideFailed(true)}
              className="aspect-[2/3] h-full w-full object-cover"
            />
          </div>
        ) : null}

        <div className="absolute inset-x-0 bottom-0 flex flex-col gap-2.5 p-5 pb-14 md:p-8 md:pb-16 md:pr-72 lg:pr-80">
          <div className="flex flex-wrap items-center gap-2">
            <span className="rounded-full bg-primary px-2.5 py-0.5 text-[.66rem] font-extrabold uppercase tracking-wider text-white">
              Spotlight
            </span>
            {item.ep_label ? (
              <span className="rounded-full border border-white/15 bg-black/45 px-2.5 py-0.5 text-[.68rem] font-semibold text-white/90 backdrop-blur">
                {item.ep_label}
              </span>
            ) : null}
            {item.views_label ? (
              <span className="text-xs font-medium text-white/70">{item.views_label}</span>
            ) : null}
          </div>
          <h2 className="text-shadow-lg max-w-2xl text-2xl font-black leading-[1.08] tracking-tight md:text-4xl">
            {item.title}
          </h2>
          {item.description ? (
            <p className="text-shadow line-clamp-2 max-w-xl text-xs leading-relaxed text-white/80 md:text-sm">
              {item.description}
            </p>
          ) : null}
          <div className="flex flex-wrap items-center gap-2.5 pt-1">
            <a
              href={watchHref}
              className="inline-flex min-h-11 items-center gap-2 rounded-full bg-white px-6 py-2 text-sm font-extrabold text-neutral-950 no-underline shadow-lg transition-transform hover:scale-[1.02] active:scale-[0.98]"
            >
              <span aria-hidden="true">▶</span> Play now
            </a>
            <a
              href={item.href}
              className="inline-flex min-h-11 items-center rounded-full border border-white/20 bg-white/10 px-5 py-2 text-sm font-semibold text-white no-underline backdrop-blur-md transition-colors hover:bg-white/20"
            >
              Episodes &amp; info
            </a>
          </div>
        </div>
      </div>

      {count > 1 ? (
        <div className="absolute bottom-2.5 left-1/2 flex -translate-x-1/2 gap-1" role="tablist" aria-label="Featured dramas">
          {items.map((it, i) => (
            <button
              key={it.id}
              type="button"
              role="tab"
              aria-selected={i === index}
              aria-label={'Featured ' + (i + 1)}
              onClick={() => setIndex(i)}
              className="grid h-9 w-9 place-items-center"
            >
              <span className={cx('block h-1.5 rounded-full transition-all', i === index ? 'w-6 bg-white' : 'w-1.5 bg-white/40 hover:bg-white/70')} />
            </button>
          ))}
        </div>
      ) : null}
    </section>
  );
}
