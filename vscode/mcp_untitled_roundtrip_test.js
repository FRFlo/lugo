const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { writeSnapshot } = require('./mcp_sync');
const { createApplyBridge } = require('./mcp_apply');
async function run() {
const temp = fs.mkdtempSync(path.join(os.tmpdir(),'lugo-untitled-'));
try {
 const root=path.join(temp,'workspace');fs.mkdirSync(root);
 const store=writeSnapshot(root,[{uri:'untitled:Untitled-1',languageId:'lua',text:'local unsaved = 1\n',version:1}],path.join(temp,'private'));
 const snapshot=JSON.parse(fs.readFileSync(store.snapshot,'utf8'));
 assert.equal(snapshot.untitled['untitled:Untitled-1'].text,'local unsaved = 1\n');
 assert.equal(snapshot.untitled['untitled:Untitled-1'].version,1);
 assert.deepEqual(snapshot.files,{});
 let text=snapshot.untitled['untitled:Untitled-1'].text, version=1;
 const document={uri:{scheme:'untitled',toString:()=> 'untitled:Untitled-1'},languageId:'lua',get version(){return version},getText:()=>text};
 const vscode={
  Range:class {constructor(...values){this.values=values}},
  WorkspaceEdit:class {constructor(){this.entries=[]}replace(uri,range,value){this.entries.push({uri,range,value})}},
  workspace:{textDocuments:[document],openTextDocument:async()=>document,applyEdit:async edit=>{for(const entry of edit.entries){text=entry.value;version++}return true}},
 };
 const bridge=createApplyBridge(vscode,root,store.dir);
 try {
  const applied=await bridge.apply({operationId:'0123456789abcdef0123456789abcdef',path:'untitled:Untitled-1',version:1,sourceHash:bridge.hash(text),text:'local unsaved = 2\n'});
  assert.equal(applied.applied,true);
  assert.equal(document.getText(),'local unsaved = 2\n');
  assert.equal(document.version,2);
  await assert.rejects(bridge.apply({operationId:'1123456789abcdef0123456789abcdef',path:'untitled:Other',version:1,sourceHash:bridge.hash(text),text:'return 0\n'}),/authorized editor snapshot/);
  assert.equal(fs.readdirSync(root).length,0);
 } finally {await bridge.close()}
} finally {fs.rmSync(temp,{recursive:true,force:true})}
}
run().catch(error => { console.error(error); process.exitCode = 1; });
