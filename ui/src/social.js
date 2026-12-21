// Pure helpers for the social endpoints (src/social.go): likes, custom lists, history.
// Kept free of React/DOM so the node tests exercise exactly what the hub ships.
export const SOCIAL = {
  likes: '/api/likes',
  like: '/api/like',
  lists: '/api/lists',
  history: '/api/history',
  renameProfile: '/api/profiles/rename',
};

export function socialListsUrl(listId) {
  return `${SOCIAL.lists}/${encodeURIComponent(String(listId))}`;
}
export function socialListItemsUrl(listId) {
  return `${socialListsUrl(listId)}/items`;
}
export function socialListItemUrl(listId, dramaId) {
  return `${socialListItemsUrl(listId)}/${encodeURIComponent(String(dramaId))}`;
}

export function isWatchLater(name) {
  return String(name || '').trim().toLowerCase() === 'watch later';
}

export function findWatchLater(lists) {
  return (Array.isArray(lists) ? lists : []).find((l) => isWatchLater(l && l.name)) || null;
}

export function likeToggle(liked) {
  return liked ? { liked: false } : { liked: true };
}

// A list is "in" when the drama id is a member of the list's item set.
export function isInList(items, dramaId) {
  return Array.isArray(items) && items.includes(String(dramaId));
}

// History entries: series links when series_id is a series key, otherwise resolve by video id.
export function historyHref(entry) {
  const e = entry || {};
  if (/^s_[a-f0-9]{10}$/.test(String(e.series_id || ''))) return `/series/${encodeURIComponent(e.series_id)}`;
  if (/^[0-9]{5,25}$/.test(String(e.video_id || ''))) return `/resolve?url=${encodeURIComponent(e.video_id)}`;
  return '/';
}

export function historyProgress(entry) {
  const e = entry || {};
  if (!(Number(e.duration_ms) > 0) || !(Number(e.position_ms) > 0)) return null;
  return Math.min(1, Math.max(0, Number(e.position_ms) / Number(e.duration_ms)));
}
