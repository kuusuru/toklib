// Small shared helpers for the TokLib hub. No template data, no placeholder catalog.
// Profile cookie contract (server reads it in viewerForUser): numeric id,
// Path=/, SameSite=Lax, 1 year, Secure only on https.
const profileCookieSuffix = () => '; Path=/; SameSite=Lax' + (typeof location !== 'undefined' && location.protocol === 'https:' ? '; Secure' : '');

export function setProfileCookie(id) {
  if (!id) { clearProfileCookie(); return; }
  try { document.cookie = 'toklib_profile=' + encodeURIComponent(id) + '; Max-Age=' + (365 * 24 * 60 * 60) + profileCookieSuffix(); } catch (e) {}
}

export function clearProfileCookie() {
  try { document.cookie = 'toklib_profile=; Max-Age=0' + profileCookieSuffix(); } catch (e) {}
}

export async function apiJSON(path, opts) {
  const headers = Object.assign({}, (opts && opts.headers) || {});
  let picked = null;
  try { picked = localStorage.getItem('toklibProfile'); } catch (e) {}
  if (picked) {
    headers['X-Profile-Id'] = picked;
    setProfileCookie(picked);
  }
  const res = await fetch(path, Object.assign({ headers: Object.assign({ accept: 'application/json' }, headers) }, opts || {}));
  if (!res.ok) throw new Error('request failed (' + res.status + ')');
  return res.json();
}

export function coverPlaceholderClass(i) {
  const styles = ['from-rose-900/60 to-fuchsia-950/80', 'from-rose-950/70 to-neutral-900/80', 'from-red-900/40 to-rose-950/80', 'from-fuchsia-950/60 to-neutral-950/80', 'from-red-900/50 to-neutral-950/80', 'from-rose-800/40 to-neutral-950/80'];
  return styles[Math.abs(Number(i) || 0) % styles.length];
}

// Install prompt visibility: shown only on Home, signed in with a profile selected,
// after watching at least 3 distinct episodes, when not standalone/installed, when
// the browser can install (deferred prompt or iOS Share steps), and outside the
// 14-day cooldown after dismiss or install.
export const INSTALL_COOLDOWN_MS = 14 * 24 * 60 * 60 * 1000;
export const INSTALL_MIN_EPISODES = 3;

export function installPromptMode({ standalone, installed, platform, promptAvailable } = {}) {
  if (standalone || installed) return 'none';
  if (platform === 'ios') return 'ios';
  if (promptAvailable) return 'native';
  return 'none';
}

export function installPromptVisible({
  standalone,
  installed,
  path,
  signedIn,
  profileSelected,
  episodesWatched,
  mode,
  dismissedAt,
  now,
} = {}) {
  if (standalone || installed) return false;
  if (path !== '/') return false;
  if (!signedIn || !profileSelected) return false;
  if ((Number(episodesWatched) || 0) < INSTALL_MIN_EPISODES) return false;
  if (mode === 'none') return false;
  const at = Number(dismissedAt) || 0;
  if (at && (Number(now) || Date.now()) - at < INSTALL_COOLDOWN_MS) return false;
  return true;
}

// Width-variant cover URL: /s/{kind}/{id} -> /s/{kind}/{id}?w=N (backend allowlist
// 96/240/320/480/720/1080; missing/unknown w falls back to the full-size bytes).
export function withWidth(url, w) {
  if (!url || !w) return url;
  return url + (url.includes('?') ? '&' : '?') + 'w=' + w;
}

export function coverSrcset(url, widths) {
  if (!url || !widths || !widths.length) return undefined;
  return widths.map((w) => withWidth(url, w) + ' ' + w + 'w').join(', ');
}

export function cx(...parts) {
  return parts.filter(Boolean).join(' ');
}

export function initialsOf(title) {
  const words = String(title || 'Drama').trim().split(/\s+/).filter(Boolean).slice(0, 2);
  const out = words.map((w) => w.charAt(0)).join('').toUpperCase();
  return out || 'TL';
}

// Real-only label helpers: a badge is rendered only when TikTok returned the field.
export function labelsOf(item) {
  const out = [];
  if (item.label_hot) out.push(['HOT', 'bg-primary text-primary-foreground']);
  if (item.label_new) out.push(['NEW', 'bg-primary text-primary-foreground']);
  if (item.is_limited_free) out.push(['LIMITED FREE', 'border border-white/25 bg-white/10 text-white/85']);
  return out;
}

// Featured / seasonal shelf from /api/home. The backend sends one
// { name, slug, items } object; an array or the older featured_shelf/seasonal
// keys are accepted too. Items without an id are dropped and duplicates are
// removed, and an empty result is null, so the hub never renders an empty rail.
export function featuredShelfOf(data) {
  const raw = data && (data.featured_shelf || data.featured || data.seasonal);
  if (!raw) return null;
  const isList = Array.isArray(raw);
  const list = isList ? raw : Array.isArray(raw.items) ? raw.items : Array.isArray(raw.dramas) ? raw.dramas : [];
  const seen = new Set();
  const items = list.filter((it) => {
    const id = it && String(it.id || '');
    if (!id || seen.has(id)) return false;
    seen.add(id);
    return true;
  });
  if (!items.length) return null;
  const slug = isList ? '' : String(raw.slug || '');
  const genres = data && Array.isArray(data.genres) ? data.genres : [];
  const genreName = slug ? ((genres.find((g) => g && g.slug === slug) || {}).name || '') : '';
  const label = (isList ? '' : String(raw.label || raw.name || '')) || genreName || 'Featured';
  const subtitle = genreName && genreName.toLowerCase() !== label.toLowerCase() ? genreName : 'Featured';
  return { label, subtitle, slug, items };
}
