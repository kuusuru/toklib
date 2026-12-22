import React from 'react';

// One SVG icon set for section heads and controls. Stroke icons, no text glyphs.
const PATHS = {
  play: <path d="M7 4.5v15l13-7.5-13-7.5Z" fill="currentColor" stroke="none" />,
  flame: <><path d="M12 3c.8 2.6-.6 4.2-2 5.6C8.6 10 7.5 11.4 7.5 13.5A4.5 4.5 0 0 0 12 18a4.5 4.5 0 0 0 4.5-4.5c0-1.4-.6-2.4-1.4-3.4.3 1.2.2 2.4-.5 3.1-.7-2.2-1.9-4.3-2.6-6.2-.5-1.5-.6-2.9 0-4Z" /><path d="M12 21a6 6 0 0 1-6-6c0-2.3 1.2-3.9 2.4-5.3C9.6 8.4 10.6 6.8 11 4" /></>,
  trending: <><path d="m3 17 6-6 4 4 8-8" /><path d="M15 7h6v6" /></>,
  sparkles: <><path d="M12 3l1.9 5.8L20 10.7l-6.1 1.9L12 18l-1.9-5.4L4 10.7l6.1-1.9L12 3Z" /><path d="M19 3v3M17.5 4.5h3" /></>,
  heart: <path d="M20.8 5.8c-2.1-1.4-4.6-1.4-6.6 0L12 7.5l-2.2-1.7c-2-1.4-4.5-1.4-6.6 0C.5 7.8.5 11.2 2.7 13.5L12 22l9.3-8.5c2.2-2.3 2.2-5.7-.5-7.7Z" />,
  grid: <><rect x="3.5" y="3.5" width="7" height="7" rx="1.5" /><rect x="13.5" y="3.5" width="7" height="7" rx="1.5" /><rect x="3.5" y="13.5" width="7" height="7" rx="1.5" /><rect x="13.5" y="13.5" width="7" height="7" rx="1.5" /></>,
  crown: <path d="m3 8 4.5 4L12 5l4.5 7L21 8l-1.6 10H4.6L3 8Z" />,
  search: <><circle cx="11" cy="11" r="7" /><path d="m20 20-3.8-3.8" /></>,
  clock: <><circle cx="12" cy="12" r="8.5" /><path d="M12 7.5V12l3 2" /></>,
  close: <path d="M6 6l12 12M18 6 6 18" />,
  chevronLeft: <path d="m14 6-6 6 6 6" />,
  chevronRight: <path d="m10 6 6 6-6 6" />,
};

export function Icon({ name, className }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false" className={className || 'h-5 w-5'}>{PATHS[name] || PATHS.grid}</svg>
  );
}
