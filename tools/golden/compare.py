#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Compares freshly generated golden files with the committed ones.

numpy selects SIMD code paths by CPU, so regenerating on another machine can
change the last digits of iterative results such as CCT (around 1e-13
relative). The golden files are reproducible when every number agrees within
a tolerance far tighter than the tests' own (1e-9 relative instead of 1e-6,
1 mK instead of 0.1 K for CCT) and all structure and text is identical.

  python3 tools/golden/compare.py COMMITTED_DIR REGENERATED_DIR
"""
import json
import math
import pathlib
import sys

RTOL = 1e-9
ATOL = 1e-12
# Ohno's CCT search amplifies last-digit differences of its inputs (about
# 1e-9 relative at 15000 K was observed between CPUs). 1 mK is still 100
# times tighter than the 0.1 K test tolerance.
CCT_ATOL = 1e-3
# Duv comes out of the same search; 1e-9 is 1000 times tighter than the
# tests' absolute tolerance for it.
DUV_ATOL = 1e-9
FILES = ["colorcore.json", "reference_grayscale.json"]


def compare(a, b, path: str, worst: list) -> list[str]:
    if isinstance(a, bool) or isinstance(b, bool) or a is None or b is None or isinstance(a, str) or isinstance(b, str):
        return [] if a == b else [f"{path}: {a!r} != {b!r}"]
    if isinstance(a, (int, float)) and isinstance(b, (int, float)):
        if math.isnan(a) or math.isnan(b):
            return [f"{path}: NaN"]
        diff = abs(a - b)
        atol = CCT_ATOL if path.endswith(".CCT") else DUV_ATOL if path.endswith(".Duv") else ATOL
        limit = max(atol, RTOL * max(abs(a), abs(b)))
        rel = diff / max(abs(a), abs(b)) if diff else 0.0
        if rel > worst[0]:
            worst[0], worst[1] = rel, path
        return [] if diff <= limit else [f"{path}: {a!r} vs {b!r} (|Δ| {diff:.3g} > {limit:.3g})"]
    if isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b):
            return [f"{path}: length {len(a)} != {len(b)}"]
        out = []
        for i, (x, y) in enumerate(zip(a, b)):
            out += compare(x, y, f"{path}[{i}]", worst)
        return out
    if isinstance(a, dict) and isinstance(b, dict):
        if a.keys() != b.keys():
            return [f"{path}: keys {sorted(a.keys() ^ b.keys())} differ"]
        out = []
        for k in a:
            out += compare(a[k], b[k], f"{path}.{k}", worst)
        return out
    return [f"{path}: type {type(a).__name__} != {type(b).__name__}"]


def main() -> int:
    committed, regenerated = (pathlib.Path(p) for p in sys.argv[1:3])
    failed = False
    for name in FILES:
        a = json.loads((committed / name).read_text(encoding="utf-8"))
        b = json.loads((regenerated / name).read_text(encoding="utf-8"))
        worst = [0.0, ""]
        problems = compare(a, b, name, worst)
        for p in problems[:20]:
            print(p, file=sys.stderr)
        if problems:
            failed = True
            print(f"{name}: {len(problems)} differences beyond rtol {RTOL}, atol {ATOL}", file=sys.stderr)
        else:
            print(f"{name}: reproducible (largest relative difference {worst[0]:.2g} at {worst[1] or '-'})")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
