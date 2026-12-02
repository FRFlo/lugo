# GTA V speech index

`speeches.txt` is a compact index derived from
[`speeches.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/speeches.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. The first line holds
all distinct speech names; following lines hold a voice name and its distinct
speech names, separated by tabs. Indices of individual recorded variations are
not used as native argument values. This is a vanilla snapshot, and FiveM
resources can provide additional voices or speeches.

Reproduce it with `python3 lsp/gta_speech/update.py`, or compare the current
index with `python3 lsp/gta_speech/update.py --check`. The script validates
its input before atomically replacing the snapshot. The upstream repository
does not specify a license; confirm permission before redistributing this data.
