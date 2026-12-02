package lsp

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_speech/speeches.txt
var gtaSpeechData string

type gtaSpeechCatalog struct {
	names   string
	voices  []string
	byVoice map[string]string
}

// The index references embedded text; it does not allocate per speech name.
var gtaSpeeches = sync.OnceValue(func() *gtaSpeechCatalog {
	names, data, ok := strings.Cut(gtaSpeechData, "\n")
	if !ok {
		return nil
	}
	catalog := &gtaSpeechCatalog{names: names, byVoice: make(map[string]string)}
	for len(data) != 0 {
		var line string
		line, data, ok = strings.Cut(data, "\n")
		if !ok {
			break
		}
		voice, speeches, found := strings.Cut(line, "\t")
		if !found {
			voice = line
		}
		if voice == "" {
			continue
		}
		catalog.voices = append(catalog.voices, voice)
		catalog.byVoice[strings.ToUpper(voice)] = speeches
	}
	return catalog
})

// gtaSpeechCompletion supplies open-ended speech names, voice names and speech
// parameters. Only a literal voice or speech is used to filter its counterpart.
func (s *Server) gtaSpeechCompletion(doc *Document, offset uint32) (CompletionList, bool) {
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
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return CompletionList{}, false
	}
	name := string(doc.Source()[fn.Start:fn.End])
	canonical := name
	switch name {
	case "PlayAmbientSpeech1":
		canonical = "PlayPedAmbientSpeechNative"
	case "PlayAmbientSpeech2":
		canonical = "PlayPedAmbientSpeechAndCloneNative"
	case "PlayAmbientSpeechWithVoice":
		canonical = "PlayPedAmbientSpeechWithVoiceNative"
	case "PlayAmbientSpeechAtCoords":
		canonical = "PlayAmbientSpeechFromPositionNative"
	}
	speechIndex, voiceIndex, parameterIndex := ^uint32(0), ^uint32(0), ^uint32(0)
	switch canonical {
	case "PlayPedAmbientSpeechNative", "PlayPedAmbientSpeechAndCloneNative":
		speechIndex, parameterIndex = 1, 2
	case "DoesContextExistForThisPed":
		speechIndex = 1
	case "PlayPedAmbientSpeechWithVoiceNative":
		speechIndex, voiceIndex, parameterIndex = 1, 2, 3
	case "PlayAmbientSpeechFromPositionNative":
		speechIndex, voiceIndex, parameterIndex = 0, 1, 5
	case "SetAmbientVoiceName":
		voiceIndex = 1
	case "AddPedToConversation", "InterruptConversation", "InterruptConversationAndPause":
		voiceIndex = 2
	default:
		return CompletionList{}, false
	}
	isSpeech := callArgument(doc, call, speechIndex) == id
	isVoice := callArgument(doc, call, voiceIndex) == id
	isParameter := callArgument(doc, call, parameterIndex) == id
	if !isSpeech && !isVoice && !isParameter {
		return CompletionList{}, false
	}
	if name == canonical {
		if !s.gtaResolvedNative(doc, call.Left) {
			return CompletionList{}, false
		}
	} else if s.gtaResolvedNativeAlias(doc, call.Left) != canonical {
		return CompletionList{}, false
	}
	prefix := strings.ToUpper(gtaCompletionPrefix(doc.Source(), arg.Start, offset))
	const limit = 100
	items := make([]CompletionItem, 0, limit)
	docText := s.completionContent("[GTA V speech and voice data](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/speeches.json) · [CitizenFX speech parameters](https://github.com/citizenfx/natives/blob/master/AUDIO/PlayPedAmbientSpeechNative.md)")
	appendItem := func(value, detail string) bool {
		if !strings.HasPrefix(strings.ToUpper(value), prefix) {
			return true
		}
		if len(items) == limit {
			return false
		}
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: detail, InsertText: value, Documentation: &docText})
		return true
	}
	if isParameter {
		for _, value := range gtaSpeechParameters {
			if !appendItem(value, "FiveM speech parameter") {
				return CompletionList{Items: items, IsIncomplete: true}, true
			}
		}
		return CompletionList{Items: items}, true
	}
	catalog := gtaSpeeches()
	if catalog == nil {
		return CompletionList{}, false
	}
	otherIndex := speechIndex
	if isSpeech {
		otherIndex = voiceIndex
	}
	var other string
	if otherID := callArgument(doc, call, otherIndex); otherID != ast.InvalidNode && int(otherID) < len(doc.Tree.Nodes) {
		node := doc.Tree.Nodes[otherID]
		if node.Kind == ast.KindString && node.Start <= node.End && node.End <= uint32(len(doc.Source())) {
			other = gtaPrefixEscapes.Replace(unquoteLuaString(string(doc.Source()[node.Start:node.End])))
		}
	}
	if isVoice {
		for _, voice := range catalog.voices {
			if other != "" && !gtaSpeechContains(catalog.byVoice[strings.ToUpper(voice)], other) {
				continue
			}
			if !appendItem(voice, "GTA V voice") {
				return CompletionList{Items: items, IsIncomplete: true}, true
			}
		}
	} else {
		names := catalog.names
		if other != "" {
			var ok bool
			names, ok = catalog.byVoice[strings.ToUpper(other)]
			if !ok {
				return CompletionList{}, false
			}
		}
		for len(names) != 0 {
			value, rest, found := strings.Cut(names, "\t")
			if !appendItem(value, "GTA V speech") {
				return CompletionList{Items: items, IsIncomplete: true}, true
			}
			if !found {
				break
			}
			names = rest
		}
	}
	// An unrecognized literal can come from a custom resource.
	if len(items) == 0 && other != "" {
		return CompletionList{}, false
	}
	return CompletionList{Items: items}, true
}

func gtaSpeechContains(names, target string) bool {
	for len(names) != 0 {
		value, rest, found := strings.Cut(names, "\t")
		if strings.EqualFold(value, target) {
			return true
		}
		if !found {
			break
		}
		names = rest
	}
	return false
}

// https://github.com/citizenfx/natives/blob/master/AUDIO/PlayPedAmbientSpeechNative.md
var gtaSpeechParameters = []string{
	"SPEECH_PARAMS_ADD_BLIP", "SPEECH_PARAMS_ADD_BLIP_ALLOW_REPEAT", "SPEECH_PARAMS_ADD_BLIP_FORCE",
	"SPEECH_PARAMS_ADD_BLIP_INTERRUPT", "SPEECH_PARAMS_ADD_BLIP_INTERRUPT_FORCE", "SPEECH_PARAMS_ADD_BLIP_SHOUTED",
	"SPEECH_PARAMS_ADD_BLIP_SHOUTED_FORCE", "SPEECH_PARAMS_ALLOW_REPEAT", "SPEECH_PARAMS_BEAT", "SPEECH_PARAMS_FORCE",
	"SPEECH_PARAMS_FORCE_FRONTEND", "SPEECH_PARAMS_FORCE_HELI", "SPEECH_PARAMS_FORCE_MEGAPHONE", "SPEECH_PARAMS_FORCE_NO_REPEAT_FRONTEND",
	"SPEECH_PARAMS_FORCE_NORMAL", "SPEECH_PARAMS_FORCE_NORMAL_CLEAR", "SPEECH_PARAMS_FORCE_NORMAL_CRITICAL",
	"SPEECH_PARAMS_FORCE_PRELOAD_ONLY", "SPEECH_PARAMS_FORCE_PRELOAD_ONLY_SHOUTED", "SPEECH_PARAMS_FORCE_PRELOAD_ONLY_SHOUTED_CLEAR",
	"SPEECH_PARAMS_FORCE_PRELOAD_ONLY_SHOUTED_CRITICAL", "SPEECH_PARAMS_FORCE_SHOUTED", "SPEECH_PARAMS_FORCE_SHOUTED_CLEAR",
	"SPEECH_PARAMS_FORCE_SHOUTED_CRITICAL", "SPEECH_PARAMS_HELI", "SPEECH_PARAMS_INTERRUPT", "SPEECH_PARAMS_INTERRUPT_FRONTEND",
	"SPEECH_PARAMS_INTERRUPT_NO_FORCE", "SPEECH_PARAMS_INTERRUPT_NO_FORCE_FRONTEND", "SPEECH_PARAMS_INTERRUPT_SHOUTED",
	"SPEECH_PARAMS_INTERRUPT_SHOUTED_CLEAR", "SPEECH_PARAMS_INTERRUPT_SHOUTED_CRITICAL", "SPEECH_PARAMS_MEGAPHONE",
	"SPEECH_PARAMS_SHOUTED", "SPEECH_PARAMS_SHOUTED_CLEAR", "SPEECH_PARAMS_SHOUTED_CRITICAL", "SPEECH_PARAMS_STANDARD",
}
