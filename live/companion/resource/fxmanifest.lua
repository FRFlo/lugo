fx_version 'cerulean'
game 'gta5'
lua54 'yes'

name 'lugo_companion'
description 'Lugo live control companion for development servers. Never install on production.'
version '1'

shared_script 'shared/core.lua'

server_scripts {
  'server/core.lua',
  'server/modules/*.lua',
}

client_scripts {
  'client/core.lua',
  'client/modules/*.lua',
}

-- trace.lua is not listed: other resources load it with
-- shared_script '@lugo_companion/trace.lua'.
files { 'trace.lua' }
