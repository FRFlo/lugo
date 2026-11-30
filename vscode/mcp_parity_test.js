const assert = require('node:assert/strict');
const fs = require('node:fs');
const { registerMcp } = require('./mcp');
const exists = fs.existsSync;
fs.existsSync = () => true;
try {
  let provider, configChanged, changed = 0;
  const folder = {name:'project',uri:{scheme:'file',fsPath:'/project'}};
  const workspace = {workspaceFolders:[folder],getConfiguration:()=>({get:()=>true}),onDidChangeWorkspaceFolders:()=>({dispose(){}}),onDidChangeConfiguration:fn=>(configChanged=fn,{dispose(){}})};
  class EventEmitter { constructor(){this.event=()=>{}} fire(){changed++} dispose(){} }
  class Definition { constructor(label,command,args,env){Object.assign(this,{label,command,args,env})} }
  const vscode={workspace,EventEmitter,McpStdioServerDefinition:Definition,lm:{registerMcpServerDefinitionProvider:(_,p)=>(provider=p,{dispose(){}})}};
  registerMcp(vscode,{extensionPath:'/extension',subscriptions:[]},()=>({knownGlobals:['ProjectGlobal'],diagShadowing:false}));
  const definition=provider.provideMcpServerDefinitions()[0];
  const options=JSON.parse(definition.env.LUGO_MCP_OPTIONS);
  assert.deepEqual(options.knownGlobals,['ProjectGlobal']);
  assert.equal(options.diagShadowing,false);
  configChanged({affectsConfiguration:key=>key==='lugo'});
  assert.ok(changed>0,'Lugo setting changes must refresh MCP definitions');
} finally {fs.existsSync=exists}
