#!/usr/bin/env python3
"""Fetches the core font set into pkg/fonts/core and writes pkg/fonts/core.json.

Run from the repository root: python3 pkg/scripts/fetch-core-fonts.py
The files come from Fontsource at the versions below. With core.json in place, a file whose
checksum differs from the one recorded there stops the run; --accept takes the new ones.
"""

import hashlib
import json
import re
import sys
import urllib.request
from pathlib import Path

ROOT = Path("pkg/fonts")
CDN = "https://cdn.jsdelivr.net/npm/@fontsource"
SUBSETS = ("latin", "latin-ext")

# id: (name, version, generic fallback)
FAMILIES = {
    "anton": ("Anton", "5.3.1", "sans-serif"),
    "epilogue": ("Epilogue", "6.0.0", "sans-serif"),
    "fraunces": ("Fraunces", "6.0.0", "serif"),
    "inter": ("Inter", "6.0.0", "sans-serif"),
    "bricolage-grotesque": ("Bricolage Grotesque", "6.0.0", "sans-serif"),
    "instrument-serif": ("Instrument Serif", "6.0.0", "serif"),
    "instrument-sans": ("Instrument Sans", "6.0.0", "sans-serif"),
    "archivo-black": ("Archivo Black", "5.3.1", "sans-serif"),
    "archivo": ("Archivo", "6.0.0", "sans-serif"),
    "newsreader": ("Newsreader", "6.0.0", "serif"),
    "public-sans": ("Public Sans", "6.0.0", "sans-serif"),
    "space-grotesk": ("Space Grotesk", "6.0.0", "sans-serif"),
    "dm-serif-display": ("DM Serif Display", "6.0.0", "serif"),
    "dm-sans": ("DM Sans", "6.0.0", "sans-serif"),
    "oswald": ("Oswald", "5.3.1", "sans-serif"),
    "source-sans-3": ("Source Sans 3", "6.0.0", "sans-serif"),
    "libre-caslon-condensed": ("Libre Caslon Condensed", "6.0.0", "serif"),
    "work-sans": ("Work Sans", "6.0.0", "sans-serif"),
}

# heading family, the weight it is meant to have, text family (always 400 and 700)
PAIRS = [
    ("anton", 400, "epilogue"),
    ("fraunces", 700, "inter"),
    ("bricolage-grotesque", 800, "bricolage-grotesque"),
    ("instrument-serif", 400, "instrument-sans"),
    ("archivo-black", 400, "archivo"),
    ("newsreader", 600, "public-sans"),
    ("space-grotesk", 700, "space-grotesk"),
    ("dm-serif-display", 400, "dm-sans"),
    ("oswald", 600, "source-sans-3"),
    ("libre-caslon-condensed", 700, "work-sans"),
]


def get(url):
    request = urllib.request.Request(url, headers={"User-Agent": "Mozilla/5.0"})
    with urllib.request.urlopen(request, timeout=60) as response:
        return response.read()


def main():
    accept = "--accept" in sys.argv[1:]
    manifest = ROOT / "core.json"
    known = {}
    if manifest.exists():
        for family in json.loads(manifest.read_text())["families"]:
            for face in family["faces"]:
                known[face["file"]] = face["sha256"]

    weights = {family: set() for family in FAMILIES}
    for heading, weight, text in PAIRS:
        weights[heading].add(weight)
        weights[text] |= {400, 700}

    core = ROOT / "core"
    core.mkdir(parents=True, exist_ok=True)
    families, wanted = [], set()
    for family, (name, version, generic) in FAMILIES.items():
        base = f"{CDN}/{family}@{version}"
        faces = []
        for weight in sorted(weights[family]):
            css = get(f"{base}/{weight}.css").decode()
            for subset in SUBSETS:
                file = f"{family}-{subset}-{weight}-normal.woff2"
                data = get(f"{base}/files/{file}")
                if data[:4] != b"wOF2":
                    sys.exit(f"{file} is not a woff2 font")
                digest = hashlib.sha256(data).hexdigest()
                if known.get(file, digest) != digest and not accept:
                    sys.exit(f"{file} has changed since core.json was written; --accept takes it")
                block = next(b for b in re.findall(r"@font-face\s*{[^}]*}", css) if file in b)
                unicode_range = re.search(r"unicode-range:\s*([^;}]+)", block).group(1).strip()
                (core / file).write_bytes(data)
                wanted.add(file)
                faces.append({"file": file, "weight": weight, "range": unicode_range, "sha256": digest})
        licence = f"{family}-LICENSE.txt"
        (core / licence).write_bytes(get(f"{base}/LICENSE"))
        wanted.add(licence)
        families.append({"id": family, "name": name, "generic": generic, "version": version, "faces": faces})
    for path in core.iterdir():
        if path.name not in wanted:
            path.unlink()

    pairs = [
        {"id": h if h == t else f"{h}-{t}", "heading": h, "headingWeight": w, "text": t} for h, w, t in PAIRS
    ]
    manifest.write_text(json.dumps({"pairs": pairs, "families": families}, indent=2) + "\n")
    print(f"{len(wanted)} files, {sum(p.stat().st_size for p in core.iterdir()) // 1024} KB")


main()
