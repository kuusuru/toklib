// Admin-only raw TikTok feed controller, extracted from app.js so normal user pages
// never download or parse ~640 lines of admin feed code.
(() => {
  'use strict';
  // app.js keeps its ADMIN const inside its own IIFE, so read the same flag here.
  const ADMIN = document.body.dataset.admin === '1';
  const core = window.__toklibCore;
  if (!core) return;
  const { $, $$, api, el, fmtTime, flash, shareCurrent, loadLibrary } = core;
  const feed = $('#feed');
  const slides = feed ? $$('.slide', feed) : [];
  if (feed && slides.length) initFeed(feed, slides);
  else if ($('#pasteInput')) $('#pasteInput').focus({ preventScroll: true });

  function initFeed(feed, slides) {
    const body = document.body;
    const startMs = Number(body.dataset.startMs) || 0;
    const speeds = [1, 1.25, 1.5, 2, 3];
    let speedIdx = 0;
    let active = 0;
    let unlocked = false;
    let muted = false;
    let saveTimer = 0;
    let resumed = false;

    const data = slides.map((el) => ({
      el,
      id: el.dataset.id,
      play: el.dataset.play,
      cover: el.dataset.cover,
      handle: el.dataset.handle || '',
      caption: el.dataset.caption,
      series: el.dataset.series || '',
      part: Number(el.dataset.part) || 0,
      paid: el.dataset.paid === '1',
      stage: $('.stage', el),
      scrub: $('.scrub', el),
    }));
    const feedMore = $('#feedMore');
    let moreOff = feed.dataset.more !== '1';
    let loadingMore = false;
    let moreFails = 0;
    let io = null;

    function setMoreNote(text) {
      if (!feedMore) return;
      feedMore.textContent = text || '';
      feedMore.hidden = !text;
    }

    function makeSlide(it) {
      const a = el('article', 'slide');
      a.dataset.id = it.id;
      a.dataset.play = it.play;
      a.dataset.cover = it.cover;
      if (ADMIN) { a.dataset.handle = it.handle || ''; a.dataset.nick = it.nick || ''; }
      a.dataset.caption = it.caption || '';
      a.dataset.series = '';
      a.dataset.part = '0';
      a.dataset.label = '';
      const img = el('img', 'poster');
      img.src = it.cover;
      img.alt = '';
      img.loading = 'lazy';
      const stage = el('div', 'stage');
      const meta = el('div', 'meta');
      const by = el('div', 'byline');
      if (ADMIN) by.append(el('strong', '', '@' + (it.handle || 'tiktok')));
      meta.append(by, el('p', 'caption', it.caption || ''));
      const controls = el('div', 'controls');
      const scrub = el('input', 'scrub');
      scrub.type = 'range';
      scrub.min = '0';
      scrub.max = '1000';
      scrub.value = '0';
      scrub.setAttribute('aria-label', 'Seek');
      const btns = el('div', 'btns');
      for (const pair of [['speed', '1x'], ['mute', 'Mute'], ['creator', 'Creator'], ['bookmark', 'Save']]) {
        const b = el('button', 'ctl', pair[1]);
        b.type = 'button';
        b.dataset.act = pair[0];
        btns.append(b);
      }
      controls.append(scrub, btns);
      a.append(img, stage, meta, controls);
      return a;
    }

    async function loadMore() {
      if (loadingMore || moreOff) return;
      loadingMore = true;
      setMoreNote('Loading more');
      try {
        const ids = data.slice(-150).map((d) => d.id).join(',');
        const r = await fetch('/api/feed?exclude=' + encodeURIComponent(ids));
        if (!r.ok) throw new Error('request failed');
        const j = await r.json();
        const items = Array.isArray(j.items) ? j.items : [];
        let added = 0;
        for (const it of items) {
          if (!/^[0-9]{5,25}$/.test(it.id || '') || data.some((d) => d.id === it.id)) continue;
          if (!/^\/s\/v\/[0-9]{5,25}$/.test(it.play || '') || !/^\/s\/c\/[0-9]{5,25}$/.test(it.cover || '')) continue;
          const article = makeSlide(it);
          const idx = data.length;
          article.dataset.index = String(idx);
          feed.append(article);
          slides.push(article);
          data.push({
            el: article,
            id: it.id,
            play: it.play,
            cover: it.cover,
            handle: it.handle || '',
            caption: it.caption || '',
            series: '',
            part: 0,
            paid: false,
            stage: $('.stage', article),
            scrub: $('.scrub', article),
          });
          bindSlide(article, idx);
          io.observe(article);
          added++;
        }
        if (added === 0) {
          moreFails++;
          if (moreFails >= 2) { moreOff = true; setMoreNote(''); }
        } else {
          moreFails = 0;
          setMoreNote('');
        }
      } catch (e) {
        moreFails++;
        setMoreNote('');
        if (moreFails >= 3) { moreOff = true; }
      } finally {
        loadingMore = false;
      }
    }

    function maybeMore(idx) {
      if (!moreOff && !loadingMore && idx >= data.length - 6) loadMore();
    }

    // Recycled 3-element video pool: prev, current, next only. Elements are moved, never recreated,
    // so the unmuted audio unlock from the first tap survives every swipe.
    const pool = [0, 1, 2].map(() => {
      const v = document.createElement('video');
      v.className = 'player';
      v.playsInline = true;
      v.setAttribute('playsinline', '');
      v.setAttribute('webkit-playsinline', '');
      v.preload = 'metadata';
      v.muted = true;
      return v;
    });
    const slotOf = new Map();

    function videoFor(idx) {
      for (const [p, s] of slotOf) if (s === idx) return pool[p];
      return null;
    }

    function attach(idx, v) {
      if (idx < 0 || idx >= data.length) return;
      const d = data[idx];
      if (d.paid) return;
      if (v.dataset.src !== d.play) {
        v.dataset.src = d.play;
        v.src = d.play;
        v.load();
      }
      if (v.parentNode !== d.stage) d.stage.appendChild(v);
      v.playbackRate = speeds[speedIdx];
      v.muted = !unlocked || muted;
    }

    function mountWindow(center) {
      const want = [center - 1, center, center + 1].filter((i) => i >= 0 && i < data.length && !data[i].paid);
      for (const [p, s] of Array.from(slotOf.entries())) {
        if (!want.includes(s)) {
          pool[p].pause();
          slotOf.delete(p);
        }
      }
      for (const idx of want) {
        if (videoFor(idx)) continue;
        let chosen = -1;
        for (let p = 0; p < pool.length; p++) if (!slotOf.has(p)) { chosen = p; break; }
        if (chosen < 0) {
          let far = null;
          let farDist = -1;
          for (const [p, s] of slotOf) {
            const dist = Math.abs(s - center);
            if (dist > farDist) { farDist = dist; far = p; }
          }
          if (far === null) break;
          pool[far].pause();
          slotOf.delete(far);
          chosen = far;
        }
        slotOf.set(chosen, idx);
        attach(idx, pool[chosen]);
      }
      for (const idx of [center - 2, center + 2]) {
        if (idx >= 0 && idx < data.length) {
          const st = data[idx].stage;
          if (st && st.firstChild) st.textContent = '';
        }
      }
    }

    function warm(idx) {
      const d = data[idx];
      if (!d) return;
      // Warm the next two slides' first 1 MB in server RAM so swiping hits memory, not the network.
      for (const j of [idx + 1, idx + 2]) {
        const n = data[j];
        if (n && !n.paid && /^[0-9]{5,25}$/.test(n.id)) {
          fetch(`/api/prefetch/${encodeURIComponent(n.id)}`, { priority: 'low' }).catch(() => {});
        }
      }
      const m2 = data[idx + 1];
      if (m2 && !m2.paid) fetch(`/api/video/${encodeURIComponent(m2.id)}`, { priority: 'low' }).catch(() => {});
    }

    function saveProgress(idx) {
      const d = data[idx];
      const v = videoFor(idx);
      if (!d || d.paid || !v || !v.duration || !isFinite(v.duration)) return;
      const payload = {
        video_id: d.id,
        caption: d.caption,
        cover: d.cover,
        series_id: d.series,
        part: d.part,
        position_ms: Math.round(v.currentTime * 1000),
        duration_ms: Math.round(v.duration * 1000),
      };
      fetch('/api/progress', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
        keepalive: true,
      }).catch(() => {});
    }

    function setActive(idx, opts = {}) {
      if (idx < 0 || idx >= data.length) return;
      if (idx === active && !opts.force) return;
      const prev = active;
      active = idx;
      const prevV = videoFor(prev);
      if (prevV && prev !== idx) {
        prevV.pause();
        saveProgress(prev);
      }
      mountWindow(idx);
      const v = videoFor(idx);
      const d = data[idx];
      if (d && d.paid) {
        d.el.classList.add('playing');
      } else if (unlocked && v) {
        v.muted = muted;
        v.playbackRate = speeds[speedIdx];
        const p = v.play();
        if (p && p.catch) p.catch(() => {});
        d.el.classList.add('playing');
      }
      warm(idx + 1);
      warm(idx + 2);
      maybeMore(idx);
      if (startMs > 0 && !resumed && v && idx === 0) {
        v.addEventListener('loadedmetadata', () => {
          if (!resumed && isFinite(v.duration)) {
            v.currentTime = Math.min(startMs / 1000, Math.max(0, v.duration - 1));
            resumed = true;
          }
        }, { once: true });
      }
    }

    function unlockAndPlay() {
      const d = data[active];
      const v = videoFor(active);
      if (!v || !d || d.paid) return;
      unlocked = true;
      d.el.classList.add('playing');
      v.muted = muted;
      v.playbackRate = speeds[speedIdx];
      const p = v.play();
      if (p && p.catch) p.catch(() => {});
    }

    function bindSlide(sl, idx) {
      sl.addEventListener('click', (ev) => {
        if (ev.target.closest('.controls') || ev.target.closest('a')) return;
        if (idx !== active) return;
        if (data[idx].paid) return;
        const v = videoFor(active);
        if (!unlocked) { unlockAndPlay(); return; }
        if (!v) return;
        if (v.paused) {
          v.play().catch(() => {});
          sl.classList.add('playing');
        } else {
          v.pause();
          sl.classList.remove('playing');
        }
      });
      sl.addEventListener('input', (ev) => {
        const scrub = ev.target.closest('.scrub');
        if (!scrub || idx !== active) return;
        const v = videoFor(active);
        if (v && isFinite(v.duration)) v.currentTime = (Number(scrub.value) / 1000) * v.duration;
      });
      sl.addEventListener('click', async (ev) => {
        const btn = ev.target.closest('.ctl');
        if (!btn) return;
        const d = data[idx];
        const v = idx === active ? videoFor(active) : null;
        const act = btn.dataset.act;
        if (act === 'speed') {
          speedIdx = (speedIdx + 1) % speeds.length;
          const label = speeds[speedIdx] === 1 ? '1x' : speeds[speedIdx] + 'x';
          $$('.ctl[data-act="speed"]').forEach((b) => { b.textContent = label; });
          pool.forEach((p) => { p.playbackRate = speeds[speedIdx]; });
        } else if (act === 'mute') {
          muted = !muted;
          $$('.ctl[data-act="mute"]').forEach((b) => { b.textContent = muted ? 'Unmute' : 'Mute'; });
          if (v) v.muted = muted;
        } else if (act === 'creator') {
          if (ADMIN && /^[A-Za-z0-9_.]{1,64}$/.test(d.handle || '')) {
            location.href = '/resolve?url=' + encodeURIComponent('@' + d.handle);
          }
        } else if (act === 'episodes') {
          openEpisodeSheet();
        } else if (act === 'next') {
          goNextEpisode();
        } else if (act === 'bookmark') {
          const isSeries = !!d.series;
          const payload = isSeries
            ? { kind: 'series', key: d.series, label: d.caption || 'Saved drama' }
            : ADMIN && d.handle
              ? { kind: 'creator', key: d.handle, label: '@' + d.handle, subtitle: d.caption }
              : null;
          if (!payload) return;
          try {
            const res = await api('/api/bookmark', {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify(payload),
            });
            btn.textContent = res.added ? 'Saved' : 'Save';
          } catch {}
        }
      });
    }
    const episodeSheet = $('#episodeSheet');
    const episodeBackdrop = $('#episodeBackdrop');
    const episodeList = $('#episodeList');
    const episodeNote = $('#episodeSheetNote');
    const episodeTitle = $('#episodeSheetTitle');
    const closeEpisodesBtn = $('#closeEpisodes');
    let episodeState = { key: '', items: [], title: '', total: 0, note: '', error: '', loading: false, loaded: false };
    let episodeReq = 0;
    let episodePromise = null;

    function currentEpisodeMeta() {
      const d = data[active];
      if (!d) return { id: '', number: 0, title: '', total: 0, drama: '' };
      const elx = d.el;
      return {
        id: d.id || '',
        number: Number(elx.dataset.episode) || Number(elx.dataset.part) || 0,
        title: elx.dataset.dramaTitle || '',
        total: Number(elx.dataset.episodeTotal) || 0,
        drama: elx.dataset.drama || '',
      };
    }

    function localEpisodeItems() {
      const items = [];
      for (const d of data) {
        const num = Number(d.el.dataset.part) || Number(d.el.dataset.episode) || 0;
        if (!d.id || !num) continue;
        items.push({ id: d.id, number: num, label: d.el.dataset.label || ('Episode ' + num), paid: !!d.paid });
      }
      items.sort((a, b) => a.number - b.number);
      return items;
    }

    function expectedEpisodeTotal() {
      let total = 0;
      for (const d of data) total = Math.max(total, Number(d.el.dataset.episodeTotal) || 0, Number(d.el.dataset.part) || 0);
      return total;
    }

    function closeEpisodeSheet() {
      if (!episodeSheet) return;
      episodeSheet.hidden = true;
      if (episodeBackdrop) episodeBackdrop.hidden = true;
    }

    function chooseEpisode(ep) {
      if (!ep || ep.paid) return;
      const meta = currentEpisodeMeta();
      if (ep.id === meta.id) { closeEpisodeSheet(); return; }
      const idx = data.findIndex((d) => d.id === ep.id && !d.paid);
      if (idx >= 0) {
        closeEpisodeSheet();
        data[idx].el.scrollIntoView({ behavior: 'smooth', block: 'start' });
        setActive(idx);
      } else {
        if (episodeNote) episodeNote.textContent = 'Opening episode ' + ep.number + '…';
        location.href = '/resolve?url=' + encodeURIComponent(ep.id);
      }
    }

    function retryButton() {
      const b = el('button', 'ctl retrybtn', 'Retry');
      b.type = 'button';
      b.addEventListener('click', () => loadEpisodes(true));
      return b;
    }

    function renderEpisodeSheet() {
      if (!episodeSheet || !episodeList || !episodeNote) return;
      const meta = currentEpisodeMeta();
      if (episodeTitle) episodeTitle.textContent = episodeState.title || meta.title || 'Episodes';
      episodeList.textContent = '';
      episodeNote.textContent = '';
      if (episodeState.loading) {
        episodeNote.textContent = 'Loading episodes…';
        return;
      }
      if (episodeState.error) {
        episodeNote.textContent = episodeState.error;
        episodeNote.append(retryButton());
        return;
      }
      const items = Array.isArray(episodeState.items) ? episodeState.items : [];
      if (!items.length) {
        episodeNote.textContent = episodeState.note || 'No episodes found for this drama.';
        if (episodeState.note) episodeNote.append(retryButton());
        return;
      }
      if (episodeState.note) {
        episodeNote.textContent = episodeState.note;
        episodeNote.append(retryButton());
      } else {
        episodeNote.textContent = items.length + (items.length === 1 ? ' episode' : ' episodes');
      }
      for (const ep of items) {
        const b = el('button', 'epbtn');
        b.type = 'button';
        b.dataset.episode = String(ep.number);
        b.dataset.episodeId = ep.id;
        const current = ep.id === meta.id || (meta.number > 0 && ep.number === meta.number);
        if (current) {
          b.classList.add('current');
          b.setAttribute('aria-current', 'true');
        }
        b.append(el('span', 'epnum', String(ep.number)));
        if (ep.paid) {
          b.classList.add('paid');
          b.disabled = true;
          b.append(el('small', 'eppaid', 'Paid'));
          b.setAttribute('aria-label', 'Episode ' + ep.number + ', paid episode, skipped');
        } else {
          if (ep.finished) b.classList.add('done');
          b.setAttribute('aria-label', 'Episode ' + ep.number + (current ? ', current' : '') + (ep.finished ? ', watched' : (ep.watchedPct ? ', ' + ep.watchedPct + '% watched' : '')));
          if (ep.finished) b.append(el('span', 'epdone', '✓'));
          if (ep.watchedPct) {
            const bar = el('span', 'epprog');
            bar.setAttribute('style', '--p:' + ep.watchedPct + '%');
            bar.setAttribute('aria-hidden', 'true');
            b.append(bar);
          }
          b.addEventListener('click', () => chooseEpisode(ep));
        }
        episodeList.append(b);
      }
      const cur = episodeList.querySelector('.current');
      if (cur && !episodeState.scrolled) {
        episodeState.scrolled = true;
        setTimeout(() => { try { cur.scrollIntoView({ block: 'center' }); } catch {} }, 0);
      }
    }

    async function loadEpisodes(force) {
      const meta = currentEpisodeMeta();
      if (!meta.id) return episodeState;
      const key = meta.id;
      if (!force && episodeState.key === key && episodePromise) return episodePromise;
      const req = ++episodeReq;
      episodeState = { key, items: [], title: episodeState.title || meta.title || 'Episodes', total: meta.total, note: '', error: '', loading: true, loaded: false };
      if (episodeSheet && !episodeSheet.hidden) renderEpisodeSheet();
      episodePromise = (async () => {
        try {
          const r = await fetch('/api/episodes/' + encodeURIComponent(key) + (force ? '?refresh=1' : ''));
          const j = await r.json().catch(() => ({}));
          if (req !== episodeReq || episodeState.key !== key) return episodeState;
          if (!r.ok || !j.ok || !j.series) {
            episodeState = { key, items: [], title: meta.title || 'Episodes', total: meta.total, note: '', error: (j && j.error) || 'Could not load the episode list. Try again.', loading: false, loaded: true };
          } else {
            const s = j.series || {};
            const parts = Array.isArray(s.parts) ? s.parts : [];
            const items = parts.map((p) => ({
              id: p.video && p.video.id,
              number: Number(p.number) || 0,
              label: p.label || ('Episode ' + (Number(p.number) || 0)),
              paid: !!(p.video && p.video.paid),
              watchedPct: Math.min(100, Math.max(0, Number(p.watched_pct) || 0)),
              finished: !!p.finished,
            })).filter((x) => x.id && x.number > 0).sort((a, b) => a.number - b.number);
            const total = Number(s.total) || items.reduce((m, x) => Math.max(m, x.number), 0);
            let note = s.note || '';
            if (!note && total > items.length) note = 'Showing ' + items.length + ' of ' + total + ' episodes — the rest did not load. Retry to load them.';
            episodeState = { key, items, title: s.title || meta.title || 'Episodes', total, note, error: items.length ? '' : 'No episodes were returned for this drama.', loading: false, loaded: true };
          }
        } catch {
          if (req !== episodeReq || episodeState.key !== key) return episodeState;
          episodeState = { key, items: [], title: meta.title || 'Episodes', total: meta.total, note: '', error: 'Could not load the episode list right now. Check your connection and try again.', loading: false, loaded: true };
        }
        if (req === episodeReq) episodePromise = null;
        if (episodeSheet && !episodeSheet.hidden) renderEpisodeSheet();
        return episodeState;
      })();
      return episodePromise;
    }

    async function goNextEpisode() {
      const meta = currentEpisodeMeta();
      if (!meta.id || meta.total < 2) return;
      let items = data.length > 1 ? localEpisodeItems() : (episodeState.key === meta.id && episodeState.loaded ? episodeState.items : []);
      if (!items.length) {
        setMoreNote('Loading episodes…');
        if (episodeState.key === meta.id && episodeState.loading && episodePromise) await episodePromise;
        else if (!(episodeState.key === meta.id && episodeState.loaded)) await loadEpisodes(false);
        setMoreNote('');
        items = episodeState.key === meta.id && episodeState.loaded ? episodeState.items : [];
      }
      if (!items.length) { openEpisodeSheet(); return; }
      const next = items.find((x) => x.number > meta.number);
      if (!next) { openEpisodeSheet(); return; }
      if (next.paid) {
        openEpisodeSheet();
        if (episodeNote) episodeNote.textContent = 'Episode ' + next.number + ' is paid/locked and skipped.';
        return;
      }
      chooseEpisode(next);
    }

    function openEpisodeSheet() {
      if (!episodeSheet) return;
      const meta = currentEpisodeMeta();
      if (!meta.id) return;
      episodeSheet.hidden = false;
      if (episodeBackdrop) episodeBackdrop.hidden = false;
      const local = localEpisodeItems();
      const total = expectedEpisodeTotal() || local.length;
      if (data.length > 1 && local.length > 0 && meta.drama) {
        const complete = !total || local.length >= total;
        const note = complete ? '' : 'Showing ' + local.length + ' of ' + total + ' episodes — the rest did not load. Retry to load them.';
        episodeState = { key: meta.id, items: local, title: meta.title || 'Episodes', total, note, error: '', loading: false, loaded: true };
        renderEpisodeSheet();
        return;
      }
      if (episodeState.key === meta.id && (episodeState.loading || episodeState.loaded)) {
        renderEpisodeSheet();
        return;
      }
      loadEpisodes(false);
    }

    if (episodeBackdrop) episodeBackdrop.addEventListener('click', closeEpisodeSheet);
    if (closeEpisodesBtn) closeEpisodesBtn.addEventListener('click', closeEpisodeSheet);
    document.addEventListener('keydown', (ev) => {
      if (ev.key === 'Escape' && episodeSheet && !episodeSheet.hidden) closeEpisodeSheet();
    });

    slides.forEach((sl, idx) => bindSlide(sl, idx));

    function markUnavailable(idx) {
      const d = data[idx];
      if (!d || d.unavailable) return;
      d.unavailable = true;
      d.el.classList.remove('playing');
      const pill = el('span', 'pill unavailable', 'Unavailable');
      const by = $('.byline', d.el);
      if (by) by.append(pill);
    }

    pool.forEach((v) => {
      v.addEventListener('error', () => {
        const idx = slotOf.get(pool.indexOf(v));
        if (idx === undefined) return;
        markUnavailable(idx);
      });
      v.addEventListener('timeupdate', () => {
        const idx = slotOf.get(pool.indexOf(v));
        if (idx !== active || !v.duration || !isFinite(v.duration)) return;
        const d = data[idx];
        if (d.scrub && document.activeElement !== d.scrub) {
          d.scrub.value = String(Math.round((v.currentTime / v.duration) * 1000));
        }
        const now = Date.now();
        if (now - saveTimer > 5000) {
          saveTimer = now;
          saveProgress(idx);
        }
      });
      v.addEventListener('ended', () => {
        const idx = slotOf.get(pool.indexOf(v));
        if (idx !== active) return;
        const next = data[idx + 1];
        if (next) next.el.scrollIntoView({ behavior: 'smooth' });
        else maybeMore(idx);
      });
    });

    io = new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (e.isIntersecting && e.intersectionRatio >= 0.6) {
          const idx = Number(e.target.dataset.index);
          if (!Number.isNaN(idx)) setActive(idx);
        }
      }
    }, { root: feed, threshold: [0.6] });
    slides.forEach((el) => io.observe(el));

    document.addEventListener('visibilitychange', () => {
      if (document.hidden) {
        saveProgress(active);
        const v = videoFor(active);
        if (v) v.pause();
      } else if (unlocked) {
        const v = videoFor(active);
        if (v) v.play().catch(() => {});
      }
    });
    window.addEventListener('pagehide', () => saveProgress(active));

    setActive(0, { force: true });

    const meta0 = currentEpisodeMeta();
    if (data.length === 1 && meta0.id && meta0.total > 1 && meta0.drama) {
      setTimeout(() => {
        if (!episodeState.loading && !episodeState.loaded) loadEpisodes(false);
      }, 900);
    }
  }


})();
