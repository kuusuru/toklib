import React, { useEffect, useRef, useState } from 'react';
import * as Dialog from '@radix-ui/react-dialog';
import { apiJSON, cx } from '../lib.js';

// Real catalog search over /api/catalog/search (SQLite rows collected from TikTok). No demo data.
export function SearchDialog({ open, onOpenChange }) {
  const [query, setQuery] = useState('');
  const [rows, setRows] = useState(null);
  const [total, setTotal] = useState(0);
  const [nextOffset, setNextOffset] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const inputRef = useRef(null);
  const reqId = useRef(0);

  async function load(q, offset, append) {
    const id = ++reqId.current;
    setLoading(true);
    setFailed(false);
    try {
      const data = await apiJSON('/api/catalog/search?q=' + encodeURIComponent(q) + '&limit=12&offset=' + encodeURIComponent(offset));
      if (id !== reqId.current) return;
      const items = Array.isArray(data.items) ? data.items : [];
      setRows((old) => (append && Array.isArray(old) ? old.concat(items) : items));
      setTotal(Number(data.total) || 0);
      setNextOffset(Number(data.next_offset) || 0);
      setHasMore(!!data.has_more);
    } catch {
      if (id === reqId.current) setFailed(true);
    } finally {
      if (id === reqId.current) setLoading(false);
    }
  }

  useEffect(() => {
    if (!open) {
      setQuery('');
      setRows(null);
      setTotal(0);
      setHasMore(false);
      setNextOffset(0);
      setFailed(false);
      reqId.current++;
      return undefined;
    }
    const timer = setTimeout(() => inputRef.current && inputRef.current.focus(), 30);
    return () => clearTimeout(timer);
  }, [open]);

  useEffect(() => {
    const q = query.trim();
    if (!open) return undefined;
    if (!q) {
      reqId.current++;
      setRows(null);
      setTotal(0);
      setHasMore(false);
      setFailed(false);
      return undefined;
    }
    const timer = setTimeout(() => load(q, 0, false), 220);
    return () => clearTimeout(timer);
  }, [query, open]);

  const items = Array.isArray(rows) ? rows : [];

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/70 backdrop-blur-sm" />
        <Dialog.Content className="fixed left-1/2 top-1/2 z-50 w-[min(94vw,42rem)] -translate-x-1/2 -translate-y-1/2 overflow-hidden rounded-2xl border border-border bg-popover shadow-2xl">
          <Dialog.Title className="sr-only">Search dramas</Dialog.Title>
          <Dialog.Description className="sr-only">Search the live TikTok drama catalog by title.</Dialog.Description>
          <div className="relative border-b border-border p-3">
            <span aria-hidden="true" className="absolute left-6 top-1/2 -translate-y-1/2 text-muted-foreground">⌕</span>
            <input
              ref={inputRef}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              type="search"
              placeholder="Search dramas..."
              aria-label="Search dramas"
              className="h-11 w-full rounded-xl border-0 bg-muted/40 pl-10 pr-3 text-base outline-none focus-visible:ring-1 focus-visible:ring-primary"
            />
          </div>
          <div className="max-h-[60dvh] overflow-y-auto p-3">
            {loading && items.length === 0 ? <p className="py-10 text-center text-sm text-muted-foreground">Searching the catalog…</p> : null}
            {failed && items.length === 0 ? <p className="py-10 text-center text-sm text-rose-300">Search is unavailable right now. Try again.</p> : null}
            {query.trim() && !loading && !failed && items.length === 0 ? <p className="py-10 text-center text-sm text-muted-foreground">No catalog drama matches “{query.trim()}”.</p> : null}
            {!query.trim() ? <p className="py-10 text-center text-sm text-muted-foreground">Find a drama by title.</p> : null}
            <div className="grid grid-cols-1 gap-1">
              {items.map((it, i) => (
                <a key={it.id} href={it.href || '/drama/' + it.id} onClick={() => onOpenChange(false)} className="group flex items-center gap-3 rounded-xl p-2 no-underline transition-colors hover:bg-muted/50">
                  <span className={cx('relative h-16 w-11 flex-none overflow-hidden rounded-md border border-white/10 bg-card')}>
                    {it.cover ? <img src={it.cover} alt="" loading="lazy" className="h-full w-full object-cover" /> : <span aria-hidden="true" className="absolute inset-0 grid place-items-center text-white/40">▶</span>}
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-bold group-hover:text-primary">{it.title}</span>
                    <span className="block truncate text-xs text-muted-foreground">{[it.ep_label, it.views_label].filter(Boolean).join(' · ')}</span>
                  </span>
                </a>
              ))}
            </div>
            {hasMore ? (
              <button type="button" disabled={loading} onClick={() => load(query.trim(), nextOffset, true)} className="mx-auto mt-3 block rounded-full border border-white/15 bg-white/5 px-4 py-1.5 text-xs font-semibold disabled:opacity-50">
                {loading ? 'Loading…' : 'Load more (' + (total - items.length) + ' more)'}
              </button>
            ) : null}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
