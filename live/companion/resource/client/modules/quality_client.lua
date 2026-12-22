-- Client side of the quality feature: frame pacing measured inside the game.

local MAX_SECONDS = 120

local function percentile(sorted, p)
  local index = math.max(1, math.ceil(#sorted * p))
  return sorted[index]
end

Lugo.method('quality.frames', function(params, ctx)
  local seconds = tonumber(params.seconds)
  if not seconds or seconds < 1 or seconds > MAX_SECONDS then
    Lugo.fail('invalid_argument', 'seconds must be between 1 and ' .. MAX_SECONDS)
  end
  local frames, total = {}, 0
  local started = GetGameTimer()
  local deadline = started + math.floor(seconds * 1000)
  while GetGameTimer() < deadline and not ctx.cancelled() do
    Wait(0)
    local ms = GetFrameTime() * 1000.0
    frames[#frames + 1] = ms
    total = total + ms
  end
  if #frames == 0 then
    Lugo.fail('unavailable', 'no frame was rendered during the measurement')
  end
  local elapsed = math.max(1, GetGameTimer() - started) / 1000.0
  table.sort(frames)
  return {
    frames = #frames,
    seconds = elapsed,
    fps = #frames / elapsed,
    frameMs = {
      avg = total / #frames,
      p95 = percentile(frames, 0.95),
      max = frames[#frames],
    },
    luaMemoryKb = collectgarbage('count'),
  }
end)
