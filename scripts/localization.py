"""Read Lugo's shared message catalogs for standalone scripts."""

import json
import os
from pathlib import Path

_root = Path(__file__).resolve().parent.parent / "localization"
_english = json.loads((_root / "en.json").read_text(encoding="utf-8"))
_locale = os.environ.get("LUGO_MCP_LOCALE", "").lower()
_messages = (
    json.loads((_root / "fr.json").read_text(encoding="utf-8"))
    if _locale == "fr" or _locale.startswith("fr-")
    else _english
)


def message(key):
    return _messages.get(key, _english.get(key, key))


def configure_argparse():
    """Use the shared catalog for argparse's user-facing messages."""
    import argparse

    translations = {
        text: message(key) for key, text in _english.items() if key.startswith("argparse.")
    }
    argparse._ = lambda text: translations.get(text, text)
    argparse.ngettext = lambda singular, plural, count: translations.get(
        singular if count == 1 else plural, singular if count == 1 else plural
    )
