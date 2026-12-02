#!/usr/bin/env python3
"""Extract reproducible hair colour indices from the pinned GTA V dump."""
import json
import os
from pathlib import Path
import re
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/pedHairColors.json"
DEST = Path(__file__).with_name("hair_colors.txt")


def main():
    with urllib.request.urlopen(URL, timeout=30) as response:
        data = json.load(response)
    if not isinstance(data, list) or not data:
        raise ValueError("unexpected empty hair colour catalogue")
    result = []
    seen = set()
    for item in data:
        if not isinstance(item, dict):
            raise ValueError("expected a hair colour object")
        index, color = item.get("Index"), item.get("Hex")
        if type(index) is not int or index < 0 or index in seen or not isinstance(color, str) or not re.fullmatch(r"#[0-9A-Fa-f]{6}", color):
            raise ValueError("invalid or duplicate hair colour")
        seen.add(index)
        result.append({"index": index, "hex": color.upper()})
    contents = (json.dumps(result, indent=2) + "\n").encode("utf-8")
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=DEST.parent, delete=False) as out:
            temporary = out.name
            out.write(contents)
        os.chmod(temporary, 0o644)
        os.replace(temporary, DEST)
    finally:
        if temporary and os.path.exists(temporary):
            os.unlink(temporary)


if __name__ == "__main__":
    main()
