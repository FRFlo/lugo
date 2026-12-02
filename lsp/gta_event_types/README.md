# GTA event type snapshot

`event_types.txt` is derived from the C `enum eEventType` declaration in
[DurtyFree/gta-v-data-dumps](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/eEventType.txt)
at commit `b65684e00f689fdec405c5f1055322c802d3c895`. The enum assigns
consecutive integer values unless an explicit value overrides them. Reproduce
it with `python3 lsp/gta_event_types/update.py`.

IDs can shift between game builds. Suggestions and hover are informative for
this snapshot and do not validate unknown values. CitizenFX links to the same
kind of declaration in its [event native documentation](https://github.com/citizenfx/natives/blob/master/EVENT/AddShockingEventForEntity.md).
The upstream repository does not specify a license; confirm permission before
redistributing this snapshot.
