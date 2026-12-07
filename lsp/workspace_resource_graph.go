package lsp

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

type workspaceGraphNode struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Manifest   string   `json:"manifest,omitempty"`
	Unanalysed []string `json:"unanalysed,omitempty"`
}
type workspaceGraphEdge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
}
type workspaceGraph struct {
	Nodes     []workspaceGraphNode `json:"nodes"`
	Edges     []workspaceGraphEdge `json:"edges"`
	Locations map[int]Location     `json:"locations,omitempty"`
}

func (s *Server) workspaceResourceGraph(overlays map[string]string) workspaceGraph {
	result := workspaceGraph{Nodes: []workspaceGraphNode{}, Edges: []workspaceGraphEdge{}}
	if s.FiveMResourceGraph == nil {
		return result
	}
	graph := s.FiveMResourceGraph
	nodes := map[string]bool{}
	nodeIndexes := map[string]int{}
	compiledByRoot := map[string]map[string]bool{}
	edges := map[workspaceGraphEdge]bool{}
	locations := map[workspaceGraphEdge]Location{}
	setLocation := func(edge workspaceGraphEdge, loc Location) {
		if edge.From == "" || loc.URI == "" {
			return
		}
		old, ok := locations[edge]
		if !ok || loc.URI < old.URI || loc.URI == old.URI && (loc.Range.Start.Line < old.Range.Start.Line || loc.Range.Start.Line == old.Range.Start.Line && loc.Range.Start.Character < old.Range.Start.Character) {
			locations[edge] = loc
		}
	}
	for root, node := range graph.ByRoot {
		if node != nil && node.Resource != nil {
			entry := workspaceGraphNode{ID: root, Name: node.Name, Manifest: node.ManifestURI}
			compiled := map[string]bool{}
			compiledByRoot[root] = compiled
			for _, group := range [][]FiveMResourceGraphExpansion{node.ClientEntries, node.ServerEntries, node.SharedEntries} {
				for _, script := range group {
					if script.Entry != nil && script.Entry.EmittedName == "file" {
						continue
					}
					name := script.Pattern
					if script.Kind == FiveMResourceGraphExpansionInclude {
						name = script.Include
					}
					if strings.HasSuffix(strings.ToLower(name), ".dll") && !compiled[name] {
						compiled[name] = true
						entry.Unanalysed = append(entry.Unanalysed, name)
					}
				}
			}
			sort.Strings(entry.Unanalysed)
			nodeIndexes[root] = len(result.Nodes)
			result.Nodes = append(result.Nodes, entry)
			nodes[root] = true
		}
	}
	add := func(from, target, kind, detail string) workspaceGraphEdge {
		if !nodes[from] || target == "" {
			return workspaceGraphEdge{}
		}
		to := ""
		if resource := graph.Resolve(target); resource != nil {
			to = resource.RootURI
		} else {
			to = "missing:" + target
			if !nodes[to] {
				nodes[to] = true
				result.Nodes = append(result.Nodes, workspaceGraphNode{ID: to, Name: target})
			}
		}
		edge := workspaceGraphEdge{from, to, kind, detail}
		if !edges[edge] {
			edges[edge] = true
			result.Edges = append(result.Edges, edge)
		}
		return edge
	}
	for root, node := range graph.ByRoot {
		if node == nil {
			continue
		}
		for _, dep := range node.Dependencies {
			if strings.HasPrefix(dep, "/") {
				continue
			}
			edge := add(root, dep, "dependency", dep)
			if node.Resource != nil && node.Resource.Manifest != nil {
				for _, entry := range node.Resource.Manifest.Entries {
					if (entry.EmittedName == "dependency" || entry.EmittedName == "dependencie") && entry.Value == dep {
						setLocation(edge, Location{URI: entry.SourceURI, Range: entry.ValueRange})
					}
				}
			}
		}
		for _, entries := range [][]FiveMResourceGraphExpansion{node.ClientEntries, node.ServerEntries, node.SharedEntries} {
			for _, entry := range entries {
				if entry.Kind == FiveMResourceGraphExpansionInclude {
					edge := add(root, entry.IncludeResource, "include", entry.Include)
					if entry.Entry != nil {
						setLocation(edge, Location{URI: entry.Entry.SourceURI, Range: entry.Entry.ValueRange})
					}
				}
			}
		}
	}
	type eventRef struct {
		root string
		kind FiveMEventKind
		env  FileEnv
	}
	events := map[string]map[eventRef]Location{}
	type convarRef struct {
		root      string
		direction FiveMContractDirection
	}
	type callbackRef struct {
		root      string
		trigger   bool
		targetEnv FileEnv
		loc       Location
	}
	convars := map[string]map[convarRef]Location{}
	callbacks := map[string][]callbackRef{}
	recordCallback := func(root, name, api string, env FileEnv, loc Location) {
		if name == "" || !nodes[root] {
			return
		}
		addRef := func(trigger bool, targetEnv FileEnv) {
			callbacks[name] = append(callbacks[name], callbackRef{root: root, trigger: trigger, targetEnv: targetEnv, loc: loc})
		}
		switch api {
		case "QBCore.Functions.TriggerCallback", "callbackTriggerServer":
			addRef(true, EnvServer)
		case "QBCore.Functions.CreateCallback", "callbackRegisterServer":
			addRef(false, EnvServer)
		case "QBCore.Functions.TriggerClientCallback", "callbackTriggerClient":
			addRef(true, EnvClient)
		case "QBCore.Functions.CreateClientCallback", "callbackRegisterClient":
			addRef(false, EnvClient)
		case "lib.callback.await", "callbackAwait":
			roles := []FileEnv{env}
			if env == EnvShared || env == EnvUnknown {
				roles = []FileEnv{EnvClient, EnvServer}
			}
			for _, role := range roles {
				if role == EnvClient {
					addRef(true, EnvServer)
				} else if role == EnvServer {
					addRef(true, EnvClient)
				}
			}
		case "lib.callback.register", "callbackRegister":
			roles := []FileEnv{env}
			if env == EnvShared || env == EnvUnknown {
				roles = []FileEnv{EnvClient, EnvServer}
			}
			for _, role := range roles {
				if role == EnvClient || role == EnvServer {
					addRef(false, role)
				}
			}
		}
	}
	for _, doc := range s.Documents {
		if doc == nil || doc.Tree == nil {
			continue
		}
		root := s.getDocResourceRoot(doc)
		if !nodes[root] {
			continue
		}
		for _, event := range doc.FiveMEvents {
			if event.Name != "" {
				if events[event.Name] == nil {
					events[event.Name] = map[eventRef]Location{}
				}
				ref := eventRef{root, event.Kind, s.getDocumentFiveMProfile(doc).Env()}
				loc := Location{URI: doc.URI, Range: getNodeRange(doc.Tree, event.NodeID)}
				old := events[event.Name][ref]
				if old.URI == "" || loc.URI < old.URI {
					events[event.Name][ref] = loc
				}
			}
		}
		for i, n := range doc.Tree.Nodes {
			if n.Kind == ast.KindCallExpr {
				name, call := fiveMCall(doc, ast.NodeID(i))
				callee := strings.Join(strings.Fields(string(doc.nodeSource(call.Left))), "")
				switch callee {
				case "QBCore.Functions.TriggerCallback", "QBCore.Functions.CreateCallback", "QBCore.Functions.TriggerClientCallback", "QBCore.Functions.CreateClientCallback", "lib.callback.await", "lib.callback.register":
					arg := callArgument(doc, call, 0)
					if value, ok := doc.fiveMStaticEventName(arg, 0); ok && value != "" {
						recordCallback(root, value, callee, s.getDocumentFiveMProfile(doc).Env(), Location{URI: doc.URI, Range: getNodeRange(doc.Tree, arg)})
					}
				}
				direction := FiveMContractDirection("")
				switch name {
				case "SetConvar", "SetConvarReplicated", "SetConvarServerInfo":
					direction = FiveMContractLuaToHost
				case "GetConvar", "GetConvarBool", "GetConvarInt", "GetConvarFloat":
					direction = FiveMContractHostToLua
				}
				if direction != "" && doc.referenceAt(call.Left) == ast.InvalidNode {
					arg := callArgument(doc, call, 0)
					if value, ok := doc.fiveMStaticEventName(arg, 0); ok && value != "" {
						if convars[value] == nil {
							convars[value] = map[convarRef]Location{}
						}
						ref := convarRef{root, direction}
						loc := Location{URI: doc.URI, Range: getNodeRange(doc.Tree, arg)}
						old := convars[value][ref]
						if old.URI == "" || loc.URI < old.URI || loc.URI == old.URI && (loc.Range.Start.Line < old.Range.Start.Line || loc.Range.Start.Line == old.Range.Start.Line && loc.Range.Start.Character < old.Range.Start.Character) {
							convars[value][ref] = loc
						}
					}
				}
				isResourceCall := name == "GetResourceState" || name == "GetResourcePath" || name == "GetResourceMetadata" || name == "GetNumResourceMetadata" || name == "LoadResourceFile" || name == "SaveResourceFile" || name == "StartResource" || name == "StopResource" || name == "EnsureResource" || name == "RefreshResource" || name == "require"
				if isResourceCall && doc.referenceAt(call.Left) == ast.InvalidNode {
					arg := callArgument(doc, call, 0)
					value, ok := doc.fiveMStaticEventName(arg, 0)
					if ok && value != "" {
						switch name {
						case "GetResourceState", "GetResourcePath", "GetResourceMetadata", "GetNumResourceMetadata", "LoadResourceFile", "SaveResourceFile", "StartResource", "StopResource", "EnsureResource", "RefreshResource":
							setLocation(add(root, value, "resource", name), Location{URI: doc.URI, Range: getNodeRange(doc.Tree, ast.NodeID(i))})
						case "require":
							if target := s.resolveModule(doc.URI, value); target != nil {
								if targetRoot := s.getDocResourceRoot(target); targetRoot != "" && targetRoot != root && nodes[targetRoot] {
									edge := workspaceGraphEdge{root, targetRoot, "require", value}
									if !edges[edge] {
										edges[edge] = true
										result.Edges = append(result.Edges, edge)
									}
									setLocation(edge, Location{URI: doc.URI, Range: getNodeRange(doc.Tree, ast.NodeID(i))})
								}
							}
						}
					}
				}
			}

			if (n.Kind != ast.KindMemberExpr && n.Kind != ast.KindIndexExpr) || n.Left == ast.InvalidNode || n.Right == ast.InvalidNode || int(n.Left) >= len(doc.Tree.Nodes) || int(n.Right) >= len(doc.Tree.Nodes) {
				continue
			}
			left, right := doc.Tree.Nodes[n.Left], doc.Tree.Nodes[n.Right]
			source := doc.Source()
			if left.Start > left.End || right.Start > right.End || uint64(left.End) > uint64(len(source)) || uint64(right.End) > uint64(len(source)) {
				continue
			}
			if left.Kind != ast.KindIdent || string(source[left.Start:left.End]) != "exports" || doc.referenceAt(n.Left) != ast.InvalidNode {
				continue
			}
			name := string(source[right.Start:right.End])
			if n.Kind == ast.KindIndexExpr {
				var ok bool
				name, ok = doc.fiveMStaticEventName(n.Right, 0)
				if !ok {
					continue
				}
			}
			loc := Location{URI: doc.URI, Range: getNodeRange(doc.Tree, ast.NodeID(i))}
			setLocation(add(root, name, "export", name), loc)
			if n.Parent == ast.InvalidNode || int(n.Parent) >= len(doc.Tree.Nodes) {
				continue
			}
			parent := doc.Tree.Nodes[n.Parent]
			if parent.Left != ast.NodeID(i) || parent.Right == ast.InvalidNode || int(parent.Right) >= len(doc.Tree.Nodes) {
				continue
			}
			member := ""
			switch parent.Kind {
			case ast.KindMethodCall:
				member = string(doc.nodeSource(parent.Right))
			case ast.KindMemberExpr, ast.KindIndexExpr:
				if parent.Parent == ast.InvalidNode || int(parent.Parent) >= len(doc.Tree.Nodes) || doc.Tree.Nodes[parent.Parent].Kind != ast.KindCallExpr || doc.Tree.Nodes[parent.Parent].Left != n.Parent {
					continue
				}
				if parent.Kind == ast.KindIndexExpr {
					member, _ = doc.fiveMStaticEventName(parent.Right, 0)
				} else {
					member = string(doc.nodeSource(parent.Right))
				}
			}
			if member != "" {
				setLocation(add(root, name, "export", name+":"+member), Location{URI: doc.URI, Range: getNodeRange(doc.Tree, n.Parent)})
			}
		}
	}
	for root, node := range graph.ByRoot {
		s.graphNUIFiles(node, overlays, func(path, source string, html bool) {
			facts := graphNUIScripts(source, html)
			if len(facts) == 0 {
				return
			}
			tree := graphSourceTree(source, s.positionEncoding)
			for _, fact := range facts {
				edge := workspaceGraphEdge{}
				if fact.resource == "" {
					edge = workspaceGraphEdge{root, root, "nui", fact.path}
					if !edges[edge] {
						edges[edge] = true
						result.Edges = append(result.Edges, edge)
					}
				} else {
					edge = add(root, fact.resource, "nui", fact.path)
				}
				setLocation(edge, Location{URI: s.pathToURI(path), Range: getRange(tree, uint32(fact.start), uint32(fact.end))})
			}
		})
		s.graphForeignScripts(node, overlays, func(path, source string, env FileEnv) {
			if strings.EqualFold(filepath.Ext(path), ".dll") {
				declaration, name := s.graphDotNetDeclaration(node, path, env)
				if name != "" && !compiledByRoot[root][name] {
					compiledByRoot[root][name] = true
					index := nodeIndexes[root]
					result.Nodes[index].Unanalysed = append(result.Nodes[index].Unanalysed, name)
				}
				for _, name := range graphDotNetHandlers([]byte(source)) {
					if events[name] == nil {
						events[name] = map[eventRef]Location{}
					}
					ref := eventRef{root, FiveMEventRegisterNet, env}
					old := events[name][ref]
					if old.URI == "" || declaration.URI != "" && (declaration.URI < old.URI || declaration.URI == old.URI && (declaration.Range.Start.Line < old.Range.Start.Line || declaration.Range.Start.Line == old.Range.Start.Line && declaration.Range.Start.Character < old.Range.Start.Character)) {
						events[name][ref] = declaration
					}
				}
				for _, call := range graphDotNetCalls([]byte(source)) {
					if call.convarDir != "" && call.name != "" {
						if convars[call.name] == nil {
							convars[call.name] = map[convarRef]Location{}
						}
						ref := convarRef{root, call.convarDir}
						old := convars[call.name][ref]
						if old.URI == "" || declaration.URI != "" && (declaration.URI < old.URI || declaration.URI == old.URI && (declaration.Range.Start.Line < old.Range.Start.Line || declaration.Range.Start.Line == old.Range.Start.Line && declaration.Range.Start.Character < old.Range.Start.Character)) {
							convars[call.name][ref] = declaration
						}
						continue
					}
					if call.resourceOp != "" {
						setLocation(add(root, call.name, "resource", call.resourceOp), declaration)
						continue
					}
					if events[call.name] == nil {
						events[call.name] = map[eventRef]Location{}
					}
					ref := eventRef{root, call.kind, env}
					old := events[call.name][ref]
					if old.URI == "" || declaration.URI != "" && (declaration.URI < old.URI || declaration.URI == old.URI && (declaration.Range.Start.Line < old.Range.Start.Line || declaration.Range.Start.Line == old.Range.Start.Line && declaration.Range.Start.Character < old.Range.Start.Character)) {
						events[call.name][ref] = declaration
					}
				}
				return
			}
			facts := graphForeignFacts(source)
			if len(facts) == 0 {
				return
			}
			tree := graphSourceTree(source, s.positionEncoding)
			for _, fact := range facts {
				loc := Location{URI: s.pathToURI(path), Range: getRange(tree, uint32(fact.start), uint32(fact.end))}
				switch fact.kind {
				case "export":
					setLocation(add(root, fact.name, "export", fact.name), loc)
					if fact.detail != "" {
						setLocation(add(root, fact.name, "export", fact.name+":"+fact.detail), loc)
					}
				case "convarRead", "convarWrite":
					if convars[fact.name] == nil {
						convars[fact.name] = map[convarRef]Location{}
					}
					direction := FiveMContractHostToLua
					if fact.kind == "convarWrite" {
						direction = FiveMContractLuaToHost
					}
					ref := convarRef{root, direction}
					old := convars[fact.name][ref]
					if old.URI == "" || loc.URI < old.URI || loc.URI == old.URI && (loc.Range.Start.Line < old.Range.Start.Line || loc.Range.Start.Line == old.Range.Start.Line && loc.Range.Start.Character < old.Range.Start.Character) {
						convars[fact.name][ref] = loc
					}
				case "callbackTriggerServer", "callbackRegisterServer", "callbackTriggerClient", "callbackRegisterClient", "callbackAwait", "callbackRegister":
					recordCallback(root, fact.name, fact.kind, env, loc)
				case "trigger", "triggerNet", "triggerServer", "triggerClient", "handler", "handlerNet", "triggerCallback", "handlerCallback":
					if events[fact.name] == nil {
						events[fact.name] = map[eventRef]Location{}
					}
					refs := []eventRef{}
					switch fact.kind {
					case "handler":
						refs = append(refs, eventRef{root, FiveMEventAddHandler, env})
					case "handlerNet":
						refs = append(refs, eventRef{root, FiveMEventRegisterNet, env})
					case "handlerCallback":
						refs = append(refs, eventRef{root, FiveMFrameworkRegisterServerCallback, env})
					case "triggerCallback":
						refs = append(refs, eventRef{root, FiveMFrameworkTriggerServerCallback, env})
					case "triggerServer":
						refs = append(refs, eventRef{root, FiveMEventTriggerServer, env})
					case "triggerClient":
						refs = append(refs, eventRef{root, FiveMEventTriggerClient, env})
					case "triggerNet":
						if env == EnvClient || env == EnvShared {
							refs = append(refs, eventRef{root, FiveMEventTriggerServer, EnvClient})
						}
						if env == EnvServer || env == EnvShared {
							refs = append(refs, eventRef{root, FiveMEventTriggerClient, EnvServer})
						}
						if env == EnvUnknown {
							refs = append(refs, eventRef{root, FiveMEventTriggerServer, EnvUnknown}, eventRef{root, FiveMEventTriggerClient, EnvUnknown})
						}
					default:
						refs = append(refs, eventRef{root, FiveMEventTriggerLocal, env})
					}
					for _, ref := range refs {
						if old := events[fact.name][ref]; old.URI == "" || loc.URI < old.URI || loc.URI == old.URI && (loc.Range.Start.Line < old.Range.Start.Line || loc.Range.Start.Line == old.Range.Start.Line && loc.Range.Start.Character < old.Range.Start.Character) {
							events[fact.name][ref] = loc
						}
					}
				default:
					if strings.HasPrefix(fact.kind, "resource:") {
						setLocation(add(root, fact.name, "resource", strings.TrimPrefix(fact.kind, "resource:")), loc)
					}
				}
			}
		})
	}
	for name, refs := range events {
		for from := range refs {
			if from.kind != FiveMEventTriggerLocal && from.kind != FiveMEventTriggerServer && from.kind != FiveMEventTriggerClient && from.kind != FiveMFrameworkTriggerServerCallback {
				continue
			}
			for to := range refs {
				if (from.kind == FiveMFrameworkTriggerServerCallback && to.kind == FiveMFrameworkRegisterServerCallback) || (from.kind != FiveMFrameworkTriggerServerCallback && (to.kind == FiveMEventAddHandler || to.kind == FiveMEventRegisterNet)) {
					if from.kind != FiveMFrameworkTriggerServerCallback && from.env != EnvUnknown && to.env != EnvUnknown && !fiveMEventTriggerMatches(from.env, to.env, from.kind, to.kind) {
						continue
					}
					edge := workspaceGraphEdge{from.root, to.root, "event", name}
					if from.kind == FiveMFrameworkTriggerServerCallback {
						edge.Kind = "callback"
					}
					if !edges[edge] {
						edges[edge] = true
						result.Edges = append(result.Edges, edge)
					}
					setLocation(edge, refs[from])
				}
			}
		}
	}
	for name, refs := range callbacks {
		for _, from := range refs {
			if !from.trigger {
				continue
			}
			for _, to := range refs {
				if to.trigger || from.targetEnv != to.targetEnv {
					continue
				}
				edge := workspaceGraphEdge{from.root, to.root, "callback", name}
				if !edges[edge] {
					edges[edge] = true
					result.Edges = append(result.Edges, edge)
				}
				setLocation(edge, from.loc)
			}
		}
	}
	for name, refs := range convars {
		for from := range refs {
			if from.direction != FiveMContractLuaToHost {
				continue
			}
			for to := range refs {
				if to.direction != FiveMContractHostToLua {
					continue
				}
				edge := workspaceGraphEdge{from.root, to.root, "convar", name}
				if !edges[edge] {
					edges[edge] = true
					result.Edges = append(result.Edges, edge)
				}
				setLocation(edge, refs[from])
			}
		}
	}
	for i := range result.Nodes {
		sort.Strings(result.Nodes[i].Unanalysed)
	}
	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].ID < result.Nodes[j].ID })
	sort.Slice(result.Edges, func(i, j int) bool {
		a, b := result.Edges[i], result.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Detail < b.Detail
	})
	if len(locations) > 0 {
		result.Locations = make(map[int]Location, len(locations))
		for i, edge := range result.Edges {
			if loc, ok := locations[edge]; ok {
				result.Locations[i] = loc
			}
		}
	}
	return result
}

func (s *Server) handleWorkspaceResourceGraph(req Request) {
	var params struct {
		Overlays []struct {
			URI  string `json:"uri"`
			Text string `json:"text"`
		} `json:"overlays"`
	}
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) != nil {
		WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Error: ResponseError{Code: -32602, Message: "invalid resource graph parameters"}})
		return
	}
	overlays := make(map[string]string, len(params.Overlays))
	for _, overlay := range params.Overlays {
		if !strings.HasPrefix(overlay.URI, "file://") {
			continue
		}
		path := filepath.Clean(s.uriToPath(overlay.URI))
		if !filepath.IsAbs(path) {
			continue
		}
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		overlays[path] = overlay.Text
	}
	graph := s.workspaceResourceGraph(overlays)
	s.addWorkspaceCodeContracts(&graph)
	WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: graph})
}
