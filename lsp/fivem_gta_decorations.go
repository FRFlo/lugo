package lsp

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_decorations/decorations.json.gz
var gtaDecorationData []byte

type gtaDecorationOverlay struct {
	Name   string `json:"name"`
	Hash   uint32 `json:"hash"`
	Gender string `json:"gender"`
	Zone   string `json:"zone"`
}
type gtaDecorationCollection struct {
	Name     string                 `json:"name"`
	Hash     uint32                 `json:"hash"`
	Overlays []gtaDecorationOverlay `json:"overlays"`
}

var gtaDecorations = sync.OnceValue(func() []gtaDecorationCollection {
	reader, err := gzip.NewReader(bytes.NewReader(gtaDecorationData))
	if err != nil {
		return nil
	}
	defer reader.Close()
	var result []gtaDecorationCollection
	if json.NewDecoder(reader).Decode(&result) != nil {
		return nil
	}
	return result
})

// gtaDecorationCollectionLiteral resolves only static collection names or
// explicitly supplied 32-bit hashes; custom and dynamic values stay valid.
func (s *Server) gtaDecorationCollectionLiteral(doc *Document, id ast.NodeID) *gtaDecorationCollection {
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return nil
	}
	node := doc.Tree.Nodes[id]
	if node.Start >= node.End || node.End > uint32(len(doc.Source())) {
		return nil
	}
	var name string
	var hash uint64
	var hasHash bool
	switch node.Kind {
	case ast.KindHashedString:
		raw := string(doc.Source()[node.Start:node.End])
		if len(raw) < 2 || raw[0] != '`' || raw[len(raw)-1] != '`' {
			return nil
		}
		name = raw[1 : len(raw)-1]
	case ast.KindCallExpr:
		if !s.gtaModelHashFunction(doc, node) {
			return nil
		}
		arg := callArgument(doc, node, 0)
		if arg == ast.InvalidNode || int(arg) >= len(doc.Tree.Nodes) {
			return nil
		}
		str := doc.Tree.Nodes[arg]
		if str.Kind != ast.KindString || str.Start >= str.End || str.End > uint32(len(doc.Source())) {
			return nil
		}
		name = unquoteLuaString(string(doc.Source()[str.Start:str.End]))
	case ast.KindNumber, ast.KindUnaryExpr:
		negative := node.Kind == ast.KindUnaryExpr
		if negative {
			if doc.Source()[node.Start] != '-' || node.Right == ast.InvalidNode || int(node.Right) >= len(doc.Tree.Nodes) {
				return nil
			}
			node = doc.Tree.Nodes[node.Right]
			if node.Kind != ast.KindNumber || node.Start >= node.End || node.End > uint32(len(doc.Source())) {
				return nil
			}
		}
		raw := string(doc.Source()[node.Start:node.End])
		base := 10
		if strings.HasPrefix(raw, "0x") || strings.HasPrefix(raw, "0X") {
			base = 0
		}
		parsed, err := strconv.ParseUint(raw, base, 32)
		if err != nil || negative && parsed > 1<<31 {
			return nil
		}
		if negative {
			parsed = uint64(uint32(-int64(parsed)))
		}
		hash, hasHash = parsed, true
	default:
		return nil
	}
	var found *gtaDecorationCollection
	for i := range gtaDecorations() {
		collection := &gtaDecorations()[i]
		if (name != "" && strings.EqualFold(collection.Name, name)) || (hasHash && uint64(collection.Hash) == hash) {
			// A hash collision cannot safely identify one collection.
			if found != nil {
				return nil
			}
			found = collection
		}
	}
	return found
}

// gtaDecorationCompletion suggests collection hashes and overlays belonging to
// the collection literal. Dynamic/custom collections never become errors.
func (s *Server) gtaDecorationCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return CompletionList{}, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	arg := doc.Tree.Nodes[id]
	if (arg.Kind != ast.KindHashedString && arg.Kind != ast.KindString) || arg.Start >= arg.End || arg.End > uint32(len(doc.Source())) || offset <= arg.Start || offset > arg.End || arg.Parent == ast.InvalidNode || int(arg.Parent) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	raw := doc.Source()[arg.Start:arg.End]
	if (arg.Kind == ast.KindHashedString && raw[0] != '`') || (arg.Kind == ast.KindString && raw[0] != '\'' && raw[0] != '"') {
		return CompletionList{}, false
	}
	callID := arg.Parent
	call := doc.Tree.Nodes[callID]
	target := id
	if arg.Kind == ast.KindString {
		if call.Kind != ast.KindCallExpr || callArgument(doc, call, 0) != id || !s.gtaModelHashFunction(doc, call) || call.Parent == ast.InvalidNode || int(call.Parent) >= len(doc.Tree.Nodes) {
			return CompletionList{}, false
		}
		target = callID
		callID = call.Parent
		call = doc.Tree.Nodes[callID]
	}
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return CompletionList{}, false
	}
	var collectionIndex, overlayIndex uint32
	canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
	switch canonical {
	case "AddPedDecorationFromHashes", "AddPedDecorationFromHashesInCorona":
		collectionIndex, overlayIndex = 1, 2
	case "GetPedDecorationZoneFromHashes":
		collectionIndex, overlayIndex = 0, 1
	default:
		return CompletionList{}, false
	}
	isCollection := callArgument(doc, call, collectionIndex) == target
	if !isCollection && callArgument(doc, call, overlayIndex) != target {
		return CompletionList{}, false
	}
	if !s.gtaResolvedNativeName(doc, call.Left, canonical) {
		return CompletionList{}, false
	}
	collections := gtaDecorations()
	if len(collections) == 0 {
		return CompletionList{}, false
	}
	var entries []gtaDecorationOverlay
	if isCollection {
		entries = make([]gtaDecorationOverlay, 0, len(collections))
		for _, c := range collections {
			entries = append(entries, gtaDecorationOverlay{Name: c.Name, Hash: c.Hash})
		}
	} else {
		collection := s.gtaDecorationCollectionLiteral(doc, callArgument(doc, call, collectionIndex))
		if collection == nil {
			return CompletionList{}, false
		}
		entries = collection.Overlays
	}
	prefix := strings.ToLower(gtaCompletionPrefix(doc.Source(), arg.Start, offset))
	end := arg.End
	if len(raw) > 1 && raw[len(raw)-1] == raw[0] {
		end--
	}
	editRange := getRange(doc.Tree, arg.Start+1, end)
	const limit = 100
	items := make([]CompletionItem, 0, min(limit, len(entries)))
	for _, entry := range entries {
		if !strings.HasPrefix(strings.ToLower(entry.Name), prefix) {
			continue
		}
		if len(items) == limit {
			return CompletionList{Items: items, IsIncomplete: true}, true
		}
		insert := entry.Name
		if arg.Kind == ast.KindString {
			insert = strings.NewReplacer(`\`, `\\`, string(raw[0]), `\`+string(raw[0]), "\n", `\n`, "\r", `\r`).Replace(insert)
		}
		detail := "GTA V decoration"
		if isCollection {
			detail = "GTA V decoration collection"
		}
		description := fmt.Sprintf("**%s** · hash `0x%08X`", entry.Name, entry.Hash)
		if entry.Gender != "" {
			description += "\n\n" + entry.Gender + " · " + entry.Zone
		}
		description += "\n\n[GTA V decoration data](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/pedOverlayCollections.json)"
		documentation := s.completionContent(description)
		items = append(items, CompletionItem{Label: entry.Name, Kind: FieldCompletion, Detail: detail, InsertText: insert, TextEdit: &TextEdit{NewText: insert, Range: editRange}, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
