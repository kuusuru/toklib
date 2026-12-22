import React, { useRef } from 'react';
import { Icon } from './icons.jsx';

export function SectionHead({ title, subtitle, href, action = 'Show all', icon, id }) {
  return (
    <div className="mb-3 flex items-end justify-between gap-3">
      <div className="flex min-w-0 items-center gap-2.5">
        {icon ? <Icon name={icon} className="h-5 w-5 shrink-0 text-primary" /> : null}
        <div className="min-w-0">
          <h2 id={id} className="text-base font-bold normal-case leading-tight md:text-lg">{title}</h2>
          {subtitle ? <p className="text-xs normal-case text-muted-foreground">{subtitle}</p> : null}
        </div>
      </div>
      {href ? <a href={href} className="flex-none rounded-full px-2.5 py-1 text-xs font-bold text-primary no-underline hover:bg-primary/10">{action}</a> : null}
    </div>
  );
}

export function ScrollRow({ children, label }) {
  const trackRef = useRef(null);
  const scrollBy = (direction) => {
    const node = trackRef.current;
    if (!node) return;
    node.scrollBy({ left: direction * Math.max(280, node.clientWidth * 0.82), behavior: 'smooth' });
  };
  return (
    <div className="group/rail relative">
      <div
        ref={trackRef}
        role="list"
        aria-label={label}
        tabIndex={0}
        className="hide-scrollbar snap-row flex gap-3 overflow-x-auto pb-1 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/70"
      >
        {children}
      </div>
      <button type="button" aria-label={'Scroll ' + label + ' left'} onClick={() => scrollBy(-1)} className="absolute left-1 top-1/2 hidden h-11 w-11 -translate-y-1/2 place-items-center rounded-full border border-white/15 bg-black/80 text-white opacity-0 transition-opacity group-hover/rail:opacity-100 focus-visible:opacity-100 md:grid"><Icon name="chevronLeft" /></button>
      <button type="button" aria-label={'Scroll ' + label + ' right'} onClick={() => scrollBy(1)} className="absolute right-1 top-1/2 hidden h-11 w-11 -translate-y-1/2 place-items-center rounded-full border border-white/15 bg-black/80 text-white opacity-0 transition-opacity group-hover/rail:opacity-100 focus-visible:opacity-100 md:grid"><Icon name="chevronRight" /></button>
    </div>
  );
}
