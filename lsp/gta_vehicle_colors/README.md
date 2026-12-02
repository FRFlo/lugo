# Vehicle colour snapshot

`colors.txt` is derived from
[`vehicleColors.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/vehicleColors.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. Regenerate it with
`python3 lsp/gta_vehicle_colors/update.py`. It retains the explicit indices,
paint names and hex colours for vehicle paint, xenon and window tints.

The upstream repository does not specify a license; confirm permission before
redistributing this snapshot. Vehicle content can depend on the game build and
custom resources, so unknown values are not errors. Window and plate names in
the upstream translated labels do not consistently match the native enums;
Lugo uses the explicit CitizenFX enum names instead.
