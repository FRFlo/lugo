# GTA V model and weapon names

`models.json.gz` contains model names, unsigned hashes, English labels, DLC
names, and weapon-component associations extracted from [`vehicles.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/vehicles.json),
[`peds.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/peds.json),
[`ObjectList.ini`](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/ObjectList.ini),
and [`weapons.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/weapons.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. Run
`python3 lsp/gta_models/update.py` to reproduce the snapshot. It validates the
source and replaces the file atomically. The upstream repository has no stated
license; obtain permission before redistributing this snapshot.

These catalogues describe vanilla GTA V and are not exhaustive of models or
weapons added by FiveM resources. Missing values are never diagnosed.

Object hashes are calculated from the model name with the GTA JOAAT algorithm. Weapon-component suggestions are only offered when the associated weapon is statically known.
