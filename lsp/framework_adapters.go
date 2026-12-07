package lsp

import (
	"reflect"
	"strings"

	"github.com/FRFlo/lugo/localization"
)

// FrameworkAdapterConfig selects an optional framework adapter pack. Adapter packs
// only contribute editor metadata; they do not alter Lua resolution semantics.
type FrameworkAdapterConfig struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type FrameworkAdapterSymbol struct {
	Kind          string // event, export, callback, player, or job
	Name          string
	Detail        string
	Documentation string
}

type FrameworkAdapter struct {
	Name            string
	Version         string
	KnownGlobals    []string
	Symbols         []FrameworkAdapterSymbol
	DiagnosticCodes []string
}

var frameworkAdapterPacks = []FrameworkAdapter{
	{Name: "esx", Version: "1", KnownGlobals: []string{"ESX"}, Symbols: []FrameworkAdapterSymbol{
		{Kind: "event", Name: "esx:playerLoaded", Detail: localization.Message("", "framework.esx.event")},
		{Kind: "event", Name: "esx:getSharedObject", Detail: localization.Message("", "framework.esx.event")},
		{Kind: "export", Name: "es_extended:getSharedObject", Detail: localization.Message("", "framework.esx.export")},
		{Kind: "callback", Name: "ESX.TriggerServerCallback", Detail: localization.Message("", "framework.esx.callback")},
		{Kind: "callback", Name: "ESX.RegisterServerCallback", Detail: localization.Message("", "framework.esx.callback")},
		{Kind: "player", Name: "ESX.GetPlayerData", Detail: localization.Message("", "framework.esx.player")},
		{Kind: "job", Name: "xPlayer.getJob", Detail: localization.Message("", "framework.esx.job")},
	}},
	{Name: "qbcore", Version: "1", KnownGlobals: []string{"QBCore"}, Symbols: []FrameworkAdapterSymbol{
		{Kind: "event", Name: "QBCore:Client:OnPlayerLoaded", Detail: localization.Message("", "framework.qb.event")},
		{Kind: "event", Name: "QBCore:Server:OnPlayerLoaded", Detail: localization.Message("", "framework.qb.event")},
		{Kind: "export", Name: "qb-core:GetCoreObject", Detail: localization.Message("", "framework.qb.export")},
		{Kind: "callback", Name: "QBCore.Functions.TriggerCallback", Detail: localization.Message("", "framework.qb.callback")},
		{Kind: "callback", Name: "QBCore.Functions.CreateCallback", Detail: localization.Message("", "framework.qb.callback")},
		{Kind: "player", Name: "QBCore.Functions.GetPlayerData", Detail: localization.Message("", "framework.qb.player")},
		{Kind: "job", Name: "PlayerData.job", Detail: localization.Message("", "framework.qb.job")},
	}},
	{Name: "ox", Version: "1", KnownGlobals: []string{"lib"}, Symbols: []FrameworkAdapterSymbol{
		{Kind: "event", Name: "ox:playerLoaded", Detail: localization.Message("", "framework.ox.event")},
		{Kind: "export", Name: "ox_inventory:Items", Detail: localization.Message("", "framework.ox.export")},
		{Kind: "callback", Name: "lib.callback.register", Detail: localization.Message("", "framework.ox.callback")},
		{Kind: "callback", Name: "lib.callback.await", Detail: localization.Message("", "framework.ox.callback")},
		{Kind: "player", Name: "ESX.GetPlayerData", Detail: localization.Message("", "framework.ox.player")},
		{Kind: "job", Name: "playerState.job", Detail: localization.Message("", "framework.ox.job")},
	}},
}

// FrameworkAdapterPacks returns the declarative built-in packs.
func FrameworkAdapterPacks() []FrameworkAdapter { return frameworkAdapterPacks }

// SelectFrameworkAdapters resolves configured names and versions. Unknown or
// incompatible entries are ignored so adding a typo cannot change diagnostics.
func SelectFrameworkAdapters(config []FrameworkAdapterConfig) []FrameworkAdapter {
	return selectFrameworkAdapters(config)
}

func selectFrameworkAdapters(config []FrameworkAdapterConfig) []FrameworkAdapter {
	var out []FrameworkAdapter
	for _, want := range config {
		if want.Enabled != nil && !*want.Enabled {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(want.Name))
		for _, pack := range frameworkAdapterPacks {
			if pack.Name == name && adapterVersionMatches(want.Version, pack.Version) {
				out = append(out, pack)
				break
			}
		}
	}
	return out
}

func adapterVersionMatches(requested, available string) bool {
	if requested == "" || requested == available {
		return true
	}
	// Packs advertise a major line (for example "1"); accept a pinned
	// semver in that line without pretending to model framework behavior.
	return strings.HasPrefix(requested, available+".")
}

func frameworkAdaptersEqual(a, b []FrameworkAdapter) bool { return reflect.DeepEqual(a, b) }

func adapterCompletions(adapters []FrameworkAdapter) []CompletionItem {
	var items []CompletionItem
	for _, adapter := range adapters {
		for _, symbol := range adapter.Symbols {
			item := CompletionItem{Label: symbol.Name, Kind: FunctionCompletion, Detail: symbol.Detail}
			if symbol.Documentation != "" {
				item.Documentation = &MarkupContent{Kind: "markdown", Value: symbol.Documentation}
			}
			items = append(items, item)
		}
	}
	return items
}
