#!/usr/bin/env python3
"""Rebuild or check the pinned offline sound catalogue."""

import argparse
import gzip
import json
from pathlib import Path
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/soundNames.json"
TARGET = Path(__file__).with_name("soundNames.json.gz")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="compare the existing snapshot without writing")
    args = parser.parse_args()

    with urllib.request.urlopen(URL, timeout=60) as response:
        raw = response.read()
    entries = json.loads(raw)
    if not isinstance(entries, list) or not entries:
        raise ValueError("expected a nonempty array of sound entries")
    for index, entry in enumerate(entries):
        if not isinstance(entry, dict) or any(
            not isinstance(entry.get(field), str) for field in ("AudioName", "AudioRef")
        ):
            raise ValueError(f"invalid AudioName/AudioRef at entry {index}")

    if args.check:
        if gzip.decompress(TARGET.read_bytes()) != raw:
            raise ValueError("snapshot differs from the pinned upstream file")
        print(f"Snapshot matches upstream ({len(entries)} entries).")
        return

    # Normalize the gzip OS byte as well as the timestamp across platforms.
    compressed = bytearray(gzip.compress(raw, compresslevel=9, mtime=0))
    compressed[9] = 255
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=TARGET.parent, delete=False) as output:
            temporary = Path(output.name)
            output.write(compressed)
        temporary.chmod(0o644)
        temporary.replace(TARGET)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)
    print(f"Updated {TARGET.name} ({len(entries)} entries).")


if __name__ == "__main__":
    main()
