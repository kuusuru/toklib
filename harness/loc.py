#!/usr/bin/env python3
"""Non-comment, non-blank line counter (line-based, strips // comments and /* */ blocks)."""
import json
import os
import sys


def count_go(path):
    code = comments = blanks = 0
    in_block = False
    for line in open(path, encoding="utf-8", errors="replace"):
        s = line.strip()
        if not s:
            blanks += 1
            continue
        if in_block:
            if "*/" in s:
                in_block = False
                rest = s.split("*/", 1)[1].strip()
                if rest and not rest.startswith("//"):
                    code += 1
            else:
                comments += 1
            continue
        if s.startswith("//"):
            comments += 1
            continue
        if s.startswith("/*"):
            comments += 1
            if "*/" not in s:
                in_block = True
            continue
        # strip trailing // comment (not inside string: approximate by only counting code lines)
        code += 1
    return {"code": code, "comment": comments, "blank": blanks}


def main(root):
    out = {"root": os.path.abspath(root), "prod_go": {}, "tests_go": {}, "web": {}}
    for f in sorted(os.listdir(root)):
        p = os.path.join(root, f)
        if not f.endswith(".go"):
            continue
        c = count_go(p)
        (out["tests_go"] if f.endswith("_test.go") else out["prod_go"])[f] = c
    web = os.path.join(root, "web")
    if os.path.isdir(web):
        for f in sorted(os.listdir(web)):
            p = os.path.join(web, f)
            if os.path.isfile(p) and f not in ("pages.html.tmpl",):
                out["web"][f] = {"bytes": os.path.getsize(p)}
    out["prod_code_total"] = sum(v["code"] for v in out["prod_go"].values())
    out["test_code_total"] = sum(v["code"] for v in out["tests_go"].values())
    print(json.dumps(out, indent=2))
    print(f"PROD non-comment LOC: {out['prod_code_total']}", file=sys.stderr)


if __name__ == "__main__":
    main(sys.argv[1] if len(sys.argv) > 1 else ".")
