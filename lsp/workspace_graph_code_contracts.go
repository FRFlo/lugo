package lsp

import (
	"sort"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

type workspaceGraphCodeRef struct {
	root string
	name string
	loc  Location
}

func (s *Server) addWorkspaceCodeContracts(graph *workspaceGraph) {
	if graph == nil || s == nil {
		return
	}
	nodes := make(map[string]bool, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes[node.ID] = true
	}
	commands := make(map[string][]workspaceGraphCodeRef)
	commandCalls := make(map[string][]workspaceGraphCodeRef)
	stateBagWrites := make(map[string][]workspaceGraphCodeRef)
	stateBagHandlers := make(map[string][]workspaceGraphCodeRef)
	for _, doc := range sortedFiveMDocuments(s.Documents) {
		if doc.Tree == nil || doc.Source() == nil {
			continue
		}
		root := s.getDocResourceRoot(doc)
		if !nodes[root] {
			continue
		}
		for id := ast.NodeID(1); int(id) < len(doc.Tree.Nodes); id++ {
			n := doc.Tree.Nodes[id]
			if n.Kind == ast.KindMemberExpr && s.stateBagMember(doc, id) && workspaceGraphStateBagAssignment(doc, id) {
				key := stateBagNodeText(doc, n.Right)
				if key != "" {
					ref := workspaceGraphCodeRef{root, key, Location{URI: doc.URI, Range: getNodeRange(doc.Tree, n.Right)}}
					stateBagWrites[strings.ToLower(key)] = append(stateBagWrites[strings.ToLower(key)], ref)
				}
			}
			if n.Kind == ast.KindIndexExpr && workspaceGraphStateBagIndex(doc, id) && workspaceGraphStateBagAssignment(doc, id) {
				if key, ok := fiveMLiteralString(doc, n.Right); ok {
					ref := workspaceGraphCodeRef{root, key, Location{URI: doc.URI, Range: getNodeRange(doc.Tree, n.Right)}}
					stateBagWrites[strings.ToLower(key)] = append(stateBagWrites[strings.ToLower(key)], ref)
				}
			}
			if n.Kind == ast.KindCallExpr || n.Kind == ast.KindMethodCall {
				if name, receiver := stateBagCall(doc, id); name == "set" && receiver {
					if key, ok := fiveMLiteralString(doc, callArgument(doc, n, 0)); ok {
						ref := workspaceGraphCodeRef{root, key, Location{URI: doc.URI, Range: getNodeRange(doc.Tree, callArgument(doc, n, 0))}}
						stateBagWrites[strings.ToLower(key)] = append(stateBagWrites[strings.ToLower(key)], ref)
					}
				}
				if stateBagCallName(doc, id) == "AddStateBagChangeHandler" {
					if key, ok := fiveMLiteralString(doc, callArgument(doc, n, 0)); ok {
						ref := workspaceGraphCodeRef{root, key, Location{URI: doc.URI, Range: getNodeRange(doc.Tree, callArgument(doc, n, 0))}}
						stateBagHandlers[strings.ToLower(key)] = append(stateBagHandlers[strings.ToLower(key)], ref)
					}
				}
				name, call := fiveMCall(doc, id)
				command, arg, ok := fiveMCommandArg(doc, call, 0)
				if !ok {
					continue
				}
				location := Location{URI: doc.URI, Range: getNodeRange(doc.Tree, arg)}
				switch name {
				case "RegisterCommand":
					key := strings.ToLower(command)
					commands[key] = append(commands[key], workspaceGraphCodeRef{root, command, location})
				case "RegisterKeyMapping":
					key := strings.ToLower(command)
					commandCalls[key] = append(commandCalls[key], workspaceGraphCodeRef{root, command, location})
				case "ExecuteCommand":
					fields := strings.Fields(command)
					if len(fields) == 0 {
						continue
					}
					key := strings.ToLower(fields[0])
					switch key {
					case "add_ace", "remove_ace", "add_principal", "remove_principal":
						continue
					}
					commandCalls[key] = append(commandCalls[key], workspaceGraphCodeRef{root, fields[0], location})
				}
			}
		}
	}
	newLocations := make(map[workspaceGraphEdge]Location)
	add := func(from, to workspaceGraphCodeRef, kind string) {
		if !nodes[from.root] || !nodes[to.root] {
			return
		}
		edge := workspaceGraphEdge{from.root, to.root, kind, to.name}
		if _, ok := newLocations[edge]; !ok {
			newLocations[edge] = from.loc
		}
	}
	for name, calls := range commandCalls {
		for _, from := range calls {
			for _, to := range commands[name] {
				add(from, to, "command")
			}
		}
	}
	for name, writes := range stateBagWrites {
		for _, from := range writes {
			for _, to := range stateBagHandlers[name] {
				add(from, to, "statebag")
			}
		}
	}
	if len(newLocations) == 0 {
		return
	}
	locations := make(map[workspaceGraphEdge]Location, len(graph.Edges)+len(newLocations))
	for i, edge := range graph.Edges {
		if loc, ok := graph.Locations[i]; ok {
			locations[edge] = loc
		}
	}
	for edge, loc := range newLocations {
		if _, exists := locations[edge]; !exists {
			locations[edge] = loc
		}
	}
	set := make(map[workspaceGraphEdge]bool, len(graph.Edges)+len(newLocations))
	for _, edge := range graph.Edges {
		set[edge] = true
	}
	for edge := range newLocations {
		set[edge] = true
	}
	graph.Edges = graph.Edges[:0]
	for edge := range set {
		graph.Edges = append(graph.Edges, edge)
	}
	sort.Slice(graph.Edges, func(i, j int) bool {
		a, b := graph.Edges[i], graph.Edges[j]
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
	graph.Locations = make(map[int]Location, len(locations))
	for i, edge := range graph.Edges {
		if loc, ok := locations[edge]; ok {
			graph.Locations[i] = loc
		}
	}
}

func workspaceGraphStateBagIndex(doc *Document, id ast.NodeID) bool {
	if doc == nil || doc.Tree == nil || id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return false
	}
	n := doc.Tree.Nodes[id]
	if n.Kind != ast.KindIndexExpr || n.Left == ast.InvalidNode || int(n.Left) >= len(doc.Tree.Nodes) {
		return false
	}
	left := doc.Tree.Nodes[n.Left]
	return sStateBagReceiver(doc, n.Left) || (left.Kind == ast.KindMemberExpr && stateBagField(doc, n.Left) && sStateBagReceiver(doc, left.Left))
}

func workspaceGraphStateBagAssignment(doc *Document, id ast.NodeID) bool {
	if doc == nil || doc.Tree == nil || id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return false
	}
	if isStateBagAssignment(doc, id) {
		return true
	}
	listID := doc.Tree.Nodes[id].Parent
	if listID == ast.InvalidNode || int(listID) >= len(doc.Tree.Nodes) {
		return false
	}
	list := doc.Tree.Nodes[listID]
	if list.Kind != ast.KindExprList || list.Parent == ast.InvalidNode || int(list.Parent) >= len(doc.Tree.Nodes) {
		return false
	}
	assignment := doc.Tree.Nodes[list.Parent]
	if assignment.Kind != ast.KindAssign || assignment.Left != listID {
		return false
	}
	for i := uint32(0); i < list.Count && list.Extra+i < uint32(len(doc.Tree.ExtraList)); i++ {
		if doc.Tree.ExtraList[list.Extra+i] == id {
			return true
		}
	}
	return false
}
