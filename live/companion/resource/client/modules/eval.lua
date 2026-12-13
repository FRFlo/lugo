-- eval.run: the one method behind every eval.* action. Lugo sends the engine
-- text (live/eval/engine.lua) when this resource does not have it yet, so the
-- same file serves the server and the client: keep server/modules/eval.lua and
-- client/modules/eval.lua identical (a test checks it).

local Lugo = Lugo
local engine

Lugo.method('eval.run', function(params, ctx)
  local source, version = params.engine, params.version
  if type(source) == 'string' and (not engine or engine.version ~= version) then
    local chunk, err = load(source, '=lugo_eval', 't', _ENV)
    if not chunk then Lugo.fail('failed', 'the eval engine does not load: ' .. tostring(err)) end
    engine = chunk()
    rawset(_G, '__lugo_eval', engine)
    engine.attach(Lugo, source)
  end
  if not engine or engine.version ~= version then Lugo.fail('not_found', 'engine_missing') end
  params.cancelled = ctx.cancelled
  return Lugo.json.raw(engine.call(params))
end)
