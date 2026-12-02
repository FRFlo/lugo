package lsp

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_interiors/interiors.txt
var gtaInteriorData []byte

type gtaInterior struct {
	Name    string       `json:"name"`
	DLC     string       `json:"dlc"`
	Origins [][3]float64 `json:"origins"`
}

var gtaInteriorCatalog = sync.OnceValue(func() []gtaInterior {
	var interiors []gtaInterior
	if json.Unmarshal(gtaInteriorData, &interiors) != nil {
		return nil
	}
	return interiors
})

// gtaInteriorCompletion suggests the interior types explicitly documented by CitizenFX.
func (s *Server) gtaInteriorCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return CompletionList{}, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	arg := doc.Tree.Nodes[id]
	if arg.Kind != ast.KindString || arg.Parent == ast.InvalidNode || int(arg.Parent) >= len(doc.Tree.Nodes) || offset <= arg.Start || offset > arg.End || arg.End > uint32(len(doc.Source())) {
		return CompletionList{}, false
	}
	if c := doc.Source()[arg.Start]; c != '\'' && c != '"' {
		return CompletionList{}, false
	}
	call := doc.Tree.Nodes[arg.Parent]
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) || callArgument(doc, call, 3) != id {
		return CompletionList{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) || string(doc.Source()[fn.Start:fn.End]) != "GetInteriorAtCoordsWithType" || !s.gtaResolvedNative(doc, call.Left) {
		return CompletionList{}, false
	}
	prefix := strings.ToLower(gtaCompletionPrefix(doc.Source(), arg.Start, offset))
	items := make([]CompletionItem, 0, 3)
	documentation := s.completionContent("Interior type documented by CitizenFX. Availability depends on the game and resources. [CitizenFX reference](https://github.com/citizenfx/natives/blob/master/INTERIOR/GetInteriorAtCoordsWithType.md)")
	// MLO asset names are not generally the interior type accepted by this native.
	for _, interiorType := range []string{"V_Michael", "V_Franklins", "V_Franklinshouse"} {
		if !strings.HasPrefix(strings.ToLower(interiorType), prefix) {
			continue
		}
		items = append(items, CompletionItem{Label: interiorType, Kind: FieldCompletion, Detail: "Documented GTA V interior type", InsertText: interiorType, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}

// gtaInteriorHover reports nearby recorded MLO origins without inferring which
// interior, if any, contains the point.
func (s *Server) gtaInteriorHover(doc *Document, offset uint32) *Hover {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return nil
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return nil
	}
	original, argument := id, id
	for {
		parent := doc.Tree.Nodes[id].Parent
		if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
			return nil
		}
		n := doc.Tree.Nodes[parent]
		if n.Kind == ast.KindCallExpr {
			id = parent
			break
		}
		if n.Kind != ast.KindParenExpr && n.Kind != ast.KindUnaryExpr {
			return nil
		}
		id, argument = parent, parent
	}
	call := doc.Tree.Nodes[id]
	if call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return nil
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return nil
	}
	canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
	switch canonical {
	case "GetInteriorAtCoords", "GetInteriorAtCoordsWithType", "GetInteriorAtCoordsWithTypehash", "GetInteriorFromCollision":
	default:
		return nil
	}
	var point [3]float64
	found := false
	for i := uint32(0); i < 3; i++ {
		arg := callArgument(doc, call, i)
		if arg == argument {
			found = true
		}
		value, ok := fiveMGTAUnitIntervalLiteral(doc, arg)
		if !ok || math.IsInf(value, 0) || math.IsNaN(value) {
			return nil
		}
		point[i] = value
	}
	if !found || !s.gtaResolvedNativeName(doc, call.Left, canonical) {
		return nil
	}
	type match struct {
		name     string
		distance float64
	}
	var matches []match
	for _, interior := range gtaInteriorCatalog() {
		nearest := math.Inf(1)
		for _, origin := range interior.Origins {
			dx, dy, dz := point[0]-origin[0], point[1]-origin[1], point[2]-origin[2]
			distance := dx*dx + dy*dy + dz*dz
			if distance < nearest {
				nearest = distance
			}
		}
		if nearest <= 50*50 {
			matches = append(matches, match{interior.Name, nearest})
		}
	}
	if len(matches) == 0 {
		return nil
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].distance == matches[j].distance {
			return matches[i].name < matches[j].name
		}
		return matches[i].distance < matches[j].distance
	})
	var text strings.Builder
	text.WriteString("**Nearby recorded MLO origins** (within 50 game units):\n")
	for _, candidate := range matches[:min(len(matches), 3)] {
		fmt.Fprintf(&text, "\n- `%s` — %.1f units", candidate.name, math.Sqrt(candidate.distance))
	}
	if len(matches) > 3 {
		text.WriteString("\n- Additional nearby origins omitted.")
	}
	text.WriteString("\n\nOrigins do not describe interior boundaries and do not predict the native's result. The snapshot can be incomplete or differ from the current game and resources. [GTA V interior data](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/mloInteriors.json)")
	r := getNodeRange(doc.Tree, original)
	return &Hover{Contents: s.hoverContent(text.String()), Range: &r}
}
