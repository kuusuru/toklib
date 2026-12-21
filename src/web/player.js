(() => {
  'use strict';
  const root = document.querySelector('.watchroot');
  if (!root || !window.__toklibWatch) return;
  const api = window.__toklibWatch;
  const $ = (s, r = document) => r.querySelector(s);

  const sheet = document.getElementById('episodeSheet');
  const desktop = window.matchMedia('(min-width: 900px)');

  // Auto-hiding controls: reveal on pointer move, focus, pause and keyboard use, hide
  // after 3 s of inactivity only while the episode is actually playing.
  let hideTimer = 0;
  const hideControls = () => root.classList.add('controls-hidden');
  const revealControls = () => {
    root.classList.remove('controls-hidden');
    clearTimeout(hideTimer);
    hideTimer = setTimeout(() => {
      const video = api.getVideo();
      const endCard = document.getElementById('endCard');
      if (video && !video.paused && !video.ended && !api.isSheetOpen() && !(endCard && !endCard.hidden)) hideControls();
    }, 3000);
  };
  root.addEventListener('pointermove', revealControls);
  root.addEventListener('pointerdown', revealControls, { passive: true });
  root.addEventListener('toklib:reveal', revealControls);
  document.addEventListener('focusin', revealControls);
  document.addEventListener('play', revealControls, true);
  document.addEventListener('pause', revealControls, true);

  // Desktop drawer: the existing episode sheet docks to the right and starts open.
  // On mobile it stays the same bottom sheet, modal and dismissed.
  let autoOpened = false;
  function syncDrawer() {
    const open = !!(sheet && !sheet.hidden && desktop.matches);
    root.classList.toggle('draweropen', open);
    if (sheet) sheet.setAttribute('aria-modal', desktop.matches ? 'false' : 'true');
  }
  if (sheet) {
    new MutationObserver(syncDrawer).observe(sheet, { attributes: true, attributeFilter: ['hidden', 'class'] });
    if (desktop.matches) { api.openSheet(); autoOpened = true; }
    const onDesktopChange = () => {
      if (desktop.matches) {
        if (!api.isSheetOpen()) { api.openSheet(); autoOpened = true; }
      } else if (autoOpened && api.isSheetOpen()) {
        autoOpened = false;
        api.closeSheet();
      }
      syncDrawer();
    };
    if (desktop.addEventListener) desktop.addEventListener('change', onDesktopChange);
    else if (desktop.addListener) desktop.addListener(onDesktopChange);
    syncDrawer();
  }

  // Episode range tabs inside the drawer or sheet: 30 per range for long series.
  const list = document.getElementById('episodeList');
  const tabs = document.getElementById('watchRangeTabs');
  if (list && tabs) {
    const items = Array.from(list.querySelectorAll('.epbtn'));
    let max = 0;
    items.forEach((el) => { max = Math.max(max, Number(el.dataset.episode) || 0); });
    if (max > 30) {
      const ranges = [];
      for (let start = 1; start <= max; start += 30) ranges.push([start, Math.min(start + 29, max)]);
      const current = items.find((el) => el.classList.contains('current'));
      const currentNum = current ? Number(current.dataset.episode) : 0;
      let active = ranges.findIndex(([a, b]) => currentNum >= a && currentNum <= b);
      if (active < 0) active = 0;
      const buttons = ranges.map(([a, b], i) => {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'eprange';
        btn.textContent = a + '–' + b;
        btn.setAttribute('aria-controls', list.id || 'episodeList');
        btn.setAttribute('aria-pressed', 'false');
        btn.addEventListener('click', () => show(i));
        tabs.appendChild(btn);
        return btn;
      });
      function show(i) {
        active = i;
        const [a, b] = ranges[i];
        items.forEach((el) => {
          const n = Number(el.dataset.episode) || 0;
          el.hidden = n < a || n > b;
        });
        buttons.forEach((btn, j) => btn.setAttribute('aria-pressed', String(j === active)));
      }
      tabs.hidden = false;
      show(active);
    }
  }

  const volume = document.getElementById('watchVolume');
  if (volume) volume.addEventListener('input', () => api.setVolume(Number(volume.value)));

  document.addEventListener('keydown', (ev) => {
    revealControls();
    const target = ev.target;
    if (target && typeof target.closest === 'function' && target.closest('input, textarea, select, [contenteditable="true"]')) return;
    const key = ev.key;
    if (key === 'j' || key === 'J') { ev.preventDefault(); api.seekBy(-10); }
    else if (key === 'l' || key === 'L') { ev.preventDefault(); api.seekBy(10); }
    else if (key === 'k' || key === 'K') { ev.preventDefault(); api.togglePlay(); }
    else if (key === 'm' || key === 'M') { ev.preventDefault(); api.toggleMute(); }
    else if (key === 'f' || key === 'F') {
      ev.preventDefault();
      const btn = document.getElementById('watchFullscreen');
      if (btn) btn.click();
    } else if (key === 'n' || key === 'N') {
      const next = root.querySelector('a[data-act="next"][href]');
      if (next) { ev.preventDefault(); api.go(next.getAttribute('href')); }
      else {
        const locked = root.querySelector('button[data-act="next"][data-locked-next]');
        if (locked) { ev.preventDefault(); locked.click(); }
      }
    } else if (key === 'Escape' && desktop.matches && api.isSheetOpen()) {
      api.closeSheet();
    }
  });

  revealControls();

  // Fullscreen: element fullscreen where the browser has it (Android, iPad), otherwise
  // in-page immersive mode. iPhone's native video player is a system surface: it hides
  // our controls and stops the seamless next-episode handover, so we never enter it.
  const fsBtn = document.getElementById('watchFullscreen');
  const setImmersive = (on) => {
    root.classList.toggle('uihidden', on);
    if (on) root.classList.remove('controls-hidden');
  };
  if (fsBtn) fsBtn.addEventListener('click', () => {
    if (document.fullscreenElement) { document.exitFullscreen().catch(() => setImmersive(false)); return; }
    if (root.classList.contains('uihidden')) { setImmersive(false); return; }
    if (typeof root.requestFullscreen === 'function') {
      root.requestFullscreen({ navigationUI: 'hide' }).catch(() => setImmersive(true));
      return;
    }
    setImmersive(true);
  });
})();
