# GTA V data snapshots

The `.txt` files contain name arrays derived from
[DurtyFree/gta-v-data-dumps](https://github.com/DurtyFree/gta-v-data-dumps),
commit `b65684e00f689fdec405c5f1055322c802d3c895`. They are embedded so
completion works offline. The upstream repository does not specify a license;
confirm permission before redistributing these snapshots.

To reproduce these snapshots, run `python3 lsp/gta_data/update.py`. To update
them, supply `--revision <commit>` and update both the script’s `REVISION`
constant and the recorded commit above after reviewing the diff. The script downloads the named files, extracts `Name`
from object arrays (`RadioName` for radio stations), removes duplicate and
empty names, and writes JSON string arrays. Run `go test ./lsp -run TestFiveMGTA`
afterwards. These lists describe vanilla GTA V; FiveM resources may supply
additional names.

`movementClipsetsCompact` contains the complete movement clipset list; the
walking-only dump is a subset of this snapshot. Native arguments that accept a
clipset may also accept custom assets, which are not excluded by the catalog.

The updater downloads and validates all sources before writing, stages every
file, then replaces each snapshot atomically. The set of replacements is not a
single filesystem transaction: interruption during replacement can leave a mix
of revisions. Re-run the updater with the intended revision if that happens.
Run `PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s lsp/gta_data -p test_update.py`
to verify download, validation, and staging failures leave the snapshots intact.
