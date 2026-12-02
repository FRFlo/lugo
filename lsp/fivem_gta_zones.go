package lsp

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_zones/zones.txt
var gtaZoneData []byte

type gtaZone struct {
	Name    string          `json:"name"`
	Display string          `json:"display"`
	Bounds  [][2][3]float64 `json:"bounds"`
}

var gtaZoneCatalog = sync.OnceValue(func() []gtaZone {
	var zones []gtaZone
	if json.Unmarshal(gtaZoneData, &zones) != nil {
		return nil
	}
	return zones
})

// gtaZoneHover describes bounds candidates, not the native's actual return.
func (s *Server) gtaZoneHover(doc *Document, offset uint32) (string, *Range, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return "", nil, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return "", nil, false
	}
	original := id
	argument := id
	for {
		node := doc.Tree.Nodes[id]
		parent := node.Parent
		if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
			return "", nil, false
		}
		p := doc.Tree.Nodes[parent]
		if p.Kind == ast.KindCallExpr {
			id = parent
			break
		}
		if p.Kind != ast.KindParenExpr && p.Kind != ast.KindUnaryExpr {
			return "", nil, false
		}
		id = parent
		argument = id
	}
	call := doc.Tree.Nodes[id]
	if call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return "", nil, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) || string(doc.Source()[fn.Start:fn.End]) != "GetNameOfZone" {
		return "", nil, false
	}
	found := false
	for i := uint32(0); i < 3; i++ {
		if callArgument(doc, call, i) == argument {
			found = true
			break
		}
	}
	if !found {
		return "", nil, false
	}
	var point [3]float64
	for i := uint32(0); i < 3; i++ {
		arg := callArgument(doc, call, i)
		value, ok := fiveMGTAUnitIntervalLiteral(doc, arg)
		if !ok {
			return "", nil, false
		}
		point[i] = value
	}
	if !s.gtaResolvedNative(doc, call.Left) {
		return "", nil, false
	}
	const limit = 6
	var matches []string
	more := false
	for _, zone := range gtaZoneCatalog() {
		for _, box := range zone.Bounds {
			if point[0] < box[0][0] || point[0] > box[1][0] || point[1] < box[0][1] || point[1] > box[1][1] || point[2] < box[0][2] || point[2] > box[1][2] {
				continue
			}
			if len(matches) == limit {
				more = true
				break
			}
			name := "`" + zone.Name + "`"
			if zone.Display != "" {
				name += " — " + zone.Display
			}
			matches = append(matches, name)
			break
		}
		if more {
			break
		}
	}
	if len(matches) == 0 {
		return "", nil, false
	}
	text := "**Possible GTA V zones** (matching recorded bounds):\n\n- " + strings.Join(matches, "\n- ")
	if more {
		text += "\n- Additional matching zones omitted."
	}
	text += fmt.Sprint("\n\nBounds can overlap and the snapshot is incomplete; the actual native result may differ. ", "[Zone data](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/zones.json)")
	r := getNodeRange(doc.Tree, original)
	return text, &r, true
}
