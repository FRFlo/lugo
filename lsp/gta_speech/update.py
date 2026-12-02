#!/usr/bin/env python3
"""Rebuild the compact voice/speech name index from its pinned source."""

import argparse
import json
import os
from pathlib import Path
import tempfile
from urllib.request import urlopen

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/speeches.json"
TARGET = Path(__file__).with_name("speeches.txt")


def checked_string(value, location):
    if not isinstance(value, str) or not value or any(c in value for c in "\x00\t\r\n"):
        raise ValueError(f"{location}: expected nonempty string without NUL, tab or newline")
    return value


def build(records):
    if not isinstance(records, list) or not records:
        raise ValueError("expected a nonempty voice array")
    voices, all_speeches = {}, set()
    for i, record in enumerate(records):
        if not isinstance(record, dict):
            raise ValueError(f"voice {i}: expected object")
        name = checked_string(record.get("Name"), f"voice {i} name")
        if name.upper() in voices:
            raise ValueError(f"voice {i}: case-insensitive duplicate {name!r}")
        speeches = record.get("Speeches")
        if not isinstance(speeches, list):
            raise ValueError(f"voice {i}: expected speeches array")
        names = set()
        for j, speech in enumerate(speeches):
            if not isinstance(speech, dict):
                raise ValueError(f"voice {i} speech {j}: expected object")
            names.add(checked_string(speech.get("Name"), f"voice {i} speech {j} name"))
        voices[name.upper()] = (name, sorted(names))
        all_speeches.update(names)
    lines = ["\t".join(sorted(all_speeches)) + "\n"]
    lines.extend("\t".join([name, *names]) + "\n" for name, names in voices.values())
    return "".join(lines).encode("utf-8"), len(voices), len(all_speeches)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="compare the existing index without writing")
    args = parser.parse_args()
    with urlopen(URL, timeout=60) as response:
        content, voices, speeches = build(json.load(response))
    if args.check:
        if TARGET.read_bytes() != content:
            raise ValueError("snapshot differs from the pinned upstream file")
    else:
        with tempfile.NamedTemporaryFile(dir=TARGET.parent, prefix=".speeches-", delete=False) as out:
            path = Path(out.name)
            try:
                out.write(content)
                out.flush()
                os.chmod(path, 0o644)
                os.replace(path, TARGET)
            finally:
                path.unlink(missing_ok=True)
    print(f"{voices} voices, {speeches} distinct speech names; {len(content)} bytes")


if __name__ == "__main__":
    main()
