import importlib.util
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("gta_data_update", Path(__file__).with_name("update.py"))
update = importlib.util.module_from_spec(spec)
spec.loader.exec_module(update)


class UpdateTest(unittest.TestCase):
    def test_failed_download_or_invalid_schema_preserves_all_snapshots(self):
        sources = {"one": None, "two": "Name"}
        with tempfile.TemporaryDirectory() as directory, patch.object(update, "SOURCES", sources):
            root = Path(directory)
            for name in sources:
                (root / f"{name}.txt").write_text(f"old {name}")
            for second in (OSError("network failed"), b'[{"Wrong": "x"}]', b'{}', b'[]'):
                def fetch(url, timeout):
                    if "one.json" in url:
                        return io.BytesIO(b'["new"]')
                    if isinstance(second, Exception):
                        raise second
                    return io.BytesIO(second)
                with self.subTest(second=second), patch.object(update, "urlopen", fetch):
                    with self.assertRaises((OSError, ValueError)):
                        update.write_snapshots(root, update.fetch_snapshots("test"))
                    self.assertEqual((root / "one.txt").read_text(), "old one")
                    self.assertEqual((root / "two.txt").read_text(), "old two")

    def test_staging_failure_preserves_targets_and_cleans_temporary_files(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "one.txt").write_text("old one")
            (root / "two.txt").write_text("old two")
            with patch.object(update.os, "chmod", side_effect=[None, OSError("disk error")]):
                with self.assertRaises(OSError):
                    update.write_snapshots(root, {"one.txt": b"new one", "two.txt": b"new two"})
            self.assertEqual((root / "one.txt").read_text(), "old one")
            self.assertEqual((root / "two.txt").read_text(), "old two")
            self.assertEqual(sorted(p.name for p in root.iterdir()), ["one.txt", "two.txt"])

    def test_successful_update_deduplicates_names(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(update, "SOURCES", {"one": None, "two": "Name"}):
            def fetch(url, timeout):
                return io.BytesIO(b'["a", "a", ""]' if "one.json" in url else b'[{"Name":"b"}]')
            with patch.object(update, "urlopen", fetch):
                update.write_snapshots(Path(directory), update.fetch_snapshots("test"))
            self.assertEqual((Path(directory) / "one.txt").read_text(), '[\n  "a"\n]\n')
            self.assertEqual((Path(directory) / "two.txt").read_text(), '[\n  "b"\n]\n')


if __name__ == "__main__":
    unittest.main()
