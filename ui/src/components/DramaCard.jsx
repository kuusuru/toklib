import React from 'react';
import { coverPlaceholderClass, coverSrcset, cx, labelsOf, withWidth } from '../lib.js';

// Plain anchor card (no JS click handler, no overlay) so a tap always navigates, with or without JS.
export function DramaCard({ item, index = 0, rank = 0, compact = false }) {
  const badges = labelsOf(item);
  return (
    <a
      href={item.href || '/drama/' + item.id}
      data-drama-id={item.id}
      className={cx('group flex min-w-0 flex-col gap-1.5 no-underline text-foreground', compact ? 'w-[8.4rem] flex-none snap-item' : 'w-full')}
    >
      <span
        className={cx(
          'relative block overflow-hidden rounded-xl border border-white/[.07] bg-gradient-to-br',
          compact ? 'aspect-[3/4]' : 'aspect-[3/4]',
          item.cover ? 'bg-card' : coverPlaceholderClass(index)
        )}
      >
        {item.cover ? <img src={withWidth(item.cover, 320)} srcSet={coverSrcset(item.cover, [240, 320, 480])} sizes={compact ? '(max-width: 640px) 42vw, 134px' : '(max-width: 640px) 50vw, (max-width: 1024px) 33vw, 200px'} alt="" loading="lazy" fetchPriority="auto" decoding="async" className="h-full w-full object-cover" /> : <span aria-hidden="true" className="absolute inset-0 grid place-items-center text-2xl text-white/50">▶</span>}
        {item.quality === 'high' ? (
          <span className="absolute right-1.5 top-1.5 rounded-full bg-emerald-300/95 px-1.5 py-px text-[.56rem] font-extrabold tracking-wide text-emerald-950" title={'High quality' + (item.quality_score ? ' · score ' + item.quality_score : '')}>HQ</span>
        ) : null}
        {rank > 0 ? (
          <span className="absolute left-1.5 top-1.5 grid h-6 min-w-6 place-items-center rounded-md bg-black/70 px-1 text-[.72rem] font-black text-white backdrop-blur" aria-label={'Rank ' + rank}>{rank}</span>
        ) : null}
        {badges.length > 0 ? (
          <span className="absolute inset-x-1.5 bottom-1.5 flex flex-wrap gap-1">
            {badges.map(([text, cls]) => <span key={text} className={cx('rounded-full px-1.5 py-px text-[.56rem] font-extrabold tracking-wide', cls)}>{text}</span>)}
          </span>
        ) : null}
      </span>
      <strong className="line-clamp-2 text-[.82rem] font-semibold leading-tight">{item.title}</strong>
      <span className="flex flex-wrap items-center gap-1 text-[.68rem] text-muted-foreground">
        {item.ep_label ? <span>{item.ep_label}</span> : null}
        {item.views_label ? <><span aria-hidden="true">·</span><span>{item.views_label}</span></> : null}
      </span>
      {item.date_label ? (
        <span className="text-[.62rem] text-muted-foreground/80" title={item.date_label.startsWith('Released') ? 'Release date of the first episode' : 'First seen by TokLib; no publish date was given yet'}>{item.date_label}</span>
      ) : null}
    </a>
  );
}
