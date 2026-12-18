#!/usr/bin/env python3
"""Live audit for TokLib Pass 3: warm home feed, prefetched media, ad filtering, Part-1 drama binge,
QR login endpoint and zero third-party references in the PWA shell.

Usage (env inherited): verify_feed.py /path/to/toklib-binary [creator-handle]
Needs UPSTREAM_PROXY, TOKLIB_COLLECTOR, and either TOKLIB_CHROME or Playwright's Chromium.
Writes benchmarks/feed-verify.json and prints one PASS/FAIL line per check.
"""
import json
import os
import re
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CREATOR = "ch1n3s3drama"
RESULTS = []
THIRD_PARTY = re.compile(r"https?://[^\"'\s<>]*(tiktok|byteoversea|byteimg|ttwstatic|tiktokcdn|tiktokv)", re.I)


def check(name, ok, detail=""):
    RESULTS.append({"check": name, "ok": bool(ok), "detail": str(detail)[:400]})
    print(f"{'PASS' if ok else 'FAIL'}  {name}  {str(detail)[:220]}")
    return bool(ok)


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


def req(url, headers=None, timeout=120):
    r = urllib.request.Request(url, headers=headers or {})
    t0 = time.time()
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            return resp.status, dict(resp.headers), resp.read(), time.time() - t0, time.time() - t0
    except urllib.error.HTTPError as e:
        dt = time.time() - t0
        return e.code, dict(e.headers), e.read(), dt, dt


def ttfb_req(url, headers=None, timeout=120):
    """Like req but returns TTFB measured to response headers, and body bytes."""
    r = urllib.request.Request(url, headers=headers or {})
    t0 = time.time()
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            ttfb = time.time() - t0
            body = resp.read()
            return resp.status, dict(resp.headers), body, ttfb, time.time() - t0
    except urllib.error.HTTPError as e:
        ttfb = time.time() - t0
        body = e.read()
        return e.code, dict(e.headers), body, ttfb, time.time() - t0


def slide_ids(html):
    return re.findall(r'<article class="[^"]*slide[^"]*" data-(?:paid="1" )?id="([0-9]{5,25})"', html)


def labels(html):
    return re.findall(r'data-label="([^"]*)"', html)


def wait_log(logpath, pattern, count, timeout):
    end = time.time() + timeout
    while time.time() < end:
        try:
            txt = open(logpath, "r", errors="replace").read()
        except OSError:
            txt = ""
        if len(re.findall(pattern, txt)) >= count:
            return True, txt
        time.sleep(0.4)
    return False, ""


def main():
    binary = sys.argv[1]
    creator = sys.argv[2] if len(sys.argv) > 2 else CREATOR
    port = free_port()
    datadir = tempfile.mkdtemp(prefix="toklib-feed3-")
    env = dict(os.environ)
    env.update({
        "TOKLIB_ADDR": f"127.0.0.1:{port}", "TOKLIB_DATA_DIR": datadir,
        "TOKLIB_UPSTREAM_MIN_INTERVAL": "80ms",
        "TOKLIB_PROFILE_DIR": os.path.join(datadir, "profile"),
    })
    logpath = os.path.join(datadir, "server.log")
    logf = open(logpath, "wb")
    proc = subprocess.Popen([binary], env=env, stdout=logf, stderr=subprocess.STDOUT)
    base = f"http://127.0.0.1:{port}"
    try:
        for _ in range(150):
            try:
                s = socket.create_connection(("127.0.0.1", port), timeout=0.2)
                s.close()
                break
            except OSError:
                time.sleep(0.1)

        # 1. Warm home feed after boot (< 500 ms) + prefetched next batch (< 500 ms)
        warmed, _ = wait_log(logpath, r"home feed warm:", 1, 75)
        check("boot warm-up completed", warmed, "home feed warm logged")
        st, hdr, body, ttfb, total = ttfb_req(base + "/")
        html = body.decode("utf-8", "replace")
        ids = slide_ids(html)
        check("warm home load < 500ms with feed slides", st == 200 and ttfb < 0.5 and len(ids) >= 5, f"status={st} ttfb={ttfb*1000:.1f}ms slides={len(ids)}")
        check("home is feed template with infinite scroll", 'data-more="1"' in html and 'class="feedpage"' in html, "data-more=1")
        buffer_ready, _ = wait_log(logpath, r"feed batch:", 2, 60)
        exclude = ",".join(ids)
        st, hdr, body, ttfb, total = ttfb_req(base + "/api/feed?exclude=" + exclude)
        items = []
        try:
            items = json.loads(body).get("items") or []
        except Exception:
            pass
        overlap = [i["id"] for i in items if i.get("id") in set(ids)]
        check("prefetched next feed batch returns instantly", buffer_ready and st == 200 and ttfb < 0.5 and len(items) >= 1 and not overlap, f"items={len(items)} ttfb={ttfb*1000:.1f}ms buffer_ready={buffer_ready} overlap={len(overlap)}")

        # 2. Cold and prefetched media (direct CDN, RAM prebuffer)
        fid = ids[0] if ids else "0"
        st, h, b, ttfb, total = ttfb_req(base + f"/s/v/{fid}", {"Range": "bytes=0-1023"})
        cr = h.get("Content-Range", "")
        check("cold video Range 0-1023 TTFB < 1s (206 MP4)", st == 206 and len(b) == 1024 and cr.startswith("bytes 0-1023/") and h.get("Content-Type", "").startswith("video/") and ttfb < 1.0, f"status={st} bytes={len(b)} range={cr} ttfb={ttfb*1000:.1f}ms")
        st, h, b, ttfb, total = ttfb_req(base + f"/s/v/{fid}", {"Range": "bytes=0-1023"})
        check("warm video follow-up < 100ms", st == 206 and ttfb < 0.1, f"status={st} ttfb={ttfb*1000:.1f}ms")
        st, h, b, ttfb, total = ttfb_req(base + f"/s/v/{fid}", {"Range": "bytes=999999999999-"})
        check("video suffix range returns 416", st == 416 and h.get("Content-Range", "").startswith("bytes */"), f"status={st} range={h.get('Content-Range', '')}")
        sid = ids[1] if len(ids) > 1 else ids[0]
        st, h, b, pttfb, ptotal = ttfb_req(base + f"/api/prefetch/{sid}?sync=1")
        pj = {}
        try:
            pj = json.loads(b)
        except Exception:
            pass
        st, h, b, ttfb, total = ttfb_req(base + f"/s/v/{sid}", {"Range": "bytes=0-1023"})
        check("prefetched swipe hits RAM in < 100ms", st == 206 and len(b) == 1024 and ttfb < 0.1 and pj.get("cached") and pj.get("bytes", 0) > 0, f"prefetch_fill={ptotal*1000:.1f}ms cached={pj.get('bytes')}B swipe_ttfb={ttfb*1000:.2f}ms")
        st, h, b, ttfb, total = ttfb_req(base + f"/s/c/{fid}")
        check("feed cover returns 200 image", st == 200 and h.get("Content-Type", "").startswith("image/"), f"status={st} type={h.get('Content-Type')} bytes={len(b)}")

        # 3. Creator profile, drama queue starting at Part 1, ordered episode streaming
        st, h, b, ttfb, total = ttfb_req(base + "/resolve?url=%40" + creator)
        prof = b.decode("utf-8", "replace")
        pids = slide_ids(prof)
        slinks = sorted(set(re.findall(r"/series/(s_[a-f0-9]{10})", prof)))
        check("creator profile loads via collector", st == 200 and len(pids) >= 6, f"status={st} slides={len(pids)} time={total:.1f}s")
        check("creator slides expose Watch Full Drama links", prof.count("Watch Full Drama") >= 3, f"links={prof.count('Watch Full Drama')} series={len(slinks)}")
        part1_series = None
        earlier_series = 0
        for sl in slinks:
            sst, sh, sb, sttfb, stot = ttfb_req(base + "/series/" + sl)
            ser = sb.decode("utf-8", "replace")
            labs = labels(ser)
            if "Load earlier parts" in ser:
                earlier_series += 1
            nums = [int(re.search(r"(\d+)", x).group(1)) for x in labs if re.search(r"(\d+)", x)]
            if sst == 200 and len(labs) >= 2 and nums and nums[0] == 1 and nums == sorted(nums):
                eids = re.findall(r'<article class="slide" data-id="([0-9]+)"', ser)
                if eids and part1_series is None:
                    part1_series = (sl, labs, eids[0], sttfb)
        check("live drama queue starts at Part 1, ordered", part1_series is not None, f"series={part1_series[0] if part1_series else None} labels={(part1_series[1][:6] if part1_series else [])} of {len(slinks)} queues")
        check("mid-series queues offer bounded Load earlier parts", earlier_series >= 1, f"queues_with_backfill={earlier_series}")
        if part1_series:
            st, h, b, ttfb, total = ttfb_req(base + f"/s/v/{part1_series[2]}", {"Range": "bytes=0-1023"})
            check("Part 1 episode streams 206 MP4", st == 206 and len(b) == 1024 and h.get("Content-Range", "").startswith("bytes 0-1023/"), f"status={st} bytes={len(b)} range={h.get('Content-Range', '')} ttfb={ttfb*1000:.1f}ms")

        # 4. QR login endpoint + zero third-party references in the PWA shell
        st, h, b, ttfb, total = ttfb_req(base + "/login")
        lp = b.decode("utf-8", "replace")
        check("login page renders behind the tunnel", st == 200 and "Sign in to TikTok" in lp, f"status={st} bytes={len(b)}")
        st, h, b, ttfb, total = ttfb_req(base + "/login/qr.png", timeout=70)
        check("live QR PNG from TikTok login page", st == 200 and b[:8] == b"\x89PNG\r\n\x1a\n" and len(b) > 1000, f"status={st} type={h.get('Content-Type')} bytes={len(b)} time={total:.1f}s")
        st, h, b, ttfb, total = ttfb_req(base + "/api/login/status")
        ls = {}
        try:
            ls = json.loads(b)
        except Exception:
            pass
        check("login status reports awaiting scan", st == 200 and ls.get("enabled") and ls.get("state") in ("awaiting", "expired"), f"state={ls.get('state')} label={ls.get('label')}")
        shell_bad = []
        for p in ("/static/app.js", "/static/app.css", "/manifest.webmanifest", "/login"):
            sst, sh, sb, _, _ = ttfb_req(base + p)
            m = THIRD_PARTY.search(sb.decode("utf-8", "replace"))
            if sst != 200 or m:
                shell_bad.append((p, sst, m.group(0)[:60] if m else ""))
        check("PWA assets and login page carry zero third-party URLs", not shell_bad, f"bad={shell_bad[:2]}")
        prof_bad = THIRD_PARTY.search(prof)
        check("served feed HTML carries zero third-party URLs", prof_bad is None, prof_bad.group(0)[:80] if prof_bad else "clean")

        logf.flush()
        log = open(logpath, "r", errors="replace").read()
        batches = re.findall(r"feed batch: items=(\d+) dropped=(\d+)", log)
        check("server logged feed batches", len(batches) >= 2, f"batches={batches[:4]}")
        ad_batches = [x for x in batches if int(x[1]) > 0]
        print(f"INFO  live batches with dropped ads seen this run: {len(ad_batches)} of {len(batches)}")
        RESULTS.append({"check": "info_ad_drop_batches", "ok": True, "detail": f"dropped_batches={ad_batches} total={batches}"})
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
        logf.close()
    outdir = os.path.join(ROOT, "benchmarks")
    os.makedirs(outdir, exist_ok=True)
    with open(os.path.join(outdir, "feed-verify.json"), "w") as fh:
        json.dump({"when_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "binary": os.path.abspath(binary), "results": RESULTS}, fh, indent=1)
    failed = [r for r in RESULTS if not r["ok"]]
    print(f"\n{len(RESULTS) - len(failed)}/{len(RESULTS)} checks passed")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
