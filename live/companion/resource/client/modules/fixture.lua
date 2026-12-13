-- Client side of fixtures: the values only the game client can set or read.
local weathers = { 'EXTRASUNNY', 'CLEAR', 'CLOUDS', 'SMOG', 'FOGGY', 'OVERCAST', 'RAIN', 'THUNDER', 'CLEARING',
  'NEUTRAL', 'SNOW', 'BLIZZARD', 'SNOWLIGHT', 'XMAS', 'HALLOWEEN' }

local function weatherName(hash)
  for _, name in ipairs(weathers) do
    if GetHashKey(name) == hash then return name:lower() end
  end
end

-- fixture.world reports the clock and the weather the client currently shows.
Lugo.method('fixture.world', function()
  return {
    hour = GetClockHours(), minute = GetClockMinutes(),
    weather = weatherName(GetNextWeatherTypeHashName()), previousWeather = weatherName(GetPrevWeatherTypeHashName()),
  }
end)

-- fixture.vitals sets health and armour on the player's ped and reads them back.
Lugo.method('fixture.vitals', function(params)
  local entity = PlayerPedId()
  if type(params.health) == 'number' then SetEntityHealth(entity, math.floor(params.health)) end
  if type(params.armour) == 'number' then SetPedArmour(entity, math.floor(params.armour)) end
  return { health = GetEntityHealth(entity), armour = GetPedArmour(entity) }
end)
