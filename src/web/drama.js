(() => {
  'use strict';
  const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));

  // Poster frames: real shimmer until the image loads, designed fallback on error,
  // never an empty dark rectangle.
  $$('.posterframe').forEach((frame) => {
    const img = frame.querySelector('.posterimg');
    if (!img) { frame.classList.add('is-failed'); return; }
    const done = () => frame.classList.add('is-loaded');
    const fail = () => frame.classList.add('is-failed');
    if (img.complete) { if (img.naturalWidth) done(); else fail(); }
    img.addEventListener('load', done, { once: true });
    img.addEventListener('error', fail, { once: true });
  });

  // Episode range tabs come from the shared component (episodes.js), so the drama page
  // and the player's episode sheet use the same page size and behaviour.
  const grid = document.getElementById('epGrid');
  const tabs = document.getElementById('epRangeTabs');
  if (grid && tabs && window.TokLibEpisodes) window.TokLibEpisodes.mount({ grid, tabs, itemSelector: '.epcard', pageSize: Number(tabs.dataset.rangeSize) || undefined });
})();
