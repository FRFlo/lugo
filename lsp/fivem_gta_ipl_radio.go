package lsp

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_ipl_radio/metadata.txt
var gtaIPLandRadioData []byte

type gtaIPLMetadata struct {
	DLC      string     `json:"dlc"`
	Position [3]float64 `json:"position"`
}
type gtaRadioMetadata struct {
	Label string `json:"label"`
	Genre string `json:"genre"`
}
type gtaIPLandRadioCatalog struct {
	IPLs   map[string]gtaIPLMetadata   `json:"ipls"`
	Radios map[string]gtaRadioMetadata `json:"radios"`
}

var gtaIPLandRadioMetadata = sync.OnceValue(func() *gtaIPLandRadioCatalog {
	var result gtaIPLandRadioCatalog
	if json.Unmarshal(gtaIPLandRadioData, &result) != nil {
		return nil
	}
	return &result
})

// gtaIPLandRadioHover documents only literal IPL and station arguments of
// resolved FiveM natives. Unknown or custom names remain valid.
func (s *Server) gtaIPLandRadioHover(doc *Document, offset uint32) *Hover {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return nil
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return nil
	}
	arg := doc.Tree.Nodes[id]
	if arg.Kind != ast.KindString || arg.Start >= arg.End || arg.End > uint32(len(doc.Source())) || arg.Parent == ast.InvalidNode || int(arg.Parent) >= len(doc.Tree.Nodes) {
		return nil
	}
	call := doc.Tree.Nodes[arg.Parent]
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return nil
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return nil
	}
	name := string(doc.Source()[fn.Start:fn.End])
	canonical := name
	switch name {
	case "IsRadioStationVisible":
		canonical = "IsRadioStationFavourited"
	case "SetRadioStationDisabled":
		canonical = "LockRadioStation"
	case "GetCurrentRadioTrackName":
		canonical = "GetCurrentTrackSoundName"
	}
	var index uint32
	isIPL := false
	switch canonical {
	case "RequestIpl", "RemoveIpl", "IsIplActive":
		isIPL = true
	case "SetVehRadioStation", "SetEmitterRadioStation":
		index = 1
	case "SetRadioToStationName", "IsRadioStationFavourited", "FreezeRadioStation", "UnfreezeRadioStation", "LockRadioStation", "SetRadioStationIsVisible", "SetRadioStationMusicOnly", "UnlockRadioStationTrackList", "LockRadioStationTrackList", "SetCustomRadioTrackList", "ClearCustomRadioTrackList", "SetRadioTrackMix", "GetCurrentRadioTrackPlaybackTime", "GetCurrentTrackSoundName", "SetInitialPlayerStation", "SetRadioTrack":
	default:
		return nil
	}
	if callArgument(doc, call, index) != id {
		return nil
	}
	if name == canonical {
		if !s.gtaResolvedNative(doc, call.Left) {
			return nil
		}
	} else if s.gtaResolvedNativeAlias(doc, call.Left) != canonical {
		return nil
	}
	value, ok := decodeLuaString(string(doc.Source()[arg.Start:arg.End]))
	if !ok {
		return nil
	}
	catalog := gtaIPLandRadioMetadata()
	if catalog == nil {
		return nil
	}
	var b strings.Builder
	if isIPL {
		entry, ok := catalog.IPLs[strings.ToLower(value)]
		if !ok {
			return nil
		}
		fmt.Fprintf(&b, "**GTA V IPL** `%s`\n\n", value)
		if entry.DLC != "" {
			fmt.Fprintf(&b, "DLC: `%s`\n\n", entry.DLC)
		}
		fmt.Fprintf(&b, "Recorded position: `(%.2f, %.2f, %.2f)`\n\n", entry.Position[0], entry.Position[1], entry.Position[2])
		b.WriteString("Reference position from the vanilla snapshot; it does not indicate whether the IPL is loaded.\n\n[IPL data](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/ipls.json)")
	} else {
		entry, ok := catalog.Radios[strings.ToLower(value)]
		if !ok {
			return nil
		}
		fmt.Fprintf(&b, "**GTA V radio station** `%s`", value)
		if entry.Label != "" {
			fmt.Fprintf(&b, "\n\n%s", entry.Label)
		}
		if entry.Genre != "" {
			fmt.Fprintf(&b, "\n\nGenre code: `%s`", entry.Genre)
		}
		b.WriteString("\n\n[Radio data](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/radioStations.json)")
	}
	r := getNodeRange(doc.Tree, id)
	return &Hover{Contents: s.hoverContent(b.String()), Range: &r}
}
