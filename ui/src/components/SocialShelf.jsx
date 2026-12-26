import React, { useEffect, useState } from 'react';
import { apiJSON } from '../lib.js';
import { SOCIAL } from '../social.js';
import { SectionHead } from './SectionRow.jsx';

// "Your social" shelf on Home: liked-drama count + custom lists from the real
// /api/likes and /api/lists shapes. Renders nothing when signed out (401) or
// when there is nothing to show, so first paint never waits on it.
export function SocialShelf() {
  const [state, setState] = useState({ status: 'idle', likes: 0, lists: [] });

  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const [likesRes, listsRes] = await Promise.all([apiJSON(SOCIAL.likes), apiJSON(SOCIAL.lists)]);
        if (!alive) return;
        const likes = Array.isArray(likesRes && likesRes.items) ? likesRes.items.length : 0;
        const lists = Array.isArray(listsRes && listsRes.lists) ? listsRes.lists : [];
        setState({ status: 'ready', likes, lists });
      } catch {
        if (alive) setState({ status: 'empty', likes: 0, lists: [] });
      }
    })();
    return () => { alive = false; };
  }, []);

  if (state.status !== 'ready' || (state.likes === 0 && state.lists.length === 0)) return null;
  return (
    <section aria-labelledby="social-heading">
      <SectionHead title="Your social" subtitle="Likes and custom lists" href="/mylist" icon="heart" id="social-heading" />
      <div className="flex flex-wrap gap-2">
        {state.likes > 0 ? (
          <a href="/mylist" className="inline-flex min-h-11 items-center rounded-full border border-white/10 bg-white/[.06] px-3 text-xs font-semibold no-underline hover:bg-white/10">
            ♥ {state.likes} liked {state.likes === 1 ? 'drama' : 'dramas'}
          </a>
        ) : null}
        {state.lists.slice(0, 8).map((l) => (
          <a key={l.id} href="/mylist" className="inline-flex min-h-11 items-center rounded-full border border-white/10 bg-white/[.06] px-3 text-xs font-semibold no-underline hover:bg-white/10">
            ☰ {l.name} · {Number(l.count) || 0} items
          </a>
        ))}
      </div>
    </section>
  );
}
