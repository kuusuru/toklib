# TokLib UI (drama hub)

React 19 + Tailwind + Radix UI primitives, adapted from the archived SnapReels web UI patterns (`../templates/snapreels/web`). It is compiled once by `build.mjs` (esbuild + Tailwind CLI) into static assets under `../src/web/hub/`, which the Go server embeds and serves with content-versioned URLs, ETags and the existing service-worker cache versioning. No Next.js SSR, MongoDB, Firebase, payment, ad or AI runtime is used.

## Build

```bash
cd ui
npm install
npm run build
```

Output: `../src/web/hub/hub.css`, `../src/web/hub/hub.js`, `../src/web/hub/build-manifest.json`. The Go `shellVersion` hash covers these files, so `hub.js?v=<hash>` changes on every UI edit.

## M1 scope

- Main `/` is a drama discovery hub rendered by Go (`index` template) with a React island (`#toklib-root`) that reads `/api/home`.
- Sections: featured hero carousel, What's Hot ranked with real HOT/NEW badges only when TikTok returns them, Categories, New dramas, theme shelves, live catalog coverage stats, and a search dialog backed by `/api/catalog/search`.
- Navigation keeps For You (`/for-you`), Discover (`/discover`), My List (`/mylist`) and Account (`/login`) available.
- Only real TikTok catalog data is shown. Template dramas, ratings, years, VIP/coins, demo users and placeholder images are not included.

## Styling

`tailwind.config.js` and `src/styles.css` carry the dark Tailwind theme tokens adapted from SnapReels (`hsl(var(--background))`, rose primary, card/muted/border tokens) with TokLib branding.
