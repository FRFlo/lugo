# GTA V ped decorations

`decorations.json.gz` contains collection names and hashes and their overlay
names, hashes, gender and zone, extracted from
[`pedOverlayCollections.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/pedOverlayCollections.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. Regenerate with
`python3 lsp/gta_decorations/update.py`; the script validates the upstream
schema before atomic replacement and writes deterministic gzip bytes.

The upstream repository does not specify a license; confirm permission before
redistributing this snapshot. Custom resources may define other collections and
overlays. The pairs are used by [ADD_PED_DECORATION_FROM_HASHES](https://github.com/citizenfx/natives/blob/master/PED/AddPedDecorationFromHashes.md)
and [GET_PED_DECORATION_ZONE_FROM_HASHES](https://github.com/citizenfx/natives/blob/master/PED/GetPedDecorationZoneFromHashes.md).
