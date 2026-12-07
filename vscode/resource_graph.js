const crypto = require("node:crypto");

// Group resources by their actual parent URI, keeping missing resources separate.
function graphLayout(nodes) {
 const byFolder = new Map();
 for (const node of nodes) {
  const folder = node.manifest ? node.id.replace(/\/$/, '').replace(/\/[^/]*$/, '') : '';
  if (!byFolder.has(folder)) byFolder.set(folder, []);
  byFolder.get(folder).push(node);
 }
 const folders = [...byFolder.keys()].filter(Boolean).sort();
 const parts = folders.map(folder => folder.split('/'));
 let common = 0;
 while (parts.length && parts.every(p => common < p.length - 1 && p[common] === parts[0][common])) common++;
 const positions = new Map(), groups = [];
 let x = 0, y = 0, rowHeight = 0;
 const rowWidth = Math.max(1800, Math.ceil(Math.sqrt(byFolder.size) * 1.2) * 620);
 for (const folder of [...folders, ...(byFolder.has('') ? [''] : [])]) {
  const members = byFolder.get(folder).slice().sort((a,b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
  const width = 560, height = 100 + Math.ceil(members.length / 3) * 70;
  if (x && x + width > rowWidth) { x = 0; y += rowHeight + 80; rowHeight = 0; }
  let label = folder ? folder.split('/').slice(common).join('/') : 'Missing resources';
  try { label = decodeURIComponent(label); } catch { /* Keep malformed URIs readable. */ }
  groups.push({x, y, width, height, label, ids: members.map(node => node.id)});
  members.forEach((node, i) => positions.set(node.id, {x: x + 65 + i % 3 * 175, y: y + 100 + Math.floor(i / 3) * 70}));
  x += width + 60;
  rowHeight = Math.max(rowHeight, height);
 }
 return {positions, groups};
}

// Neighbours stay grouped by folder; bidirectional neighbours occupy the output side.
function graphFocusLayout(nodes, edges, selected) {
 const incoming = new Set(), outgoing = new Set();
 for (const edge of edges) {
  if (edge.to === selected && edge.from !== selected) incoming.add(edge.from);
  if (edge.from === selected && edge.to !== selected) outgoing.add(edge.to);
 }
 const positions = new Map([[selected, {x: 0, y: 0}]]), groups = [];
 for (const [ids, x] of [[incoming, -1000], [outgoing, 700]]) {
  const members = nodes.filter(node => ids.has(node.id) && (x > 0 || !outgoing.has(node.id)));
  const folderGroups = graphLayout(members).groups;
  let y = 0;
  for (const group of folderGroups) {
   const height = 80 + group.ids.length * 65;
   groups.push({...group, x, y, width: 500, height});
   group.ids.forEach((id, i) => positions.set(id, {x: x + 250, y: y + 75 + i * 65}));
   y += height + 35;
  }
  for (const group of groups.filter(group => group.x === x)) group.y -= y / 2;
  for (const node of members) positions.get(node.id).y -= y / 2;
 }
 return {positions, groups};
}

// Draw each common trunk once, with separate directional branches at its ends.
function graphFocusSegments(edges, positions, selected) {
 const center = positions.get(selected), buckets = new Map(), seen = new Set(), segments = [];
 if (!center) return segments;
 for (const edge of edges) {
  if (edge.from !== selected && edge.to !== selected) continue;
  const key = JSON.stringify([edge.from, edge.to]);
  if (seen.has(key)) continue;
  seen.add(key);
  if (edge.from === edge.to) { segments.push({loop:true, direction:'outgoing'}); continue; }
  const incoming = edge.to === selected, node = positions.get(incoming ? edge.from : edge.to);
  if (!node) continue;
  const side = node.x < center.x ? -1 : 1, direction = incoming ? 'incoming' : 'outgoing';
  const bucketKey = direction + side;
  if (!buckets.has(bucketKey)) buckets.set(bucketKey, {direction, side, nodes:[]});
  buckets.get(bucketKey).nodes.push(node);
 }
 for (const {direction, side, nodes} of buckets.values()) {
  const offset = direction === 'incoming' ? -9 : 9;
  const bus = center.x + side * (direction === 'incoming' ? 445 : 475);
  const cy = center.y + offset, ys = nodes.map(node => node.y + offset);
  segments.push({x1:bus,y1:Math.min(cy,...ys),x2:bus,y2:Math.max(cy,...ys),direction});
  segments.push({x1:direction === 'incoming' ? bus : center.x + side * 190,y1:cy,x2:direction === 'incoming' ? center.x + side * 190 : bus,y2:cy,direction,arrow:direction === 'incoming'});
  for (const node of nodes) {
   const port = node.x - side * 190, y = node.y + offset;
   segments.push({x1:direction === 'incoming' ? port : bus,y1:y,x2:direction === 'incoming' ? bus : port,y2:y,direction,arrow:direction === 'outgoing'});
  }
 }
 return segments;
}

function graphFilterEdges(edges, kind, direction, selected, query = '') {
 const term = query.trim().toLowerCase();
 return edges.filter(edge => (!kind || edge.kind === kind) && (!term || (edge.detail || '').toLowerCase().includes(term)) && (!selected || direction === 'all' || (direction === 'incoming' ? edge.to === selected : edge.from === selected)));
}

function graphHTML() {
 const nonce = crypto.randomBytes(16).toString("base64");
 return `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-${nonce}'"><meta name="viewport" content="width=device-width, initial-scale=1"><style>
 body { color:var(--vscode-foreground);background:var(--vscode-editor-background);font:var(--vscode-font-size) var(--vscode-font-family);margin:0 } header { display:flex;align-items:center;gap:10px;padding:12px;flex-wrap:wrap;border-bottom:1px solid var(--vscode-panel-border) } h1 { font-size:1.2em;margin:0 } input,button { color:var(--vscode-input-foreground);background:var(--vscode-input-background);border:1px solid var(--vscode-input-border, transparent);padding:6px } button { cursor:pointer } #status,.hint { color:var(--vscode-descriptionForeground) } #layout { display:flex;height:calc(100vh - 60px) } #canvas { flex:1;min-width:0;overflow:hidden;touch-action:none;cursor:grab } #canvas:active { cursor:grabbing } svg { display:block;width:100%;height:100% } aside { width:300px;overflow:auto;padding:12px;border-left:1px solid var(--vscode-panel-border) } aside ul { padding-left:20px } aside li { display:flex;align-items:flex-start;gap:4px;margin-bottom:8px;overflow-wrap:anywhere } aside li button:first-child { flex:1;min-width:0;text-align:left;overflow-wrap:anywhere } .edge { stroke:var(--vscode-descriptionForeground);stroke-width:1.5;opacity:.65;fill:none } .node circle { fill:var(--vscode-button-background);stroke:var(--vscode-editor-background);stroke-width:2 } .node.selected circle { stroke:var(--vscode-focusBorder);stroke-width:4 } .node.missing circle { fill:var(--vscode-editorWarning-foreground) } .node text { fill:var(--vscode-foreground);paint-order:stroke;stroke:var(--vscode-editor-background);stroke-linejoin:round } .node { cursor:pointer } .overview .node text { display:none } .overview .node:hover text, .overview .node:focus text, .overview .node.match text { display:block } .dim { opacity:.1 } @media(max-width:700px){aside{width:180px}}
 .edge.incoming { stroke:var(--vscode-charts-blue, #75beff);opacity:.9;stroke-width:2;stroke-dasharray:6 3 } .edge.outgoing { stroke:var(--vscode-charts-orange, #d7ba7d);opacity:.9;stroke-width:2 } .node rect { fill:var(--vscode-editorWidget-background, var(--vscode-input-background));stroke:var(--vscode-panel-border);stroke-width:2 } .node.selected rect { stroke:var(--vscode-focusBorder);stroke-width:4 } .node.missing rect { stroke:var(--vscode-editorWarning-foreground) } .node:hover rect,.node:focus rect { stroke:var(--vscode-focusBorder) } .node text { paint-order:normal;stroke:none;pointer-events:none } .overview .node text { display:block } .filters { display:grid;grid-template-columns:1fr 1fr;gap:8px;margin:12px 0 } .filters .relation-search { grid-column:1 / -1 } .filters label { display:grid;gap:4px;color:var(--vscode-descriptionForeground) } select { min-width:0;padding:6px;color:var(--vscode-dropdown-foreground);background:var(--vscode-dropdown-background);border:1px solid var(--vscode-dropdown-border, transparent) }
 </style></head><body><header><h1>Resource graph</h1><input id="search" type="search" placeholder="Find a resource" aria-label="Find a resource"><button id="reset">Fit graph</button><button id="refresh">Refresh</button><label><input id="all-links" type="checkbox"> Overview links</label><span id="status" role="status">Loading…</span></header><div id="layout"><div id="canvas"><svg id="graph" aria-label="Directed resource relationships"></svg></div><aside><h2 id="selection">All relations</h2><div class="filters"><label class="relation-search">Relation name<input id="relation-search" type="search" placeholder="Event, export, convar…"></label><label>Relation type<select id="kind"><option value="">All types</option></select></label><label>Direction<select id="direction" disabled><option value="all">Both directions</option><option value="incoming">Incoming</option><option value="outgoing">Outgoing</option></select></label></div><p id="filter-count" class="hint" role="status"></p><p class="hint">Select a resource to display its links: dashed lines are incoming, solid lines are outgoing. Parallel relations share a line; every relation is listed below. Overview links displays all connections at once. Drag nodes or the canvas, and scroll to zoom. Yellow resources were not found.</p><p class="hint">Static references only. Dynamic calls and compiled scripts may be missing.</p><p id="unanalysed" class="hint" hidden></p><button id="open" hidden>Open manifest</button><button id="clear" hidden>Show all</button><div id="matches"></div><ul id="relations"></ul></aside></div><script nonce="${nonce}">
 const vscode=acquireVsCodeApi(),svg=document.getElementById('graph'),canvas=document.getElementById('canvas'),status=document.getElementById('status'),search=document.getElementById('search'),list=document.getElementById('relations'),selection=document.getElementById('selection'),openButton=document.getElementById('open'),clearButton=document.getElementById('clear');
 const graphLayout=${graphLayout.toString()},graphFocusLayout=${graphFocusLayout.toString()},graphFocusSegments=${graphFocusSegments.toString()},graphFilterEdges=${graphFilterEdges.toString()},kindFilter=document.getElementById('kind'),directionFilter=document.getElementById('direction'),relationSearch=document.getElementById('relation-search');
 let data={nodes:[],edges:[]},positions=new Map(),groups=[],nodeElements=new Map(),edgeElements=new Map(),selected='',view={x:-500,y:-500,w:1000,h:1000},drag=null;
 const element=(tag,attrs)=>{const e=document.createElementNS('http://www.w3.org/2000/svg',tag);for(const [k,v] of Object.entries(attrs))e.setAttribute(k,v);return e;};
 function applyView(){svg.setAttribute('viewBox',[view.x,view.y,view.w,view.h].join(' '));const rect=svg.getBoundingClientRect(),scale=Math.min(rect.width/view.w,rect.height/view.h);if(!scale)return;for(const node of nodeElements.values()){const label=node.querySelector('text'),name=label.dataset.name,width=selected?380:150,limit=Math.max(0,Math.floor((width*scale-12)/7));label.setAttribute('font-size',12/scale);label.setAttribute('y',4/scale);label.textContent=limit<4?'':name.length>limit?name.slice(0,limit-1)+'…':name;}for(const label of svg.querySelectorAll('.group-label')){label.setAttribute('font-size',10/scale);const name=label.dataset.name,limit=Math.max(4,Math.floor(520*scale/6));label.textContent=name.length>limit?'…'+name.slice(-(limit-1)):name;}}
 function filteredEdges(){return graphFilterEdges(data.edges,kindFilter.value,directionFilter.value,selected,relationSearch.value);}
 function related(){const ids=new Set([selected]);if(selected)filteredEdges().forEach(e=>{if(e.from===selected)ids.add(e.to);if(e.to===selected)ids.add(e.from);});return ids;}
 function fit(){const ids=selected?related():null,points=[...positions].filter(([id])=>!ids||ids.has(id)).map(([,p])=>p);if(!points.length){view={x:-500,y:-500,w:1000,h:1000};}else{const xs=points.map(p=>p.x),ys=points.map(p=>p.y),margin=selected?260:100,minX=Math.min(...xs)-margin,maxX=Math.max(...xs)+margin,minY=Math.min(...ys)-100,maxY=Math.max(...ys)+100;const w=Math.max(300,maxX-minX),h=Math.max(300,maxY-minY);view={x:(minX+maxX-w)/2,y:(minY+maxY-h)/2,w,h};}applyView();}
 function point(e){const rect=svg.getBoundingClientRect(), scale=Math.min(rect.width/view.w,rect.height/view.h), offsetX=(rect.width-view.w*scale)/2,offsetY=(rect.height-view.h*scale)/2;return {x:view.x+(e.clientX-rect.left-offsetX)/scale,y:view.y+(e.clientY-rect.top-offsetY)/scale};}
 function layout(){({positions,groups}=graphLayout(data.nodes));fit();}
 function selectResource(id){selected=id;search.value='';directionFilter.disabled=!id;if(!id)directionFilter.value='all';if(id)({positions,groups}=graphFocusLayout(data.nodes,filteredEdges(),id));else ({positions,groups}=graphLayout(data.nodes));fit();draw();}
 function edgePath(edge){const a=positions.get(edge.from),b=positions.get(edge.to);if(edge.from===edge.to)return 'M '+a.x+' '+(a.y-21)+' v -30 h 105 v 30 h -30';const direction=b.x>=a.x?1:-1,mid=(a.x+b.x)/2;return 'M '+(a.x+direction*75)+' '+a.y+' H '+mid+' V '+b.y+' H '+(b.x-direction*75);}
 function drawEdges(){const layer=document.getElementById('edges');if(!layer)return;layer.replaceChildren();if(selected){for(const s of graphFocusSegments(filteredEdges(),positions,selected)){let d;if(s.loop){const p=positions.get(selected);d='M '+(p.x-120)+' '+(p.y-25)+' v -45 h 240 v 45';}else d='M '+s.x1+' '+s.y1+' L '+s.x2+' '+s.y2;const line=element('path',{d,class:'edge '+s.direction,'vector-effect':'non-scaling-stroke'});if(s.arrow||s.loop)line.setAttribute('marker-end','url(#arrow)');layer.append(line);}return;}if(!document.getElementById('all-links').checked)return;const seen=new Set();for(const edge of filteredEdges()){const key=JSON.stringify([edge.from,edge.to]);if(seen.has(key)||!positions.has(edge.from)||!positions.has(edge.to))continue;seen.add(key);layer.append(element('path',{d:edgePath(edge),class:'edge','marker-end':'url(#arrow)','vector-effect':'non-scaling-stroke'}));}}
 function draw(){svg.replaceChildren();svg.classList.toggle('overview',!selected&&data.nodes.length>80);nodeElements=new Map();edgeElements=new Map();const defs=element('defs',{}),marker=element('marker',{id:'arrow',viewBox:'0 0 10 10',refX:'9',refY:'5',markerWidth:'6',markerHeight:'6',orient:'auto-start-reverse'});marker.append(element('path',{d:'M 0 0 L 10 5 L 0 10 z',fill:'var(--vscode-descriptionForeground)'}));defs.append(marker);svg.append(defs);
 const q=search.value.toLowerCase(),matched=new Set(data.nodes.filter(x=>x.name.toLowerCase().includes(q)).map(x=>x.id)),neighbors=related();
 groups.forEach(group=>{if(selected&&!group.ids.some(id=>neighbors.has(id)))return;const box=element('rect',{x:group.x,y:group.y,width:group.width,height:group.height,rx:12,fill:'var(--vscode-editor-background)',stroke:'var(--vscode-panel-border)','stroke-width':2});const label=element('text',{x:group.x+20,y:group.y+35,fill:'var(--vscode-descriptionForeground)',class:'group-label'});label.dataset.name=group.label;const title=element('title',{});title.textContent=group.label;box.append(title);svg.append(box,label);});
 const edgeLayer=element('g',{id:'edges'});svg.append(edgeLayer);drawEdges();
 data.nodes.forEach(node=>{if(selected&&!neighbors.has(node.id))return;const p=positions.get(node.id),dim=(q&&!matched.has(node.id))||(selected&&!neighbors.has(node.id)),width=selected?380:150,height=selected?50:40;const g=element('g',{class:'node'+(q&&matched.has(node.id)?' match':'')+(!node.manifest?' missing':'')+(selected===node.id?' selected':'')+(dim?' dim':''),transform:'translate('+p.x+' '+p.y+')',tabindex:'0',role:'button','aria-label':node.name});const card=element('rect',{x:-width/2,y:-height/2,width,height,rx:8,'vector-effect':'non-scaling-stroke'}),label=element('text',{x:0,y:4,'text-anchor':'middle'});label.dataset.name=node.name;const title=element('title',{});title.textContent=node.name+' · '+(node.manifest||'Resource not found in workspace');g.append(card,label,title);g.addEventListener('pointerdown',e=>{e.stopPropagation();if(selected!==node.id)selectResource(node.id);drag={node:node.id,moved:false};canvas.setPointerCapture(e.pointerId);});g.addEventListener('keydown',e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();selectResource(node.id);}});svg.append(g);nodeElements.set(node.id,g);});
 const matches=document.getElementById('matches');matches.replaceChildren();if(q){data.nodes.filter(x=>matched.has(x.id)).slice(0,100).forEach(node=>{const button=document.createElement('button');button.textContent=node.name;button.addEventListener('click',()=>{selectResource(node.id);});matches.append(button);});} const edgeIndexes=new Map(data.edges.map((edge,index)=>[edge,index])),names=new Map(data.nodes.map(x=>[x.id,x.name])),current=data.nodes.find(x=>x.id===selected);selection.textContent=current?current.name:'All relations';const unanalysed=document.getElementById('unanalysed');unanalysed.hidden=!current||!current.unanalysed?.length;unanalysed.textContent=unanalysed.hidden?'':'Compiled scripts may be incompletely analysed: '+current.unanalysed.join(', ');openButton.hidden=!current||!current.manifest;clearButton.hidden=!current;list.replaceChildren();filteredEdges().filter(e=>(!q||matched.has(e.from)||matched.has(e.to))&&(!selected||e.from===selected||e.to===selected)).sort((a,b)=>Number(a.from===a.to)-Number(b.from===b.to)).forEach(e=>{const li=document.createElement('li');const target=selected===e.from?e.to:e.from,button=document.createElement('button');button.textContent=(names.get(e.from)||e.from)+' → '+(names.get(e.to)||e.to)+' · '+e.kind+(e.detail?' · '+e.detail:'');button.addEventListener('click',()=>{selectResource(target);});li.append(button);const index=edgeIndexes.get(e);if(data.locations&&data.locations[index]){const source=document.createElement('button');source.textContent='Location';source.title='Open a source occurrence or compiled script declaration';source.setAttribute('aria-label','Open location: '+button.textContent);source.addEventListener('click',()=>vscode.postMessage({source:index}));li.append(source);}list.append(li);});const visible=filteredEdges().filter(e=>!selected||e.from===selected||e.to===selected).length,total=selected?data.edges.filter(e=>e.from===selected||e.to===selected).length:data.edges.length;document.getElementById('filter-count').textContent=visible+' of '+total+' relations';status.textContent=data.nodes.length+' resources · '+data.edges.length+' relations';applyView();}
 canvas.addEventListener('pointerdown',e=>{drag={point:point(e)};canvas.setPointerCapture(e.pointerId);});canvas.addEventListener('pointermove',e=>{if(!drag)return;const p=point(e);if(drag.node){positions.set(drag.node,p);nodeElements.get(drag.node).setAttribute('transform','translate('+p.x+' '+p.y+')');drawEdges();}else{view.x+=drag.point.x-p.x;view.y+=drag.point.y-p.y;applyView();}});canvas.addEventListener('pointerup',()=>{drag=null;});canvas.addEventListener('pointercancel',()=>{drag=null;});canvas.addEventListener('wheel',e=>{e.preventDefault();const p=point(e),factor=Math.exp(Math.max(-1,Math.min(1,e.deltaY*.001)));if(view.w*factor<100||view.w*factor>100000)return;view.x=p.x+(view.x-p.x)*factor;view.y=p.y+(view.y-p.y)*factor;view.w*=factor;view.h*=factor;applyView();},{passive:false});
 window.addEventListener('message',e=>{if(e.data.error){status.textContent=e.data.error;return;}data=e.data;selected='';directionFilter.value='all';directionFilter.disabled=true;const previous=kindFilter.value;kindFilter.replaceChildren(new Option('All types',''));[...new Set(data.edges.map(edge=>edge.kind))].sort().forEach(kind=>kindFilter.add(new Option(kind,kind)));kindFilter.value=[...kindFilter.options].some(option=>option.value===previous)?previous:'';layout();draw();});search.addEventListener('input',draw);function applyFilters(){if(selected){({positions,groups}=graphFocusLayout(data.nodes,filteredEdges(),selected));fit();}draw();}for(const filter of [kindFilter,directionFilter])filter.addEventListener('change',applyFilters);relationSearch.addEventListener('input',applyFilters);document.getElementById('all-links').addEventListener('change',draw);document.getElementById('reset').addEventListener('click',fit);document.getElementById('refresh').addEventListener('click',()=>{status.textContent='Loading…';vscode.postMessage({refresh:true});});clearButton.addEventListener('click',()=>selectResource(''));openButton.addEventListener('click',()=>{const node=data.nodes.find(x=>x.id===selected);if(node&&node.manifest)vscode.postMessage({open:node.manifest});});vscode.postMessage({refresh:true});
 </script></body></html>`;
}
function openResourceGraph(vscode, context, getClient) {
 const panel = vscode.window.createWebviewPanel("lugo.resourceGraph", "FiveM Resource Graph", vscode.ViewColumn.One, {enableScripts:true});
 panel.webview.html = graphHTML();
 let locations = {};
 panel.webview.onDidReceiveMessage(async message => {
  if (message.refresh) { try { const client=getClient(); if (!client) throw new Error("Language server is not ready"); const overlays = (vscode.workspace.textDocuments || []).filter(doc => doc.isDirty && doc.uri.scheme === "file" && vscode.workspace.getWorkspaceFolder(doc.uri) && /\.(?:js|ts|jsx|tsx|vue|cs|html?)$/i.test(doc.uri.fsPath)).map(doc => ({uri:doc.uri.toString(), text:doc.getText()})); const graph = await client.sendRequest("lugo/resourceGraph", {overlays}); locations = graph.locations || {}; await panel.webview.postMessage(graph); } catch (error) { await panel.webview.postMessage({error: `Unable to load graph: ${error.message}`}); } }
  else if (Number.isInteger(message.source) && locations[message.source]) {
   const location=locations[message.source], uri=vscode.Uri.parse(location.uri), start=location.range?.start, end=location.range?.end;
   if (uri.scheme === "file" && [start?.line,start?.character,end?.line,end?.character].every(n=>Number.isSafeInteger(n)&&n>=0)) {
    await vscode.window.showTextDocument(uri,{selection:new vscode.Range(start.line,start.character,end.line,end.character),preview:true});
   }
  }
  else if (message.open && typeof message.open === "string") { const uri=vscode.Uri.parse(message.open); if (uri.scheme === "file") await vscode.commands.executeCommand("vscode.open",uri); }
 }, null, context.subscriptions);
}
module.exports = { openResourceGraph, graphHTML, graphLayout, graphFocusLayout, graphFocusSegments, graphFilterEdges };
