#!/usr/bin/env python3
"""Rebuild the offline particle effects snapshot from a pinned upstream revision."""
import json
import pathlib
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
URL = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/particleEffectsCompact.json"
target = pathlib.Path(__file__).with_name("effects.txt")
with urllib.request.urlopen(URL, timeout=60) as response:
    data = json.load(response)
if not isinstance(data, list) or not data:
    raise ValueError("expected a nonempty array of particle dictionaries")
result = {}
for row in data:
    if not isinstance(row, dict) or not isinstance(row.get("DictionaryName"), str) or not isinstance(row.get("EffectNames"), list):
        raise ValueError("invalid particle dictionary entry")
    if any(not isinstance(effect, str) or not effect for effect in row["EffectNames"]):
        raise ValueError("invalid effect name")
    name = row["DictionaryName"]
    if not name or name in result:
        raise ValueError("empty or duplicate dictionary")
    result[name] = list(dict.fromkeys(row["EffectNames"]))
text = json.dumps(result, ensure_ascii=False, separators=(",", ":")) + "\n"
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
