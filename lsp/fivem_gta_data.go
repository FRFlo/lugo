package lsp

import (
	"embed"
	"encoding/json"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_data/*.txt
var gtaDataFS embed.FS

type gtaNativeCatalog struct {
	file       string
	argument   uint32
	values     []string
	additional []gtaNativeCatalog
}

var gtaNativeCatalogs = func() map[string]gtaNativeCatalog {
	catalogs := map[string]gtaNativeCatalog{
		"ShakeCam":                                    {file: "camShakeTypesCompact", argument: 1},
		"ShakeGameplayCam":                            {file: "camShakeTypesCompact"},
		"ShakeCinematicCam":                           {file: "camShakeTypesCompact"},
		"TaskStartScenarioInPlace":                    {file: "scenariosCompact", argument: 1},
		"TaskStartScenarioAtPosition":                 {file: "scenariosCompact", argument: 1},
		"AnimpostfxPlay":                              {file: "animPostFxNamesCompact"},
		"AnimpostfxStop":                              {file: "animPostFxNamesCompact"},
		"AnimpostfxIsRunning":                         {file: "animPostFxNamesCompact"},
		"AnimpostfxStopAndDoUnk":                      {file: "animPostFxNamesCompact"},
		"AnimpostfxGetUnk":                            {file: "animPostFxNamesCompact"},
		"SetExclusiveScenarioGroup":                   {file: "scenarioGroupNames"},
		"DoesScenarioGroupExist":                      {file: "scenarioGroupNames"},
		"IsScenarioTypeEnabled":                       {file: "scenariosCompact"},
		"SetScenarioTypeEnabled":                      {file: "scenariosCompact"},
		"IsPedUsingScenario":                          {file: "scenariosCompact", argument: 1},
		"AddPatrolRouteNode":                          {file: "scenariosCompact", argument: 1},
		"TaskStandGuard":                              {file: "scenariosCompact", argument: 5},
		"RequestAnimSet":                              {file: "movementClipsetsCompact"},
		"HasAnimSetLoaded":                            {file: "movementClipsetsCompact"},
		"RemoveAnimSet":                               {file: "movementClipsetsCompact"},
		"RequestClipSet":                              {file: "movementClipsetsCompact"},
		"HasClipSetLoaded":                            {file: "movementClipsetsCompact"},
		"RemoveClipSet":                               {file: "movementClipsetsCompact"},
		"SetPedMovementClipset":                       {file: "movementClipsetsCompact", argument: 1},
		"SetPedWeaponMovementClipset":                 {file: "movementClipsetsCompact", argument: 1},
		"SetPedStrafeClipset":                         {file: "movementClipsetsCompact", argument: 1},
		"SetPedDriveByClipsetOverride":                {file: "movementClipsetsCompact", argument: 1},
		"SetScenarioGroupEnabled":                     {file: "scenarioGroupNames"},
		"IsScenarioGroupEnabled":                      {file: "scenarioGroupNames"},
		"StartAudioScene":                             {file: "audioSceneNames"},
		"StopAudioScene":                              {file: "audioSceneNames"},
		"IsAudioSceneActive":                          {file: "audioSceneNames"},
		"PrepareAlarm":                                {file: "alarmSounds"},
		"StartAlarm":                                  {file: "alarmSounds"},
		"StopAlarm":                                   {file: "alarmSounds"},
		"IsAlarmPlaying":                              {file: "alarmSounds"},
		"PrepareMusicEvent":                           {file: "musicEventNames"},
		"TriggerMusicEvent":                           {file: "musicEventNames"},
		"CancelMusicEvent":                            {file: "musicEventNames"},
		"RequestAmbientAudioBank":                     {file: "ambientAudioBankNames"},
		"RequestMissionAudioBank":                     {file: "missionAudioBankNames"},
		"ReleaseNamedScriptAudioBank":                 {file: "scriptAudioBankNames"},
		"RequestScriptAudioBank":                      {file: "scriptAudioBankNames"},
		"PlayMissionCompleteAudio":                    {file: "missionCompleteAudioNames"},
		"PlayPoliceReport":                            {file: "policeReportNames"},
		"RequestCutFile":                              {file: "cutsceneNames"},
		"HasCutFileLoaded":                            {file: "cutsceneNames"},
		"RemoveCutFile":                               {file: "cutsceneNames"},
		"GetCutFileNumSections":                       {file: "cutsceneNames"},
		"RequestCutscene":                             {file: "cutsceneNames"},
		"RequestCutsceneWithPlaybackList":             {file: "cutsceneNames"},
		"ApplyPedDamagePack":                          {file: "pedDamagePacks", argument: 1},
		"SetStaticEmitterEnabled":                     {file: "staticEmitters"},
		"SetEmitterRadioStation":                      {file: "staticEmitters", additional: []gtaNativeCatalog{{file: "radioStations", argument: 1}}},
		"SetAmbientZoneState":                         {file: "ambientZones"},
		"SetAmbientZoneStatePersistent":               {file: "ambientZones"},
		"GetCurrentTrackSoundName":                    {file: "radioStations"},
		"SetInitialPlayerStation":                     {file: "radioStations"},
		"ForceMusicTrackList":                         {file: "radioStations"},
		"SetRadioToStationName":                       {file: "radioStations"},
		"UnlockRadioStationTrackList":                 {file: "radioStations"},
		"LockRadioStationTrackList":                   {file: "radioStations"},
		"SetCustomRadioTrackList":                     {file: "radioStations"},
		"ClearCustomRadioTrackList":                   {file: "radioStations"},
		"SetRadioTrackMix":                            {file: "radioStations"},
		"GetCurrentRadioTrackPlaybackTime":            {file: "radioStations"},
		"SetRadioTrack":                               {file: "radioStations"},
		"SetVehRadioStation":                          {file: "radioStations", argument: 1},
		"PresetInteriorAmbientCache":                  {file: "timecycleModifiers"},
		"SetTimecycleModifier":                        {file: "timecycleModifiers"},
		"CloneTimecycleModifier":                      {file: "timecycleModifiers"},
		"SetTransitionTimecycleModifier":              {file: "timecycleModifiers"},
		"SetExtraTimecycleModifier":                   {file: "timecycleModifiers"},
		"SetTimecycleModifierVar":                     {file: "timecycleModifiers"},
		"RequestIpl":                                  {file: "ipls"},
		"RemoveIpl":                                   {file: "ipls"},
		"IsIplActive":                                 {file: "ipls"},
		"RequestWaypointRecording":                    {file: "waypointRecordings"},
		"GetIsWaypointRecordingLoaded":                {file: "waypointRecordings"},
		"RemoveWaypointRecording":                     {file: "waypointRecordings"},
		"WaypointRecordingGetSpeedAtPoint":            {file: "waypointRecordings"},
		"WaypointRecordingGetCoord":                   {file: "waypointRecordings"},
		"WaypointRecordingGetNumPoints":               {file: "waypointRecordings"},
		"WaypointRecordingGetClosestWaypoint":         {file: "waypointRecordings"},
		"UseWaypointRecordingAsAssistedMovementRoute": {file: "waypointRecordings"},
		"TaskVehicleFollowWaypointRecording":          {file: "waypointRecordings", argument: 2},
		"HasThisCutsceneLoaded":                       {file: "cutsceneNames"},
		"SetAudioSceneVariable":                       {file: "audioSceneNames"},
		"IsAmbientZoneEnabled":                        {file: "ambientZones"},
		"ClearAmbientZoneState":                       {file: "ambientZones"},
		"LinkStaticEmitterToEntity":                   {file: "staticEmitters"},
		"IsRadioStationFavourited":                    {file: "radioStations"},
		"FreezeRadioStation":                          {file: "radioStations"},
		"UnfreezeRadioStation":                        {file: "radioStations"},
		"LockRadioStation":                            {file: "radioStations"},
		"SetRadioStationIsVisible":                    {file: "radioStations"},
		"SetRadioStationMusicOnly":                    {file: "radioStations"},
		"RemoveTimecycleModifier":                     {file: "timecycleModifiers"},
		"RemoveTimecycleModifierVar":                  {file: "timecycleModifiers"},
		"GetTimecycleModifierIndexByName":             {file: "timecycleModifiers"},
		"GetTimecycleModifierVarCount":                {file: "timecycleModifiers"},
		"GetTimecycleModifierVar":                     {file: "timecycleModifiers"},
		"DoesTimecycleModifierHasVar":                 {file: "timecycleModifiers"},
		"GetTimecycleModifierVarNameByIndex":          {file: "timecycleModifiers"},
	}
	valuesByFile := make(map[string][]string)
	load := func(catalog *gtaNativeCatalog) {
		if values, ok := valuesByFile[catalog.file]; ok {
			catalog.values = values
			return
		}
		data, err := gtaDataFS.ReadFile("gta_data/" + catalog.file + ".txt")
		if err != nil {
			panic(err)
		}
		if err := json.Unmarshal(data, &catalog.values); err != nil {
			panic(err)
		}
		valuesByFile[catalog.file] = catalog.values
	}
	for name, catalog := range catalogs {
		load(&catalog)
		for i := range catalog.additional {
			load(&catalog.additional[i])
		}
		catalogs[name] = catalog
	}
	return catalogs
}()

func (s *Server) gtaCatalogForCall(doc *Document, call ast.Node) (gtaNativeCatalog, bool) {
	if doc == nil || doc.Tree == nil || call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) || !s.getDocumentFiveMProfile(doc).HasResource() {
		return gtaNativeCatalog{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.End > uint32(len(doc.Source())) {
		return gtaNativeCatalog{}, false
	}
	name := string(doc.Source()[fn.Start:fn.End])
	canonical := name
	switch name {
	case "GetCurrentRadioTrackName":
		canonical = "GetCurrentTrackSoundName"
	case "IsRadioStationVisible":
		canonical = "IsRadioStationFavourited"
	case "SetRadioStationDisabled":
		canonical = "LockRadioStation"
	case "RequestCutsceneEx":
		canonical = "RequestCutsceneWithPlaybackList"
	case "StopScreenEffect":
		canonical = "AnimpostfxStop"
	case "StartScreenEffect":
		canonical = "AnimpostfxPlay"
	}
	catalog, ok := gtaNativeCatalogs[canonical]
	if !ok {
		return gtaNativeCatalog{}, false
	}
	if name == canonical {
		if !s.gtaResolvedNative(doc, call.Left) {
			return gtaNativeCatalog{}, false
		}
	} else if s.gtaResolvedNativeAlias(doc, call.Left) != canonical {
		return gtaNativeCatalog{}, false
	}
	return catalog, true
}

func gtaCatalogURL(c gtaNativeCatalog) string {
	return "https://github.com/DurtyFree/gta-v-data-dumps/blob/master/" + c.file + ".json"
}

func (s *Server) gtaNativeCompletions(doc *Document, offset uint32) ([]CompletionItem, bool) {
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return nil, false
	}
	n := doc.Tree.Nodes[id]
	if n.Kind != ast.KindString || n.Parent == ast.InvalidNode || int(n.Parent) >= len(doc.Tree.Nodes) {
		return nil, false
	}
	call := doc.Tree.Nodes[n.Parent]
	catalog, ok := s.gtaCatalogForCall(doc, call)
	if !ok {
		return nil, false
	}
	if callArgument(doc, call, catalog.argument) != id {
		matched := false
		for _, candidate := range catalog.additional {
			if callArgument(doc, call, candidate.argument) == id {
				catalog, matched = candidate, true
				break
			}
		}
		if !matched {
			return nil, false
		}
	}
	if offset < n.Start || offset > n.End || offset > uint32(len(doc.Source())) {
		return nil, false
	}
	prefixSource := string(doc.Source()[n.Start:offset])
	prefix := ""
	if len(prefixSource) > 0 {
		switch prefixSource[0] {
		case '\'', '"':
			prefix = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\'`, `'`, `\n`, "\n", `\r`, "\r").Replace(prefixSource[1:])
		case '[':
			if i := strings.IndexByte(prefixSource[1:], '['); i >= 0 {
				prefix = prefixSource[i+2:]
			}
		}
	}
	const maxItems = 200
	items := make([]CompletionItem, 0, min(len(catalog.values), maxItems))
	var escaper *strings.Replacer
	if n.Start < uint32(len(doc.Source())) && (doc.Source()[n.Start] == '\'' || doc.Source()[n.Start] == '"') {
		quote := string(doc.Source()[n.Start])
		escaper = strings.NewReplacer(`\`, `\\`, quote, `\`+quote, "\n", `\n`, "\r", `\r`)
	}
	for _, value := range catalog.values {
		if len(value) < len(prefix) || !strings.EqualFold(value[:len(prefix)], prefix) {
			continue
		}
		if len(items) == maxItems {
			return items, true
		}
		insert := value
		if escaper != nil {
			insert = escaper.Replace(value)
		}
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: "GTA V · " + catalog.file, InsertText: insert, Documentation: new(s.completionContent("[GTA V data dump](" + gtaCatalogURL(catalog) + ")"))})
	}
	return items, false
}
