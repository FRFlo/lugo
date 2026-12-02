package lsp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// Values and names come from CitizenFX's TASK_VEHICLE_DRIVE_TO_COORD_LONGRANGE
// eDriveBehaviorFlags documentation, not the order of the GTA data dump.
var gtaDrivingFlags = []struct {
	bit  uint32
	name string
}{
	{1, "DF_StopForCars"}, {2, "DF_StopForPeds"}, {4, "DF_SwerveAroundAllCars"},
	{8, "DF_SteerAroundStationaryCars"}, {16, "DF_SteerAroundPeds"}, {32, "DF_SteerAroundObjects"},
	{64, "DF_DontSteerAroundPlayerPed"}, {128, "DF_StopAtLights"}, {256, "DF_GoOffRoadWhenAvoiding"},
	{512, "DF_DriveIntoOncomingTraffic"}, {1024, "DF_DriveInReverse"}, {2048, "DF_UseWanderFallbackInsteadOfStraightLine"},
	{4096, "DF_AvoidRestrictedAreas"}, {8192, "DF_PreventBackgroundPathfinding"}, {16384, "DF_AdjustCruiseSpeedBasedOnRoadSpeed"},
	{262144, "DF_UseShortCutLinks"}, {524288, "DF_ChangeLanesAroundObstructions"}, {2097152, "DF_UseSwitchedOffNodes"},
	{4194304, "DF_PreferNavmeshRoute"}, {8388608, "DF_PlaneTaxiMode"}, {16777216, "DF_ForceStraightLine"},
	{33554432, "DF_UseStringPullingAtJunctions"}, {536870912, "DF_AvoidHighways"}, {1073741824, "DF_ForceJoinInRoadDirection"},
}

// gtaDrivingStyleHover describes numeric literals passed to documented driving
// style arguments. Unknown bits remain valid and are displayed without warning.
func (s *Server) gtaDrivingStyleHover(doc *Document, offset uint32) *Hover {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return nil
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return nil
	}
	n := doc.Tree.Nodes[id]
	if n.Kind != ast.KindNumber || n.Start > n.End || n.End > uint32(len(doc.Source())) || n.Parent == ast.InvalidNode || int(n.Parent) >= len(doc.Tree.Nodes) {
		return nil
	}
	call := doc.Tree.Nodes[n.Parent]
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return nil
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return nil
	}
	var index uint32
	switch string(doc.Source()[fn.Start:fn.End]) {
	case "TaskVehicleDriveToCoordLongrange":
		index = 6
	case "TaskVehicleDriveWander":
		index = 3
	case "TaskVehicleEscort":
		index = 5
	case "SetDriveTaskDrivingStyle":
		index = 1
	default:
		return nil
	}
	if callArgument(doc, call, index) != id || !s.gtaResolvedNative(doc, call.Left) {
		return nil
	}
	raw := string(doc.Source()[n.Start:n.End])
	base := 10
	if strings.HasPrefix(raw, "0x") || strings.HasPrefix(raw, "0X") {
		base = 0
	}
	value, err := strconv.ParseUint(raw, base, 32)
	if err != nil {
		return nil
	}
	remaining := uint32(value)
	var b strings.Builder
	fmt.Fprintf(&b, "**Driving style** `%d` (`0x%X`)\n\n", value, value)
	if remaining == 0 {
		b.WriteString("No flags set.\n\n")
	}
	for _, flag := range gtaDrivingFlags {
		if remaining&flag.bit != 0 {
			fmt.Fprintf(&b, "- `%s` (%d)\n", flag.name, flag.bit)
			remaining &^= flag.bit
		}
	}
	if remaining != 0 {
		fmt.Fprintf(&b, "\nOther bits: `0x%X` (not listed in the reference).\n", remaining)
	}
	b.WriteString("\n[CitizenFX driving behavior flags](https://github.com/citizenfx/natives/blob/master/TASK/TaskVehicleDriveToCoordLongrange.md)")
	r := getNodeRange(doc.Tree, id)
	return &Hover{Contents: s.hoverContent(b.String()), Range: &r}
}
