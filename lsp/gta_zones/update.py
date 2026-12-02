#!/usr/bin/env python3
"""Rebuild the compact GTA V zone bounds snapshot from a pinned upstream revision."""
import json
import math
import os
import tempfile
from pathlib import Path
from urllib.request import urlopen

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/zones.json"
OUTPUT = Path(__file__).with_name("zones.txt")


def compact(raw):
    zones = json.loads(raw)
    if not isinstance(zones, list) or not zones:
        raise ValueError("expected a non-empty zone list")
    result = []
    for zone in zones:
        if not isinstance(zone, dict) or not isinstance(zone.get("Name"), str) or not zone["Name"] or not (zone.get("DisplayName") is None or isinstance(zone["DisplayName"], str)):
            raise ValueError("invalid zone names")
        bounds = zone.get("Bounds")
        if not isinstance(bounds, list) or not bounds:
            raise ValueError("invalid zone bounds")
        compact_bounds = []
        for box in bounds:
            points = []
            for key in ("Minimum", "Maximum"):
                point = box.get(key) if isinstance(box, dict) else None
                if not isinstance(point, dict):
                    raise ValueError("invalid bound")
                values = [point.get(axis) for axis in "XYZ"]
                if any(isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v) for v in values):
                    raise ValueError("invalid coordinate")
                points.append(values)
            if any(a > b for a, b in zip(*points)):
                continue  # Upstream contains boxes with reversed bounds.
            compact_bounds.append(points)
        result.append({"name": zone["Name"], "display": zone["DisplayName"] or "", "bounds": compact_bounds})
    return (json.dumps(result, ensure_ascii=False, separators=(",", ":")) + "\n").encode("utf-8")


def main():
    with urlopen(URL, timeout=60) as response:
        data = compact(response.read())
    fd, path = tempfile.mkstemp(dir=OUTPUT.parent, prefix=".zones-")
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
