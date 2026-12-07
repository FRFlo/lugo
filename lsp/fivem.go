package lsp

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/localization"
)

// Go-friendly alias for LSP URI values used across the FiveM integration.
// This keeps type-consistent signatures without introducing a new concrete type.
type URI = string

// (helper function moved below to proper imports block)

type FileEnv int

const (
	EnvUnknown FileEnv = iota
	EnvShared
	EnvClient
	EnvServer
)

type FiveMExecutionProfileKind int

const (
	FiveMProfilePlainLua FiveMExecutionProfileKind = iota
	FiveMProfileManifest
	FiveMProfileClient
	FiveMProfileServer
	FiveMProfileShared
	FiveMProfileExportBridge
)

type FiveMExecutionProfile struct {
	Kind         FiveMExecutionProfileKind
	ResourceRoot string
	ResourceName string
}

type FiveMManifestSourceKind int

const (
	FiveMManifestSourceUnknown FiveMManifestSourceKind = iota
	FiveMManifestSourceFXManifest
	FiveMManifestSourceResourceLua
)

func (kind FiveMManifestSourceKind) String() string {
	switch kind {
	case FiveMManifestSourceFXManifest:
		return "fxmanifest.lua"
	case FiveMManifestSourceResourceLua:
		return "__resource.lua"
	default:
		return ""
	}
}

func (kind FiveMManifestSourceKind) Precedence() int {
	switch kind {
	case FiveMManifestSourceFXManifest:
		return 2
	case FiveMManifestSourceResourceLua:
		return 1
	default:
		return 0
	}
}

type FiveMManifestEntryShape int

const (
	FiveMManifestEntryScalar FiveMManifestEntryShape = iota
	FiveMManifestEntryTableValue
	FiveMManifestEntryExtra
	FiveMManifestEntryInjected
)

type FiveMManifestEntry struct {
	SourceURI      string
	RawName        string
	EmittedName    string
	NormalizedName string
	Shape          FiveMManifestEntryShape
	Range          Range
	ValueRange     Range
	RawValue       string
	Value          string
	ReservedKey    bool
	LoaderInjected bool
	ExtraKey       string
	RawExtraKey    string
}

func (entry FiveMManifestEntry) Equal(other FiveMManifestEntry) bool {
	return entry.SourceURI == other.SourceURI &&
		entry.RawName == other.RawName &&
		entry.EmittedName == other.EmittedName &&
		entry.NormalizedName == other.NormalizedName &&
		entry.Shape == other.Shape &&
		entry.Range == other.Range &&
		entry.ValueRange == other.ValueRange &&
		entry.RawValue == other.RawValue &&
		entry.Value == other.Value &&
		entry.ReservedKey == other.ReservedKey &&
		entry.LoaderInjected == other.LoaderInjected &&
		entry.ExtraKey == other.ExtraKey &&
		entry.RawExtraKey == other.RawExtraKey
}

type FiveMManifest struct {
	ResourceName string
	ResourceRoot string
	SourceURI    string
	SourceKind   FiveMManifestSourceKind
	IsCfxV2      bool
	Entries      []FiveMManifestEntry
}

func (manifest *FiveMManifest) Equal(other *FiveMManifest) bool {
	if manifest == other {
		return true
	}

	if manifest == nil || other == nil {
		return false
	}

	if manifest.ResourceName != other.ResourceName || manifest.ResourceRoot != other.ResourceRoot || manifest.SourceURI != other.SourceURI || manifest.SourceKind != other.SourceKind || manifest.IsCfxV2 != other.IsCfxV2 {
		return false
	}

	return slices.EqualFunc(manifest.Entries, other.Entries, func(a, b FiveMManifestEntry) bool {
		return a.Equal(b)
	})
}

func (kind FiveMExecutionProfileKind) String() string {
	switch kind {
	case FiveMProfileManifest:
		return "fivem-manifest"
	case FiveMProfileClient:
		return "fivem-client"
	case FiveMProfileServer:
		return "fivem-server"
	case FiveMProfileShared:
		return "fivem-shared"
	case FiveMProfileExportBridge:
		return "fivem-export-bridge"
	default:
		return "plain-lua"
	}
}

func (profile FiveMExecutionProfile) Env() FileEnv {
	switch profile.Kind {
	case FiveMProfileClient:
		return EnvClient
	case FiveMProfileServer:
		return EnvServer
	case FiveMProfileShared:
		return EnvShared
	default:
		return EnvUnknown
	}
}

func (profile FiveMExecutionProfile) HasResource() bool {
	return profile.ResourceRoot != ""
}

// IsResourceProfile returns true when the profile kind corresponds to a FiveM
// resource document (manifest, client, server, shared, or export bridge).
// Plain Lua documents return false.
func (profile FiveMExecutionProfile) IsResourceProfile() bool {
	switch profile.Kind {
	case FiveMProfileManifest, FiveMProfileClient, FiveMProfileServer, FiveMProfileShared, FiveMProfileExportBridge:
		return true
	default:
		return false
	}
}

func (profile FiveMExecutionProfile) AllowsExportBridge() bool {
	switch profile.Kind {
	case FiveMProfileClient, FiveMProfileServer, FiveMProfileShared, FiveMProfileExportBridge:
		return true
	default:
		return false
	}
}

func (profile FiveMExecutionProfile) AllowsFiveMGlobal(name string) bool {
	switch name {
	case "exports":
		return profile.AllowsExportBridge()
	default:
		return false
	}
}

func (profile FiveMExecutionProfile) AllowsRuntimeLibrary() bool {
	switch profile.Kind {
	case FiveMProfileClient, FiveMProfileServer, FiveMProfileShared:
		return true
	default:
		return false
	}
}

func (profile FiveMExecutionProfile) ExportBridge() FiveMExecutionProfile {
	if !profile.AllowsExportBridge() {
		return FiveMExecutionProfile{
			Kind:         FiveMProfilePlainLua,
			ResourceRoot: profile.ResourceRoot,
			ResourceName: profile.ResourceName,
		}
	}

	return FiveMExecutionProfile{
		Kind:         FiveMProfileExportBridge,
		ResourceRoot: profile.ResourceRoot,
		ResourceName: profile.ResourceName,
	}
}

type FiveMResource struct {
	Name                string
	RootURI             string
	ManifestURI         string
	ManifestSource      FiveMManifestSourceKind
	Manifest            *FiveMManifest
	ManifestVersion     string
	FXVersion           string
	Games               []string
	UseExperimentalOAL  bool
	Dependencies        []string
	Provides            []string
	UIPage              string
	ServerOnly          bool
	IsCfxV2             bool
	ClientGlobs         []string
	ServerGlobs         []string
	SharedGlobs         []string
	ClientCrossIncludes []string
	ServerCrossIncludes []string
	SharedCrossIncludes []string
	ClientExports       []string
	ServerExports       []string
}

type FiveMNativeFamily int

const (
	FiveMNativeFamilyUnknown FiveMNativeFamily = iota
	FiveMNativeFamilyGTA5
	FiveMNativeFamilyServer
)

func (family FiveMNativeFamily) String() string {
	switch family {
	case FiveMNativeFamilyGTA5:
		return "gta5"
	case FiveMNativeFamilyServer:
		return "server"
	default:
		return ""
	}
}

type FiveMNativeSelection struct {
	Family             FiveMNativeFamily
	Builds             []string
	UseExperimentalOAL bool
}

func (selection FiveMNativeSelection) Active() bool {
	return len(selection.Builds) != 0
}

func normalizeFiveMGameName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "gta5", "gtaiv", "gta4", "gta-ny", "ny":
		if strings.Contains(strings.ToLower(strings.TrimSpace(name)), "ny") || strings.Contains(strings.ToLower(strings.TrimSpace(name)), "iv") || strings.Contains(strings.ToLower(strings.TrimSpace(name)), "4") {
			return "ny"
		}

		return "gta5"
	default:
		return strings.ToLower(strings.TrimSpace(name))
	}
}

func isFiveMManifestVersionAtLeastAdamant(fxVersion string) bool {
	switch strings.ToLower(strings.TrimSpace(fxVersion)) {
	case "adamant", "bodacious", "cerulean":
		return true
	default:
		return false
	}
}

func (res *FiveMResource) clientNativeFamily() FiveMNativeFamily {
	return FiveMNativeFamilyGTA5
}

func (res *FiveMResource) clientNativeFamilyBuilds() []string {
	if res == nil {
		return nil
	}

	return []string{"natives_client.lua"}
}

func (res *FiveMResource) NativeSelection(profile FiveMExecutionProfile) FiveMNativeSelection {
	if res == nil {
		return FiveMNativeSelection{}
	}

	switch profile.Kind {
	case FiveMProfileClient:
		return FiveMNativeSelection{
			Family:             res.clientNativeFamily(),
			Builds:             res.clientNativeFamilyBuilds(),
			UseExperimentalOAL: res.UseExperimentalOAL,
		}
	case FiveMProfileServer:
		return FiveMNativeSelection{
			Family:             FiveMNativeFamilyServer,
			Builds:             []string{"natives_server.lua"},
			UseExperimentalOAL: false,
		}
	default:
		return FiveMNativeSelection{}
	}
}

type FiveMResourceGraphExpansionKind int

const (
	FiveMResourceGraphExpansionLocal FiveMResourceGraphExpansionKind = iota
	FiveMResourceGraphExpansionInclude
)

type FiveMResourceGraphExpansion struct {
	Entry           *FiveMManifestEntry
	Kind            FiveMResourceGraphExpansionKind
	Pattern         string
	Include         string
	IncludeResource string
	IncludePath     string
}

type FiveMResourceGraphNode struct {
	Resource       *FiveMResource
	Name           string
	RootURI        string
	ManifestURI    string
	ManifestSource FiveMManifestSourceKind
	Provides       []string
	Dependencies   []string
	ClientEntries  []FiveMResourceGraphExpansion
	ServerEntries  []FiveMResourceGraphExpansion
	SharedEntries  []FiveMResourceGraphExpansion
	ServerHandlers []FiveMEventRef
	ClientHandlers []FiveMEventRef
	SharedHandlers []FiveMEventRef
	ServerTriggers []FiveMEventRef
	ClientTriggers []FiveMEventRef
	SharedTriggers []FiveMEventRef
}

type FiveMEventRef struct {
	Name string
	URI  string
	Kind FiveMEventKind
}

type FiveMResourceGraph struct {
	ByRoot    map[string]*FiveMResourceGraphNode
	ByName    map[string]*FiveMResourceGraphNode
	ByProvide map[string][]*FiveMResourceGraphNode
}

func NewFiveMResourceGraph() *FiveMResourceGraph {
	return &FiveMResourceGraph{
		ByRoot:    make(map[string]*FiveMResourceGraphNode),
		ByName:    make(map[string]*FiveMResourceGraphNode),
		ByProvide: make(map[string][]*FiveMResourceGraphNode),
	}
}

type FiveMBuiltinEvent struct {
	Name           string
	Subset         string // Host execution subset (CLIENT, SERVER, or SHARED).
	Profile        string // Resource profile in which the host event is available.
	Direction      string // Direction from the host runtime to resource code.
	Description    string
	Payload        string
	NetworkBuiltin bool // Host/system network events need no workspace RegisterNetEvent.
}

func (e FiveMBuiltinEvent) metadata() (profile, direction string) {
	profile = e.Profile
	if profile == "" {
		profile = e.Subset
	}
	direction = e.Direction
	if direction == "" {
		direction = "host → resource"
	}
	return profile, direction
}

func normalizeFiveMEventName(name string) string {
	name = strings.TrimSpace(name)
	if len(name) >= 2 {
		if (name[0] == '"' && name[len(name)-1] == '"') || (name[0] == '\'' && name[len(name)-1] == '\'') {
			name = name[1 : len(name)-1]
		}
	}
	return name
}

func lookupFiveMBuiltinEvent(name string) (FiveMBuiltinEvent, bool) {
	event, ok := EventsBuiltin[normalizeFiveMEventName(name)]
	return event, ok
}

func builtinEventDocumentation(event FiveMBuiltinEvent, locale string) string {
	profile, direction := event.metadata()
	key := "event.description." + event.Name
	text := localization.Message(locale, key)
	if text == key {
		text = event.Description
	}
	if event.Payload != "" {
		text += "\n" + localization.Message(locale, "event.doc.payload") + event.Payload
	}
	switch direction {
	case "host → resource":
		direction = localization.Message(locale, "event.direction.host")
	case "server → client resource":
		direction = localization.Message(locale, "event.direction.server-client")
	case "client → server resource":
		direction = localization.Message(locale, "event.direction.client-server")
	}
	return text + "\n" + localization.Message(locale, "event.doc.profile") + profile + "\n" + localization.Message(locale, "event.doc.direction") + direction
}

var EventsBuiltin = map[string]FiveMBuiltinEvent{
	"playerConnecting": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.playerConnecting"),
		Payload:     "(name: string, setKickReason: function, deferrals: table)",
	},
	"playerJoining": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.playerJoining"),
		Payload:     "(oldID: string)",
	},
	"playerDropped": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.playerDropped"),
		Payload:     "(reason: string, resourceName: string, dropReason: number)",
	},
	"entityCreating": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.entityCreating"),
		Payload:     "(entityId: number)",
	},
	"entityCreated": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.entityCreated"),
		Payload:     "(entityId: number)",
	},
	"entityRemoved": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.entityRemoved"),
		Payload:     "(entityId: number)",
	},
	"weaponDamageEvent": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.weaponDamageEvent"),
		Payload:     "(sender: number, data: table)",
	},
	"onResourceStarting": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.onResourceStarting"),
		Payload:     "(resourceName: string)",
	},
	"onResourceStart": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.onResourceStart"),
		Payload:     "(resourceName: string)",
	},
	"onResourceStop": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.onResourceStop"),
		Payload:     "(resourceName: string)",
	},
	"playerSpawned": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.playerSpawned"),
		Payload:     "(spawnData: table)",
	},
	"characterUnloaded": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.characterUnloaded"),
		Payload:     "(characterId: number)",
	},
	"gameEventTriggered": {
		Subset:      "CLIENT",
		Description: localization.Message("en", "event.description.gameEventTriggered"),
		Payload:     "(eventName: string, eventPayload: table)",
	},
	"entityDamaged": {
		Subset:      "CLIENT",
		Description: localization.Message("en", "event.description.entityDamaged"),
		Payload:     "(entityId: number, damage: number, initiator: number)",
	},
	"sessionInitialized": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.sessionInitialized"),
		Payload:     "()",
	},
	"playerEnteredScope": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.playerEnteredScope"),
		Payload:     "(data: table)",
	},
	"playerLeftScope": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.playerLeftScope"),
		Payload:     "(data: table)",
	},
	"populationPedCreating": {
		Subset:      "CLIENT",
		Description: localization.Message("en", "event.description.populationPedCreating"),
		Payload:     "(handle: number)",
	},
	"onClientResourceStart": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.onClientResourceStart"),
		Payload:     "(resourceName: string)",
	},
	"onClientResourceStop": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.onClientResourceStop"),
		Payload:     "(resourceName: string)",
	},
	"onServerResourceStart": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.onServerResourceStart"),
		Payload:     "(resourceName: string)",
	},
	"onServerResourceStop": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.onServerResourceStop"),
		Payload:     "(resourceName: string)",
	},
	"chatMessage": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.chatMessage"),
		Payload:     "(source: number, name: string, message: string)",
	},
	"rconCommand": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.rconCommand"),
		Payload:     "(commandName: string, args: table)",
	},
	"serverEntityCreated": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.serverEntityCreated"),
		Payload:     "(handle: number)",
	},
	"onPlayerBucketChange": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.onPlayerBucketChange"),
		Payload:     "(player: string, bucket: number, oldBucket: number)",
	},
	"onEntityBucketChange": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.onEntityBucketChange"),
		Payload:     "(entity: string, bucket: number, oldBucket: number)",
	},
	"removeAllWeaponsEvent": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.removeAllWeaponsEvent"),
		Payload:     "(sender: number, data: table)",
	},
	"startProjectileEvent": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.startProjectileEvent"),
		Payload:     "(sender: number, data: table)",
	},
	"ptFxEvent": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.ptFxEvent"),
		Payload:     "(sender: number, data: table)",
	},
	"givePedScriptedTaskEvent": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.givePedScriptedTaskEvent"),
		Payload:     "(sender: number, data: table)",
	},
	"onResourceListRefresh": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.onResourceListRefresh"),
		Payload:     "()",
	},
	"mumbleConnected": {
		Subset:      "CLIENT",
		Description: localization.Message("en", "event.description.mumbleConnected"),
		Payload:     "(address: string, reconnecting: boolean)",
	},
	"mumbleDisconnected": {
		Subset:      "CLIENT",
		Description: localization.Message("en", "event.description.mumbleDisconnected"),
		Payload:     "(address: string)",
	},
	"onPlayerDropped": {
		Subset:      "CLIENT",
		Description: localization.Message("en", "event.description.onPlayerDropped"),
	},
	"__cfx_internal:commandFallback": {
		Subset:      "SERVER",
		Description: localization.Message("en", "event.description.__cfx_internal:commandFallback"),
		Payload:     "(command: string)",
	},
	"__cfx_internal:httpResponse": {
		Subset:      "SHARED",
		Description: localization.Message("en", "event.description.__cfx_internal:httpResponse"),
	},
	"__cfx_internal:serverPrint": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.__cfx_internal:serverPrint"),
		Payload:        "(message: string)",
		NetworkBuiltin: true,
	},
	"disconnecting": {
		Subset:      "CLIENT",
		Description: localization.Message("en", "event.description.disconnecting"),
	},
	"chat:addMessage": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:addMessage"),
		Payload:        "(message: table)",
		NetworkBuiltin: true,
	},
	"chat:addSuggestion": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:addSuggestion"),
		Payload:        "(name: string, help: string, params: table)",
		NetworkBuiltin: true,
	},
	"chat:addSuggestions": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:addSuggestions"),
		Payload:        "(suggestions: table)",
		NetworkBuiltin: true,
	},
	"chat:removeSuggestion": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:removeSuggestion"),
		Payload:        "(name: string)",
		NetworkBuiltin: true,
	},
	"chat:addMode": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:addMode"),
		Payload:        "(mode: table)",
		NetworkBuiltin: true,
	},
	"chat:removeMode": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:removeMode"),
		Payload:        "(mode: string)",
		NetworkBuiltin: true,
	},
	"chat:addTemplate": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:addTemplate"),
		Payload:        "(id: string, html: string)",
		NetworkBuiltin: true,
	},
	"chat:clear": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.chat:clear"),
		NetworkBuiltin: true,
	},
	"chat:init": {
		Subset:         "SERVER",
		Direction:      "client → server resource",
		Description:    localization.Message("en", "event.description.chat:init"),
		NetworkBuiltin: true,
	},
	"_chat:messageEntered": {
		Subset:         "SERVER",
		Direction:      "client → server resource",
		Description:    localization.Message("en", "event.description._chat:messageEntered"),
		Payload:        "(author: string, color: table, message: string)",
		NetworkBuiltin: true,
	},
	"sessionHostResult": {
		Subset:         "CLIENT",
		Direction:      "server → client resource",
		Description:    localization.Message("en", "event.description.sessionHostResult"),
		Payload:        "(status: string)",
		NetworkBuiltin: true,
	},
}

func init() {
	for name, event := range EventsBuiltin {
		if event.Name == "" {
			event.Name = name
			EventsBuiltin[name] = event
		}
	}
}

func (g *FiveMResourceGraph) Clear() {
	if g == nil {
		return
	}

	clear(g.ByRoot)
	clear(g.ByName)
	clear(g.ByProvide)
}

func normalizeFiveMResourceAlias(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func parseFiveMResourceInclude(value string) (resourceName, path string, ok bool) {
	if !strings.HasPrefix(value, "@") {
		return "", "", false
	}

	trimmed := value[1:]
	sep := strings.IndexByte(trimmed, '/')
	if sep <= 0 || sep == len(trimmed)-1 {
		return "", "", false
	}

	resourceName = normalizeFiveMResourceAlias(trimmed[:sep])
	path = trimmed[sep+1:]

	return resourceName, path, resourceName != "" && path != ""
}

func newFiveMResourceGraphExpansion(entry *FiveMManifestEntry) FiveMResourceGraphExpansion {
	expansion := FiveMResourceGraphExpansion{Entry: entry}

	if entry != nil && strings.HasPrefix(entry.Value, "@") {
		expansion.Kind = FiveMResourceGraphExpansionInclude
		expansion.Include = entry.Value
		if includeResource, includePath, ok := parseFiveMResourceInclude(entry.Value); ok {
			expansion.IncludeResource = includeResource
			expansion.IncludePath = includePath
		}

		return expansion
	}

	expansion.Kind = FiveMResourceGraphExpansionLocal
	if entry != nil {
		expansion.Pattern = entry.Value
	}

	return expansion
}

func newFiveMResourceGraphNode(res *FiveMResource) *FiveMResourceGraphNode {
	node := &FiveMResourceGraphNode{
		Resource:       res,
		Name:           normalizeFiveMResourceAlias(res.Name),
		RootURI:        res.RootURI,
		ManifestURI:    res.ManifestURI,
		ManifestSource: res.ManifestSource,
	}

	if res.Manifest == nil {
		node.Provides = append(node.Provides, res.Provides...)
		node.Dependencies = append(node.Dependencies, res.Dependencies...)

		for _, pattern := range res.ClientGlobs {
			node.ClientEntries = append(node.ClientEntries, FiveMResourceGraphExpansion{Kind: FiveMResourceGraphExpansionLocal, Pattern: pattern})
		}

		for _, include := range res.ClientCrossIncludes {
			expansion := FiveMResourceGraphExpansion{Kind: FiveMResourceGraphExpansionInclude, Include: include}
			includeResource, includePath, ok := parseFiveMResourceInclude(include)
			if !ok {
				continue
			}

			expansion.IncludeResource = includeResource
			expansion.IncludePath = includePath
			node.ClientEntries = append(node.ClientEntries, expansion)
		}

		for _, pattern := range res.ServerGlobs {
			node.ServerEntries = append(node.ServerEntries, FiveMResourceGraphExpansion{Kind: FiveMResourceGraphExpansionLocal, Pattern: pattern})
		}

		for _, include := range res.ServerCrossIncludes {
			expansion := FiveMResourceGraphExpansion{Kind: FiveMResourceGraphExpansionInclude, Include: include}
			includeResource, includePath, ok := parseFiveMResourceInclude(include)
			if !ok {
				continue
			}

			expansion.IncludeResource = includeResource
			expansion.IncludePath = includePath
			node.ServerEntries = append(node.ServerEntries, expansion)
		}

		for _, pattern := range res.SharedGlobs {
			node.SharedEntries = append(node.SharedEntries, FiveMResourceGraphExpansion{Kind: FiveMResourceGraphExpansionLocal, Pattern: pattern})
		}

		for _, include := range res.SharedCrossIncludes {
			expansion := FiveMResourceGraphExpansion{Kind: FiveMResourceGraphExpansionInclude, Include: include}
			includeResource, includePath, ok := parseFiveMResourceInclude(include)
			if !ok {
				continue
			}

			expansion.IncludeResource = includeResource
			expansion.IncludePath = includePath
			node.SharedEntries = append(node.SharedEntries, expansion)
		}

		return node
	}

	for i := 0; i < len(res.Manifest.Entries); i++ {
		entry := res.Manifest.Entries[i]
		if entry.LoaderInjected || entry.ReservedKey {
			continue
		}

		switch entry.EmittedName {
		case "dependency", "dependencie":
			if entry.Value != "" {
				node.Dependencies = append(node.Dependencies, entry.Value)
			}
		case "provide":
			alias := normalizeFiveMResourceAlias(entry.Value)
			if alias != "" {
				node.Provides = append(node.Provides, alias)
			}
		case "client_script":
			node.ClientEntries = append(node.ClientEntries, newFiveMResourceGraphExpansion(&res.Manifest.Entries[i]))
		case "server_script":
			node.ServerEntries = append(node.ServerEntries, newFiveMResourceGraphExpansion(&res.Manifest.Entries[i]))
		case "shared_script", "file":
			node.SharedEntries = append(node.SharedEntries, newFiveMResourceGraphExpansion(&res.Manifest.Entries[i]))
		}
	}

	return node
}

func (node *FiveMResourceGraphNode) allowedIncludes(env FileEnv, visit func(FiveMResourceGraphExpansion) bool) bool {
	if node == nil || visit == nil {
		return false
	}

	for _, entry := range node.SharedEntries {
		if entry.Kind == FiveMResourceGraphExpansionInclude && !visit(entry) {
			return true
		}
	}

	var scopedEntries []FiveMResourceGraphExpansion
	switch env {
	case EnvClient:
		scopedEntries = node.ClientEntries
	case EnvServer:
		scopedEntries = node.ServerEntries
	}

	for _, entry := range scopedEntries {
		if entry.Kind == FiveMResourceGraphExpansionInclude && !visit(entry) {
			return true
		}
	}

	return false
}

func compareFiveMResourceGraphNodes(a, b *FiveMResourceGraphNode) int {
	if a == nil && b == nil {
		return 0
	}

	if a == nil {
		return 1
	}

	if b == nil {
		return -1
	}

	if a.Name != b.Name {
		if a.Name < b.Name {
			return -1
		}

		return 1
	}

	if a.RootURI != b.RootURI {
		if a.RootURI < b.RootURI {
			return -1
		}

		return 1
	}

	return 0
}

func removeFiveMResourceGraphNode(nodes []*FiveMResourceGraphNode, target *FiveMResourceGraphNode) []*FiveMResourceGraphNode {
	for i, node := range nodes {
		if node == target {
			copy(nodes[i:], nodes[i+1:])
			nodes = nodes[:len(nodes)-1]

			break
		}
	}

	return nodes
}

func (g *FiveMResourceGraph) removeNode(node *FiveMResourceGraphNode) {
	if g == nil || node == nil {
		return
	}

	delete(g.ByRoot, node.RootURI)
	if node.Name != "" && g.ByName[node.Name] == node {
		delete(g.ByName, node.Name)
	}

	for _, alias := range node.Provides {
		nodes := removeFiveMResourceGraphNode(g.ByProvide[alias], node)
		if len(nodes) == 0 {
			delete(g.ByProvide, alias)
		} else {
			g.ByProvide[alias] = nodes
		}
	}
}

func (g *FiveMResourceGraph) Register(res *FiveMResource) *FiveMResource {
	if g == nil || res == nil {
		return nil
	}

	current := g.ResourceByRoot(res.RootURI)
	if current != nil && current.ManifestSource.Precedence() > res.ManifestSource.Precedence() {
		return current
	}

	if currentNode := g.ByRoot[res.RootURI]; currentNode != nil {
		g.removeNode(currentNode)
	}

	node := newFiveMResourceGraphNode(res)
	g.ByRoot[node.RootURI] = node
	if node.Name != "" {
		g.ByName[node.Name] = node
	}

	for _, alias := range node.Provides {
		if alias == "" {
			continue
		}

		nodes := append(g.ByProvide[alias], node)
		if len(nodes) > 1 {
			sort.SliceStable(nodes, func(i, j int) bool {
				return compareFiveMResourceGraphNodes(nodes[i], nodes[j]) < 0
			})
		}

		g.ByProvide[alias] = nodes
	}

	return res
}

func (g *FiveMResourceGraph) ResourceByRoot(root string) *FiveMResource {
	if g == nil {
		return nil
	}

	if node := g.ByRoot[root]; node != nil {
		return node.Resource
	}

	return nil
}

func (g *FiveMResourceGraph) NodeByRoot(root string) *FiveMResourceGraphNode {
	if g == nil {
		return nil
	}

	return g.ByRoot[root]
}

func (g *FiveMResourceGraph) Resolve(name string) *FiveMResource {
	if g == nil {
		return nil
	}

	alias := normalizeFiveMResourceAlias(name)
	if alias == "" {
		return nil
	}

	if node := g.ByName[alias]; node != nil {
		return node.Resource
	}

	if nodes := g.ByProvide[alias]; len(nodes) > 0 && nodes[0] != nil {
		return nodes[0].Resource
	}

	return nil
}

func (g *FiveMResourceGraph) PublicNames() []string {
	if g == nil {
		return nil
	}

	names := make([]string, 0, len(g.ByName)+len(g.ByProvide))
	for name := range g.ByName {
		names = append(names, name)
	}

	for alias := range g.ByProvide {
		if _, exists := g.ByName[alias]; exists {
			continue
		}

		names = append(names, alias)
	}

	sort.Strings(names)

	return names
}

func (res *FiveMResource) Equal(other *FiveMResource) bool {
	if res == other {
		return true
	}

	if res == nil || other == nil {
		return false
	}

	if res.Name != other.Name || res.RootURI != other.RootURI || res.ManifestURI != other.ManifestURI || res.ManifestSource != other.ManifestSource || res.ManifestVersion != other.ManifestVersion || res.FXVersion != other.FXVersion || res.UseExperimentalOAL != other.UseExperimentalOAL || res.UIPage != other.UIPage || res.ServerOnly != other.ServerOnly || res.IsCfxV2 != other.IsCfxV2 {
		return false
	}

	if !res.Manifest.Equal(other.Manifest) {
		return false
	}

	if !slices.Equal(res.Dependencies, other.Dependencies) {
		return false
	}

	if !slices.Equal(res.Games, other.Games) {
		return false
	}

	if !slices.Equal(res.Provides, other.Provides) {
		return false
	}

	if !slices.Equal(res.ClientGlobs, other.ClientGlobs) {
		return false
	}

	if !slices.Equal(res.ServerGlobs, other.ServerGlobs) {
		return false
	}

	if !slices.Equal(res.SharedGlobs, other.SharedGlobs) {
		return false
	}

	if !slices.Equal(res.ClientCrossIncludes, other.ClientCrossIncludes) {
		return false
	}

	if !slices.Equal(res.ServerCrossIncludes, other.ServerCrossIncludes) {
		return false
	}

	if !slices.Equal(res.SharedCrossIncludes, other.SharedCrossIncludes) {
		return false
	}

	if !slices.Equal(res.ClientExports, other.ClientExports) {
		return false
	}

	if !slices.Equal(res.ServerExports, other.ServerExports) {
		return false
	}

	return true
}

func unquoteLuaString(s string) string {
	s = strings.TrimSpace(s)

	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') {
		if s[len(s)-1] == s[0] {
			return s[1 : len(s)-1]
		}

		return s[1:]
	}

	if strings.HasPrefix(s, "[") {
		idx := strings.IndexByte(s[1:], '[')
		if idx != -1 {
			start := 2 + idx
			if start < len(s) && s[start] == '\n' {
				start++
			}

			end := len(s) - (2 + idx)
			if start <= end {
				return s[start:end]
			}
		}
	}

	return s
}

func fiveMManifestSourceFromURI(uri string) FiveMManifestSourceKind {
	switch {
	case strings.HasSuffix(uri, "/fxmanifest.lua"):
		return FiveMManifestSourceFXManifest
	case strings.HasSuffix(uri, "/__resource.lua"):
		return FiveMManifestSourceResourceLua
	default:
		return FiveMManifestSourceUnknown
	}
}

func fiveMManifestNormalizedName(name string) string {
	lower := strings.ToLower(name)

	switch lower {
	case "client_scripts":
		return "client_script"
	case "server_scripts":
		return "server_script"
	case "shared_scripts":
		return "shared_script"
	case "files":
		return "file"
	case "exports":
		return "export"
	case "client_exports":
		return "client_export"
	case "server_exports":
		return "server_export"
	case "dependencies", "dependencie":
		return "dependency"
	case "provides":
		return "provide"
	default:
		if strings.HasSuffix(lower, "s") {
			return strings.TrimSuffix(lower, "s")
		}

		return lower
	}
}

func isReservedFiveMManifestKey(name string) bool {
	return strings.EqualFold(name, "is_cfxv2")
}

func isValidFiveMManifestDirectiveIdentifier(name string) bool {
	if name == "" {
		return false
	}

	for i := 0; i < len(name); i++ {
		c := name[i]

		switch {
		case c >= 'a' && c <= 'z':
			continue
		case i > 0 && c >= '0' && c <= '9':
			continue
		case i > 0 && c == '_':
			continue
		default:
			return false
		}
	}

	return true
}

func hasReservedFiveMManifestEntry(entries []FiveMManifestEntry) bool {
	for _, entry := range entries {
		if entry.ReservedKey && !entry.LoaderInjected {
			return true
		}
	}

	return false
}

func (s *Server) buildFiveMManifestDiagnostics(doc *Document) []Diagnostic {
	if doc == nil || !doc.IsFiveMManifest {
		return nil
	}

	res := s.parseFiveMManifest(doc)
	if res == nil || res.Manifest == nil {
		return nil
	}

	diags := make([]Diagnostic, 0, 8)
	seenReserved := make(map[Range]bool, 4)

	for _, entry := range res.Manifest.Entries {
		if !entry.ReservedKey || entry.LoaderInjected {
			continue
		}

		if seenReserved[entry.Range] {
			continue
		}

		seenReserved[entry.Range] = true

		name := entry.RawName
		if name == "" {
			name = entry.EmittedName
		}

		diags = append(diags, Diagnostic{
			Range:    entry.Range,
			Severity: SeverityWarning,
			Code:     "fivem-manifest-reserved-directive",
			Message:  fmt.Sprintf(s.message("manifest.reserved"), name),
		})
	}

	if doc.Tree.Root == ast.InvalidNode || int(doc.Tree.Root) >= len(doc.Tree.Nodes) {
		return diags
	}

	root := doc.Tree.Nodes[doc.Tree.Root]
	if root.Left == ast.InvalidNode || int(root.Left) >= len(doc.Tree.Nodes) {
		return diags
	}

	block := doc.Tree.Nodes[root.Left]
	for i := uint32(0); i < block.Count; i++ {
		if block.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) {
			continue
		}

		stmtID := doc.Tree.ExtraList[block.Extra+uint32(i)]
		if int(stmtID) >= len(doc.Tree.Nodes) {
			continue
		}

		stmt := doc.Tree.Nodes[stmtID]
		if stmt.Kind != ast.KindCallExpr && stmt.Kind != ast.KindMethodCall {
			diags = append(diags, Diagnostic{
				Range:    getNodeRange(doc.Tree, stmtID),
				Severity: SeverityWarning,
				Code:     "fivem-manifest-invalid-construct",
				Message:  s.message("manifest.invalid-top-level"),
			})

			continue
		}

		rawName, _, _, entries, ok := s.fiveMManifestEntriesForCall(doc, stmtID)
		if !ok || len(entries) == 0 {
			diags = append(diags, Diagnostic{
				Range:    getNodeRange(doc.Tree, stmtID),
				Severity: SeverityWarning,
				Code:     "fivem-manifest-invalid-construct",
				Message:  s.message("manifest.invalid-direct-call"),
			})

			continue
		}

		if hasReservedFiveMManifestEntry(entries) {
			continue
		}

		if !isValidFiveMManifestDirectiveIdentifier(rawName) {
			diags = append(diags, Diagnostic{
				Range:    getNodeRange(doc.Tree, stmtID),
				Severity: SeverityWarning,
				Code:     "fivem-manifest-unknown-directive",
				Message:  fmt.Sprintf(s.message("manifest.unknown"), rawName),
			})
		}

		for _, entry := range entries {
			switch entry.EmittedName {
			case "client_script", "server_script", "shared_script", "file":
				if strings.HasPrefix(entry.Value, "@") {
					if _, _, ok := parseFiveMResourceInclude(entry.Value); !ok {
						diags = append(diags, Diagnostic{
							Range:    entry.ValueRange,
							Severity: SeverityWarning,
							Code:     "fivem-manifest-invalid-include",
							Message:  fmt.Sprintf(s.message("manifest.cross-resource"), entry.Value),
						})
					}
				}
			}
		}
	}

	return diags
}

func (s *Server) fiveMManifestNodeValue(doc *Document, nodeID ast.NodeID) (string, string, Range, bool) {
	if int(nodeID) >= len(doc.Tree.Nodes) {
		return "", "", Range{}, false
	}

	node := doc.Tree.Nodes[nodeID]
	if node.Start > node.End || node.End > uint32(len(doc.Source())) {
		return "", "", Range{}, false
	}

	raw := string(doc.Source()[node.Start:node.End])
	value := raw

	if node.Kind == ast.KindString {
		value = unquoteLuaString(raw)
	}

	return raw, value, getNodeRange(doc.Tree, nodeID), true
}

func (s *Server) fiveMManifestEntriesForCall(doc *Document, nodeID ast.NodeID) (rawName, emittedName, normalizedName string, entries []FiveMManifestEntry, ok bool) {
	if int(nodeID) >= len(doc.Tree.Nodes) {
		return "", "", "", nil, false
	}

	node := doc.Tree.Nodes[nodeID]
	if node.Kind != ast.KindCallExpr && node.Kind != ast.KindMethodCall {
		return "", "", "", nil, false
	}

	if int(node.Left) >= len(doc.Tree.Nodes) {
		return "", "", "", nil, false
	}

	left := doc.Tree.Nodes[node.Left]

	if left.Kind == ast.KindCallExpr || left.Kind == ast.KindMethodCall {
		rawName, emittedName, normalizedName, entries, ok = s.fiveMManifestEntriesForCall(doc, node.Left)
		if !ok || rawName == "" {
			return "", "", "", nil, false
		}

		rawExtraKey := ""
		extraKey := ""
		rawValue := ""
		value := ""
		valueRange := Range{}

		if node.Count >= 1 && node.Extra < uint32(len(doc.Tree.ExtraList)) {
			if keyRaw, keyValue, _, found := s.fiveMManifestNodeValue(doc, doc.Tree.ExtraList[node.Extra]); found {
				rawExtraKey = keyRaw
				extraKey = keyValue
			}
		}

		if node.Count >= 2 && node.Extra+1 < uint32(len(doc.Tree.ExtraList)) {
			if payloadRaw, payloadValue, payloadRange, found := s.fiveMManifestNodeValue(doc, doc.Tree.ExtraList[node.Extra+1]); found {
				rawValue = payloadRaw
				value = payloadValue
				valueRange = payloadRange
			}
		}

		entries = append(entries, FiveMManifestEntry{
			SourceURI:      doc.URI,
			RawName:        rawName,
			EmittedName:    emittedName + "_extra",
			NormalizedName: normalizedName,
			Shape:          FiveMManifestEntryExtra,
			Range:          getNodeRange(doc.Tree, nodeID),
			ValueRange:     valueRange,
			RawValue:       rawValue,
			Value:          value,
			ReservedKey:    isReservedFiveMManifestKey(emittedName),
			ExtraKey:       extraKey,
			RawExtraKey:    rawExtraKey,
		})

		return rawName, emittedName, normalizedName, entries, true
	}

	if left.Kind != ast.KindIdent || left.Start > left.End || left.End > uint32(len(doc.Source())) {
		return "", "", "", nil, false
	}

	rawName = string(doc.Source()[left.Start:left.End])
	normalizedName = fiveMManifestNormalizedName(rawName)
	emittedName = strings.ToLower(rawName)
	callRange := getNodeRange(doc.Tree, nodeID)
	reserved := isReservedFiveMManifestKey(emittedName)

	if node.Count == 1 && node.Extra < uint32(len(doc.Tree.ExtraList)) {
		argID := doc.Tree.ExtraList[node.Extra]
		if int(argID) < len(doc.Tree.Nodes) && doc.Tree.Nodes[argID].Kind == ast.KindTableExpr {
			tableNode := doc.Tree.Nodes[argID]
			emittedName = normalizedName

			for i := uint32(0); i < tableNode.Count; i++ {
				if tableNode.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) {
					continue
				}

				valueID := doc.Tree.ExtraList[tableNode.Extra+uint32(i)]
				rawValue, value, valueRange, found := s.fiveMManifestNodeValue(doc, valueID)
				if !found {
					continue
				}

				entries = append(entries, FiveMManifestEntry{
					SourceURI:      doc.URI,
					RawName:        rawName,
					EmittedName:    emittedName,
					NormalizedName: normalizedName,
					Shape:          FiveMManifestEntryTableValue,
					Range:          callRange,
					ValueRange:     valueRange,
					RawValue:       rawValue,
					Value:          value,
					ReservedKey:    reserved,
				})
			}

			return rawName, emittedName, normalizedName, entries, true
		}
	}

	if node.Count == 0 {
		entries = append(entries, FiveMManifestEntry{
			SourceURI:      doc.URI,
			RawName:        rawName,
			EmittedName:    emittedName,
			NormalizedName: normalizedName,
			Shape:          FiveMManifestEntryScalar,
			Range:          callRange,
			ReservedKey:    reserved,
		})

		return rawName, emittedName, normalizedName, entries, true
	}

	for i := uint32(0); i < node.Count; i++ {
		if node.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) {
			continue
		}

		valueID := doc.Tree.ExtraList[node.Extra+uint32(i)]
		rawValue, value, valueRange, found := s.fiveMManifestNodeValue(doc, valueID)
		if !found {
			continue
		}

		entries = append(entries, FiveMManifestEntry{
			SourceURI:      doc.URI,
			RawName:        rawName,
			EmittedName:    emittedName,
			NormalizedName: normalizedName,
			Shape:          FiveMManifestEntryScalar,
			Range:          callRange,
			ValueRange:     valueRange,
			RawValue:       rawValue,
			Value:          value,
			ReservedKey:    reserved,
		})
	}

	return rawName, emittedName, normalizedName, entries, true
}

func parseFiveMBoolSetting(value string) bool {
	if value == "" {
		return true
	}

	switch strings.ToLower(strings.TrimSpace(value)) {
	case "false", "0", "off", "no", "nil":
		return false
	default:
		return true
	}
}

func (res *FiveMResource) deriveFromManifest() {
	res.ManifestVersion = ""
	res.FXVersion = ""
	res.Games = res.Games[:0]
	res.UseExperimentalOAL = false
	res.Dependencies = res.Dependencies[:0]
	res.Provides = res.Provides[:0]
	res.UIPage = ""
	res.ServerOnly = false
	res.IsCfxV2 = false
	res.ClientGlobs = res.ClientGlobs[:0]
	res.ServerGlobs = res.ServerGlobs[:0]
	res.SharedGlobs = res.SharedGlobs[:0]
	res.ClientCrossIncludes = res.ClientCrossIncludes[:0]
	res.ServerCrossIncludes = res.ServerCrossIncludes[:0]
	res.SharedCrossIncludes = res.SharedCrossIncludes[:0]
	res.ClientExports = res.ClientExports[:0]
	res.ServerExports = res.ServerExports[:0]

	if res.Manifest == nil {
		return
	}

	res.ManifestURI = res.Manifest.SourceURI
	res.ManifestSource = res.Manifest.SourceKind
	res.IsCfxV2 = res.Manifest.IsCfxV2

	for _, entry := range res.Manifest.Entries {
		if entry.LoaderInjected {
			if entry.EmittedName == "is_cfxv2" {
				res.IsCfxV2 = parseFiveMBoolSetting(entry.Value)
			}

			continue
		}

		if entry.ReservedKey {
			continue
		}

		switch entry.EmittedName {
		case "resource_manifest_version":
			if entry.Value != "" {
				res.ManifestVersion = entry.Value
			}
		case "fx_version":
			if entry.Value != "" {
				res.FXVersion = entry.Value
			}
		case "game":
			if game := normalizeFiveMGameName(entry.Value); game != "" {
				res.Games = append(res.Games, game)
			}
		case "use_experimental_fxv2_oal":
			res.UseExperimentalOAL = parseFiveMBoolSetting(entry.Value)
		case "dependency", "dependencie":
			if entry.Value != "" {
				res.Dependencies = append(res.Dependencies, entry.Value)
			}
		case "provide":
			if entry.Value != "" {
				res.Provides = append(res.Provides, entry.Value)
			}
		case "ui_page":
			if entry.Value != "" {
				res.UIPage = entry.Value
			}
		case "server_only":
			res.ServerOnly = parseFiveMBoolSetting(entry.Value)
		case "client_script":
			if strings.HasPrefix(entry.Value, "@") {
				res.ClientCrossIncludes = append(res.ClientCrossIncludes, entry.Value)
			} else if entry.Value != "" {
				res.ClientGlobs = append(res.ClientGlobs, entry.Value)
			}
		case "server_script":
			if strings.HasPrefix(entry.Value, "@") {
				res.ServerCrossIncludes = append(res.ServerCrossIncludes, entry.Value)
			} else if entry.Value != "" {
				res.ServerGlobs = append(res.ServerGlobs, entry.Value)
			}
		case "shared_script", "file":
			if strings.HasPrefix(entry.Value, "@") {
				res.SharedCrossIncludes = append(res.SharedCrossIncludes, entry.Value)
			} else if entry.Value != "" {
				res.SharedGlobs = append(res.SharedGlobs, entry.Value)
			}
		case "export", "client_export":
			if entry.Value != "" {
				res.ClientExports = append(res.ClientExports, entry.Value)
			}
		case "server_export":
			if entry.Value != "" {
				res.ServerExports = append(res.ServerExports, entry.Value)
			}
		}
	}
}

func (s *Server) parseFiveMManifest(doc *Document) *FiveMResource {
	if doc.FiveMManifestResource != nil {
		return doc.FiveMManifestResource
	}
	manifest := &FiveMManifest{
		SourceURI:  doc.URI,
		SourceKind: fiveMManifestSourceFromURI(doc.URI),
	}

	manifest.ResourceRoot = doc.URI[:strings.LastIndex(doc.URI, "/")]
	parts := strings.Split(manifest.ResourceRoot, "/")
	manifest.ResourceName = strings.ToLower(parts[len(parts)-1])

	res := &FiveMResource{
		Name:           manifest.ResourceName,
		RootURI:        manifest.ResourceRoot,
		ManifestURI:    manifest.SourceURI,
		ManifestSource: manifest.SourceKind,
		Manifest:       manifest,
	}

	for i := 1; i < len(doc.Tree.Nodes); i++ {
		node := doc.Tree.Nodes[i]
		if (node.Kind == ast.KindCallExpr || node.Kind == ast.KindMethodCall) && !(node.Parent != ast.InvalidNode && int(node.Parent) < len(doc.Tree.Nodes) && (doc.Tree.Nodes[node.Parent].Kind == ast.KindCallExpr || doc.Tree.Nodes[node.Parent].Kind == ast.KindMethodCall) && doc.Tree.Nodes[node.Parent].Left == ast.NodeID(i)) {
			_, _, _, entries, ok := s.fiveMManifestEntriesForCall(doc, ast.NodeID(i))
			if ok {
				manifest.Entries = append(manifest.Entries, entries...)
			}
		}
	}

	if manifest.SourceKind == FiveMManifestSourceFXManifest {
		manifest.IsCfxV2 = true
		manifest.Entries = append(manifest.Entries, FiveMManifestEntry{
			SourceURI:      manifest.SourceURI,
			RawName:        "is_cfxv2",
			EmittedName:    "is_cfxv2",
			NormalizedName: "is_cfxv2",
			Shape:          FiveMManifestEntryInjected,
			RawValue:       "true",
			Value:          "true",
			ReservedKey:    true,
			LoaderInjected: true,
		})
	}

	res.deriveFromManifest()
	doc.FiveMManifestResource = res

	return res
}

func (s *Server) registerFiveMManifestResource(res *FiveMResource) *FiveMResource {
	if res == nil {
		return nil
	}

	if s.FiveMResourceGraph == nil {
		s.FiveMResourceGraph = NewFiveMResourceGraph()
	}

	active := s.FiveMResourceGraph.Register(res)
	if active == nil {
		return nil
	}
	if s.GlobalIndex != nil {
		s.GlobalIndex.RegisterFiveMResource(active)
	}

	// FiveMResourceGraph is the single source of truth; no local map rebuild needed

	return active
}

func (s *Server) getDocFileEnv(res *FiveMResource, doc *Document) FileEnv {
	return s.getDocumentFiveMProfile(doc).Env()
}

func (s *Server) getDocumentFiveMProfile(doc *Document) FiveMExecutionProfile {
	if doc == nil {
		return FiveMExecutionProfile{}
	}

	if doc.FiveMProfileCached {
		return doc.FiveMProfile
	}

	profile := FiveMExecutionProfile{Kind: FiveMProfilePlainLua}

	if doc.IsLibrary {
		doc.FiveMProfile = profile
		doc.FiveMProfileCached = true

		return profile
	}

	if doc.IsFiveMManifest {
		profile.Kind = FiveMProfileManifest
		profile.ResourceRoot = doc.URI[:strings.LastIndex(doc.URI, "/")]
		profile.ResourceName = fiveMResourceNameFromRoot(profile.ResourceRoot)

		if res := s.FiveMResourceGraph.ResourceByRoot(profile.ResourceRoot); res != nil && res.Name != "" {
			profile.ResourceName = res.Name
		}

		doc.FiveMProfile = profile
		doc.FiveMProfileCached = true

		return profile
	}

	root, res := s.findFiveMResource(doc)
	if root != "" {
		profile.ResourceRoot = root
		profile.ResourceName = fiveMResourceNameFromRoot(root)

		if res != nil && res.Name != "" {
			profile.ResourceName = res.Name
		}

		switch s.classifyDocumentEnv(res, doc) {
		case EnvClient:
			profile.Kind = FiveMProfileClient
		case EnvServer:
			profile.Kind = FiveMProfileServer
		case EnvShared:
			profile.Kind = FiveMProfileShared
		}
	}

	doc.FiveMProfile = profile
	doc.FiveMProfileCached = true

	return profile
}

func (s *Server) getFiveMExportBridgeProfile(doc *Document) FiveMExecutionProfile {
	return s.getDocumentFiveMProfile(doc).ExportBridge()
}

func (s *Server) isFiveMGlobalAvailable(doc *Document, name string) bool {
	return s.getDocumentFiveMProfile(doc).AllowsFiveMGlobal(name)
}

func (s *Server) isFiveMServerEventSourceReference(doc *Document, refID ast.NodeID) bool {
	if doc == nil || refID == ast.InvalidNode || int(refID) >= len(doc.Tree.Nodes) {
		return false
	}

	profile := s.getDocumentFiveMProfile(doc)
	if profile.Env() != EnvServer {
		return false
	}

	refNode := doc.Tree.Nodes[refID]
	if refNode.Kind != ast.KindIdent || refNode.Start >= refNode.End || refNode.End > uint32(len(doc.Source())) {
		return false
	}

	if string(doc.Source()[refNode.Start:refNode.End]) != "source" {
		return false
	}

	for _, event := range doc.FiveMEvents {
		if event.Kind != FiveMEventAddHandler && event.Kind != FiveMEventRegisterNet {
			continue
		}

		if event.HandlerID == ast.InvalidNode || int(event.HandlerID) >= len(doc.Tree.Nodes) {
			continue
		}

		handler := doc.Tree.Nodes[event.HandlerID]
		if handler.Kind != ast.KindFunctionExpr {
			continue
		}

		for parentID := refNode.Parent; parentID != ast.InvalidNode; parentID = doc.Tree.Nodes[parentID].Parent {
			if parentID == event.HandlerID {
				return true
			}
		}

		if refID == event.HandlerID {
			return true
		}
	}

	return false
}

func (s *Server) hasFiveMExportBridge(doc *Document) bool {
	return s.getFiveMExportBridgeProfile(doc).Kind == FiveMProfileExportBridge
}

func (s *Server) getFiveMNativeSelection(doc *Document) FiveMNativeSelection {
	profile := s.getDocumentFiveMProfile(doc)
	if profile.Kind != FiveMProfileClient && profile.Kind != FiveMProfileServer {
		return FiveMNativeSelection{}
	}

	res := s.resolveFiveMResourceByRoot(profile.ResourceRoot)
	if res == nil {
		return FiveMNativeSelection{}
	}

	return res.NativeSelection(profile)
}

func (s *Server) findFiveMResource(doc *Document) (string, *FiveMResource) {
	var bestRoot string

	for root := range s.FiveMResourceGraph.ByRoot {
		if strings.HasPrefix(doc.URI, root+"/") || doc.URI == root {
			if len(root) > len(bestRoot) {
				bestRoot = root
			}
		}
	}

	if bestRoot == "" {
		return "", nil
	}

	return bestRoot, s.resolveFiveMResourceByRoot(bestRoot)
}

func (s *Server) resolveFiveMResource(name string) *FiveMResource {
	if s == nil || s.FiveMResourceGraph == nil {
		return nil
	}

	return s.FiveMResourceGraph.Resolve(name)
}

func (s *Server) resolveFiveMResourceByRoot(root string) *FiveMResource {
	if s == nil || s.FiveMResourceGraph == nil {
		return nil
	}

	if res := s.FiveMResourceGraph.ResourceByRoot(root); res != nil {
		return res
	}

	return nil
}

func (s *Server) getFiveMResourceGraphNode(root string) *FiveMResourceGraphNode {
	if s == nil || s.FiveMResourceGraph == nil {
		return nil
	}

	return s.FiveMResourceGraph.NodeByRoot(root)
}

func (s *Server) getFiveMResourceNames() []string {
	if s == nil || s.FiveMResourceGraph == nil {
		return nil
	}

	return s.FiveMResourceGraph.PublicNames()
}

func (s *Server) canSeeFiveMCrossResourceInclude(srcProfile FiveMExecutionProfile, tgtDoc *Document) bool {
	if s == nil || s.FiveMResourceGraph == nil || tgtDoc == nil || srcProfile.ResourceRoot == "" {
		return false
	}

	srcNode := s.getFiveMResourceGraphNode(srcProfile.ResourceRoot)
	if srcNode == nil {
		return false
	}

	tgtProfile := s.getDocumentFiveMProfile(tgtDoc)
	tgtRoot := tgtProfile.ResourceRoot
	if tgtRoot == "" {
		return false
	}

	var relPath string
	if len(tgtDoc.URI) > len(tgtRoot) {
		relPath = tgtDoc.URI[len(tgtRoot)+1:]
	}

	if relPath == "" {
		return false
	}

	matched := false
	srcNode.allowedIncludes(srcProfile.Env(), func(include FiveMResourceGraphExpansion) bool {
		if include.IncludeResource == "" || include.IncludePath == "" {
			return true
		}
		if include.IncludePath != relPath && !matchGlob(include.IncludePath, relPath) {
			return true
		}

		resolved := s.resolveFiveMResource(include.IncludeResource)
		if resolved == nil || resolved.RootURI != tgtRoot {
			return true
		}

		matched = true
		return false
	})

	return matched
}

func (s *Server) classifyDocumentEnv(res *FiveMResource, doc *Document) FileEnv {
	if res == nil {
		return EnvUnknown
	}

	var relPath string

	if len(doc.URI) > len(res.RootURI) {
		relPath = doc.URI[len(res.RootURI)+1:]
	} else {
		relPath = ""
	}

	var (
		sharedGlobs = res.SharedGlobs
		clientGlobs = res.ClientGlobs
		serverGlobs = res.ServerGlobs
	)

	// `file` packages assets (including Lua files), but does not make them
	// executable. Read manifest entries directly so the compatibility globs
	// above can continue to describe all shared files.
	if res.Manifest != nil {
		sharedGlobs = nil
		clientGlobs = nil
		serverGlobs = nil
		for _, entry := range res.Manifest.Entries {
			switch entry.EmittedName {
			case "client_script":
				clientGlobs = append(clientGlobs, entry.Value)
			case "server_script":
				serverGlobs = append(serverGlobs, entry.Value)
			case "shared_script":
				sharedGlobs = append(sharedGlobs, entry.Value)
			}
		}
	}

	for _, glob := range sharedGlobs {
		if matchGlob(glob, relPath) {
			return EnvShared
		}
	}

	var isClient, isServer bool
	for _, glob := range clientGlobs {
		if matchGlob(glob, relPath) {
			isClient = true
			break
		}
	}
	for _, glob := range serverGlobs {
		if matchGlob(glob, relPath) {
			isServer = true
			break
		}
	}

	if isClient && isServer {
		return EnvShared
	}
	if isClient {
		return EnvClient
	}
	if isServer {
		return EnvServer
	}
	return EnvUnknown
}

func fiveMResourceNameFromRoot(root string) string {
	idx := strings.LastIndexByte(root, '/')
	if idx == -1 {
		return strings.ToLower(root)
	}

	return strings.ToLower(root[idx+1:])
}

// removeFiveMResource removes a FiveM resource associated with the given URI from
// the server state. It performs the following steps:
//   - Locate the resource by its root URI inferred from the document URI
//   - Remove the resource node from the graph (single source of truth)
//   - Remove the resource node from the graph
//   - Invalidate FiveMProfileCached for all documents under the resource root
func removeFiveMResource(server *Server, uri URI) {
	if server == nil {
		return
	}
	uriStr := string(uri)
	if server.FiveMResourceGraph == nil || len(server.FiveMResourceGraph.ByRoot) == 0 {
		return
	}

	var targetRoot string
	var targetRes *FiveMResource
	// Search graph by root for the candidate resource
	for root, node := range server.FiveMResourceGraph.ByRoot {
		if root == "" || node == nil || node.Resource == nil {
			continue
		}
		if uriStr == root || strings.HasPrefix(uriStr, root+"/") {
			if targetRoot == "" || len(root) > len(targetRoot) {
				targetRoot = root
				targetRes = node.Resource
			}
		}
	}
	if targetRes == nil {
		return
	}
	oldBindings := server.snapshotFiveMBindingsUnder(targetRoot)

	// Remove from graph
	if targetRoot != "" {
		if gnode := server.FiveMResourceGraph.NodeByRoot(targetRoot); gnode != nil {
			server.FiveMResourceGraph.removeNode(gnode)
		} else {
			delete(server.FiveMResourceGraph.ByRoot, targetRoot)
		}
	}
	if targetRes.Name != "" {
		delete(server.FiveMResourceGraph.ByName, targetRes.Name)
	}
	// A legacy manifest may still define this resource after fxmanifest.lua is
	// removed. Restore that topology before migrating the scripts.
	var fallback *Document
	for dURI, doc := range server.Documents {
		if doc == nil || dURI == string(uri) || !doc.IsFiveMManifest || doc.Dir == "" {
			continue
		}
		if doc.Dir != server.uriToPath(targetRoot) {
			continue
		}
		if fallback == nil || strings.HasSuffix(dURI, "/fxmanifest.lua") {
			fallback = doc
		}
	}
	if fallback != nil {
		server.registerFiveMManifestResource(server.parseFiveMManifest(fallback))
	} else if server.GlobalIndex != nil {
		server.GlobalIndex.UnregisterFiveMResource(ResourceURI(targetRoot))
	}
	server.reconcileFiveMBindings(targetRoot, oldBindings)
}
