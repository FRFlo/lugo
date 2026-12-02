package lsp

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_pickups/pickups.txt
var gtaPickupData []byte

type gtaPickupType struct {
	Name  string `json:"Name"`
	Hash  uint32 `json:"Hash"`
	Model string `json:"Model"`
}

var gtaPickupTypes = sync.OnceValue(func() []gtaPickupType {
	var pickups []gtaPickupType
	if json.Unmarshal(gtaPickupData, &pickups) != nil {
		return nil
	}
	return pickups
})

// gtaPickupCompletion completes pickup type hashes, not the separate model hash.
func (s *Server) gtaPickupCompletion(doc *Document, offset uint32) (CompletionList, bool) {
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
	var index uint32
	canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
	switch canonical {
	case "CreatePickup", "CreatePickupRotate", "CreateAmbientPickup", "CreateNonNetworkedAmbientPickup", "CreatePortablePickup", "CreateNonNetworkedPortablePickup", "RemoveAllPickupsOfType", "GetWeaponTypeFromPickupType", "DoesPickupOfTypeExistInArea":
	case "ToggleUsePickupsForPlayer":
		index = 1
	default:
		return CompletionList{}, false
	}
	if callArgument(doc, call, index) != target || !s.gtaResolvedNativeName(doc, call.Left, canonical) {
		return CompletionList{}, false
	}
	pickups := gtaPickupTypes()
	if len(pickups) == 0 {
		return CompletionList{}, false
	}
	prefix := strings.ToLower(gtaCompletionPrefix(doc.Source(), arg.Start, offset))
	end := arg.End
	if len(raw) > 1 && raw[len(raw)-1] == raw[0] {
		end--
	}
	editRange := getRange(doc.Tree, arg.Start+1, end)
	const limit = 100
	items := make([]CompletionItem, 0, min(limit, len(pickups)))
	for _, pickup := range pickups {
		if !strings.HasPrefix(strings.ToLower(pickup.Name), prefix) {
			continue
		}
		if len(items) == limit {
			return CompletionList{Items: items, IsIncomplete: true}, true
		}
		insert := pickup.Name
		if arg.Kind == ast.KindString {
			insert = strings.NewReplacer(`\`, `\\`, string(raw[0]), `\`+string(raw[0]), "\n", `\n`, "\r", `\r`).Replace(insert)
		}
		description := fmt.Sprintf("**%s** · pickup hash `0x%08X`", pickup.Name, pickup.Hash)
		if pickup.Model != "" {
			description += "\n\nModel: `" + pickup.Model + "`"
		}
		description += "\n\n[GTA V pickup types](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/pickupTypes.json)"
		documentation := s.completionContent(description)
		items = append(items, CompletionItem{Label: pickup.Name, Kind: FieldCompletion, Detail: "GTA V pickup type", InsertText: insert, TextEdit: &TextEdit{NewText: insert, Range: editRange}, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
