# IPL and radio metadata

`metadata.txt` is a compact JSON snapshot extracted from
[`ipls.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/ipls.json)
and [`radioStations.json`](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/radioStations.json)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. It contains IPL DLC and
recorded position, and radio English label (when available) and raw genre code.
Run `python3 lsp/gta_ipl_radio/update.py` to reproduce it, or add `--check` to
compare without writing. Data is a vanilla GTA V snapshot and may omit content
added by a server. An IPL position is a recorded reference point, not bounds or
a guarantee that the IPL is loaded. Genre codes are not translated into labels.

The upstream repository does not specify a license; confirm permission before
redistributing this snapshot.
