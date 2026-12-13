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
