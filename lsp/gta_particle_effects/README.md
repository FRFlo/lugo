# GTA V particle effects

`effects.txt` contains the dictionary-to-effect mapping extracted from
[particleEffectsCompact.json](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/particleEffectsCompact.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. Regenerate with
`python3 lsp/gta_particle_effects/update.py`.

The upstream project does not specify a license; confirm permission before
redistributing this snapshot. Custom resources may add dictionaries or effects.
`UseParticleFxAsset` applies to a subsequent particle call, so Lugo infers a
mapping only across adjacent statements with side-effect-free literal arguments or local variable reads.
