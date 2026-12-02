#!/usr/bin/env python3
"""Rebuild the offline collection/overlay index from the pinned GTA V dump."""
import gzip
import json
import pathlib
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/pedOverlayCollections.json"
target = pathlib.Path(__file__).with_name("decorations.json.gz")
with urllib.request.urlopen(URL, timeout=120) as response:
    rows = json.load(response)
if not isinstance(rows, list) or not rows:
    raise ValueError("expected a nonempty collection array")

def valid_name(value):
    return isinstance(value, str) and value and not any(ch in value for ch in "\r\n`\x00")

def valid_hash(value):
    return isinstance(value, int) and not isinstance(value, bool) and 0 <= value <= 0xffffffff

result = []
seen = set()
for row in rows:
    if not isinstance(row, dict):
        raise ValueError("invalid collection")
    name, hash_value, overlays = row.get("CollectionName"), row.get("CollectionHash"), row.get("Overlays")
    if not valid_name(name) or not valid_hash(hash_value) or not isinstance(overlays, list) or name.lower() in seen:
        raise ValueError("invalid collection name, hash or overlays")
    seen.add(name.lower())
    entries = []
    for overlay in overlays:
        if not isinstance(overlay, dict):
            raise ValueError("invalid overlay")
        overlay_name, overlay_hash = overlay.get("OverlayName"), overlay.get("OverlayHash")
        if not valid_name(overlay_name) or not valid_hash(overlay_hash):
            raise ValueError("invalid overlay name or hash")
        gender, zone = overlay.get("Gender"), overlay.get("ZoneName")
        if not isinstance(gender, str) or not isinstance(zone, str):
            raise ValueError("invalid overlay metadata")
        entries.append({"name": overlay_name, "hash": overlay_hash, "gender": gender, "zone": zone})
    result.append({"name": name, "hash": hash_value, "overlays": entries})
encoded = (json.dumps(result, ensure_ascii=False, separators=(",", ":")) + "\n").encode("utf-8")
temporary = None
try:
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as out:
        temporary = pathlib.Path(out.name)
        with gzip.GzipFile(fileobj=out, mode="wb", filename="", mtime=0) as compressed:
            compressed.write(encoded)
    temporary.chmod(0o644)
    temporary.replace(target)
finally:
    if temporary is not None:
        temporary.unlink(missing_ok=True)
