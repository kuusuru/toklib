// Small shared helpers for the TokLib hub. No template data, no placeholder catalog.
export async function apiJSON(path, opts) {
  const res = await fetch(path, Object.assign({ headers: { accept: 'application/json' } }, opts || {}));
  if (!res.ok) throw new Error('request failed (' + res.status + ')');
  return res.json();
}

export function coverPlaceholderClass(i) {
  const styles = ['from-rose-900/60 to-fuchsia-950/80', 'from-teal-900/50 to-slate-950/80', 'from-amber-900/40 to-rose-950/80', 'from-violet-900/50 to-slate-950/80', 'from-red-900/50 to-neutral-950/80', 'from-cyan-900/40 to-indigo-950/80'];
  return styles[Math.abs(Number(i) || 0) % styles.length];
}

export function cx(...parts) {
  return parts.filter(Boolean).join(' ');
}

// Real-only label helpers: a badge is rendered only when TikTok returned the field.
export function labelsOf(item) {
  const out = [];
  if (item.label_hot) out.push(['HOT', 'bg-primary text-primary-foreground']);
  if (item.label_new) out.push(['NEW', 'bg-accent text-accent-foreground']);
  if (item.is_limited_free) out.push(['LIMITED FREE', 'border border-amber-300/40 bg-amber-300/10 text-amber-200']);
  return out;
}
