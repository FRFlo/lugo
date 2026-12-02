# GTA V interior names and origins

`interiors.txt` contains names, DLC names and MLO origins extracted from
[`mloInteriors.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/mloInteriors.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. The upstream repository
has no stated license; confirm permission before redistributing this snapshot.
Reproduce it with `python3 lsp/gta_interiors/update.py`.

The native documentation lists some matching names as interior types, but this
is not proof that every MLO name is accepted. Suggestions are candidates only.
Coordinates describe instance origins, not boundaries: proximity does not prove
that a point lies in an interior, nor predict the native's return value. Custom
resources and other game builds can have different interiors.
