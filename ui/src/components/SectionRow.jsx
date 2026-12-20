import React, { useRef } from 'react';

export function SectionHead({ title, subtitle, href, action = 'Show all', icon, id }) {
  return (
    <div className="mb-3 flex items-end justify-between gap-3">
      <div className="flex items-center gap-2.5">
        {icon ? <span aria-hidden="true" className="grid h-8 w-8 place-items-center rounded-xl bg-primary/10 text-base text-primary">{icon}</span> : null}
        <div>
          <h2 id={id} className="text-base font-black uppercase italic tracking-tight md:text-lg">{title}</h2>
          {subtitle ? <p className="text-[.62rem] font-bold uppercase tracking-[.18em] text-muted-foreground">{subtitle}</p> : null}
        </div>
      </div>
      {href ? <a href={href} className="flex-none rounded-full px-2.5 py-1 text-[.72rem] font-bold text-primary no-underline hover:bg-primary/10">{action}</a> : null}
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
        className="hide-scrollbar snap-row -mx-4 flex gap-3 overflow-x-auto px-4 pb-1 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/70 md:-mx-6 md:px-6"
      >
        {children}
      </div>
      <button type="button" aria-label={'Scroll ' + label + ' left'} onClick={() => scrollBy(-1)} className="absolute left-1 top-1/2 hidden h-9 w-9 -translate-y-1/2 place-items-center rounded-full border border-white/15 bg-black/80 text-lg text-white opacity-0 transition-opacity group-hover/rail:opacity-100 focus-visible:opacity-100 md:grid">‹</button>
      <button type="button" aria-label={'Scroll ' + label + ' right'} onClick={() => scrollBy(1)} className="absolute right-1 top-1/2 hidden h-9 w-9 -translate-y-1/2 place-items-center rounded-full border border-white/15 bg-black/80 text-lg text-white opacity-0 transition-opacity group-hover/rail:opacity-100 focus-visible:opacity-100 md:grid">›</button>
    </div>
  );
}
