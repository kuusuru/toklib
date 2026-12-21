#!/usr/bin/env python3
"""GTmetrix gate for TokLib.

Runs one GTmetrix test through the REST API v2.0 (or reads a saved report with
--report), then fails when the measured metrics exceed the budgets.

API shape used here (https://gtmetrix.com/api/docs/2.0/):
  - HTTP Basic auth, API key as the username, empty password.
  - POST /api/2.0/tests with Content-Type: application/vnd.api+json
  - poll GET /api/2.0/tests/{id} every 3 s until it redirects to a report
  - GET /api/2.0/reports/{id} returns the metrics under data.attributes

Exit codes: 0 pass, 1 budget exceeded, 2 inconclusive (missing metric or no key).

Usage:
  GTMETRIX_API_KEY=... python3 scripts/gtmetrix_gate.py
  python3 scripts/gtmetrix_gate.py --report saved-report.json
"""
import argparse
import base64
import json
import os
import sys
import time
import urllib.error
import urllib.request

API = "https://gtmetrix.com/api/2.0"
DEFAULT_URL = "https://toklib.kuu.co.za/"

# name -> (report attribute, limit, unit, higher_is_worse)
BUDGETS = {
    "perf": ("performance_score", 80, "score", False),
    "lcp": ("largest_contentful_paint", 2500, "ms", True),
    "tbt": ("total_blocking_time", 200, "ms", True),
    "cls": ("cumulative_layout_shift", 0.1, "score", True),
}


def api(path, key, method="GET", body=None):
    url = path if path.startswith("http") else API + path
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method)
    token = base64.b64encode((key + ":").encode()).decode()
    req.add_header("Authorization", "Basic " + token)
    if data is not None:
        req.add_header("Content-Type", "application/vnd.api+json")
    with urllib.request.urlopen(req, timeout=60) as resp:
        raw = resp.read()
        return json.loads(raw) if raw else {}


def find(attributes, name):
    """GTmetrix has used both flat numbers and {value: ...} objects; accept either."""
    value = attributes.get(name)
    if isinstance(value, dict):
        value = value.get("value")
    if value is None:
        for nested in attributes.values():
            if isinstance(nested, dict) and name in nested:
                value = nested[name]
                if isinstance(value, dict):
                    value = value.get("value")
                break
    try:
        return float(value)
    except (TypeError, ValueError):
        return None


def run_test(key, url, timeout):
    started = api("/tests", key, method="POST", body={"data": {"type": "test", "attributes": {"url": url}}})
    test_id = started["data"]["id"]
    print("gtmetrix: queued test %s for %s" % (test_id, url), flush=True)
    deadline = time.time() + timeout
    while time.time() < deadline:
        time.sleep(3)
        try:
            test = api("/tests/" + test_id, key)
        except urllib.error.HTTPError as err:
            if err.code == 303 and err.headers.get("Location"):
                return api(err.headers["Location"], key)
            raise
        attrs = test.get("data", {}).get("attributes", {})
        state = attrs.get("state")
        if state == "error":
            sys.exit("gtmetrix: test failed: " + str(attrs.get("error")))
        link = test.get("data", {}).get("links", {}).get("report")
        if state == "completed" and link:
            return api(link, key)
    sys.exit("gtmetrix: no report after %d s" % timeout)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--report", help="saved GTmetrix report JSON instead of a live test")
    ap.add_argument("--url", default=os.environ.get("GTMETRIX_URL", DEFAULT_URL))
    ap.add_argument("--timeout", type=int, default=300)
    for name, (_, limit, _, _) in BUDGETS.items():
        ap.add_argument("--" + name, type=float, default=limit)
    args = ap.parse_args()

    if args.report:
        with open(args.report) as fh:
            report = json.load(fh)
    else:
        key = os.environ.get("GTMETRIX_API_KEY", "")
        if not key:
            print("gtmetrix: SKIP, set GTMETRIX_API_KEY (or pass --report)", file=sys.stderr)
            return 2
        report = run_test(key, args.url, args.timeout)

    attrs = report.get("data", {}).get("attributes", report)
    failed, missing = [], []
    for name, (attr, _, unit, worse) in BUDGETS.items():
        limit = getattr(args, name)
        value = find(attrs, attr)
        if value is None:
            missing.append(name)
            print("gtmetrix %-5s %-28s MISSING (budget %s)" % (name, attr, limit))
            continue
        over = value > limit if worse else value < limit
        print("gtmetrix %-5s %-28s %8.2f %-5s budget %s  %s" % (name, attr, value, unit, limit, "FAIL" if over else "pass"))
        if over:
            failed.append(name)
    if failed:
        print("gtmetrix gate FAIL: " + ", ".join(failed))
        return 1
    if missing:
        print("gtmetrix gate INCONCLUSIVE: missing " + ", ".join(missing))
        return 2
    print("gtmetrix gate pass")
    return 0


if __name__ == "__main__":
    sys.exit(main())
