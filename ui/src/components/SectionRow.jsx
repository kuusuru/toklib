import React from 'react';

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
  return (
    <div role="list" aria-label={label} className="hide-scrollbar snap-row -mx-4 flex gap-3 overflow-x-auto px-4 pb-1">
      {children}
    </div>
  );
}
