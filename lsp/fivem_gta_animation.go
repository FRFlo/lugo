package lsp

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_animations/animDictsCompact.txt
var gtaAnimationData string

type gtaAnimationCatalog struct {
	dictionaries []string
	animations   map[string]string
}

// Loading this comparatively large catalogue is deferred until an animation
// completion is requested, and shared across documents.
var loadGTAAnimationCatalog = sync.OnceValue(func() *gtaAnimationCatalog {
	catalog := &gtaAnimationCatalog{animations: make(map[string]string)}
	data := gtaAnimationData
	for len(data) > 0 {
		end := strings.IndexByte(data, '\n')
		if end < 0 {
			break
		}
		line := data[:end]
		data = data[end+1:]
		separator := strings.IndexByte(line, '\t')
		if separator < 0 {
			continue
		}
		name := line[:separator]
		catalog.dictionaries = append(catalog.dictionaries, name)
		catalog.animations[name] = line[separator+1:]
	}
	return catalog
})

// gtaAnimationCompletion returns only clips belonging to a known literal
// dictionary; custom dictionaries remain valid and are not diagnosed.
func (s *Server) gtaAnimationCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	if doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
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
	if doc.Source()[arg.Start] != '\'' && doc.Source()[arg.Start] != '"' {
		return CompletionList{}, false
	}
	call := doc.Tree.Nodes[arg.Parent]
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.End > uint32(len(doc.Source())) || doc.referenceAt(call.Left) != ast.InvalidNode {
		return CompletionList{}, false
	}
	var dictIndex, clipIndex uint32
	switch string(doc.Source()[fn.Start:fn.End]) {
	case "RequestAnimDict", "HasAnimDictLoaded", "RemoveAnimDict", "DoesAnimDictExist":
		clipIndex = ^uint32(0)
	case "SetFacialClipsetOverride":
		dictIndex, clipIndex = 1, ^uint32(0)
	case "TaskMoveNetworkByName":
		dictIndex, clipIndex = 4, ^uint32(0)
	case "TaskMoveNetworkAdvancedByName":
		dictIndex, clipIndex = 11, ^uint32(0)
	case "GetAnimDuration", "FindAnimEventPhase", "GetAnimInitialOffsetRotation", "GetAnimInitialOffsetPosition", "NetworkClanAnimation":
		dictIndex, clipIndex = 0, 1
	case "TaskPlayAnim", "TaskPlayAnimAdvanced", "TaskVehiclePlayAnim", "StopAnimTask", "IsEntityPlayingAnim", "HasEntityAnimFinished", "SetEntityAnimSpeed", "GetEntityAnimCurrentTime", "SetEntityAnimCurrentTime", "GetEntityAnimTotalTime", "PlayTennisSwingAnim", "PlayAnimOnRunningScenario", "TaskPlayPhoneGestureAnimation", "IsScriptedScenarioPedUsingConditionalAnim", "SetPedAlternateWalkAnim", "NetworkAddSynchronisedSceneCamera":
		dictIndex, clipIndex = 1, 2
	case "PlayEntityAnim", "PlayCamAnim", "IsCamPlayingAnim", "PlayFacialAnim", "SetFacialIdleAnimOverride":
		dictIndex, clipIndex = 2, 1
	case "TaskSynchronizedScene", "NetworkAddPedToSynchronisedScene", "NetworkAddPedToSynchronisedSceneWithIk", "NetworkAddEntityToSynchronisedScene", "SetPedAlternateMovementAnim":
		dictIndex, clipIndex = 2, 3
	case "PlaySynchronizedCamAnim", "PlaySynchronizedEntityAnim":
		dictIndex, clipIndex = 3, 2
	case "NetworkAddMapEntityToSynchronisedScene":
		dictIndex, clipIndex = 5, 6
	case "PlaySynchronizedMapEntityAnim":
		dictIndex, clipIndex = 7, 6
	default:
		return CompletionList{}, false
	}
	isDict := callArgument(doc, call, dictIndex) == id
	if !isDict && callArgument(doc, call, clipIndex) != id {
		return CompletionList{}, false
	}
	if !s.gtaResolvedNative(doc, call.Left) {
		return CompletionList{}, false
	}
	catalog := loadGTAAnimationCatalog()
	if catalog == nil {
		return CompletionList{}, false
	}
	values := catalog.dictionaries
	if !isDict {
		dictID := callArgument(doc, call, dictIndex)
		if dictID == ast.InvalidNode || int(dictID) >= len(doc.Tree.Nodes) {
			return CompletionList{}, false
		}
		dict := doc.Tree.Nodes[dictID]
		if dict.Kind != ast.KindString || dict.End > uint32(len(doc.Source())) {
			return CompletionList{}, false
		}
		clips, ok := catalog.animations[unquoteLuaString(string(doc.Source()[dict.Start:dict.End]))]
		if !ok {
			return CompletionList{}, false
		}
		values = strings.Split(clips, "\t")
	}
	prefix := gtaCompletionPrefix(doc.Source(), arg.Start, offset)
	const limit = 100
	items := make([]CompletionItem, 0, limit)
	documentation := s.completionContent("[GTA V animation dictionaries](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/animDictsCompact.json)")
	for _, value := range values {
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		if len(items) == limit {
			return CompletionList{Items: items, IsIncomplete: true}, true
		}
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: "GTA V animation", InsertText: value, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
