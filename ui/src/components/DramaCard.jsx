import React, { useEffect, useRef, useState } from 'react';
import { coverSrcset, cx, initialsOf, labelsOf, withWidth } from '../lib.js';

export function DramaCard({ item, index = 0, rank = 0, compact = false }) {
  const frameRef = useRef(null);
  const [inView, setInView] = useState(false);
  const [posterState, setPosterState] = useState(item.cover ? 'waiting' : 'missing');
  const badges = labelsOf(item);

  useEffect(() => {
    setPosterState(item.cover ? 'waiting' : 'missing');
  }, [item.id, item.cover]);

  useEffect(() => {
    const node = frameRef.current;
    if (!node) return undefined;
    if (typeof IntersectionObserver === 'undefined') { setInView(true); return undefined; }
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) {
        setInView(true);
        observer.disconnect();
      }
    }, { rootMargin: '400px 0px' });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  const showImage = inView && item.cover && posterState !== 'failed';
  const showFallback = posterState === 'failed' || !item.cover;

  return (
    <a
      href={item.href || '/drama/' + item.id}
      data-drama-id={item.id}
      className={cx(
        'group flex min-w-0 flex-col gap-1.5 no-underline text-foreground',
        compact ? 'w-[8.75rem] flex-none snap-item sm:w-[9.75rem]' : 'w-full'
      )}
    >
      <span
        ref={frameRef}
        className="card-lift relative block aspect-[2/3] overflow-hidden rounded-xl border border-white/[.08] bg-card"
      >
        {showImage ? (
          <img
            src={withWidth(item.cover, 320)}
            srcSet={coverSrcset(item.cover, [240, 320, 480])}
            sizes={compact ? '(max-width: 640px) 38vw, 156px' : '(max-width: 640px) 50vw, (max-width: 1024px) 33vw, 200px'}
            width="320"
            height="480"
            alt=""
            loading="lazy"
            decoding="async"
            onLoad={() => setPosterState('loaded')}
            onError={() => setPosterState('failed')}
            className={cx('h-full w-full object-cover transition-opacity duration-200', posterState === 'loaded' ? 'opacity-100' : 'opacity-0')}
          />
        ) : null}
        {posterState !== 'loaded' && !showFallback ? <span className="poster-shimmer" aria-hidden="true" /> : null}
        {showFallback ? (
          <span aria-hidden="true" className="absolute inset-0 grid place-items-center bg-gradient-to-br from-rose-950 via-card to-background">
            <span className="grid h-12 w-12 place-items-center rounded-full border border-white/10 bg-black/30 text-sm font-black tracking-wide text-white/75">
              {initialsOf(item.title)}
            </span>
          </span>
        ) : null}
        {(rank > 0 || badges.length > 0) ? (
          <span className="absolute left-1.5 top-1.5 flex flex-col items-start gap-1">
            {rank > 0 ? (
              <span className="grid h-6 min-w-6 place-items-center rounded-md bg-black/75 px-1.5 text-[.72rem] font-black text-white backdrop-blur" aria-label={'Rank ' + rank}>
                {rank}
              </span>
            ) : null}
            {badges[0] ? (
              <span className={cx('rounded-full px-2 py-0.5 text-[.56rem] font-extrabold tracking-wide shadow-sm', badges[0][1])}>
                {badges[0][0]}
              </span>
            ) : null}
          </span>
        ) : null}
      </span>
      <strong className="line-clamp-2 text-[.82rem] font-semibold leading-snug text-white/95 group-hover:text-white">
        {item.title}
      </strong>
      <span className="flex flex-wrap items-center gap-1 text-[.68rem] text-muted-foreground">
        {item.ep_label ? <span>{item.ep_label}</span> : null}
        {item.views_label ? <><span aria-hidden="true">·</span><span>{item.views_label}</span></> : null}
      </span>
    </a>
  );
}
