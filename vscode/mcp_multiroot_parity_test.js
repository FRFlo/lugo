const assert = require('node:assert/strict');
const fs = require('node:fs');
const { registerMcp } = require('./mcp');
const exists = fs.existsSync; fs.existsSync = () => true;
try {
  let provider;
  const folder = p => ({name:p,uri:{scheme:'file',fsPath:p}});
  const workspace={workspaceFolders:[folder('/project-a'),folder('/project-b')],getConfiguration:()=>({get:()=>true}),onDidChangeWorkspaceFolders:()=>({dispose(){}}),onDidChangeConfiguration:()=>({dispose(){}})};
  class EventEmitter {constructor(){this.event=()=>{}} fire(){} dispose(){}}
  class Definition {constructor(label,command,args,env){Object.assign(this,{label,command,args,env})}}
  registerMcp({workspace,EventEmitter,McpStdioServerDefinition:Definition,lm:{registerMcpServerDefinitionProvider:(_,p)=>(provider=p,{dispose(){}})}},{extensionPath:'/extension',subscriptions:[]},()=>({}));
  const definitions=provider.provideMcpServerDefinitions();
  assert.equal(definitions.length,2);
  for (const def of definitions) {
    assert.deepEqual(JSON.parse(def.env.LUGO_MCP_WORKSPACE_FOLDERS).sort(),['/project-a','/project-b']);
    assert.deepEqual(Object.keys(JSON.parse(def.env.LUGO_MCP_SYNC_DIRS)).sort(),['/project-a','/project-b']);
    assert.ok(def.env.LUGO_MCP_SYNC_DIR);
  }
} finally {fs.existsSync=exists}
