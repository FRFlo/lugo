# GTA V animation catalog

`animDictsCompact.txt` is derived from
[`animDictsCompact.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/animDictsCompact.json)
in [DurtyFree/gta-v-data-dumps](https://github.com/DurtyFree/gta-v-data-dumps),
commit `b65684e00f689fdec405c5f1055322c802d3c895`. The upstream repository
does not specify a license; confirm permission before redistributing this snapshot.

Reproduce the snapshot with:

```sh
python3 lsp/gta_animations/update.py
```

Each UTF-8 line contains a dictionary name followed by its animation names,
separated by tabs and terminated by LF. The script validates the upstream data
before atomically replacing the snapshot. To update the source revision, change
`REVISION` in the script and the links and commit above, then review the diff.
The catalog describes vanilla GTA V; resources can add their own animations.
