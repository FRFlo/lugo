const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { writeSnapshot } = require('./mcp_sync');
const temp = fs.mkdtempSync(path.join(os.tmpdir(),'lugo-untitled-'));
try {
 const root=path.join(temp,'workspace');fs.mkdirSync(root);
 const store=writeSnapshot(root,[{uri:'untitled:Untitled-1',text:'local unsaved = 1\n',version:1}],path.join(temp,'private'));
 const snapshot=JSON.parse(fs.readFileSync(store.snapshot,'utf8'));
 assert.equal(snapshot.untitled['untitled:Untitled-1'].text,'local unsaved = 1\n');
 assert.equal(snapshot.untitled['untitled:Untitled-1'].version,1);
} finally {fs.rmSync(temp,{recursive:true,force:true})}
