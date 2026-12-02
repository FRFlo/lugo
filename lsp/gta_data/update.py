#!/usr/bin/env python3
"""Refresh the checked-in GTA name arrays from a pinned upstream revision."""
import argparse
import json
import os
from pathlib import Path
import tempfile
from urllib.request import urlopen

REVISION = "b65684e00f689fdec405c5f1055322c802d3c895"
SOURCES = {
    "alarmSounds": None,
    "ambientAudioBankNames": None,
    "ambientZones": "Name",
    "animPostFxNamesCompact": None,
    "audioSceneNames": None,
    "camShakeTypesCompact": None,
    "cutsceneNames": None,
    "ipls": "Name",
    "missionAudioBankNames": None,
    "missionCompleteAudioNames": None,
    "movementClipsetsCompact": "Name",
    "musicEventNames": None,
    "pedDamagePacks": None,
    "policeReportNames": None,
    "radioStations": "RadioName",
    "scenarioGroupNames": None,
    "scenariosCompact": None,
    "scriptAudioBankNames": None,
    "staticEmitters": "Name",
    "timecycleModifiers": "Name",
    "waypointRecordings": "Name",
}


def fetch_snapshots(revision):
    """Download and validate every source before changing any snapshot."""
    snapshots = {}
    for name, field in SOURCES.items():
        url = f"https://raw.githubusercontent.com/DurtyFree/gta-v-data-dumps/{revision}/{name}.json"
        with urlopen(url, timeout=60) as response:
            data = json.load(response)
        if not isinstance(data, list) or not data:
            raise ValueError(f"{name}: expected a non-empty array")
        values = []
        for entry in data:
            if field:
                if not isinstance(entry, dict) or field not in entry:
                    raise ValueError(f"{name}: missing {field}")
                entry = entry[field]
            if not isinstance(entry, str):
                raise ValueError(f"{name}: expected string names")
            if entry:
                values.append(entry)
        values = list(dict.fromkeys(values))
        if not values:
            raise ValueError(f"{name}: no names found")
        snapshots[name + ".txt"] = (json.dumps(values, ensure_ascii=False, indent=2) + "\n").encode("utf-8")
    return snapshots


def write_snapshots(root, snapshots):
    """Stage all files, then replace each target atomically."""
    staged = []
    try:
        for name, content in snapshots.items():
            with tempfile.NamedTemporaryFile(dir=root, prefix=".gta-data-", delete=False) as out:
                temporary = Path(out.name)
                staged.append((temporary, root / name))
                out.write(content)
            os.chmod(temporary, 0o644)
        for temporary, target in staged:
            os.replace(temporary, target)
            print(f"{target.name}: updated")
    finally:
        for temporary, _ in staged:
            temporary.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--revision", default=REVISION, help="upstream commit or ref")
    args = parser.parse_args()
    write_snapshots(Path(__file__).parent, fetch_snapshots(args.revision))


if __name__ == "__main__":
    main()
