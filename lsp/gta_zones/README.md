# GTA V zone bounds

`zones.txt` contains names, display names and 3D bounding boxes derived from
[`zones.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/zones.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. The upstream repository
has no stated license; confirm permission before redistributing this snapshot.

Reproduce it with `python3 lsp/gta_zones/update.py`. The script validates all
coordinates and replaces the snapshot atomically. Upstream contains 25 boxes
with inverted limits; these boxes are omitted, so coverage is incomplete. Boxes
may overlap or differ
from the game's current data: matching them yields candidates, not a prediction
of the zone returned by the native.
