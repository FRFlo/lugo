#!/usr/bin/env python3
"""Reproduce the event enum snapshot from the pinned upstream declaration."""
import json
import os
from pathlib import Path
import re
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/eEventType.txt"
DEST = Path(__file__).with_name("event_types.txt")


def main():
    with urllib.request.urlopen(URL, timeout=30) as response:
        text = response.read().decode("utf-8")
    match = re.fullmatch(r"\s*enum\s+eEventType\s*\{(.*?)\}\s*;\s*", text, re.S)
    if not match:
        raise ValueError("unexpected event enum declaration")
    result = []
    value = -1
    names = set()
    ids = set()
    for line in match.group(1).splitlines():
        line = line.strip()
        if not line:
            continue
        field = re.fullmatch(r"(EVENT_[A-Za-z0-9_]+)(?:\s*=\s*(-?\d+))?\s*,?", line)
        if not field:
            raise ValueError(f"unexpected enum member: {line!r}")
        name, explicit = field.groups()
        value = int(explicit) if explicit is not None else value + 1
        if name in names or value in ids:
            raise ValueError(f"duplicate enum entry: {line!r}")
        names.add(name)
        ids.add(value)
        result.append({"id": value, "name": name})
    if len(result) < 200 or result[-1] != {"id": -1, "name": "EVENT_INVALID"}:
        raise ValueError("incomplete event enum")
    data = (json.dumps(result, indent=2, ensure_ascii=False) + "\n").encode("utf-8")
    path = None
    try:
        with tempfile.NamedTemporaryFile(dir=DEST.parent, delete=False) as out:
            path = out.name
            out.write(data)
        os.chmod(path, 0o644)
        os.replace(path, DEST)
    finally:
        if path and os.path.exists(path):
            os.unlink(path)


if __name__ == "__main__":
    main()
