#!/usr/bin/env python3
"""Rebuild the MLO interior names and origins from a pinned GTA V data dump."""
import json
import math
import os
import tempfile
from pathlib import Path
from urllib.request import urlopen

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/mloInteriors.json"
OUTPUT = Path(__file__).with_name("interiors.txt")


def compact(raw):
    data = json.loads(raw)
    if not isinstance(data, list) or not data:
        raise ValueError("expected a non-empty interior list")
    output = []
    seen = set()
    for entry in data:
        if not isinstance(entry, dict):
            raise ValueError("invalid interior entry")
        name, dlc, locations = entry.get("Name"), entry.get("DlcName"), entry.get("Locations")
        if not isinstance(name, str) or not name or name in seen or not isinstance(dlc, str) or not isinstance(locations, list):
            raise ValueError("invalid interior metadata")
        seen.add(name)
        points = []
        for loc in locations:
            pos = loc.get("Position") if isinstance(loc, dict) else None
            if not isinstance(pos, dict):
                raise ValueError("invalid interior location")
            xyz = [pos.get(axis) for axis in "XYZ"]
            if any(isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v) for v in xyz):
                raise ValueError("invalid interior coordinates")
            points.append(xyz)
        output.append({"name": name, "dlc": dlc, "origins": points})
    return (json.dumps(output, ensure_ascii=False, separators=(",", ":")) + "\n").encode("utf-8")


def main():
    with urlopen(URL, timeout=60) as response:
        data = compact(response.read())
    fd, path = tempfile.mkstemp(dir=OUTPUT.parent, prefix=".interiors-")
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(data)
        os.chmod(path, 0o644)
        os.replace(path, OUTPUT)
    finally:
        if os.path.exists(path):
            os.unlink(path)


if __name__ == "__main__":
    main()
