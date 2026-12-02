package lsp

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_event_types/event_types.txt
var gtaEventTypesData []byte

type gtaEventType struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

var gtaEventTypes = sync.OnceValue(func() []gtaEventType {
	var events []gtaEventType
	if json.Unmarshal(gtaEventTypesData, &events) != nil {
		return nil
	}
	return events
})

// gtaEventTypeLiteral accepts only event-type arguments of the documented
// event natives. Event IDs vary across builds and are never validated here.
func (s *Server) gtaEventTypeLiteral(doc *Document, offset uint32) (ast.NodeID, float64, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return ast.InvalidNode, 0, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return ast.InvalidNode, 0, false
	}
	switch doc.Tree.Nodes[id].Kind {
	case ast.KindNumber, ast.KindUnaryExpr, ast.KindParenExpr:
	default:
		return ast.InvalidNode, 0, false
	}
	for {
		parent := doc.Tree.Nodes[id].Parent
		if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
			return ast.InvalidNode, 0, false
		}
		node := doc.Tree.Nodes[parent]
		if node.Kind == ast.KindCallExpr {
			if node.Left == ast.InvalidNode || int(node.Left) >= len(doc.Tree.Nodes) {
				return ast.InvalidNode, 0, false
			}
			fn := doc.Tree.Nodes[node.Left]
			if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
				return ast.InvalidNode, 0, false
			}
			var index uint32
			switch string(doc.Source()[fn.Start:fn.End]) {
			case "SuppressShockingEventTypeNextFrame", "AddShockingEventForEntity", "AddShockingEventAtPosition":
			case "ClearDecisionMakerEventResponse", "UnblockDecisionMakerEvent", "BlockDecisionMakerEvent":
				index = 1
			default:
				return ast.InvalidNode, 0, false
			}
			if callArgument(doc, node, index) != id || !s.gtaResolvedNative(doc, node.Left) {
				return ast.InvalidNode, 0, false
			}
			value, ok := fiveMGTAUnitIntervalLiteral(doc, id)
			if !ok || math.IsInf(value, 0) || math.Trunc(value) != value {
				return ast.InvalidNode, 0, false
			}
			return id, value, true
		}
		if node.Kind != ast.KindParenExpr && node.Kind != ast.KindUnaryExpr {
			return ast.InvalidNode, 0, false
		}
		id = parent
	}
}

func gtaEventTypeDocumentation(event gtaEventType) string {
	return fmt.Sprintf("**GTA V event** `%s` · ID `%d`\n\nIDs may vary by game build; this is a snapshot.\n\n[Event type data](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/eEventType.txt) · [CitizenFX native reference](https://github.com/citizenfx/natives/blob/master/EVENT/AddShockingEventForEntity.md)", event.Name, event.ID)
}

func (s *Server) gtaEventTypeHover(doc *Document, offset uint32) *Hover {
	id, value, ok := s.gtaEventTypeLiteral(doc, offset)
	if !ok {
		return nil
	}
	for _, event := range gtaEventTypes() {
		if value == float64(event.ID) {
			r := getNodeRange(doc.Tree, id)
			return &Hover{Contents: s.hoverContent(gtaEventTypeDocumentation(event)), Range: &r}
		}
	}
	return nil
}

func (s *Server) gtaEventTypeCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	id, _, ok := s.gtaEventTypeLiteral(doc, offset)
	if !ok {
		return CompletionList{}, false
	}
	node := doc.Tree.Nodes[id]
	if offset < node.Start || offset > node.End {
		return CompletionList{}, false
	}
	prefix := strings.TrimSpace(string(doc.Source()[node.Start:offset]))
	if strings.ContainsAny(prefix, "()") || strings.HasPrefix(prefix, "0x") || strings.HasPrefix(prefix, "0X") {
		prefix = ""
	}
	const limit = 100
	r := getNodeRange(doc.Tree, id)
	items := make([]CompletionItem, 0, limit)
	for _, event := range gtaEventTypes() {
		value := strconv.Itoa(event.ID)
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		if len(items) == limit {
			return CompletionList{Items: items, IsIncomplete: true}, true
		}
		documentation := s.completionContent(gtaEventTypeDocumentation(event))
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: event.Name + " · GTA V event", InsertText: value, TextEdit: &TextEdit{NewText: value, Range: r}, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
