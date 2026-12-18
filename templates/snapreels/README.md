# SnapReels template archive (private reference)

Archived 17 Dec 2026 under `Shared/projects/toklib/templates/` for the TokLib drama-app pivot. This directory is **not** in `src/web`, is **not** embedded in the Go binary, and is **not** served by TokLib.

Source: `Shared/Transfers/512402d4-b08f-42ad-89e0-7fcd8a699274/codecanyon-63839538-snapreels-short-drama-streaming-saas-script-with-android-app.zip`.

## What is here

- `web/` — the React 19 / Next.js 15 / Tailwind / Radix web UI source, kept as design/component reference for TokLib's adapted `ui/` app. TokLib does **not** run Next.js SSR, MongoDB, Firebase, or any payment service.
- `android/` — native Android Kotlin Jetpack Compose source tree, kept intact for future reference. No Android build is configured, run, or shipped in M1.
- `Documentation/` and `changelog.txt` — original template docs, reference only.

## Adaptation and stripping notes

- TokLib's live web app is the Go + SQLite service in `src/` plus the compiled React/Tailwind/Radix hub built from `ui/` into content-versioned static assets embedded by Go.
- SnapReels' UI patterns adapted in M1: dark `#09070b`/rose `#fe2c55` Tailwind theme tokens, hero carousel, ranked drama cards, header/nav, search dialog and Radix primitives. Branding, copy, data and APIs are TokLib's own.
- All template catalog data, demo users, seed placeholder images, reviews, ratings, years, VIP/coin/reward/wallet/payment/AdMob/third-party AI code and payment-logo assets are inactive and excluded from TokLib. They are not compiled, loaded or served.
- Removed from this archive: `.env.example`, template payment/reward/wallet/coins API and admin pages, AI flows, demo-mode/placeholder catalog files, payment logos, nested `code.zip` / `Android App.zip` duplicates, `debug.keystore`, `app/google-services.json`, and hardcoded third-party config keys. `android/app/src/main/java/com/example/data/AppConfig.kt` keeps a placeholder `API_KEY` only.
- No SnapReels template drama title, rating, release year, language/VIP badge, demo user or stat appears in the live TokLib UI. TokLib only renders real data returned by TikTok through its signed-in collector.
- No payment, ad, AI or Firebase/MongoDB runtime is installed, configured or invoked by TokLib.
