# Sound names snapshot

`soundNames.json.gz` is a lossless compressed copy of
[`soundNames.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/soundNames.json)
from DurtyFree/gta-v-data-dumps at commit `b65684e00f689fdec405c5f1055322c802d3c895`.
The upstream repository does not specify a license; confirm permission before
redistributing this snapshot. Custom FiveM resources may supply other sounds.

Run `python3 lsp/gta_audio/update.py` to download the pinned source, validate
its `AudioName` and `AudioRef` fields, and atomically replace the gzip snapshot.
The script preserves the upstream JSON bytes and fixes the gzip timestamp and OS
header byte for deterministic output. To verify the existing snapshot against
the pinned source without changing it, run `python3 lsp/gta_audio/update.py --check`.
When updating the source revision, change `REVISION` in the script and the
recorded commit above, review the data changes, and run
`go test ./lsp -run TestFiveMGTAAudioCompletion`.
