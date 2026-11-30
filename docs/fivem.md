# FiveM support


This fork is dedicated to FiveM support. Lugo activates FiveM metadata for files that belong to a detected
`fxmanifest.lua` or `__resource.lua` resource.

* **Manifest authoring:** `fxmanifest.lua` and `__resource.lua` get directive completion, hover and definition support from the embedded manifest reference. Manifest files do not expose runtime globals such as `Citizen`, `Wait`, `exports` or `source`.
* **Runtime profiles:** Files matched by the manifest are classified as `client`, `server` or `shared`. Client files see client + shared runtime metadata, server files see server + shared metadata, and shared or dual-listed files keep the shared intersection only. Plain Lua files outside a matched resource stay plain Lua.
* **Resource accounting:** Lugo warns when a Lua file sits inside a detected resource root but is not referenced by the active manifest. Unaccounted files stay isolated from the resource runtime surface until the manifest includes them.
* **Export/resource validation:** Lugo validates `exports.resourceName:methodName()` and `exports.resourceName.methodName` lookups against the addressed resource, warning for unknown resources and unknown exports.
* **Callable proxies & bridge metadata:** Imported exports and bridge callback values stay table-shaped, but Lugo still provides hover and signature help for their callable proxy surface.
* **Native helpers:** Client and server native helper docs are selected automatically from manifest metadata such as `fx_version`, `game`, `resource_manifest_version` and `use_experimental_fxv2_oal`. There is no separate FiveM setting for native bundle selection.
* **Event intelligence:** Event registrations and triggers are indexed globally, including built-in FiveM events such as `playerConnecting` and `playerDropped`. Completion, hover, definition, references, symbols and Code Lens respect client/server/shared profile visibility.
* **Resource graph:** Manifest includes, dependencies, scripts, files and unaccounted assets are tracked incrementally. Cross-resource `@resource/path.lua` references and exports are resolved through the graph.
* **Commands and convars:** Manifest `command`, `convar` and `convar_category` declarations are checked against literal uses, including scope, type and default conflicts.
* **NUI contracts:** Literal `RegisterNUICallback` and `SendNUIMessage` names are matched against local JavaScript handlers. Missing and unused handlers are reported with precise asset ranges.
* **Trust-boundary checks:** Event parameters are treated as untrusted until validated before reaching sensitive operations such as exports, SQL, HTTP, command execution or event forwarding.
* **Performance and SQL checks:** Low-confidence diagnostics flag tight `Wait(0)` loops, synchronous SQL, excessive network handlers, placeholder mismatches and optional annotated-table/column mismatches. Built-in adapter metadata covers `oxmysql` and `mysql-async`, and custom adapters can be configured.

