// Shared episode range tabs, used by the drama page (drama.js) and the player's
// episode sheet (player.js). One page size and one behaviour for both, so the two
// screens can never drift apart again.
//
// The grid keeps every episode in the DOM; a range only toggles `hidden` on the items.
// The tabs are hidden for a short series and open on the range that holds the current
// episode, scrolled into view: the sheet scrolls horizontally, so the active pill was
// clipped at the right edge before.
(() => {
  'use strict';

  const DEFAULT_PAGE_SIZE = 24;

  function mount(opts) {
    const PAGE_SIZE = Number(opts && opts.pageSize) || DEFAULT_PAGE_SIZE;
    const grid = opts && opts.grid;
    const tabs = opts && opts.tabs;
    if (!grid || !tabs) return;
    const itemSelector = (opts && opts.itemSelector) || '.epcard, .epbtn';
    const currentSelector = (opts && opts.currentSelector) || '.current';
    const items = Array.from(grid.querySelectorAll(itemSelector));
    let max = 0;
    items.forEach((el) => { max = Math.max(max, Number(el.dataset.episode) || 0); });
    if (max <= PAGE_SIZE) return;

    const ranges = [];
    for (let start = 1; start <= max; start += PAGE_SIZE) ranges.push([start, Math.min(start + PAGE_SIZE - 1, max)]);
    const current = items.find((el) => el.matches(currentSelector));
    const currentNum = current ? Number(current.dataset.episode) : 0;
    let active = ranges.findIndex(([a, b]) => currentNum >= a && currentNum <= b);
    if (active < 0) active = 0;

    const buttons = ranges.map(([a, b], i) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'eprange';
      btn.textContent = a + '\u2013' + b;
      btn.setAttribute('aria-controls', grid.id || 'episodeList');
      btn.setAttribute('aria-pressed', 'false');
      btn.addEventListener('click', () => show(i));
      tabs.append(btn);
      return btn;
    });

    function centerTab(i) {
      const btn = buttons[i];
      if (!btn || tabs.scrollWidth <= tabs.clientWidth) return;
      const target = btn.offsetLeft - (tabs.clientWidth - btn.offsetWidth) / 2;
      tabs.scrollLeft = Math.max(0, target);
    }

    function show(i) {
      active = i;
      const [a, b] = ranges[i];
      items.forEach((el) => {
        const n = Number(el.dataset.episode) || 0;
        el.hidden = n < a || n > b;
      });
      buttons.forEach((btn, j) => btn.setAttribute('aria-pressed', String(j === active)));
      centerTab(active);
    }

    tabs.hidden = false;
    show(active);
    // The sheet can open after layout settles; the caller centres again when it does.
    requestAnimationFrame(() => centerTab(active));
    return { show, center: () => centerTab(active), PAGE_SIZE };
  }

  window.TokLibEpisodes = { mount, PAGE_SIZE: DEFAULT_PAGE_SIZE };
})();
