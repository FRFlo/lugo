-- command.run: submit one command line to the game console of this client.

local Lugo = Lugo

Lugo.method('command.run', function(params)
  local command = Lugo.check.string(params, 'command')
  if command == '' or #command > 1000 or command:find('[%c]') then
    Lugo.fail('invalid_argument', 'command must be one non-empty line without control characters')
  end
  ExecuteCommand(command)
  return { submitted = true }
end)
