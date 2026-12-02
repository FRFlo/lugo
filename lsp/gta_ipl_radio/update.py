#!/usr/bin/env python3
"""Build compact IPL and radio metadata from the pinned upstream dumps."""
import argparse
import json
import math
import os
from pathlib import Path
import tempfile
from urllib.request import urlopen

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
BASE = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/"
TARGET = Path(__file__).with_name("metadata.txt")


def fetch(name):
    with urlopen(BASE + name, timeout=60) as response:
        data = json.load(response)
    if not isinstance(data, list) or not data:
        raise ValueError(f"{name}: expected a nonempty array")
    return data


def build():
    result = {"ipls": {}, "radios": {}}
    for item in fetch("ipls.json"):
        if not isinstance(item, dict) or not isinstance(item.get("Name"), str) or not item["Name"]:
            raise ValueError("IPL missing name")
        name = item["Name"].lower()
        position = item.get("Position")
        if not isinstance(position, dict) or any(type(position.get(k)) not in (int, float) or not math.isfinite(position[k]) for k in ("X", "Y", "Z")):
            raise ValueError(f"{name}: invalid position")
        dlc = item.get("DlcName")
        if not isinstance(dlc, str) or name in result["ipls"]:
            raise ValueError(f"{name}: invalid DLC or duplicate")
        result["ipls"][name] = {"dlc": dlc, "position": [position[k] for k in ("X", "Y", "Z")]}
    for item in fetch("radioStations.json"):
        if not isinstance(item, dict) or not isinstance(item.get("RadioName"), str) or not item["RadioName"]:
            raise ValueError("radio missing name")
        name = item["RadioName"].lower()
        label = item.get("TranslatedLabel")
        genre = item.get("Genre")
        if not isinstance(label, dict) or not isinstance(genre, str) or name in result["radios"]:
            raise ValueError(f"{name}: invalid radio metadata or duplicate")
        english = label.get("English")
        if english is not None and not isinstance(english, str):
            raise ValueError(f"{name}: invalid English label")
        result["radios"][name] = {"label": english or "", "genre": genre}
    return (json.dumps(result, ensure_ascii=False, separators=(",", ":"), sort_keys=True) + "\n").encode("utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="compare without writing")
    args = parser.parse_args()
    content = build()
    if args.check:
        if TARGET.read_bytes() != content:
            raise SystemExit("snapshot differs")
        print("snapshot matches")
        return
    temp = None
    try:
        with tempfile.NamedTemporaryFile(dir=TARGET.parent, prefix=".ipl-radio-", delete=False) as out:
            temp = Path(out.name)
            out.write(content)
        os.chmod(temp, 0o644)
        os.replace(temp, TARGET)
    finally:
        if temp is not None:
            temp.unlink(missing_ok=True)
    print(f"wrote {TARGET}")


if __name__ == "__main__":
    main()
