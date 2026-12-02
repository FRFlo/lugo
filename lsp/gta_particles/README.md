# GTA V particle dictionaries

`dictionaries.txt` contains the distinct `DictionaryName` values from
[particleEffectsCompact.json](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/particleEffectsCompact.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. Run
`python3 lsp/gta_particles/update.py` to reproduce it. The upstream project
has no stated license; confirm permission before redistributing this snapshot.

This list is a vanilla GTA V snapshot and does not include every custom asset.
The effect names are not suggested based on an earlier `UseParticleFxAsset`
call: that native changes the asset for a subsequent call, and branches or
other calls make a naive preceding-call match unreliable.
