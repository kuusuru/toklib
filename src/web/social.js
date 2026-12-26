// Social UI: likes, custom lists, history tabs, profile rename.
// Loaded only on drama, mylist and profiles pages; keeps app.js inside the shell gzip budget.
(() => {
  'use strict';
  const isSignedIn = () => !(document.body && document.body.dataset && document.body.dataset.signedIn === '0');
  async function api(path, opts) {
    const r = await fetch(path, opts);
    if (!r.ok) throw new Error('request failed');
    return r.json();
  }
  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }
  function flash(msg) {
    let t = document.getElementById('appToast');
    if (!t) {
      t = el('p', 'apptoast'); t.id = 'appToast';
      t.setAttribute('role', 'status'); t.setAttribute('aria-live', 'polite');
      document.body.append(t);
    }
    t.textContent = msg || ''; t.hidden = !msg;
    clearTimeout(flash.timer);
    if (msg) flash.timer = setTimeout(() => { t.hidden = true; }, 2600);
  }
  // Social: likes, custom lists, history, profile rename (src/social.go + server_account.go).
  function setLike(btn, liked, count) {
    btn.classList.toggle('liked', !!liked);
    btn.setAttribute('aria-pressed', liked ? 'true' : 'false');
    const label = btn.querySelector('.actlabel');
    if (label) label.textContent = liked ? 'Liked' : 'Like';
    const c = btn.querySelector('.like-count');
    if (c) c.textContent = count > 0 ? String(count) : '';
  }

  async function toggleLike(btn) {
    const drama = btn.dataset.drama || '';
    if (!/^[0-9]{5,25}$/.test(drama)) return;
    try {
      const res = await api('/api/like', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ drama_id: drama }),
      });
      setLike(btn, !!res.liked, Number(res.likes) || 0);
      flash(res.liked ? 'Liked' : 'Removed like');
    } catch {
      flash('Sign in to like this drama.');
    }
  }

  function pickerStatus(msg) {
    const st = document.getElementById('listPickerStatus');
    if (st) st.textContent = msg || '';
  }

  async function loadListPicker(drama) {
    const rows = document.getElementById('listPickerRows');
    if (!rows) return;
    rows.textContent = '';
    if (!isSignedIn()) { rows.append(el('p', 'muted', 'Sign in to use lists.')); return; }
    rows.append(el('p', 'muted', 'Loading lists…'));
    let data;
    try { data = await api('/api/lists'); } catch { rows.textContent = ''; rows.append(el('p', 'muted', 'Sign in to use lists.')); return; }
    const lists = Array.isArray(data.lists) ? data.lists : [];
    rows.textContent = '';
    const membership = await Promise.all(lists.map(async (l) => {
      try { const d = await api('/api/lists/' + Number(l.id)); return [Number(l.id), new Set(Array.isArray(d.items) ? d.items : [])]; }
      catch { return [Number(l.id), new Set()]; }
    }));
    const inList = new Map(membership);
    const hasWatchLater = lists.some((l) => String(l.name || '').toLowerCase() === 'watch later');
    for (const l of lists) {
      const label = el('label', 'listpick-row');
      const cb = document.createElement('input');
      cb.type = 'checkbox'; cb.dataset.listId = String(Number(l.id));
      cb.checked = inList.get(Number(l.id)).has(drama);
      cb.addEventListener('change', async () => {
        try {
          if (cb.checked) await api('/api/lists/' + cb.dataset.listId + '/items', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ drama_id: drama }) });
          else await api('/api/lists/' + cb.dataset.listId + '/items/' + encodeURIComponent(drama), { method: 'DELETE' });
          flash(cb.checked ? 'Added to ' + l.name : 'Removed from ' + l.name);
        } catch { cb.checked = !cb.checked; pickerStatus('Could not update the list.'); }
      });
      label.append(cb, document.createTextNode(String(l.name || 'List')), el('small', '', String(Number(l.count) || 0) + ' items'));
      rows.append(label);
    }
    if (!hasWatchLater) {
      const label = el('label', 'listpick-row');
      const cb = document.createElement('input');
      cb.type = 'checkbox';
      cb.addEventListener('change', async () => {
        try {
          const created = await api('/api/lists', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: 'Watch Later' }) });
          const id = Number(created.list && created.list.id);
          if (!id) throw new Error('no id');
          await api('/api/lists/' + id + '/items', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ drama_id: drama }) });
          cb.checked = true;
          flash('Added to Watch Later');
        } catch { cb.checked = false; pickerStatus('Could not create Watch Later.'); }
      });
      label.append(cb, document.createTextNode('Watch Later'), el('small', '', 'new list'));
      rows.append(label);
    }
    if (!lists.length) rows.prepend(el('p', 'muted', 'No lists yet. Create one below.'));
  }

  const likeBtn = document.querySelector('.js-like');
  if (likeBtn && isSignedIn()) {
    api('/api/likes').then((d) => {
      if (Array.isArray(d.items) && d.items.includes(likeBtn.dataset.drama)) setLike(likeBtn, true, 0);
    }).catch(() => {});
  }

  // Save bottom sheet: My List plus the custom lists. The new-list form stays hidden
  // until the viewer asks for it.
  const saveSheet = document.getElementById('saveSheet');
  const saveBackdrop = document.getElementById('saveBackdrop');
  let saveOpener = null;

  function openSave(btn) {
    if (!saveSheet || !saveBackdrop) return;
    saveOpener = btn;
    saveBackdrop.hidden = false;
    saveSheet.hidden = false;
    requestAnimationFrame(() => { saveBackdrop.classList.add('on'); saveSheet.classList.add('open'); });
    btn.setAttribute('aria-expanded', 'true');
    loadListPicker(btn.dataset.drama || '');
    const close = document.getElementById('closeSave');
    if (close) close.focus();
  }

  function closeSave() {
    if (!saveSheet || saveSheet.hidden) return;
    saveSheet.classList.remove('open');
    saveBackdrop.classList.remove('on');
    if (saveOpener) saveOpener.setAttribute('aria-expanded', 'false');
    setTimeout(() => { if (saveSheet) saveSheet.hidden = true; if (saveBackdrop) saveBackdrop.hidden = true; }, 300);
    if (saveOpener) saveOpener.focus();
  }

  const closeSaveBtn = document.getElementById('closeSave');
  if (closeSaveBtn) closeSaveBtn.addEventListener('click', closeSave);
  if (saveBackdrop) saveBackdrop.addEventListener('click', closeSave);
  document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') closeSave(); });

  const showNewList = document.getElementById('showNewList');
  if (showNewList) showNewList.addEventListener('click', () => {
    const form = document.getElementById('newListForm');
    if (!form) return;
    const open = form.hidden;
    form.hidden = !open;
    showNewList.setAttribute('aria-expanded', open ? 'true' : 'false');
    const input = document.getElementById('newListName');
    if (open && input) input.focus();
  });

  const newListForm = document.getElementById('newListForm');
  if (newListForm) newListForm.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const input = document.getElementById('newListName');
    const name = input && input.value.trim();
    const like = document.querySelector('.js-like');
    const drama = like && like.dataset.drama;
    if (!name || !/^[0-9]{5,25}$/.test(drama || '')) return;
    try {
      const created = await api('/api/lists', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name }) });
      const id = Number(created.list && created.list.id);
      if (id) await api('/api/lists/' + id + '/items', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ drama_id: drama }) });
      input.value = '';
      pickerStatus('Created “' + name + '” and added this drama.');
      await loadListPicker(drama);
    } catch { pickerStatus('Could not create that list.'); }
  });

  // My List tabs: History, Likes + custom lists, fetched on first open.
  const loadedTabs = {};
  function emptyPanel(title, text) {
    const d = el('div', 'tl-empty tl-listempty');
    d.append(el('h2', '', title), el('p', '', text));
    return d;
  }
  async function loadHistory() {
    const box = document.getElementById('historyRows');
    if (!box) return;
    box.textContent = '';
    box.append(el('p', 'muted', 'Loading history…'));
    let data;
    try { data = await api('/api/history'); } catch { box.textContent = ''; box.append(el('p', 'muted', 'Sign in to see your watch history.')); return; }
    const items = Array.isArray(data.items) ? data.items : [];
    box.textContent = '';
    if (!items.length) { box.append(emptyPanel('Nothing watched yet', 'Episodes you watch show up here so you can pick them back up.')); return; }
    const wrap = el('div', 'histlist');
    for (const e of items) {
      const row = el('div', 'histrow');
      const a = el('a', 'histlink');
      a.href = /^[0-9]{5,25}$/.test(e.video_id || '') ? '/watch/' + encodeURIComponent(e.video_id)
        : /^[0-9]{5,25}$/.test(e.drama_id || '') ? '/drama/' + encodeURIComponent(e.drama_id) : '/';
      if (/^[0-9]{5,25}$/.test(e.drama_id || '') || /^[0-9]{5,25}$/.test(e.video_id || '')) {
        const img = el('img', 'histposter');
        img.src = e.cover || (e.drama_id ? '/s/d/' + e.drama_id : '/s/c/' + e.video_id); img.alt = ''; img.loading = 'lazy';
        img.addEventListener('error', () => img.remove(), { once: true });
        a.append(img);
      }
      const body = el('span', 'histbody');
      const dramaTitle = e.title || e.caption || (e.episode ? 'Episode ' + Number(e.episode) : 'Watched drama');
      const label = e.episode && !/^episode\b/i.test(dramaTitle) ? dramaTitle + ' · Ep ' + Number(e.episode) : dramaTitle;
      const meta = el('small', 'histmeta', (e.finished ? 'Finished' : 'Resume') + (e.episodes > 1 ? ' · ' + e.episodes + ' episodes watched' : '') + (e.watched_at ? ' · ' + new Date(Number(e.watched_at) * 1000).toLocaleDateString() : ''));
      body.append(el('strong', '', String(label)), meta);
      if (e.duration_ms > 0 && e.position_ms > 0) {
        const bar = el('span', 'histbar');
        const fill = document.createElement('i');
        fill.style.width = Math.min(100, Math.max(0, (Number(e.position_ms) / Number(e.duration_ms)) * 100)) + '%';
        bar.append(fill); body.append(bar);
      }
      a.append(body); row.append(a);
      if (/^[0-9]{5,25}$/.test(e.video_id || '')) {
        const del = el('button', 'histdel', '×');
        del.type = 'button';
        del.title = 'Remove from history';
        del.setAttribute('aria-label', 'Remove ' + label + ' from watch history');
        del.addEventListener('click', async () => {
          del.disabled = true;
          try {
            await api('/api/history/' + encodeURIComponent(e.video_id), { method: 'DELETE' });
            row.remove();
            if (!wrap.querySelector('.histrow')) { box.textContent = ''; box.append(emptyPanel('Nothing watched yet', 'Episodes you watch show up here so you can pick them back up.')); }
          } catch { del.disabled = false; flash('Could not remove that item.'); }
        });
        row.append(del);
      }
      wrap.append(row);
    }
    box.append(wrap);
  }

  async function loadLikes() {
    const box = document.getElementById('likesRows');
    if (!box) return;
    box.textContent = '';
    if (!isSignedIn()) { box.append(el('p', 'muted', 'Sign in to see the dramas you liked.')); return; }
    box.append(el('p', 'muted', 'Loading liked dramas…'));
    let data;
    try { data = await api('/api/likes'); } catch { box.textContent = ''; box.append(el('p', 'muted', 'Sign in to see the dramas you liked.')); return; }
    const items = Array.isArray(data.dramas) ? data.dramas : [];
    box.textContent = '';
    if (!items.length) { box.append(emptyPanel('Nothing liked yet', 'Tap the heart on a drama and it waits here for you.')); return; }
    const grid = el('div', 'savedgrid likesgrid');
    for (const d of items) {
      const a = el('a', 'morecard tl-savedcard');
      a.href = d.href || ('/drama/' + encodeURIComponent(String(d.id || '')));
      const poster = el('span', 'moreposter');
      if (d.cover) { const img = el('img'); img.src = d.cover; img.alt = ''; img.loading = 'lazy'; img.addEventListener('error', () => img.remove(), { once: true }); poster.append(img); }
      else poster.append(el('span', 'posterfallback', '▶'));
      a.append(poster, el('strong', '', String(d.title || 'Drama')), el('span', 'dramameta', String(d.ep_label || '')));
      grid.append(a);
    }
    box.append(grid);
  }

  async function loadListsPanel() {
    const box = document.getElementById('listsRows');
    if (!box) return;
    box.textContent = '';
    if (!isSignedIn()) { box.append(el('p', 'muted', 'Sign in to see your lists.')); return; }
    box.append(el('p', 'muted', 'Loading lists…'));
    let data;
    try { data = await api('/api/lists'); } catch { box.textContent = ''; box.append(el('p', 'muted', 'Sign in to see your lists.')); return; }
    const lists = Array.isArray(data.lists) ? data.lists : [];
    const maxLists = Number(data.max) || 20;
    box.textContent = '';
    const createBar = el('form', '');
    createBar.style.cssText = 'display:flex;gap:.5rem;margin:.6rem 0 .85rem;align-items:center;flex-wrap:wrap';
    const inp = el('input'); inp.type = 'text'; inp.maxLength = 40; inp.required = true;
    inp.placeholder = 'New custom list name…'; inp.setAttribute('aria-label', 'New custom list name');
    inp.style.cssText = 'flex:1;min-width:12rem;min-height:42px;padding:.45rem .8rem;border-radius:10px;border:1px solid rgba(255,255,255,.16);background:#1a1a24;color:#fff';
    const cbtn = el('button', 'modeswitch', '+ Create list'); cbtn.type = 'submit';
    cbtn.disabled = lists.length >= maxLists;
    const cap = el('small', 'sub', lists.length + ' / ' + maxLists + ' lists'); cap.style.margin = '0';
    createBar.append(inp, cbtn, cap);
    createBar.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const nm = inp.value.trim();
      if (!nm) return;
      cbtn.disabled = true;
      try {
        await api('/api/lists', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: nm }) });
        flash('List created');
        loadListsPanel();
      } catch { flash('Could not create list (limit reached?)'); cbtn.disabled = false; }
    });
    box.append(createBar);
    if (!lists.length) { box.append(el('p', 'muted', 'No custom lists yet. Create one above or tap Save on any drama.')); return; }
    const wrap = el('div', ''); wrap.style.cssText = 'display:grid;gap:.6rem;margin-top:.7rem';
    for (const l of lists) {
      const row = el('div', ''); row.style.cssText = 'border:1px solid rgba(255,255,255,.1);border-radius:12px;padding:.7rem;background:rgba(255,255,255,.04);display:grid;gap:.5rem';
      const head = el('div', ''); head.style.cssText = 'display:flex;align-items:center;gap:.6rem';
      const count = el('small', 'sub', String(Number(l.count) || 0) + ' items'); count.style.margin = '0';
      head.append(el('strong', '', String(l.name || 'List')), count);
      const actions = el('span', ''); actions.style.cssText = 'margin-left:auto;display:flex;gap:.4rem';
      const btnStyle = 'min-height:36px;padding:.3rem .7rem;border-radius:999px;border:1px solid rgba(255,255,255,.16);background:rgba(255,255,255,.05);color:inherit;font-size:.78rem;cursor:pointer';
      const renameBtn = el('button', '', 'Rename'); renameBtn.style.cssText = btnStyle;
      renameBtn.type = 'button';
      renameBtn.addEventListener('click', async () => {
        const name = window.prompt('List name', String(l.name || ''));
        if (!name || !name.trim()) return;
        try { await api('/api/lists/' + Number(l.id), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: name.trim() }) }); l.name = name.trim(); head.querySelector('strong').textContent = name.trim(); flash('List renamed'); }
        catch { flash('Could not rename the list.'); }
      });
      const delBtn = el('button', '', 'Delete'); delBtn.style.cssText = btnStyle;
      delBtn.type = 'button';
      delBtn.addEventListener('click', async () => {
        if (!window.confirm('Delete “' + String(l.name || '') + '”?')) return;
        try { await api('/api/lists/' + Number(l.id), { method: 'DELETE' }); row.remove(); flash('List deleted'); }
        catch { flash('Could not delete the list.'); }
      });
      actions.append(renameBtn, delBtn); head.append(actions); row.append(head);
      try {
        const d = await api('/api/lists/' + Number(l.id));
        const items = Array.isArray(d.items) ? d.items : [];
        if (items.length) {
          const chips = el('div', ''); chips.style.cssText = 'display:flex;flex-wrap:wrap;gap:.4rem';
          for (const id of items.filter((x) => /^[0-9]{5,25}$/.test(x))) {
            const a = el('a', '', 'Drama ' + id); a.style.cssText = 'padding:.3rem .6rem;border-radius:999px;background:rgba(254,44,85,.14);color:#ff9bae;text-decoration:none;font-size:.8rem';
            a.href = '/drama/' + encodeURIComponent(id); chips.append(a);
          }
          row.append(chips);
        }
      } catch {}
      wrap.append(row);
    }
    box.append(wrap);
  }

  const activateListTab = (which) => {
    document.querySelectorAll('.listtab').forEach((t) => {
      const on = (t.dataset.listtab || 'saved') === which;
      t.classList.toggle('active', on); t.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    const panels = { saved: 'savedPanel', history: 'historyPanel', likes: 'likesPanel', lists: 'listsPanel' };
    Object.entries(panels).forEach(([key, id]) => { const p = document.getElementById(id); if (p) p.hidden = key !== which; });
    if (which === 'history' && !loadedTabs.history) { loadedTabs.history = true; loadHistory(); }
    if (which === 'likes' && !loadedTabs.likes) { loadedTabs.likes = true; loadLikes(); }
    if (which === 'lists' && !loadedTabs.lists) { loadedTabs.lists = true; loadListsPanel(); }
  };
  const urlTab = new URLSearchParams(location.search).get('tab');
  if (['saved', 'history', 'likes', 'lists'].includes(urlTab)) activateListTab(urlTab);
  else if (location.hash === '#history') activateListTab('history');
  else if (location.hash === '#likes') activateListTab('likes');
  else if (location.hash === '#lists') activateListTab('lists');
  document.querySelectorAll('.listtab').forEach((tab) => tab.addEventListener('click', () => activateListTab(tab.dataset.listtab || 'saved')));

  const clearHistoryBtn = document.getElementById('clearHistoryBtn');
  if (clearHistoryBtn) clearHistoryBtn.addEventListener('click', async () => {
    if (!window.confirm('Clear your whole watch history? This cannot be undone.')) return;
    clearHistoryBtn.disabled = true;
    try {
      await api('/api/history', { method: 'DELETE' });
      const cont = document.querySelector('#historyPanel .tl-contsec');
      if (cont) cont.remove();
      loadedTabs.history = true;
      await loadHistory();
      flash('Watch history cleared.');
    } catch { clearHistoryBtn.disabled = false; flash('Could not clear history.'); }
  });

  const renameForm = document.getElementById('renameProfileForm');
  if (renameForm) renameForm.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const input = document.getElementById('renameProfileName');
    const kidsEl = document.getElementById('renameProfileKids');
    const status = document.getElementById('renameProfileStatus');
    const idEl = document.getElementById('renameProfileId');
    const id = Number(idEl && idEl.value);
    const name = input && input.value.trim();
    const kids = !!(kidsEl && kidsEl.checked);
    if (!id || !name) return;
    try {
      const res = await api('/api/profiles/update', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id, name, is_kids: kids }) });
      const savedName = (res.profile && res.profile.name) || name;
      const savedKids = !!(res.profile && res.profile.is_kids);
      if (status) status.textContent = 'Saved.';
      const tile = document.querySelector('[data-profile-id="' + id + '"]');
      if (tile) {
        tile.dataset.profileName = savedName;
        tile.dataset.profileKids = savedKids ? '1' : '0';
        const lbl = tile.querySelector('.profilename'); if (lbl) lbl.textContent = savedName;
        let tag = tile.querySelector('.tag');
        if (savedKids && !tag) {
          tag = document.createElement('span'); tag.className = 'tag'; tag.title = 'Kids profile'; tag.textContent = 'Kids';
          tile.insertBefore(tag, tile.querySelector('.profileedit'));
        } else if (!savedKids && tag) tag.remove();
      }
      const sheet = document.getElementById('renameSheet'); if (sheet) sheet.hidden = true;
    } catch { if (status) status.textContent = 'Could not save that profile.'; }
  });

  document.addEventListener('click', (ev) => {
    const like = ev.target.closest('.js-like');
    if (like) { ev.preventDefault(); toggleLike(like); return; }
    const saveBtn = ev.target.closest('.js-save');
    if (saveBtn) { ev.preventDefault(); openSave(saveBtn); return; }
  });
})();
