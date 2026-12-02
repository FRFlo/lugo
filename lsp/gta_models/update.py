#!/usr/bin/env python3
"""Rebuild the small offline GTA model/weapon metadata snapshot."""
import gzip
import json
import pathlib
import tempfile
import urllib.request

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
SOURCES = (("vehicles", "DisplayName"), ("peds", "TranslatedDirectorName"), ("weapons", "TranslatedLabel"))
target = pathlib.Path(__file__).with_name("models.json.gz")
result = {}
components = {}
def joaat(name):
    value = 0
    for ch in name.lower().encode("utf-8"):
        value = (value + ch) & 0xffffffff
        value = (value + (value << 10)) & 0xffffffff
        value ^= value >> 6
    value = (value + (value << 3)) & 0xffffffff
    value ^= value >> 11
    return (value + (value << 15)) & 0xffffffff

for name, label_key in SOURCES:
    url = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/{name}.json"
    with urllib.request.urlopen(url, timeout=120) as response:
        rows = json.load(response)
    if not isinstance(rows, list) or not rows:
        raise ValueError(f"{name}: expected nonempty array")
    seen = set()
    extracted = []
    for row in rows:
        if not isinstance(row, dict) or not isinstance(row.get("Name"), str) or not isinstance(row.get("Hash"), int):
            raise ValueError(f"{name}: invalid name/hash")
        model_name = row["Name"]
        hash_value = row["Hash"]
        if not model_name or not 0 <= hash_value <= 0xffffffff or any(ch in model_name for ch in "\r\n`\x00"):
            raise ValueError(f"{name}: invalid entry")
        label = row.get(label_key)
        label = label.get("English", "") if isinstance(label, dict) else ""
        dlc = row.get("DlcName")
        if not isinstance(label, str):
            label = ""
        if not isinstance(dlc, str):
            dlc = ""
        if model_name.lower() not in seen:
            seen.add(model_name.lower())
            extracted.append({"name": model_name, "hash": hash_value, "label": label, "dlc": dlc})
    result[name] = extracted
    if name == "weapons":
        for row in rows:
            entries = []
            for component in row.get("Components") or []:
                if not isinstance(component, dict) or not isinstance(component.get("Name"), str) or not isinstance(component.get("Hash"), int):
                    raise ValueError("weapons: invalid component")
                component_name, component_hash = component["Name"], component["Hash"]
                if not component_name or not 0 <= component_hash <= 0xffffffff or any(ch in component_name for ch in "\r\n`\x00"):
                    raise ValueError("weapons: invalid component name/hash")
                label = component.get("TranslatedLabel")
                label = label.get("English", "") if isinstance(label, dict) else ""
                entries.append({"name": component_name, "hash": component_hash, "label": label if isinstance(label, str) else "", "dlc": component.get("DlcName") or ""})
            components[row["Name"].lower()] = entries
url = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{REVISION}/ObjectList.ini"
with urllib.request.urlopen(url, timeout=120) as response:
    names = response.read().decode("utf-8").splitlines()
if not names or any(not name or any(ch in name for ch in "\t\r\n`\x00") for name in names):
    raise ValueError("ObjectList.ini: invalid names")
result["objects"] = [{"name": name, "hash": joaat(name), "label": "", "dlc": ""} for name in dict.fromkeys(names)]
result.update({"components:" + key: value for key, value in components.items()})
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
