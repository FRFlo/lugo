-- server.command: submit one console line. The effect is not observable here;
-- the caller reads the console output from the timeline.

local Lugo = Lugo

Lugo.method('server.command', function(params)
  local command = Lugo.check.string(params, 'command')
  if command == '' or #command > 1000 or command:find('[%c]') then
    Lugo.fail('invalid_argument', 'command must be one non-empty line without control characters')
  end
  ExecuteCommand(command)
  return { submitted = true }
end)

-- lugo_players prints the connected players, one JSON line each. The guided
-- setup reads it to learn the tester's identifier, which is needed before any
-- client can be declared. Only the server console may run it.
RegisterCommand('lugo_players', function(source)
  if source ~= 0 then return end
  local players = GetPlayers()
  if #players == 0 then print('lugo_players: nobody is connected') end
  for _, player in ipairs(players) do
    local license
    for _, identifier in ipairs(GetPlayerIdentifiers(player)) do
      if identifier:match('^license:') then license = identifier end
    end
    print('lugo_players: ' .. Lugo.json.encode({ id = tonumber(player), name = GetPlayerName(player), identifier = license }))
  end
end, true)
