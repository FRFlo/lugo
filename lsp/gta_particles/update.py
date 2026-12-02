#!/usr/bin/env python3
"""Rebuild the offline particle dictionary snapshot from upstream."""
import json
import pathlib
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/particleEffectsCompact.json"
target = pathlib.Path(__file__).with_name("dictionaries.txt")
with urllib.request.urlopen(URL, timeout=60) as response:
    data = json.load(response)
if not isinstance(data, list) or not data:
    raise ValueError("expected a nonempty array of particle dictionaries")
names = set()
for row in data:
    if not isinstance(row, dict) or not isinstance(row.get("DictionaryName"), str) or not isinstance(row.get("EffectNames"), list):
        raise ValueError("invalid particle dictionary entry")
    if row["DictionaryName"]:
        names.add(row["DictionaryName"])
if not names:
    raise ValueError("no particle dictionary names")
text = json.dumps(sorted(names), ensure_ascii=False, indent=2) + "\n"
temporary = None
try:
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=target.parent, delete=False) as output:
        temporary = pathlib.Path(output.name)
        output.write(text)
    temporary.chmod(0o644)
    temporary.replace(target)
finally:
    if temporary is not None:
        temporary.unlink(missing_ok=True)
