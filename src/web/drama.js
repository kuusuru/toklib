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

  // Episode range tabs: 30 per range, only for long series, opening on the range
  // that holds the current episode. Every episode stays in the DOM.
  const grid = document.getElementById('epGrid');
  const tabs = document.getElementById('epRangeTabs');
  if (!grid || !tabs) return;
  const cards = $$('.epcard', grid);
  let max = 0;
  cards.forEach((c) => { max = Math.max(max, Number(c.dataset.episode) || 0); });
  if (max <= 30) return;
  const ranges = [];
  for (let start = 1; start <= max; start += 30) ranges.push([start, Math.min(start + 29, max)]);
  const current = cards.find((c) => c.classList.contains('current'));
  const currentNum = current ? Number(current.dataset.episode) : 0;
  let active = ranges.findIndex(([a, b]) => currentNum >= a && currentNum <= b);
  if (active < 0) active = 0;
  const show = (i) => {
    active = i;
    const [a, b] = ranges[i];
    cards.forEach((c) => {
      const n = Number(c.dataset.episode) || 0;
      c.hidden = n < a || n > b;
    });
    buttons.forEach((b, j) => b.setAttribute('aria-pressed', j === active ? 'true' : 'false'));
  };
  const buttons = ranges.map(([a, b], i) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'eprange';
    btn.textContent = a + '–' + b;
    btn.setAttribute('aria-controls', 'epGrid');
    btn.setAttribute('aria-pressed', 'false');
    btn.addEventListener('click', () => show(i));
    tabs.appendChild(btn);
    return btn;
  });
  tabs.hidden = false;
  show(active);
})();
