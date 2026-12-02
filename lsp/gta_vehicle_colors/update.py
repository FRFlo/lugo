#!/usr/bin/env python3
"""Reproduce the compact GTA V vehicle colour snapshot."""
import json
import os
import pathlib
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/vehicleColors.json"
TARGET = pathlib.Path(__file__).with_name("colors.txt")


def main():
    with urllib.request.urlopen(URL, timeout=60) as response:
        data = json.load(response)
    groups = {}
    for key, name_key, color_key in (
        ("PrimarySecondaryColors", "ColorName", "ColorHex"),
        ("XenonColors", None, "LightColorHex"),
        ("WindowColors", None, "ColorHex"),
    ):
        entries = data[key]
        if not isinstance(entries, list) or not entries:
            raise ValueError(f"invalid group {key}")
        result = []
        seen = set()
        for entry in entries:
            index = entry.get("Index")
            name = entry.get(name_key, "") if name_key else ""
            color = entry.get(color_key, "")
            if not isinstance(index, int) or isinstance(index, bool) or index < 0 or index in seen or not isinstance(name, str) or not isinstance(color, str):
                raise ValueError(f"invalid entry in {key}")
            seen.add(index)
            result.append({"index": index, "name": name, "color": color})
        groups[key] = result
    content = (json.dumps(groups, ensure_ascii=False, separators=(",", ":")) + "\n").encode()
    name = None
    try:
        with tempfile.NamedTemporaryFile(dir=TARGET.parent, delete=False) as out:
            name = out.name
            out.write(content)
        os.chmod(name, 0o644)
        os.replace(name, TARGET)
    finally:
        if name and os.path.exists(name):
            os.unlink(name)


if __name__ == "__main__":
    main()
