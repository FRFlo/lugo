const assert = require("node:assert/strict");
const { openResourceGraph, graphLayout, graphFocusLayout, graphFocusSegments, graphFilterEdges } = require("./resource_graph");

const layout = graphLayout([
 {id:"file:///workspace/resources/%5Bfl%5D/%5Bcore%5D/a",name:"a",manifest:"a"},
 {id:"file:///workspace/resources/%5Bfl%5D/%5Bcore%5D/b",name:"b",manifest:"b"},
 {id:"file:///workspace/resources/%5Bfl%5D/%5Bjobs%5D/c",name:"c",manifest:"c"},
 {id:"missing:x",name:"x"},
]);
assert.deepEqual(layout.groups.map(group => group.label), ["[core]", "[jobs]", "Missing resources"]);
assert.equal(layout.groups[0].ids.length, 2);
assert.notDeepEqual(layout.positions.get("file:///workspace/resources/%5Bfl%5D/%5Bcore%5D/a"), layout.positions.get("file:///workspace/resources/%5Bfl%5D/%5Bcore%5D/b"));
assert.equal(graphLayout([{id:"file:///workspace/resources/a",name:"a",manifest:"a"}]).groups[0].label, "resources");
const focusNodes = ['a','b','c','d'].map(name => ({id:'file:///resources/group/'+name,name,manifest:name}));
const [a,b,c,d] = focusNodes.map(node => node.id);
const focus = graphFocusLayout(focusNodes, [{from:b,to:a},{from:a,to:c},{from:a,to:d},{from:d,to:a},{from:b,to:a}], a);
assert.ok(focus.positions.get(b).x < focus.positions.get(a).x);
assert.ok(focus.positions.get(c).x > focus.positions.get(a).x);
assert.ok(focus.positions.get(d).x > focus.positions.get(a).x);
assert.equal(focus.positions.size, 4);
assert.equal(focus.groups.flatMap(group => group.ids).length, 3);
const segments = graphFocusSegments([{from:b,to:a},{from:b,to:a},{from:d,to:a},{from:a,to:d}], focus.positions, a);
assert.equal(segments.filter(segment => segment.arrow && segment.direction === 'incoming').length, 2);
assert.equal(segments.filter(segment => segment.arrow && segment.direction === 'outgoing').length, 1);
assert.equal(new Set(segments.map(segment => JSON.stringify(segment))).size, segments.length);
const relations = [{from:'a',to:'b',kind:'event'},{from:'b',to:'a',kind:'event'},{from:'a',to:'a',kind:'export'},{from:'b',to:'c',kind:'event'}];
assert.deepEqual(graphFilterEdges(relations, '', 'all', 'a'), relations);
assert.deepEqual(graphFilterEdges(relations, 'event', 'incoming', 'a'), [relations[1]]);
assert.deepEqual(graphFilterEdges(relations, '', 'outgoing', 'a'), [relations[0], relations[2]]);
assert.deepEqual(graphFilterEdges(relations, 'export', 'incoming', 'a'), [relations[2]]);
assert.deepEqual(graphFilterEdges(relations, 'event', 'incoming', ''), [relations[0], relations[1], relations[3]]);
const named = [{from:'a',to:'b',kind:'event',detail:'esx:openMenu'},{from:'b',to:'a',kind:'event',detail:'esx:closeMenu'},{from:'a',to:'b',kind:'export',detail:'openMenu'},{from:'a',to:'c',kind:'event'}];
assert.deepEqual(graphFilterEdges(named, 'event', 'outgoing', 'a', '  OPENmenu '), [named[0]]);
assert.deepEqual(graphFilterEdges(named, '', 'incoming', 'a', 'close'), [named[1]]);
assert.deepEqual(graphFilterEdges(named, '', 'all', '', 'missing'), []);
assert.deepEqual(graphFilterEdges(named, '', 'all', '', ' '), named);

(async () => {
 let receive, displayed, sent, request;
 const location = { uri: "file:///workspace/consumer.lua", range: { start: {line: 3, character: 2}, end: {line: 3, character: 8} } };
 const panel = { webview: { onDidReceiveMessage: handler => { receive = handler; }, postMessage: async message => { sent = message; } } };
 const vscode = {
  workspace: {textDocuments: [{isDirty:true, uri:{scheme:"file",fsPath:"/workspace/client.js",toString:()=>"file:///workspace/client.js"}, getText:()=>"emit('dirty')"}, {isDirty:false,uri:{scheme:"file",fsPath:"/workspace/saved.js"}}], getWorkspaceFolder: () => ({})},
  ViewColumn: {One: 1},
  Uri: {parse: value => ({scheme: value.split(":")[0], value})},
  Range: class { constructor(...args) { this.args = args; } },
  window: {createWebviewPanel: () => panel, showTextDocument: async (uri, options) => { displayed = {uri,options}; }},
  commands: {executeCommand: async () => {}},
 };
 openResourceGraph(vscode, {subscriptions: []}, () => ({sendRequest: async (method,params) => { request={method,params}; return {nodes: [], edges: [], locations: {"4": location}}; }}));
 await receive({refresh:true});
 assert.deepEqual(sent.locations[4], location);
 assert.deepEqual(request,{method:"lugo/resourceGraph",params:{overlays:[{uri:"file:///workspace/client.js",text:"emit('dirty')"}]}});
 await receive({source:4});
 assert.equal(displayed.uri.value, location.uri);
 assert.deepEqual(displayed.options.selection.args, [3,2,3,8]);
 displayed = undefined;
 await receive({source:5});
 assert.equal(displayed, undefined);
 console.log("resource graph source navigation tests passed");
})().catch(error => { console.error(error); process.exitCode = 1; });
