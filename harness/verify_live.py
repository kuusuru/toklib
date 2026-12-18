#!/usr/bin/env python3
"""Live smoke + audit against a real running toklib binary and real TikTok pages.

Usage: verify_live.py /path/to/toklib-binary [--skip-creator]
Prints one PASS/FAIL line per check and writes benchmarks/live-verify.json next to the project root.
"""
import gzip
import json
import os
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CSP = "default-src 'self'; media-src 'self' blob:; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'"
VIDEO_ID = "7106594312292453675"
RESULTS = []


def check(name, ok, detail=""):
    RESULTS.append({"check": name, "ok": bool(ok), "detail": str(detail)[:400]})
    print(f"{'PASS' if ok else 'FAIL'}  {name}  {str(detail)[:220]}")


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


def req(url, headers=None, timeout=40):
    r = urllib.request.Request(url, headers=headers or {})
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            return resp.status, dict(resp.headers), resp.read(), resp.geturl()
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read(), url


def main():
    binary = sys.argv[1]
    skip_creator = "--skip-creator" in sys.argv
    port = free_port()
    datadir = tempfile.mkdtemp(prefix="toklib-live-")
    env = dict(os.environ)
    env.update({"TOKLIB_ADDR": f"127.0.0.1:{port}", "TOKLIB_DATA_DIR": datadir, "TOKLIB_UPSTREAM_MIN_INTERVAL": "80ms"})
    t0 = time.time()
    proc = subprocess.Popen([binary], env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    base = f"http://127.0.0.1:{port}"
    try:
        for _ in range(200):
            try:
                if urllib.request.urlopen(base + "/", timeout=1).status == 200:
                    break
            except Exception:
                time.sleep(0.02)
        startup_ms = (time.time() - t0) * 1000
        check("cold start to first 200", startup_ms < 2000, f"{startup_ms:.0f} ms")

        st, h, body, _ = req(base + "/")
        check("home 200 + exact CSP", st == 200 and h.get("Content-Security-Policy") == CSP, f"status={st}")
        check("home has no external URL", all(x not in body.decode("utf-8", "replace").lower() for x in ["http://", "https://", "tiktokcdn", "bytedance"]), "")

        # shell gzip size
        assets = {}
        for path in ["/", "/static/app.css", "/static/app.js", "/manifest.webmanifest", "/sw.js"]:
            s, hh, b, _ = req(base + path)
            assets[path] = len(gzip.compress(b, 9))
        total_gz = sum(assets.values())
        check("app shell < 40 KB gzipped", total_gz < 40 * 1024, f"{total_gz} bytes {assets}")

        # PWA/audit headers across asset types
        st, h, man, _ = req(base + "/manifest.webmanifest")
        mj = json.loads(man)
        check("manifest standalone/portrait", st == 200 and mj.get("display") == "standalone" and mj.get("orientation") == "portrait" and len(mj.get("icons", [])) >= 2, f"icons={len(mj.get('icons', []))}")
        for ic in mj.get("icons", []):
            s, hh, b, _ = req(base + ic["src"])
            check(f"icon {ic['src']}", s == 200 and hh.get("Content-Type") == "image/png" and len(b) > 100, f"{len(b)} bytes")
        st, h, sw, _ = req(base + "/sw.js")
        swt = sw.decode()
        check("service worker bypasses /s/ and /api/", "/s/" in swt and "/api/" in swt and "caches.open" in swt, "shell cache only")
        st, h, css, _ = req(base + "/static/app.css")
        csst = css.decode()
        check("CSS scroll-snap/dvh/safe-area", all(x in csst for x in ["100dvh", "scroll-snap-type: y mandatory", "scroll-snap-stop: always", "env(safe-area-inset"]), "")
        st, h, js, _ = req(base + "/static/app.js")
        jst = js.decode()
        check("JS pool/prefetch/playsinline", all(x in jst for x in ["playsinline", "/api/prefetch/", "IntersectionObserver", "webkit-playsinline"]), "")

        # live TikTok video resolve (Tier 1 mobile)
        t1 = time.time()
        st, h, body, _ = req(base + f"/api/video/{VIDEO_ID}", timeout=60)
        resolve_ms = (time.time() - t1) * 1000
        ok = st == 200
        v = None
        if ok:
            try:
                v = json.loads(body)["video"]
            except Exception:
                ok = False
        check("live TikTok video resolves via mobile SSR", ok and v and v["id"] == VIDEO_ID, f"{resolve_ms:.0f} ms, status={st}")
        if v:
            check("API JSON uses only local routes", v["play"] == f"/s/v/{VIDEO_ID}" and v["cover"] == f"/s/c/{VIDEO_ID}" and "http" not in body.decode().lower(), f"handle=@{v['creator']['handle']}")
            t2 = time.time()
            st, h, body2, _ = req(base + f"/api/video/{VIDEO_ID}")
            cached_ms = (time.time() - t2) * 1000
            check("cached API TTFB < 50 ms", st == 200 and cached_ms < 50, f"{cached_ms:.1f} ms")
            st, h, page, _ = req(base + f"/resolve?url={VIDEO_ID}")
            html = page.decode("utf-8", "replace")
            check("server-rendered feed page has slide + CSP", st == 200 and f'data-id="{VIDEO_ID}"' in html and f'data-play="/s/v/{VIDEO_ID}"' in html and h.get("Content-Security-Policy") == CSP, "")
            check("feed HTML leaks no external URL", all(x not in html.lower() for x in ["http://", "https://", "tiktokcdn", "bytedance"]), "")

            # media proxy ranges
            media = base + f"/s/v/{VIDEO_ID}"
            st, h, b, _ = req(media, {"Range": "bytes=0-1"}, timeout=40)
            check("live media Range bytes=0-1 -> 206", st == 206 and len(b) == 2 and h.get("Content-Range", "").startswith("bytes 0-1/") and h.get("Content-Type") == "video/mp4" and h.get("Accept-Ranges") == "bytes" and h.get("Content-Length") == "2", f"status={st} cr={h.get('Content-Range')} ct={h.get('Content-Type')} len={len(b)}")
            total = int(h.get("Content-Range", "/0").split("/")[-1]) if "Content-Range" in h else 0
            st, h, b, _ = req(media, {"Range": "bytes=0-99999"}, timeout=40)
            check("live media Range bytes=0-99999 -> 206", st == 206 and len(b) == 100000 and h.get("Content-Length") == "100000", f"len={len(b)} cr={h.get('Content-Range')}")
            st, h, b, _ = req(media, {"Range": "bytes=-500"}, timeout=40)
            check("live media suffix range bytes=-500 -> 206", st == 206 and len(b) == 500, f"cr={h.get('Content-Range')}")
            st, h, b, _ = req(media, {"Range": "bytes=999999999-"}, timeout=40)
            check("live media out-of-bounds -> 416", st == 416 and (h.get("Content-Range", "").startswith("bytes */") or total == 0), f"status={st} cr={h.get('Content-Range')}")
            st, h, b, _ = req(media, {"Range": "bytes=0-1,5-9"}, timeout=40)
            check("live multi-range ignored -> full 200", st == 200 and len(b) == total and total > 0, f"status={st} len={len(b)} total={total}")
            st, h, b, _ = req(base + f"/s/c/{VIDEO_ID}", timeout=40)
            check("live cover image proxied", st == 200 and h.get("Content-Type", "").startswith("image/") and len(b) > 1000, f"{len(b)} bytes {h.get('Content-Type')}")

        # library write/read
        data = json.dumps({"video_id": VIDEO_ID, "handle": "tiktok", "caption": "frogs http://evil.example/x", "cover": f"/s/c/{VIDEO_ID}", "position_ms": 4300, "duration_ms": 24000}).encode()
        r = urllib.request.Request(base + "/api/progress", data=data, headers={"Content-Type": "application/json"}, method="POST")
        st = urllib.request.urlopen(r, timeout=10).status
        st, h, body, _ = req(base + "/api/library")
        lib = json.loads(body)
        check("progress saved + caption URL stripped", st == 200 and lib["continue"][0]["position_ms"] == 4300 and "http" not in lib["continue"][0]["caption"], f"status={st}")

        # live desktop witness: TikTok may answer this IP with an HTTP 200 WAF challenge or, intermittently,
        # a valid SSR page; both are legitimate inputs for the soft-block classifier (proven on the fixture).
        try:
            r = urllib.request.Request("https://www.tiktok.com/", headers={"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"})
            with urllib.request.urlopen(r, timeout=20) as resp:
                waf_status, waf_body = resp.status, resp.read().decode("utf-8", "replace")
            is_challenge = "Please wait" in waf_body or "wafchallengeid" in waf_body
            is_ssr = "__UNIVERSAL_DATA_FOR_REHYDRATION__" in waf_body
            kind = "HTTP 200 WAF challenge" if is_challenge else ("valid SSR page" if is_ssr else "unclassified")
            check("desktop www.tiktok.com witness (challenge or SSR, never crash)", waf_status == 200 and (is_challenge or is_ssr), f"status={waf_status} bytes={len(waf_body)} kind={kind}")
        except Exception as e:
            check("desktop www.tiktok.com witness (challenge or SSR, never crash)", False, str(e)[:120])

        if not skip_creator:
            t3 = time.time()
            st, h, body, _ = req(base + "/resolve?url=%40tiktok", timeout=60)
            creator_ms = (time.time() - t3) * 1000
            html = body.decode("utf-8", "replace")
            note = "feed unavailable" in html.lower()
            check("live creator @tiktok resolves profile header", st == 200 and ("tiktok" in html.lower()), f"{creator_ms:.0f} ms; signed item feed unavailable note={note}")

        # memory after live work
        try:
            with open(f"/proc/{proc.pid}/status") as f:
                mem = {k.strip(): v.strip() for k, v in (line.split(":", 1) for line in f if ":" in line)}
            rss_kb = int(mem.get("VmRSS", "0 kB").split()[0])
            hwm_kb = int(mem.get("VmHWM", "0 kB").split()[0])
            check("steady-state RSS < 50 MB", rss_kb < 50 * 1024, f"VmRSS={rss_kb/1024:.1f} MB VmHWM={hwm_kb/1024:.1f} MB")
        except Exception as e:
            rss_kb = 0
            check("steady-state RSS < 50 MB", False, str(e)[:120])

        summary = {"binary": binary, "binary_bytes": os.path.getsize(binary), "startup_ms": round(startup_ms, 1), "shell_gzip_bytes": total_gz, "resolve_ms": round(resolve_ms, 1) if "resolve_ms" in locals() else None, "rss_mb": round(rss_kb / 1024, 1) if rss_kb else None, "results": RESULTS}
        os.makedirs(os.path.join(ROOT, "benchmarks"), exist_ok=True)
        with open(os.path.join(ROOT, "benchmarks", "live-verify.json"), "w") as f:
            json.dump(summary, f, indent=2)
        fails = [r for r in RESULTS if not r["ok"]]
        print(f"\n{len(RESULTS)-len(fails)}/{len(RESULTS)} passed, {len(fails)} failed")
        return 1 if fails else 0
    finally:
        proc.send_signal(signal.SIGTERM)
        try:
            proc.wait(timeout=5)
        except Exception:
            proc.kill()


if __name__ == "__main__":
    sys.exit(main())
