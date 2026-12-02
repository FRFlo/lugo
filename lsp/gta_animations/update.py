#!/usr/bin/env python3
"""Rebuild the embedded animation catalog from its pinned upstream snapshot."""

import json
import os
from pathlib import Path
import tempfile
from urllib.request import urlopen

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/animDictsCompact.json"
OUTPUT = Path(__file__).with_name("animDictsCompact.txt")


def checked_field(value, location):
    if not isinstance(value, str) or not value or any(c in value for c in "\x00\t\r\n"):
        raise ValueError(f"{location}: expected a non-empty string without NUL, tab or newline")
    return value


def main():
    with urlopen(URL, timeout=60) as response:
        records = json.load(response)
    if not isinstance(records, list) or not records:
        raise ValueError("expected a non-empty array of animation dictionaries")

    lines = []
    for index, record in enumerate(records):
        if not isinstance(record, dict):
            raise ValueError(f"record {index}: expected an object")
        name = checked_field(record.get("DictionaryName"), f"record {index} DictionaryName")
        animations = record.get("Animations")
        if not isinstance(animations, list):
            raise ValueError(f"record {index} Animations: expected an array")
        fields = [name]
        fields.extend(checked_field(value, f"record {index} animation {i}") for i, value in enumerate(animations))
        lines.append("\t".join(fields) + "\n")
    content = "".join(lines).encode("utf-8")

    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=OUTPUT.parent, prefix=".animDictsCompact-", delete=False) as file:
            temporary = Path(file.name)
            file.write(content)
        os.chmod(temporary, 0o644)
        os.replace(temporary, OUTPUT)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)
    print(f"Wrote {len(records)} dictionaries to {OUTPUT}")


if __name__ == "__main__":
    main()
